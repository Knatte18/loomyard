// arbiterconsume.go applies a resume verdict of the arbiter at a relaunch, and builds the relaunch request of a run.

package loomcli

import (
	"context"
	"fmt"
	"strconv"

	"github.com/Knatte18/loomyard/internal/shedarbiter"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shedverbs"
)

// runHeldElsewhere is the refusal of a run that another holder has.
// It reads as the refusal it holds and also matches shedengine.ErrShedBusy.
type runHeldElsewhere struct{ refusal error }

// Error implements error.
func (e runHeldElsewhere) Error() string { return e.refusal.Error() }

// Unwrap returns the refusal and shedengine.ErrShedBusy.
func (e runHeldElsewhere) Unwrap() []error { return []error{e.refusal, shedengine.ErrShedBusy} }

// loomConsumeAttempt applies the resume verdict of the arbiter attempt that attempt numbers.
// A run that another machine owns, or whose owner cannot be judged, is left as it is;
// the error for one owned elsewhere wraps shedengine.ErrShedBusy.
func (c *loomCLI) loomConsumeAttempt(_ context.Context, attempt string) error {
	number, err := strconv.Atoi(attempt)
	if err != nil || number < 1 {
		return fmt.Errorf("loom: arbiter attempt %q is not a positive integer; way forward: report the stop to the run's parent in the stop report, and the parent decides", attempt)
	}
	if kind, err := c.stepOwnerRefusal(); err != nil {
		if kind == shedverbs.KindBusy {
			return runHeldElsewhere{refusal: err}
		}
		return err
	}
	return shedarbiter.ConsumeAttempt(shedrun.ArbiterAttemptDir(c.location, c.runID, number), c.relaunchRequest(shedrun.ResolveRunID(c.location, c.runID), c.settledGuard()))
}

// relaunchRequest builds the request that relaunches the run runID over the receiver's status files.
// Its guard ends the run's fixers once guard admits the move,
// and its Admitted hook sets aside the interrupted shuttle runs and resets a PR-Review review that the move lands on.
func (c *loomCLI) relaunchRequest(runID string, guard shedengine.GotoGuard) shedengine.RelaunchRequest {
	return shedengine.RelaunchRequest{
		StatusPath:              c.shedPaths.StatusPath,
		LockPath:                c.shedPaths.LockPath,
		StatusLockPath:          c.shedPaths.StatusLockPath,
		Producers:               c.routing.Producers,
		RunID:                   runID,
		MissingStatusWayForward: c.shedPaths.MissingStatusWayForward,
		Guard:                   c.gotoGuardEndingFixers(guard),
		Admitted:                c.gotoAdmitted(),
	}
}
