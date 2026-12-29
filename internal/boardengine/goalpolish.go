// goalpolish.go holds the polish round of an approved goal.
// Once every check is met, the known bugs and small gaps are settled before the goal counts as reached.
// Each approval has one such round, so the work ends while new findings go on coming.

package boardengine

import (
	"slices"
	"time"
)

// goalPolishText is how a standing says that every check is met while the polish round has work left.
const goalPolishText = "every check is met, and the polish round has begun: the open bugs and enhancements that could wait are marked as needed, " +
	"and the goal is evaluated again by itself once they are done; until then, leave the parent branch where it is"

// GoalPolish is the polish round of an approved goal.
type GoalPolish struct {
	// At is when an evaluation first met every check, in whole UTC seconds.
	At time.Time `json:"at"`
	// Notes are the slugs of the notes the round took, sorted, none for a round that was over at once.
	Notes []string `json:"notes,omitempty"`
}

// clonePolish returns a copy of polish, nil for nil.
func clonePolish(polish *GoalPolish) *GoalPolish {
	if polish == nil {
		return nil
	}
	return &GoalPolish{At: polish.At, Notes: slices.Clone(polish.Notes)}
}

// polishWaits reports whether the polish round of the project's goal took notes and still waits for its evaluation.
// evaluations are those made so far, and one filed before the round began does not end it.
func (t Task) polishWaits(evaluations []GoalEvaluation) bool {
	polish := t.GoalPolish
	if polish == nil || len(polish.Notes) == 0 || polish.At.Before(t.GoalApproved) {
		return false
	}
	return !slices.ContainsFunc(evaluations, func(e GoalEvaluation) bool { return e.filedAt().After(polish.At) })
}

// startPolishRounds starts at now the polish round of each project of after whose checks the write was first to meet.
// loaded holds the entries before the write.
// The round's notes are marked as needed for the goal.
// A round with no note to take is recorded too, so that no later one starts.
func startPolishRounds(loaded, after []Task, now time.Time) {
	before := tasksBySlug(loaded)
	for i := range after {
		project := &after[i]
		if !project.GoalStands() || project.GoalPolish != nil || !checksMet(*project) || checksMet(before[project.Slug]) {
			continue
		}
		notes := newGoals(after).polishNotes(project.Slug)
		for j := range after {
			if slices.Contains(notes, after[j].Slug) {
				after[j].GoalNeed = GoalNeedNeeded
			}
		}
		project.GoalPolish = &GoalPolish{At: entryTime(now), Notes: notes}
	}
}

// checksMet reports whether every check of project's goal is met.
func checksMet(project Task) bool {
	standing, err := StandingOf(project)
	return err == nil && standing.Met
}

// polishNotes returns, sorted, the slugs of the notes a polish round of project's goal takes:
// the open bugs and enhancements under it that are marked as ones that can wait.
// It leaves out one that triage is told to skip or that holds an outsider's text.
// It leaves out one parked on its own or by a project under project; a park of project or above it leaves none out.
// It also leaves out one that waits on an open note which may never become a task.
// Such a note is one outside the result, unless it is marked as needed and no park below project holds it.
func (g Goals) polishNotes(project string) []string {
	parks := Parks{bySlug: g.bySlug}
	var notes []string
	for _, waiting := range g.WaitingNotes(project) {
		note := g.bySlug[waiting.Slug]
		_, parkedBy := parks.Of(note.Slug)
		polishes := slices.Contains(note.Labels, LabelBug) || slices.Contains(note.Labels, LabelEnhancement)
		if polishes && !g.under(parkedBy, project) && note.TriageSkip == "" && !note.OutsiderText {
			notes = append(notes, note.Slug)
		}
	}
	return g.dropNotesWaitingOnNotes(project, notes)
}

// dropNotesWaitingOnNotes returns, in their order, the notes of notes that can each become a task under project's goal:
// those that wait on no open note outside the result, bar a needed note with no park below project.
func (g Goals) dropNotesWaitingOnNotes(project string, notes []string) []string {
	parks := Parks{bySlug: g.bySlug}
	_, projectParkedBy := parks.Of(project)
	for {
		var kept []string
		for _, slug := range notes {
			stuck := slices.ContainsFunc(g.bySlug[slug].DependsOn, func(dependency string) bool {
				entry := g.bySlug[dependency]
				_, parkedBy := parks.Of(dependency)
				coming := slices.Contains(notes, dependency) ||
					(entry.GoalNeed == GoalNeedNeeded && (parkedBy == "" || parkedBy == projectParkedBy))
				return entry.Kind == KindNote && !isDone(entry) && !coming
			})
			if !stuck {
				kept = append(kept, slug)
			}
		}
		if len(kept) == len(notes) {
			return kept
		}
		notes = kept
	}
}
