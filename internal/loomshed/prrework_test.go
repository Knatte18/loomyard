// prrework_test.go covers the number a rework plan's first card takes.

package loomshed

import (
	"path"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestNextReworkCardNumber(t *testing.T) {
	tiergate.Require(t, 0)
	plan := firstCardPlan(true, "none", "internal/firstcard/new.go", "")
	committed := plankit.Render(plan)
	reader := func(rel string) ([]byte, bool, error) {
		data, found := committed[path.Base(rel)]
		return data, found, nil
	}

	// The working tree's leftover second card is not committed, so it does not move the number.
	second := plan.Cards[0]
	second.Number, second.Slug = 2, "second-card"
	plan.Cards = append(plan.Cards, second)
	planDir := t.TempDir()
	plankit.Write(t, planDir, plan)

	got, err := NextReworkCardNumber(planDir, reader)
	if err != nil || got != 2 {
		t.Errorf("NextReworkCardNumber() = %d, %v; want 2, nil", got, err)
	}
}
