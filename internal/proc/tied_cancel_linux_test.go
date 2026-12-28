// tied_cancel_linux_test.go covers a context that ends while a tied start still runs.
// The starts run in a process that leads a group of its own, so a kill of the caller's group ends only that process.

package proc_test

import (
	"os"
	"syscall"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestStartTiedCancelledWhileStartingKillsTheChildAndSparesTheCaller(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// The cancel races the rest of the start, so one start alone could miss the window.
	caller := execkit.Command(os.Args[0])
	caller.Env = append(os.Environ(), cancelledStartsEnv+"=100")
	caller.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if output, err := caller.CombinedOutput(); err != nil {
		t.Errorf("the caller of the cancelled starts ended with %v; want exit 0\n%s", err, output)
	}
}
