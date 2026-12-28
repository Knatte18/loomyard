// goalparent.go settles whether the parent branch is in the result a beam's goal was tried on.
// It is brought in once for each goal whose checks are met, so the work ends while the parent goes on moving.

package boardengine

import (
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// GoalReachedText is how a standing says that the goal is reached.
const GoalReachedText = "the goal is reached"

// goalMetText is how a standing says that every check is met, but the goal does not count as reached yet.
const goalMetText = "every check is met, and the goal counts as reached once the parent branch is in the project's own: " +
	"where the parent has moved since, bring it in with one `lym beam merge-parent <project>`, and the musts are tried once more on the result"

// parentSettled reports whether the project's goal, whose checks are all met, waits for the parent branch no longer.
// It does not for a project that is no open beam, and for one whose latest evaluation was tried with the parent in.
// Nor does it once a merge of the parent has landed.
// That merge must have started between an evaluation that met every check and the latest one.
func (t Task) parentSettled(goal Goal, evaluations []GoalEvaluation) bool {
	if !t.Beam || isDone(t) {
		return true
	}
	latest := evaluations[len(evaluations)-1]
	if t.GoalParentIn == latest.Slug {
		return true
	}
	return slices.ContainsFunc(evaluations[:len(evaluations)-1], func(earlier GoalEvaluation) bool {
		merges, _ := t.runsBetween(earlier.filedAt(), latest.filedAt())
		return merges > 0 && t.metBy(goal, earlier)
	})
}

// metBy reports whether the answers of evaluation meet every check of goal, as the project's acceptances stand.
func (t Task) metBy(goal Goal, evaluation GoalEvaluation) bool {
	return !slices.ContainsFunc(goal.Checks, func(check Check) bool {
		answer, _ := evaluation.answerTo(check)
		accepted := !check.Must && slices.ContainsFunc(t.GoalAccepted, func(one AcceptedCheck) bool { return one.Check == check.ID })
		return answer.Answer != AnswerPassed && !accepted
	})
}

// runsBetween returns how many landed merges of the parent and how many other runs started from from until to.
// It counts those started under the goal.
// It leaves out the evaluations, and the merges that have not landed.
func (t Task) runsBetween(from, to time.Time) (merges, others int) {
	for _, run := range t.GoalRuns {
		switch {
		case run.Evaluation || run.At.Before(from) || !run.At.Before(to):
		case !fabriclayout.IsMergeTaskSlug(run.Slug):
			others++
		case run.Landed:
			merges++
		}
	}
	return merges, others
}

// keptShoulds returns the answers to the shoulds that an evaluation filed at filed keeps from the one before it.
// It also reports whether it keeps them.
// It does when that one met every check of goal and nothing but a merge of the parent has run since.
// Such an evaluation tries the musts alone.
// The one that ends the polish round tries every check, so it keeps none.
// evaluations are the earlier ones, oldest first.
func (t Task) keptShoulds(goal Goal, evaluations []GoalEvaluation, filed time.Time) ([]CheckAnswer, bool) {
	if len(evaluations) == 0 || t.polishWaits(evaluations) {
		return nil, false
	}
	latest := evaluations[len(evaluations)-1]
	merges, others := t.runsBetween(latest.filedAt(), filed)
	if merges == 0 || others > 0 || !t.metBy(goal, latest) {
		return nil, false
	}
	return slices.DeleteFunc(slices.Clone(latest.Answers), func(answer CheckAnswer) bool { return answer.Check.Must }), true
}

// RecordGoalParentIn records that the parent branch was in the project slug's branch at its evaluation evaluation.
// A project whose approved goal does not stand, or that has a later evaluation, is left as it is.
func (b *Board) RecordGoalParentIn(slug, evaluation string) error {
	silent := *b
	silent.goalWrite, silent.noEvent = true, true
	_, _, err := silent.boardCriticalSection(func(store *Store) (any, error) {
		index, found := store.index(slug)
		if !found || !store.tasks[index].GoalStands() {
			return noWrite{}, nil
		}
		project := &store.tasks[index]
		if latest, _ := project.LatestEvaluation(); latest.Slug != evaluation || project.GoalParentIn == evaluation {
			return noWrite{}, nil
		}
		project.GoalParentIn = evaluation
		return nil, nil
	}, nil)
	return err
}
