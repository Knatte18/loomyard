// actions.go runs the two parts of the prime's dobby's action step:
// the settling of the running action and the start of the next ready one.

package dobbyengine

import (
	"fmt"
	"time"
)

// ActionDeps are the seams of the action step.
// Each returns a line for the dobby's log, empty when it did nothing.
type ActionDeps struct {
	// SettleRunning settles the running action once its script's run has ended.
	SettleRunning func(now time.Time) (string, error)
	// StartNext starts the action to run next, unless none is ready or one runs.
	// It also starts none while a front task is open in the prime or an adopt hold stands.
	StartNext func(now time.Time) (string, error)
}

// settleActionStep settles the running action once its run has ended, and reports whether that did not fail.
// The adopt hold and an anchor change, named by a non-empty moving, leave the action as it is and report true.
func (d *daemon) settleActionStep(now time.Time, moving string) bool {
	// Another machine owns the prime under the adopt hold, and the hub's paths move under an anchor change.
	if d.adoptHolds || moving != "" || d.deps.Actions.SettleRunning == nil {
		return true
	}
	line, err := d.deps.Actions.SettleRunning(now)
	d.logActionLine(now, line)
	stepFailed(&d.actionSettleFailures, d.geom.WorktreeName, "settle the board's running action", err)
	return err == nil
}

// startActionStep starts the next ready action, unless the tick's settling failed, settled being false.
// An owed catch-up, held passes and a pause of the hub hold the start too.
func (d *daemon) startActionStep(now time.Time, settled bool) {
	if settled {
		stepFailed(&d.actionStartFailures, d.geom.WorktreeName, "start the board's next action", d.startAction(now))
	}
}

// startAction starts the next ready action unless a hold stands.
// An action takes no run place and no account, so no cap holds it.
func (d *daemon) startAction(now time.Time) error {
	if d.deps.Actions.SettleRunning == nil || d.catchUpOwed || d.passesHeld {
		return nil
	}
	paused, err := d.deps.PauseCovers("")
	if err != nil {
		return fmt.Errorf("read the pause record: %w", err)
	}
	if paused {
		return nil
	}
	line, err := d.deps.Actions.StartNext(now)
	d.logActionLine(now, line)
	return err
}

// logActionLine writes line to the dobby's log unless it is empty.
func (d *daemon) logActionLine(now time.Time, line string) {
	if line != "" {
		d.logLine(now, line)
	}
}
