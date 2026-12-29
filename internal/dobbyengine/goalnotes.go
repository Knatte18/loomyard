// goalnotes.go holds what the triage does differently for the notes of a project whose goal is approved.
// Such notes are judged within minutes, and the setup steps among them go to the orch instead of the triage.

package dobbyengine

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

// goalNoteWait is the longest a note of an approved goal waits from its creation before a line lists it.
const goalNoteWait = 4 * time.Minute

// judgedForGoal reports whether the triage judges note for an approved goal, at a level that gives lym the step.
func (note NoteView) judgedForGoal() bool {
	return note.GoalApproved && note.moduleTakes()
}

// nothingRuns reports whether this dobby has no start in flight and no run at work, as current last saw them.
func (d *daemon) nothingRuns(current State) bool {
	return len(d.flights) == 0 && !slices.ContainsFunc(d.knownRuns(), func(run RunView) bool { return atWork(run, current) })
}

// tellSetupSteps tells the orch, once each, of the setup steps among notes that can be taken now.
// A step that is no longer open is forgotten, so opening it again tells of it again.
// A failure is logged once per episode, and a later tick tries again.
func (d *daemon) tellSetupSteps(ctx context.Context, notes []NoteView) {
	const key = "setup steps"
	err := func() error {
		current, _, err := ReadState(d.geom.StatePath)
		if err != nil {
			return err
		}
		var told, items []string
		for _, note := range notes {
			switch {
			case !note.SetupDue || note.Parked:
			case slices.Contains(current.SetupStepsTold, note.Slug):
				told = append(told, note.Slug)
			default:
				told = append(told, note.Slug)
				items = append(items, fmt.Sprintf("`%s` (%s)", note.Slug, note.Title))
			}
		}
		if len(items) > 0 {
			if err := d.deps.Notice(ctx, setupStepsLine(items)); err != nil {
				return fmt.Errorf("tell the orch: %w", err)
			}
		}
		if slices.Equal(told, current.SetupStepsTold) {
			return nil
		}
		return UpdateState(d.geom.StatePath, func(s *State) error { s.SetupStepsTold = told; return nil })
	}()
	if err != nil {
		d.waitFailures.Fail(key, "dobbyengine: the orch was not told of the open setup steps; the next tick tries again", "worktree", d.geom.WorktreeName, "error", err)
		return
	}
	d.waitFailures.Recover(key, "dobbyengine: the orch is told of the open setup steps again", "worktree", d.geom.WorktreeName)
}

// setupStepsLine renders the line that tells the orch of the setup steps items name.
func setupStepsLine(items []string) string {
	return "setup steps of an approved goal are open: " + strings.Join(items, ", ") +
		"; way forward: take each now, as the `## Setup step` section of its note says, which `lym board get <slug>` prints; " +
		"where only the orch above may take one, ask it with `lym creel post <that orch> --expect-reply`, named as your `role-beams.md` says; " +
		"close the note done once its check passes, since the tasks that wait on it start only then"
}
