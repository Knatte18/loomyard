// isalive_test.go covers IsAlive, which has the same name and signature on both platforms.
// The file therefore carries no platform constraint.
// The package's Test Tier Purity allowlist admits its spawned child, since process control is the package's subject.

package proc

import (
	"os"
	"os/exec"
	"runtime"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// exitedChildPID returns the PID of a child process that has exited.
func exitedChildPID(t *testing.T) int {
	t.Helper()

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.Command("cmd", "/c", "exit", "0")
	} else {
		cmd = exec.Command("true")
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("cmd.Start() failed: %v", err)
	}
	pid := cmd.Process.Pid
	if err := cmd.Wait(); err != nil {
		t.Fatalf("cmd.Wait() failed: %v", err)
	}
	return pid
}

func TestIsAlive(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		pid  func(t *testing.T) int
		want bool
	}{
		{"own process", func(*testing.T) int { return os.Getpid() }, true},
		{"exited child", exitedChildPID, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			pid := tt.pid(t)
			if got := IsAlive(pid); got != tt.want {
				t.Errorf("IsAlive(%d) = %v; want %v", pid, got, tt.want)
			}
		})
	}
}
