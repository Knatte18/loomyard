// gotoresume.go holds what a written goto does after the move:
// it sets aside the interrupted shuttle runs the goto restarts, so the rows it moves onto start fresh sessions,
// and it clears the park mark of a parked run the goto moved.
// On a goto onto a drift check row it also sets aside the drift judge's snapshot.

package loomcli

import (
	"errors"

	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/state"
)

// gotoRows names the rows a written goto's after-move steps turn on.
var gotoRows = loomcore.GotoRows{
	DriftVerify:  loomshed.NameDriftVerify,
	DriftRecheck: loomshed.NameDriftRecheck,
	PlanWrite:    loomshed.NamePlanWrite,
	AheadCheck:   loomshed.NameAheadCheck,
}

// gotoAdmitted returns the hook a written goto calls with its target.
// It sets aside every interrupted shuttle run of the worktree:
// a goto restarts the work on purpose,
// and a start that resumed such a run's session would carry on the work the goto discards.
// It then clears the park mark, as clearParkMarkAfterGoto does.
// Last it sets aside the drift judge's snapshot, as reopenJudgeWindowAfterGoto does.
// It runs both and returns their errors joined.
// A receiver with no location returns nil.
func (c *loomCLI) gotoAdmitted() func(target string) error {
	if c.location == nil {
		return nil
	}
	return func(target string) error {
		c.retireInterruptedRuns()
		parkErr := c.clearParkMarkAfterGoto(target)
		reopenErr := c.reopenJudgeWindowAfterGoto(target)
		return errors.Join(parkErr, reopenErr)
	}
}

// reopenJudgeWindowAfterGoto sets aside the drift judge's snapshot on a goto onto a drift check row.
// A goto onto any other row leaves the snapshot.
// A failure fails the goto with the move already written, and its refusal names the way forward.
func (c *loomCLI) reopenJudgeWindowAfterGoto(target string) error {
	if !gotoRows.ReopensJudgeWindow(target) {
		return nil
	}
	deps := driftRecordsDeps(c.location)
	deps.CommitWithTrailers = driftRecordsCommit(c.location)
	if err := driftengine.ReopenJudgeWindow(deps); err != nil {
		return gotoRows.JudgeWindowRefusal(target, err, errors.Is(err, driftengine.ErrRecordsDiffer))
	}
	return nil
}

// retireInterruptedRuns sets aside the worktree's interrupted shuttle runs and logs how many it set aside.
// A failure is logged and never fails the goto, since the move is already written;
// it can only let a row the goto restarts resume an interrupted session.
func (c *loomCLI) retireInterruptedRuns() {
	retire := c.retireRuns
	if retire == nil {
		retire = func() (int, error) {
			runner, err := c.stepStopRunner()
			if err != nil {
				return 0, err
			}
			return runner.RetireInterruptedRuns()
		}
	}
	retired, err := retire()
	if err != nil {
		logger.Warn("loom: a goto could not set aside the interrupted shuttle runs, so a row it restarts may resume one", "error", err)
	}
	if retired > 0 {
		logger.Info("loom: a goto set aside the interrupted shuttle runs, so the rows it restarts start fresh sessions", "runs", retired)
	}
}

// clearParkMarkAfterGoto clears the plan-ahead record's park mark and commits the clear.
// It runs once a goto to target is written.
// It keys on the mark the record holds, never on the row the goto left.
// A goto that settles merged records also marks a record holding a merged tip that is not settled as merged and settled.
// A clear that fails fails the goto with the move already written; the run is left paused with its mark,
// so it would read parked once resumed, and the refusal names the way forward.
func (c *loomCLI) clearParkMarkAfterGoto(target string) error {
	message := "loom: a goto to " + target + " cleared the park mark"
	if err := pairteardown.ClearParkMark(c.location, gotoRows.SettlesMergedRecord(target), message); err != nil {
		return gotoRows.ParkClearRefusal(target, loomengine.PlanAheadRecordPath(c.location), err, errors.Is(err, state.ErrDecode))
	}
	return nil
}
