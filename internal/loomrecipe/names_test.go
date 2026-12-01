// names_test.go covers the last review row names.go finds in each embedded recipe.

package loomrecipe

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestLastReviewRow verifies the last review row is the last row of the last segment holding a Bouncer row.
// It reads the expanded recipe, so a tapestry run finds the one inside its Jacquard block.
func TestLastReviewRow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		recipe  string
		want    string
		wantErr bool
	}{
		{"DarnEndsItsCodeReviewAtTheFixRow", shedrun.RecipeDarn, loomshed.NameCodeBurlerFix, false},
		{"TapestryEndsItsCodeReviewInsideItsJacquardBlock", shedrun.RecipeTapestry, loomshed.NameCodeBurlerFix, false},
		{"HardenerEndsItsHardenReviewAtTheFixRow", shedrun.RecipeHardener, loomshed.NameHardenBurlerFix, false},
		{"PawlHasNoReviewRow", shedrun.RecipePawl, "", false},
		{"UnknownRecipeIsRefused", "no-such-recipe", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := LastReviewRow(tt.recipe)
			if got != tt.want || (err != nil) != tt.wantErr {
				t.Errorf("LastReviewRow(%q) = %q, %v; want %q, error %t", tt.recipe, got, err, tt.want, tt.wantErr)
			}
		})
	}
}
