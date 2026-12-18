//go:build linux

// processalive_linux_test.go pins that ProcessAlive reads a holder process that exited but was never reaped as dead.

package parentlock_test

import (
	"errors"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestProcessAlive_UnreapedHolderReadsAsDead(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	holder := execkit.Command("sleep", "30")
	if err := holder.Start(); err != nil {
		t.Fatalf("start sleep: %v", err)
	}
	t.Cleanup(func() {
		_ = holder.Process.Kill()
		_ = holder.Wait()
	})
	pid := holder.Process.Pid
	startTime, ok := proc.StartTime(pid)
	if !ok {
		t.Fatalf("StartTime(%d) reported false for a live child", pid)
	}
	if !parentlock.ProcessAlive(pid, startTime) {
		t.Fatalf("ProcessAlive(%d, %q) = false for the running holder; want true", pid, startTime)
	}

	if err := holder.Process.Kill(); err != nil {
		t.Fatalf("kill holder: %v", err)
	}
	// WNOWAIT returns once the holder has exited and leaves it unreaped, a zombie.
	var info unix.Siginfo
	for {
		err := unix.Waitid(unix.P_PID, pid, &info, unix.WEXITED|unix.WNOWAIT, nil)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			t.Fatalf("Waitid(%d): %v", pid, err)
		}
		break
	}

	if parentlock.ProcessAlive(pid, startTime) {
		t.Errorf("ProcessAlive(%d, %q) = true for the exited, unreaped holder; want false", pid, startTime)
	}
}
