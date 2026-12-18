// fixtureprocesses_integration_linux_test.go pins how the smoke fixtures end the processes left under their temp dirs.
// It reads the process table through /proc, so only Linux compiles it.

package loomcli

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestWaitForFixtureProcessesToExit_KillsWhatOutlivesItsPatienceAndAPusherAtOnce asserts the cleanup ends a process.
// A plain process runs under the test's temp dir and does not exit within the patience;
// it stands for a detached `lym board sync` that is still running after its verb returned.
// A process whose command line names the pusher verb is ended at once, well before its patience ends.
// Either must be dead once the test returns, or it outlives the package's run and fails it.
//
//testtiming:keep pins that the fixture cleanup SIGKILLs a process left under the test's temp root
func TestWaitForFixtureProcessesToExit_KillsWhatOutlivesItsPatienceAndAPusherAtOnce(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	tests := []struct {
		name     string
		argv     []string
		patience time.Duration
		// endsBeforePatience requires the cleanup to return before the patience is spent.
		endsBeforePatience bool
	}{
		{"APlainProcessAfterItsPatience", []string{"sleep", "60"}, 100 * time.Millisecond, false},
		// The shell's $0 and $1 put the pusher verb in its command line, and it blocks reading a pipe held open.
		{"APusherAtOnce", append([]string{"sh", "-c", "read line"}, pusherVerb...), fixtureProcessPatience, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// The pipe's write end stays open past the fixture's cleanup, so no EOF ends the process before the kill.
			stdin, held, err := os.Pipe()
			if err != nil {
				t.Fatalf("open the stdin pipe: %v", err)
			}
			t.Cleanup(func() { _ = held.Close() })
			done := make(chan error, 1)
			var cmd *exec.Cmd
			started := time.Now()
			t.Run("fixture", func(t *testing.T) {
				waitForFixtureProcessesToExit(t, tt.patience)
				cmd = execkit.Command(tt.argv[0], tt.argv[1:]...)
				cmd.Dir = t.TempDir()
				cmd.Stdin = stdin
				if err := cmd.Start(); err != nil {
					t.Fatalf("start %q: %v", tt.argv, err)
				}
				_ = stdin.Close()
				go func() { done <- cmd.Wait() }()
			})
			if cmd == nil || cmd.Process == nil {
				t.Fatal("the fixture subtest started no process")
			}
			if elapsed := time.Since(started); tt.endsBeforePatience && elapsed >= tt.patience {
				t.Errorf("the fixture's cleanup took %s; want it under the patience %s", elapsed, tt.patience)
			}

			select {
			case err := <-done:
				var exitErr *exec.ExitError
				if !errors.As(err, &exitErr) {
					t.Fatalf("%q under the fixture's temp dir ended with %v; want it killed", tt.argv, err)
				}
				status := exitErr.Sys().(syscall.WaitStatus)
				if !status.Signaled() || status.Signal() != syscall.SIGKILL {
					t.Errorf("%q under the fixture's temp dir ended with status %v; want killed by SIGKILL", tt.argv, status)
				}
			case <-time.After(5 * time.Second):
				_ = cmd.Process.Kill()
				t.Fatalf("%q under the fixture's temp dir still runs after the fixture's cleanup; want it killed", tt.argv)
			}
		})
	}
}
