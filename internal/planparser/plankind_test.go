// plankind_test.go checks that the plan kind registry covers every declared kind.

package planparser

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestPlanKinds_CoverEveryDeclaredKind(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	for _, kind := range langtable.PlanKinds() {
		if _, ok := planKinds[kind]; !ok {
			t.Errorf("planKinds has no entry for the plan kind %s; want one per declared kind", kind)
		}
	}
}
