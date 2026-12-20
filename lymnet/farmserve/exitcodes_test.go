// exitcodes_test.go covers the exit codes of the serve and probe modes.

package farmserve

import (
	"errors"
	"fmt"
	"testing"

	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestModeExitCodes(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()

	wrapped := func(err error) error { return fmt.Errorf("serve: %w", err) }
	other := errors.New("the disk is full")

	for _, tt := range []struct {
		name  string
		facts serveExitFacts
		want  int
	}{
		{"ACleanEnd", serveExitFacts{}, 0},
		{"AServerAlreadyRunning", serveExitFacts{err: wrapped(ErrRunning)}, 3},
		{"AFailedStartProbe", serveExitFacts{err: wrapped(ErrMachineProbe)}, 4},
		{"AnyOtherError", serveExitFacts{err: other}, 1},
		{"ARestartOutsideOwnUserMode", serveExitFacts{err: wrapped(ErrRestart)}, 1},
		{"ASelfCheckOutsideOwnUserMode", serveExitFacts{err: wrapped(ErrSelfCheck)}, 1},
		{"AnOwnUsersCleanEnd", serveExitFacts{ownUser: true}, 0},
		{"AnOwnUsersRestart", serveExitFacts{err: wrapped(ErrRestart), ownUser: true}, 6},
		{"AnOwnUsersServerAlreadyRunning", serveExitFacts{err: wrapped(ErrRunning), ownUser: true}, 3},
		{"AnOwnUsersFailedStartProbe", serveExitFacts{err: wrapped(ErrMachineProbe), ownUser: true}, 4},
		{"AnOwnUsersFailedSelfCheck", serveExitFacts{err: wrapped(ErrSelfCheck), ownUser: true}, 5},
		{"AnyOtherErrorOfAnOwnUser", serveExitFacts{err: other, ownUser: true}, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := serveExitCode(tt.facts); got != tt.want {
				t.Errorf("serveExitCode(%v) = %d; want %d", tt.facts, got, tt.want)
			}
		})
	}

	for _, tt := range []struct {
		name  string
		facts probeExitFacts
		want  int
	}{
		{"EveryProbeStepPassed", probeExitFacts{}, 0},
		{"ASelfCheckThatFailed", probeExitFacts{selfCheckErr: wrapped(ErrSelfCheck)}, 5},
		{"AnExecutableThatIsNotFound", probeExitFacts{executableErr: other}, 5},
		{"AMachineThatFailedAProbe", probeExitFacts{probeErr: wrapped(ErrMachineProbe)}, 4},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := probeExitCode(tt.facts); got != tt.want {
				t.Errorf("probeExitCode(%v) = %d; want %d", tt.facts, got, tt.want)
			}
		})
	}
}
