// launchopener_linux_integration_test.go drives launchOpener over a real process that fails.

package boardcli

import (
	"errors"
	"os/exec"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestLaunchOpenerReportsAFailedOpener checks the channel of a started opener carries its exit failure.
func TestLaunchOpenerReportsAFailedOpener(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	exited, err := launchOpener(exec.Command("false"))
	if err != nil {
		t.Fatalf("launchOpener: %v", err)
	}
	select {
	case err := <-exited:
		var failed *exec.ExitError
		if !errors.As(err, &failed) || failed.ExitCode() != 1 {
			t.Errorf("exit status = %v; want exit code 1", err)
		}
	case <-time.After(time.Minute):
		t.Fatalf("the opener's exit status never arrived")
	}
}
