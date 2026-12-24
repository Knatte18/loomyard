// stop.go implements the stop of a running action: its mark in the run record and the end of the runner.

package actionengine

import (
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/proc"
)

// Stop marks the run of the action slug as stopped by caller, and then ends its runner through end.
// runsDir is the directory of all the hub's runs.
// end must end the process runner of the run runID and everything below it.
// A run that already has an outcome keeps it,
// and a run already stopped keeps its first caller.
func Stop(reading Reading, runsDir, slug, caller string, end func(runID string, runner proc.TreeRecord) error) error {
	action, err := stoppable(reading, slug)
	if err != nil {
		return err
	}
	var runner proc.TreeRecord
	err = RunOf(runsDir, slug, action.ActionRun).update(func(record *RunRecord) error {
		if record.Result != "" {
			return fmt.Errorf("the run of the action %q has already ended, with the outcome %q%s; way forward: leave it to the prime's dobby, which settles the action by that outcome",
				slug, record.Result, reasonSuffix(record.Reason))
		}
		if record.StoppedBy == "" {
			record.StoppedBy = caller
		}
		runner = record.Runner
		return nil
	})
	if err != nil {
		return err
	}
	// A runner that has not claimed its run yet reads the mark as soon as it does.
	if runner.PID == 0 {
		return nil
	}
	if err := end(action.ActionRun, runner); err != nil {
		return fmt.Errorf("the action %q is marked as stopped, but its processes did not all end: %w; way forward: run `lym action stop %s` again", slug, err, slug)
	}
	return nil
}

// stoppable returns the running action slug, or an error that says why it cannot be stopped here.
func stoppable(reading Reading, slug string) (boardengine.Task, error) {
	i := slices.IndexFunc(reading.Tasks, func(t boardengine.Task) bool { return t.Slug == slug && t.Kind == boardengine.KindAction })
	if i < 0 {
		return boardengine.Task{}, fmt.Errorf("the board holds no action %q; way forward: find its slug with `lym board list`", slug)
	}
	action := reading.Tasks[i]
	if running, found := boardengine.RunningAction(reading.Tasks); !found || running.Slug != slug {
		status := "released"
		if !boardengine.IsEmptyStatus(action.Status) {
			status = *action.Status
		}
		return boardengine.Task{}, fmt.Errorf("the action %q is not running, its status is %q%s; way forward: stop only a running action, and hold back a released one by making it a draft",
			slug, status, reasonSuffix(action.ActionFailure))
	}
	if !reading.IsHere(action.ActionMachine) {
		return boardengine.Task{}, fmt.Errorf("the action %q runs on the machine %q, not on this one; way forward: run `lym action stop %s` on %q", slug, action.ActionMachine, slug, action.ActionMachine)
	}
	return action, nil
}

// reasonSuffix returns reason in parentheses after a space, empty for no reason.
func reasonSuffix(reason string) string {
	if reason == "" {
		return ""
	}
	return " (" + reason + ")"
}
