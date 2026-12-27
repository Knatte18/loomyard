// goalparent.go checks the parent branch of each goal project whose checks are all met.
// A parent that has not moved lets the goal count as reached.

package dobbyengine

import (
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/boardengine"
)

// settleGoalParents settles whether the parent branch has moved, for each goal in tasks that waits for that branch alone.
// It gives the project's view in tasks the round that follows.
// What fails is tried again on the next tick, and logged once per episode.
func (d *daemon) settleGoalParents(tasks []TaskView) {
	if d.deps.Goals.ParentMoved == nil {
		return
	}
	for _, project := range d.evaluatedHere(tasks) {
		if !project.Round.ParentDue {
			continue
		}
		key := project.Slug + "|goal-parent"
		round, err := d.settleGoalParent(project)
		if err != nil {
			d.waitFailures.Fail(key, "dobbyengine: the parent branch of a met goal was not settled; the next tick tries again", "project", project.Slug, "error", err)
			continue
		}
		d.waitFailures.Recover(key, "dobbyengine: the parent branch of the met goal is settled", "project", project.Slug)
		tasks[slices.IndexFunc(tasks, func(task TaskView) bool { return task.Slug == project.Slug })].Round = round
	}
}

// settleGoalParent returns the round of project's goal once its parent branch is judged.
// A parent found moved is kept in the state record, so its branch is read once for each evaluation.
func (d *daemon) settleGoalParent(project TaskView) (boardengine.GoalRound, error) {
	round := project.Round
	current, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		return round, fmt.Errorf("read the state record: %w", err)
	}
	if current.ParentsMoved[project.Slug] == round.Latest {
		round.ParentDue = false
		return round, nil
	}
	moved, err := d.deps.Goals.ParentMoved(project.Slug)
	if err != nil {
		return round, fmt.Errorf("read whether the parent branch has moved: %w", err)
	}
	if moved {
		err := UpdateState(d.geom.StatePath, func(s *State) error {
			if s.ParentsMoved == nil {
				s.ParentsMoved = map[string]string{}
			}
			s.ParentsMoved[project.Slug] = round.Latest
			return nil
		})
		round.ParentDue = err != nil
		return round, err
	}
	if err := d.deps.Goals.RecordParentIn(project.Slug, round.Latest); err != nil {
		return round, fmt.Errorf("record that the parent branch is in: %w", err)
	}
	round.ParentDue, round.Reached, round.Result = false, true, boardengine.GoalReachedText
	return round, nil
}
