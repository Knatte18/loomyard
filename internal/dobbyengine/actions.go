// actions.go runs the two parts of the prime's dobby's action step:
// the settling of the running action and the start of the next ready one.

package dobbyengine

import (
	"context"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/hubevents"
)

// ActionDeps are the seams of the action step.
type ActionDeps struct {
	// SettleRunning settles the running action once its script's run has ended.
	// reexecFailed reports that the dobby could not re-exec onto a changed binary since the action started.
	SettleRunning func(now time.Time, reexecFailed bool) (ActionStep, error)
	// StartNext starts the action to run next, unless none is ready or one runs.
	// It also starts none while a front task is open in the prime or an adopt hold stands.
	StartNext func(now time.Time) (ActionStep, error)
	// Reports returns every action that is done, has failed or is a draft only its release holds back.
	// It also returns every released one that waits on a project removed before it landed.
	// A report whose key told accepts for its slug may hold no more than its slug, key and status.
	Reports func(told func(slug, key string) bool) ([]ActionReport, error)
	// PostFailed hands the orch the line of a failed action.
	// operatorRelease reports that only the operator releases that action again.
	PostFailed func(ctx context.Context, line string, operatorRelease bool) error
	// FileNote files note on the board, unless an entry of its slug stands there.
	FileNote func(ctx context.Context, note UserNote) error
	// CloseNote closes the user note slug done; one no longer on the board needs no close.
	CloseNote func(ctx context.Context, slug string) error
}

// UserNote is a board note that asks the operator for one step only they can take.
type UserNote struct {
	Slug, Title, Body string
	// Why is the reason the board write carries.
	Why string
	// Run is the run the step belongs to, empty for a step of no run.
	Run string
}

// ActionStep is what one part of the action step did with an action; the zero ActionStep did nothing.
type ActionStep struct {
	// Slug is the action's slug, and Line says what was done with it.
	Slug, Line string
	// Event is the kind of hub event the step makes, empty for none.
	Event string
}

// settleActionStep settles the running action once its run has ended, and reports whether that did not fail.
// It then tells the orch and the operator of the actions that ended, will never start or are drafts nobody released.
// The adopt hold and an anchor change, named by a non-empty moving, leave the actions as they are and report true.
func (d *daemon) settleActionStep(ctx context.Context, now time.Time, moving string) bool {
	// Another machine owns the prime under the adopt hold, and the hub's paths move under an anchor change.
	if d.adoptHolds || moving != "" || d.deps.Actions.SettleRunning == nil {
		return true
	}
	step, err := d.deps.Actions.SettleRunning(now, d.reexecFailedSinceAction)
	d.noteActionStep(now, step)
	stepFailed(&d.actionSettleFailures, d.geom.WorktreeName, "settle the board's running action", err)
	stepFailed(&d.actionReportFailures, d.geom.WorktreeName, "report the board's actions", d.reportActions(ctx, now))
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
	step, err := d.deps.Actions.StartNext(now)
	if step.Event == hubevents.KindActionStart {
		d.reexecFailedSinceAction = false
	}
	d.noteActionStep(now, step)
	return err
}

// noteActionStep writes the line of step to the dobby's log and records its hub event, each unless it is empty.
func (d *daemon) noteActionStep(now time.Time, step ActionStep) {
	if step.Line != "" {
		d.logLine(now, step.Line)
	}
	if step.Event != "" {
		d.recordEvent(step.Event, step.Slug, step.Line)
	}
}
