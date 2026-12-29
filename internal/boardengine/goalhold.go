// goalhold.go holds what keeps the work under an approved goal from going on, though no limit has stopped it.
// It names the operator's steps a project waits for,
// and it records the stretches in which nothing could work, which the budget's hours leave out.

package boardengine

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/pauserecord"
)

// OperatorStep is one open step only the operator can take.
type OperatorStep struct {
	// Slug is the slug of the user note that states the step, and Title the note's title.
	Slug, Title string
}

// StepSlugs returns the slugs of steps, in their order.
func StepSlugs(steps []OperatorStep) []string {
	slugs := make([]string, len(steps))
	for i, step := range steps {
		slugs[i] = step.Slug
	}
	return slugs
}

// OperatorSteps returns the open operator's steps that hold the work towards the goal of project at now, by slug.
// It returns none once that work has ended.
// A step marked as one that can wait holds nothing, and neither does one that itself still waits on another entry.
func (g Goals) OperatorSteps(project Task, now time.Time) []OperatorStep {
	if !GoalWorkGoes(project, now) {
		return nil
	}
	var steps []OperatorStep
	for slug, entry := range g.bySlug {
		if !holdsGoal(entry) || !isUserStep(entry) || isDone(entry) || !g.under(slug, project.Slug) {
			continue
		}
		if len(entry.DependsOn) > 0 && len(g.dependencies().Pending(entry)) > 0 {
			continue
		}
		steps = append(steps, OperatorStep{Slug: slug, Title: entry.Title})
	}
	slices.SortFunc(steps, func(a, b OperatorStep) int { return strings.Compare(a.Slug, b.Slug) })
	return steps
}

// holdsGoal reports whether entry is a step the goal waits for:
// an operator's step or a setup step that is not marked as one that can wait.
func holdsGoal(entry Task) bool {
	return (isUserStep(entry) || IsSetupStep(entry)) && entry.GoalNeed != GoalNeedCanWait
}

// GoalIdle is one stretch in which nothing could work towards a project's goal:
// the machine slept, every agent waited for a usage limit to reset, the project was on hold for the operator,
// or it was done.
type GoalIdle struct {
	From time.Time `json:"from"`
	// To is zero while the stretch goes on.
	To time.Time `json:"to,omitzero"`
}

// NextGoalIdle returns the stretches recorded holds after a reading at now, and whether they changed.
// idle is whether nothing can work now, and sleeps are the machine sleeps known.
// What lies before approved, the approval of the goal, is left out.
func NextGoalIdle(recorded []GoalIdle, approved, now time.Time, idle bool, sleeps []pauserecord.Interval) ([]GoalIdle, bool) {
	next := slices.Clone(recorded)
	for _, sleep := range sleeps {
		slept := GoalIdle{From: entryTime(sleep.Start), To: entryTime(sleep.End)}
		if slept.From.Before(approved) {
			slept.From = approved
		}
		if slept.From.Before(slept.To) && !slices.ContainsFunc(next, func(held GoalIdle) bool { return held.covers(slept) }) {
			next = append(next, slept)
		}
	}
	open := slices.IndexFunc(next, func(held GoalIdle) bool { return held.To.IsZero() })
	switch {
	case idle && open < 0:
		next = append(next, GoalIdle{From: entryTime(now)})
	case !idle && open >= 0:
		next[open].To = entryTime(now)
	}
	next = joinGoalIdle(next, nil)
	return next, !slices.EqualFunc(recorded, next, func(a, b GoalIdle) bool { return a.From.Equal(b.From) && a.To.Equal(b.To) })
}

// covers reports whether the stretch holds the whole of other, which has ended.
func (i GoalIdle) covers(other GoalIdle) bool {
	return !other.From.Before(i.From) && (i.To.IsZero() || !other.To.After(i.To))
}

// joinGoalIdle returns the stretches of both a and b, oldest first, those that touch made one.
// Of two that start together it takes the end of the one that has ended.
func joinGoalIdle(a, b []GoalIdle) []GoalIdle {
	all := append(slices.Clone(a), b...)
	slices.SortStableFunc(all, func(x, y GoalIdle) int { return cmp.Or(x.From.Compare(y.From), y.To.Compare(x.To)) })
	var joined []GoalIdle
	for _, idle := range all {
		last := len(joined) - 1
		switch {
		case last >= 0 && idle.From.Equal(joined[last].From) && idle.To.IsZero():
		case last >= 0 && (joined[last].To.IsZero() || !idle.From.After(joined[last].To)):
			if idle.To.IsZero() || (!joined[last].To.IsZero() && idle.To.After(joined[last].To)) {
				joined[last].To = idle.To
			}
		default:
			joined = append(joined, idle)
		}
	}
	return joined
}

// settleGoalEnd opens an idle stretch at now on project when a write has made it done, and ends it when one reopens it.
// wasDone is whether the project was done before the write.
// A reopened project with no end recorded is idle from its last start or evaluation until now.
// An entry with no approved goal is left as it is.
func settleGoalEnd(project *Task, wasDone bool, now time.Time) {
	if project.GoalApproved.IsZero() || isDone(*project) == wasDone {
		return
	}
	if wasDone {
		recordMissingGoalEnd(project)
	}
	project.GoalIdle, _ = NextGoalIdle(project.GoalIdle, project.GoalApproved, now, isDone(*project), nil)
}

// recordMissingGoalEnd opens an idle stretch on project, which is or was done, when it holds no open one.
// The stretch starts at its last start or evaluation.
// An entry with no approved goal is left as it is.
func recordMissingGoalEnd(project *Task) {
	if _, ended := openStretch(project.GoalIdle); ended || project.GoalApproved.IsZero() {
		return
	}
	project.GoalIdle = openGoalIdleFrom(project.GoalIdle, lastGoalRecord(*project))
}

// restoreMergedGoalEnd gives a done project that lost the end of its hours in a merge that end back.
// merged is the merge of the entries origin and commit, and the end is the one either of them holds as done.
// An end of merged that is no later than theirs stands.
func restoreMergedGoalEnd(merged *Task, origin, commit Task) {
	if merged.GoalApproved.IsZero() || !isDone(*merged) {
		return
	}
	for _, side := range []Task{origin, commit} {
		end, ended := openStretch(side.GoalIdle)
		if !ended || !isDone(side) || !side.GoalApproved.Equal(merged.GoalApproved) {
			continue
		}
		if held, open := openStretch(merged.GoalIdle); open && !held.From.After(end.From) {
			continue
		}
		merged.GoalIdle = openGoalIdleFrom(merged.GoalIdle, end.From)
	}
}

// openGoalIdleFrom returns stretches with one that is open from from in place of those that start there or later.
func openGoalIdleFrom(stretches []GoalIdle, from time.Time) []GoalIdle {
	// Of two stretches that start together the join keeps the ended one, so those from there on go first.
	earlier := slices.DeleteFunc(slices.Clone(stretches), func(stretch GoalIdle) bool { return !stretch.From.Before(from) })
	return joinGoalIdle(earlier, []GoalIdle{{From: from}})
}

// openStretch returns the stretch of stretches that still goes on, and reports whether there is one.
func openStretch(stretches []GoalIdle) (GoalIdle, bool) {
	open := slices.IndexFunc(stretches, func(stretch GoalIdle) bool { return stretch.To.IsZero() })
	if open < 0 {
		return GoalIdle{}, false
	}
	return stretches[open], true
}

// lastGoalRecord returns the time of the latest run start or evaluation under project's approved goal,
// and that of the approval when it has none.
func lastGoalRecord(project Task) time.Time {
	last := project.GoalApproved
	for _, run := range project.GoalRuns {
		last = later(last, run.At)
	}
	for _, evaluation := range project.GoalEvaluations {
		last = later(last, evaluation.At)
	}
	return last
}

// workedTime returns how long the work under project's approved goal could go on up to now, or until project was done.
func workedTime(project Task, now time.Time) time.Duration {
	if _, ended := openStretch(project.GoalIdle); isDone(project) && !ended {
		// A board.json from before the board recorded a project's end holds no stretch for it.
		now = lastGoalRecord(project)
	}
	idle := make([]pauserecord.Interval, len(project.GoalIdle))
	for i, stretch := range project.GoalIdle {
		idle[i] = pauserecord.Interval{Start: stretch.From, End: stretch.To}
		if stretch.To.IsZero() {
			idle[i].End = now
		}
	}
	return pauserecord.AwakeSince(project.GoalApproved, now, idle)
}

// RecordGoalIdle records on the project slug a reading at now of whether anything can work towards its goal.
// idle is whether nothing can, and sleeps are the machine sleeps known.
// A project whose approved goal does not stand is left as it is.
func (b *Board) RecordGoalIdle(slug string, now time.Time, idle bool, sleeps []pauserecord.Interval) error {
	silent := *b
	silent.goalWrite, silent.noEvent = true, true
	_, _, err := silent.boardCriticalSection(func(store *Store) (any, error) {
		index, found := store.index(slug)
		if !found || !store.tasks[index].GoalStands() {
			return noWrite{}, nil
		}
		project := &store.tasks[index]
		next, changed := NextGoalIdle(project.GoalIdle, project.GoalApproved, now, idle, sleeps)
		if !changed {
			return noWrite{}, nil
		}
		project.GoalIdle = next
		return nil, nil
	}, nil)
	return err
}
