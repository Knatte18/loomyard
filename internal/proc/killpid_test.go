// killpid_test.go covers KillPID, which has the same name and signature on both platforms,
// so the file carries no platform constraint.
// Its tests spawn real children, which the package's Test Tier Purity allowlist admits, as process control is its subject.

package proc

import (
	"os/exec"
	"runtime"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestKillPID_KillsLiveProcess(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.Command("cmd", "/c", "ping", "-n", "6", "127.0.0.1")
	} else {
		cmd = exec.Command("sleep", "5")
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("cmd.Start() failed: %v", err)
	}
	pid := cmd.Process.Pid

	if err := KillPID(pid); err != nil {
		t.Errorf("KillPID(%d) = %v; want nil (live process)", pid, err)
	}

	// A killed process's Wait must report an error (a non-zero or signaled exit).
	// That separates a forced termination from the sleep elapsing on its own.
	if err := cmd.Wait(); err == nil {
		t.Errorf("cmd.Wait() = nil; want non-nil (process was force-killed, not a clean exit)")
	}
}

func TestKillPID_DeadPIDReturnsError(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	pid := exitedChildPID(t)
	if err := KillPID(pid); err == nil {
		t.Errorf("KillPID(%d) = nil; want non-nil error (process has exited)", pid)
	}
}
