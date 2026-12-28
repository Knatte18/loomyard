package testmain_test

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/testkit/testmain"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// leftoverRoleEnv turns a re-executed test binary into a run that leaves a process behind.
const leftoverRoleEnv = "TESTMAIN_LEFTOVER_ROLE"

// runLeftoverRole runs, as a test binary would, one "test" that leaves a sleeper in the run directory.
// It writes the run directory to stdout and returns the run's exit code.
func runLeftoverRole() int {
	sleeper := exec.Command("sleep", "60")
	code := testmain.Run(os.Stderr, nil, time.Millisecond, func() int {
		sleeper.Dir = os.Getenv("TMPDIR")
		fmt.Print(sleeper.Dir)
		if err := sleeper.Start(); err != nil {
			panic(err)
		}
		awaitCommandLine(sleeper)
		return 0
	})
	// Reaped here, so the process is gone once this one exits.
	_ = sleeper.Wait()
	return code
}

// awaitCommandLine waits until the started command's process shows its arguments, and panics when it never does.
func awaitCommandLine(cmd *exec.Cmd) {
	// Start returns when the exec closes its pipe, before the kernel has set up the new program's arguments.
	want := strings.Join(cmd.Args, "\x00") + "\x00"
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		got, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", cmd.Process.Pid))
		if string(got) == want {
			return
		}
		if time.Now().After(deadline) {
			panic(fmt.Sprintf("the command line of process %d reads %q, %v; want %q", cmd.Process.Pid, got, err, want))
		}
	}
}

func TestALeftProcessFailsThePackage(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()
	role := exec.Command(os.Args[0])
	role.Env = append(os.Environ(), leftoverRoleEnv+"=1")
	var stdout, stderr bytes.Buffer
	role.Stdout, role.Stderr = &stdout, &stderr

	err := role.Run()

	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Fatalf("the run = %v; want exit status 1\n%s", err, stderr.String())
	}
	if want := `left running by the package: ["sleep" "60"]`; !strings.Contains(stderr.String(), want) {
		t.Errorf("the run wrote %q; want a line holding %s", stderr.String(), want)
	}
	if _, err := os.Lstat(stdout.String()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Lstat(%q) of the run directory = %v; want fs.ErrNotExist", stdout.String(), err)
	}
}
