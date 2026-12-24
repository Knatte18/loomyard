// finalizerow.go answers whether a row of the embedded tapestry, arras, darn and hardener recipes,
// as expanded, is the Finalize row.

package loomrecipe

import (
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// finalizeEngine is the recipe engine name the Finalize row carries.
const finalizeEngine = "Finalize"

// IsFinalizeRow reports whether the named row of the tapestry, arras, darn or hardener recipe has engine Finalize.
// It reports false for an unknown name.
func IsFinalizeRow(row string) (bool, error) {
	for _, name := range []string{shedrun.RecipeTapestry, shedrun.RecipeArras, shedrun.RecipeDarn, shedrun.RecipeHardener} {
		recipe, err := parseEmbeddedRecipe(name)
		if err != nil {
			return false, err
		}
		for _, r := range recipe.Producers {
			if r.Name == row {
				return r.Engine == finalizeEngine, nil
			}
		}
	}
	return false, nil
}
