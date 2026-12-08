// gotoresume.go holds what a written goto does after the move:
// it sets aside the interrupted shuttle runs the goto restarts, so the rows it moves onto start fresh sessions,
// and it clears the park mark of a parked run the goto moved.
// On a goto onto a drift check row it also sets aside the drift judge's snapshot.

package loomcli

import (
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/state"
)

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

// reopenJudgeWindowAfterGoto sets aside the drift judge's snapshot on a goto onto Drift-Verify or Drift-Recheck.
// The row's next pass then takes a fresh snapshot and opens a fresh window for the judge session.
// A goto onto any other row leaves the snapshot.
// A failure fails the goto with the move already written, and its way forward is the same goto.
// Over drift records that differ from their commit, the way forward first restores them at the halt a resume reaches.
// The goto leaves the run paused, and the restore is admitted only at a halt.
func (c *loomCLI) reopenJudgeWindowAfterGoto(target string) error {
	if target != loomshed.NameDriftVerify && target != loomshed.NameDriftRecheck {
		return nil
	}
	deps := driftRecordsDeps(c.location)
	deps.CommitWithTrailers = driftRecordsCommit(c.location)
	err := driftengine.ReopenJudgeWindow(deps)
	switch {
	case errors.Is(err, driftengine.ErrRecordsDiffer):
		return fmt.Errorf("loom: the goto moved the run to %s, but %w; "+
			"way forward: run \"lym loom resume\", whose pass halts on the differing records, "+
			"then \"lym drift amend <slug> --restore\" at that halt, then \"lym loom goto --to %s\" again", target, err, target)
	case err != nil:
		return fmt.Errorf("loom: the goto moved the run to %s, but the drift judge's snapshot could not be set aside: %w; "+
			"way forward: run \"lym loom goto --to %s\" again, which sets it aside so the row's next pass takes a fresh one", target, err, target)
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
// On a goto to Plan-Write, a record holding a merged tip that is not settled is also marked merged and settled.
// The new plan is written against the merged tree.
// A clear that fails fails the goto with the move already written.
// The run is left paused with its mark, so it would read parked once resumed.
// Its way forward is the same goto, which finds the run paused, moves it and clears the mark.
// A plan-ahead record that does not decode, in the working tree or at its last commit, fails every such goto alike.
// Its way forward names the record's path instead:
// remove the record and commit the removal, then go to Ahead-Check, which judges the dependencies afresh.
func (c *loomCLI) clearParkMarkAfterGoto(target string) error {
	message := "loom: a goto to " + target + " cleared the park mark"
	err := pairteardown.ClearParkMark(c.location, target == loomshed.NamePlanWrite, message)
	if errors.Is(err, state.ErrDecode) {
		path := loomengine.PlanAheadRecordPath(c.location)
		return fmt.Errorf("loom: the goto moved the run to %s, but its park mark could not be cleared: "+
			"the plan-ahead record %s does not decode, in the working tree or at its last commit: %w; "+
			"way forward: remove %s, commit the removal with \"lym fabric commit\" in the task worktree, "+
			"then run \"lym loom goto --to %s\", which moves the paused run so %s judges its dependencies afresh",
			target, path, err, path, loomshed.NameAheadCheck, loomshed.NameAheadCheck)
	}
	if err != nil {
		return fmt.Errorf("loom: the goto moved the run to %s, but its park mark could not be cleared: %w; "+
			"way forward: run \"lym loom goto --to %s\" again, which moves the paused run and clears the mark", target, err, target)
	}
	return nil
}
