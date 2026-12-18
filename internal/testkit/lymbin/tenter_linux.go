// tenter_linux.go puts a built tenter on PATH and approves a tenter config directory.
// A test takes both steps before lym starts a program under a policy of its own.

package lymbin

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/costkit"
	"github.com/Knatte18/loomyard/internal/testkit/ptykit"
)

// approveTimeout bounds one approval, whose only wait is for its own confirmation.
const approveTimeout = time.Minute

// InstallTenter copies the built `lym` binary under the name `tenter` into a temp directory.
// It puts that directory first on `PATH` and returns the copy's path.
// It sets process-global state through t.Setenv, so the calling test is not parallel.
func InstallTenter(t *testing.T) string {
	t.Helper()
	built := Build(t)
	dir := t.TempDir()
	tenter := filepath.Join(dir, "tenter")
	CopyExecutable(t, built, tenter)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return tenter
}

// ApproveTenter approves the tenter config directory configDir with the binary tenter, answering its confirmation.
// The approval runs on a pseudo-terminal, which it takes as its session's controlling terminal.
// It skips the test where the host cannot confine a start as a test would assert.
func ApproveTenter(t *testing.T, tenter, configDir string) {
	t.Helper()
	master, terminal := ptykit.Open(t)
	ctx, cancel := context.WithTimeout(context.Background(), approveTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, tenter, "tenter", "approve")
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(), "TENTER_CONFIG_DIR="+configDir)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = terminal, terminal, terminal
	// The new session leads its own process group, which the cancel kills whole.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	costkit.CountProcess()
	if err := cmd.Start(); err != nil {
		t.Fatalf("start tenter approve: %v", err)
	}
	// With this end closed, the read below ends once the approval has exited.
	if err := terminal.Close(); err != nil {
		t.Fatalf("close the pseudo-terminal's terminal end: %v", err)
	}

	var output strings.Builder
	chunk := make([]byte, 4096)
	answered := false
	for {
		n, readErr := master.Read(chunk)
		output.Write(chunk[:n])
		if !answered && strings.Contains(output.String(), "Type yes to approve") {
			answer := "yes\n"
			if strings.Contains(output.String(), "landlock: missing") {
				answer = "no\n"
			}
			if _, err := master.WriteString(answer); err != nil {
				t.Fatalf("answer tenter approve: %v", err)
			}
			answered = true
		}
		if readErr != nil {
			break
		}
	}
	err := cmd.Wait()
	if strings.Contains(output.String(), "landlock: missing") {
		t.Skip("this kernel lacks the Landlock ABI tenter needs, so a start would not be confined as the test asserts")
	}
	if err != nil && strings.Contains(output.String(), "legacy_tiocsti") {
		// A skip is read by its last printed line, so the output goes before the reason.
		t.Logf("tenter approve output:\n%s", output.String())
		t.Skip("tenter refuses while the setting dev.tty.legacy_tiocsti is on")
	}
	if err != nil {
		t.Fatalf("tenter approve: %v; output:\n%s", err, output.String())
	}
}
