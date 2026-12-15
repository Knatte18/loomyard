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
// The refusal names the motif run as the way forward, and it returns the first refusal in after's order.
func checkArrasReleases(loaded, after []Task, recipeOf func(Task) string, recordStored func(slug string) bool) error {
	loadedBySlug := make(map[string]Task, len(loaded))
	for _, task := range loaded {
		loadedBySlug[task.Slug] = task
	}
	for _, task := range after {
		before, existed := loadedBySlug[task.Slug]
		if !releases(before, existed, task) || recipeOf(task) != shedrun.RecipeArras || (task.Discussed && recordStored(task.Slug)) {
			continue
		}
		return fmt.Errorf("task %q runs the %s recipe, which builds from a stored decision record, and it holds none, so it is not released: "+
			"%s runs only after a %s run has discussed the work and stored its record; "+
			"way forward: make it a %s run with `lym board upsert '{\"slug\":\"%s\",\"recipe\":\"%s\"}'`, then release it with `%s`",
			task.Slug, shedrun.RecipeArras, shedrun.RecipeArras, shedrun.RecipeMotif,
			shedrun.RecipeMotif, task.Slug, shedrun.RecipeMotif, releaseCommand(task.Slug))
	}
	return nil
}
