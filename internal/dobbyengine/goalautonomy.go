// goalautonomy.go turns auto and away off for the dobby's own beam once the work under its approved goal ends.
// It acts once per end, so a value a hand sets later stands.

package dobbyengine

import (
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/boardengine"
)

// GoalWork is where the work under the goal of the dobby's own beam was last recorded to stand.
// The empty value means no approved goal stood then, or none was recorded.
type GoalWork string

// The states of the work under an approved goal.
const (
	goalWorkGoing GoalWork = "going"
	goalWorkEnded GoalWork = "ended"
)

// RecordGoalWorkGoing records in the state record at statePath that the beam was given its level.
// It also records that the work under the beam's goal goes on.
// The next end of that work then counts as new, also one that comes before the dobby first reads the goal.
func RecordGoalWorkGoing(statePath string) error {
	return UpdateState(statePath, func(s *State) error {
		s.GoalWork, s.GoalOnlyRead = goalWorkGoing, false
		return nil
	})
}

// goalWorkOf returns where the work under the goal of project stands, and why it ended when it has.
func goalWorkOf(project TaskView) (work GoalWork, why string) {
	switch {
	case !project.GoalStands && boardengine.IsDoneStatus(project.Status):
		return "", "the project is done"
	case !project.GoalStands:
		return "", "the approval of the goal no longer stands"
	case project.Round.Reached:
		return goalWorkEnded, "the goal is reached"
	case len(project.BudgetReached) > 0:
		return goalWorkEnded, "the budget of the goal has reached its limit: " + boardengine.ReachedText(project.BudgetReached)
	}
	return goalWorkGoing, ""
}

// settleGoalAutonomy turns auto and away off for the dobby's own beam when the work under its goal has ended.
// It does so once, at the first tick after the end.
// The work also ends when the approval is withdrawn or the project is done.
// It never turns either on.
// A failed step is tried again on the next tick, and logged once per episode.
func (d *daemon) settleGoalAutonomy(tasks []TaskView) {
	if d.deps.TurnAutoAndAwayOff == nil {
		return
	}
	const failKey = "|goal-autonomy"
	if err := d.recordGoalWork(tasks); err != nil {
		d.waitFailures.Fail(failKey, "dobbyengine: auto and away were not settled after the work under the beam's goal; the next tick tries again", "worktree", d.geom.WorktreeName, "error", err)
		return
	}
	d.waitFailures.Recover(failKey, "dobbyengine: auto and away are settled again after the work under the beam's goal", "worktree", d.geom.WorktreeName)
}

// recordGoalWork records where the work under the goal of the dobby's own beam stands in tasks.
// It first turns auto and away off when that work has ended since the last record.
func (d *daemon) recordGoalWork(tasks []TaskView) error {
	current, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		return fmt.Errorf("read the state record: %w", err)
	}
	var project TaskView
	if index := slices.IndexFunc(tasks, func(task TaskView) bool { return task.Slug == d.geom.Slug }); index >= 0 {
		project = tasks[index]
	}
	work, why := goalWorkOf(project)
	if work == current.GoalWork {
		return nil
	}
	if work == goalWorkEnded || (work == "" && current.GoalWork == goalWorkGoing) {
		if err := d.deps.TurnAutoAndAwayOff(why); err != nil {
			return fmt.Errorf("turn auto and away off for the beam %s: %w", d.geom.Slug, err)
		}
	}
	return UpdateState(d.geom.StatePath, func(s *State) error {
		s.GoalOnlyRead = work == goalWorkGoing && (s.GoalWork == "" || s.GoalOnlyRead)
		s.GoalWork = work
		return nil
	})
}

// autoOffText says that auto and away go off with a reached budget of the project slug, and restart how they come back.
// Both are empty for a project that is not the dobby's own beam.
func (d *daemon) autoOffText(slug string) (off, restart string) {
	if d.deps.TurnAutoAndAwayOff == nil || slug != d.geom.Slug {
		return "", ""
	}
	return "; auto and away go off for the beam",
		fmt.Sprintf("once the work may go on, the operator runs `lym beam start-goal %s` in that shell to set the approved level again", slug)
}
