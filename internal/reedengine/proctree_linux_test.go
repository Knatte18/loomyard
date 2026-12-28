// proctree_linux_test.go covers the scan for live tmux servers over real processes whose open files cannot be read.

package reedengine

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func init() {
	childBodies["unreadable"] = runUnreadableChild
}

// runUnreadableChild makes this process one whose open files its own user may not read.
// It says so on stdout and returns once stdin ends.
func runUnreadableChild() {
	if err := unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("ready")
	_, _ = io.Copy(io.Discard, os.Stdin)
}

// startUnreadableChild starts a process whose command line names e's socket key and whose open files cannot be read.
// The returned function lets it exit, and the process is reaped as it does.
func startUnreadableChild(t *testing.T, e *Engine) (release func()) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	cmd := execkit.Command(exe)
	cmd.Args = []string{e.cfg.Tmux, "-L", e.Socket()}
	cmd.Env = append(os.Environ(), childBodyEnv+"=unreadable")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("StdinPipe: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("StdoutPipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start the child: %v", err)
	}
	line, readErr := bufio.NewReader(stdout).ReadString('\n')
	reaped := make(chan struct{})
	go func() {
		defer close(reaped)
		_ = cmd.Wait()
	}()
	t.Cleanup(func() {
		_ = stdin.Close()
		<-reaped
	})
	if line != "ready\n" {
		t.Fatalf("the child said %q, %v; want it ready", line, readErr)
	}
	return func() { _ = stdin.Close() }
}

func TestSocketServers_ProcessWithUnreadableFiles(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	tests := []struct {
		name  string
		exits bool
		grace time.Duration
	}{
		{name: "one that exits during the scan is skipped", exits: true, grace: time.Minute},
		{name: "one that stays alive fails the scan", grace: 50 * time.Millisecond},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newTestEngine(t)
			e.cfg.Tmux = "tmux"
			e.serverGrace = tt.grace
			release := startUnreadableChild(t, e)
			if tt.exits {
				timer := time.AfterFunc(200*time.Millisecond, release)
				t.Cleanup(func() { timer.Stop() })
			}

			servers, err := e.socketServers()

			if tt.exits && err != nil {
				t.Errorf("socketServers() error = %v; want none once the process is gone", err)
			}
			if !tt.exits && !errors.Is(err, fs.ErrPermission) {
				t.Errorf("socketServers() error = %v; want the refused read", err)
			}
			if len(servers) != 0 {
				t.Errorf("socketServers() = %+v; want no server", servers)
			}
		})
	}
}
