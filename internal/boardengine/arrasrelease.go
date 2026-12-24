// arrasrelease.go holds the refusal of a write that releases an arras task with no stored decision record.

package boardengine

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/shedrun"
)

// checkArrasReleases refuses a write that releases a task running the arras recipe with no stored decision record.
// An arras run builds only from the record a motif run's Discussion stores, so such a task has nothing to build from.
// A write releases a task as stampReleases judges it, and recipeOf resolves the recipe of a task that names none.
// The record is stored when the task carries the discussed flag and recordStored finds its file.
// The refusal names the motif run as the way forward.
// The board refuses a bare motif recipe on a bug or enhancement task with no motif reason.
// For such a task the refusal names the darn recipe first and the motif run with a stated reason.
// It returns the first refusal in after's order.
func checkArrasReleases(loaded, after []Task, recipeOf func(Task) string, recordStored func(slug string) bool) error {
	loadedBySlug := make(map[string]Task, len(loaded))
	for _, task := range loaded {
		loadedBySlug[task.Slug] = task
	}
	for _, task := range after {
		before, existed := loadedBySlug[task.Slug]
		if task.Kind != KindTask || !releases(before, existed, task) || recipeOf(task) != shedrun.RecipeArras || (task.Discussed && recordStored(task.Slug)) {
			continue
		}
		route := fmt.Sprintf("make it a %s run with `lym board upsert '{\"slug\":\"%s\",\"recipe\":\"%s\"}'`",
			shedrun.RecipeMotif, task.Slug, shedrun.RecipeMotif)
		if task.MotifReason == "" && isBugOrEnhancement(task) {
			route = fmt.Sprintf("give it recipe %s with `lym board upsert '{\"slug\":\"%s\",\"recipe\":\"%s\"}'`, "+
				"or, for a stated reason, make it a %s run with `lym board upsert '{\"slug\":\"%s\",\"recipe\":\"%s\",\"%s\":\"<reason>\"}'` "+
				"(`lym board entry-types` prints the rule)",
				shedrun.RecipeDarn, task.Slug, shedrun.RecipeDarn,
				shedrun.RecipeMotif, task.Slug, shedrun.RecipeMotif, MotifReasonKey)
		}
		return fmt.Errorf("task %q runs the %s recipe, which builds from a stored decision record, and it holds none, so it is not released: "+
			"%s runs only after a %s run has discussed the work and stored its record; "+
			"way forward: %s, then release it with `%s`",
			task.Slug, shedrun.RecipeArras, shedrun.RecipeArras, shedrun.RecipeMotif, route, releaseCommand(task.Slug))
	}
	return nil
}
