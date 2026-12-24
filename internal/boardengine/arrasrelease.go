// arrasrelease.go holds the refusal of a write that releases an arras task with no stored decision record.

package boardengine

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/shedrun"
)

// checkArrasReleases checks a write against the arras recipe and returns the first refusal in after's order, or nil.
// A task running the arras recipe is released only once it is discussed and its decision record is stored,
// since an arras run builds only from that record.
// recipeOf gives the recipe of a task, resolving one that names none.
// recordStored reports whether the decision record of a slug is stored.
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
