// `motifreason.go` holds the board's check of the stated reason a bug or enhancement task runs the motif recipe.

package boardengine

import (
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/shedrun"
)

// MotifReasonKey is the JSON key of Task.MotifReason, in `board.json` and in the JSON payloads that set it.
const MotifReasonKey = "motif_reason"

// checkMotifReasons returns the first refusal, in after's order, of the write from strandName
// that turns loaded into after, and nil when the write may go through.
// It refuses a bug or enhancement task on the motif recipe with no stated reason,
// and any change to a stated reason in a write from a run's agent session.
// A bug or enhancement task already on the motif recipe with no reason before the write is not refused for lacking one.
// recipeOf returns the recipe a task runs, the board's default for a task that names none.
func checkMotifReasons(strandName string, loaded, after []Task, recipeOf func(Task) string) error {
	before := make(map[string]Task, len(loaded))
	for _, task := range loaded {
		before[task.Slug] = task
	}
	runAgent := IsRunAgentSession(strandName)
	for _, task := range after {
		prior, existed := before[task.Slug]
		if runAgent && task.MotifReason != prior.MotifReason {
			return fmt.Errorf("the run session %s cannot set, change or clear the reason %q runs the %s recipe: "+
				"only the operator or an orch gives a %s; "+
				"way forward: drop %s from the write of %q, and when it needs a Discussion, report that to the orch with your reason; "+
				"`lym board entry-types` prints the rule",
				strandName, task.Slug, shedrun.RecipeMotif, MotifReasonKey, MotifReasonKey, task.Slug)
		}
		if lacksMotifReason(task, recipeOf) && !(existed && lacksMotifReason(prior, recipeOf)) {
			otherWay := fmt.Sprintf("state the reason with `lym board upsert '{\"slug\":\"%s\",\"%s\":\"<reason>\"}'`", task.Slug, MotifReasonKey)
			if runAgent {
				otherWay = "leave the entry as it stands and report to the orch that it needs a Discussion, with your reason"
			}
			return fmt.Errorf("task %q carries the %s or %s label and runs the %s recipe with no %s, "+
				"and such a task runs %s only for a stated reason; "+
				"way forward: give it recipe %s, or %s; `lym board entry-types` prints the rule",
				task.Slug, LabelBug, LabelEnhancement, shedrun.RecipeMotif, MotifReasonKey,
				shedrun.RecipeMotif, shedrun.RecipeDarn, otherWay)
		}
	}
	return nil
}

// lacksMotifReason reports whether task is a bug or enhancement task that runs the motif recipe with no stated reason.
func lacksMotifReason(task Task, recipeOf func(Task) string) bool {
	return task.Kind == KindTask && task.MotifReason == "" && recipeOf(task) == shedrun.RecipeMotif && isBugOrEnhancement(task)
}

// isBugOrEnhancement reports whether task carries the bug or the enhancement label.
func isBugOrEnhancement(task Task) bool {
	return slices.Contains(task.Labels, LabelBug) || slices.Contains(task.Labels, LabelEnhancement)
}
