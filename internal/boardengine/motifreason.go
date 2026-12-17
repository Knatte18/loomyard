// motifreason.go holds the board's check of the stated reason a bug or enhancement task runs the motif recipe.

package boardengine

import (
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/shedrun"
)

// MotifReasonKey is the board.json and upsert payload key of Task.MotifReason.
const MotifReasonKey = "motif_reason"

// checkMotifReasons refuses a write that leaves a bug or enhancement task on the motif recipe with no stated reason,
// and a write from a run's agent session strandName that sets, changes or clears a stated reason.
// An entry counts only where the write changed what the check reads,
// so a task an older build left on the motif recipe with no reason still takes other writes.
// recipeOf returns the recipe a task runs, the board's default for a task that names none.
// It returns the first refusal in after's order.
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
