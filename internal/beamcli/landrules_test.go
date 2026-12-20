// landrules_test.go tables the landing's pure decisions: held slugs, a parent ahead and a held beam push.

package beamcli

import (
	"errors"
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestLandRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	check := func(name string, got, want any) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if !reflect.DeepEqual(got, want) {
				t.Errorf("got %+v; want %+v", got, want)
			}
		})
	}

	check("held slugs/runs then branches", heldSlugsOf(heldSlugFacts{runIDs: []string{"r1", "r2"}, taskBranches: []string{"b1"}}), []string{"r1", "r2", "b1"})

	check("parent/no tip", parentUnmergedOf(parentTipFacts{}), false)
	check("parent/all held", parentUnmergedOf(parentTipFacts{held: []bool{true, true}}), false)
	check("parent/one not held", parentUnmergedOf(parentTipFacts{held: []bool{true, false}}), true)

	for _, tt := range []struct {
		name    string
		facts   pushBeamFacts
		refused bool
	}{
		{"push/no landing", pushBeamFacts{slug: "b"}, false},
		{"push/owed tip", pushBeamFacts{slug: "b", owedTips: 1}, true},
		{"push/unsettled landing", pushBeamFacts{slug: "b", unsettledLandings: 1}, true},
		{"push/both", pushBeamFacts{slug: "b", owedTips: 1, unsettledLandings: 1}, true},
	} {
		check(tt.name, errors.Is(pushBeamRefusal(tt.facts), errBeamHoldsLandings), tt.refused)
	}
}
