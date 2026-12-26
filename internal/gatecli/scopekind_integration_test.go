// scopekind_integration_test.go runs each shipped row's own scope derivation beside a tier of every other row.
// It is a Tier 1 test: it builds a hub and spawns git and go.

package gatecli

import (
	"io"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestScopeDerivations_LeaveEveryOtherLanguagesTierWhole(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	root := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."}).PrimeWorktree()
	gitkit.CommitFile(t, root, "go.mod", "module example.com/m\n\ngo 1.21\n", "seed the module")
	gitkit.CommitFile(t, root, "lib/lib.go", "package lib\n", "seed the package")
	base := gitkit.RevParse(t, root, "HEAD")
	plankit.WriteTree(t, root, map[string]string{"lib/lib.go": "package lib\n\nvar One = 1\n"})

	for _, hub := range langtable.Shipped().Names() {
		cfg, others := hubBesideEveryRow(hub)
		request := testRequest{tiers: append([]int{0}, others...), base: base, stderr: io.Discard}

		derived, err := scopeKindOf(cfg).derive(t.Context(), scopeCall{cfg: cfg, root: root, request: request, form: scopeBase})
		if err != nil {
			t.Fatalf("derive(a %s hub) error = %v; want nil", hub, err)
		}
		sc, err := computeScope(t.Context(), cfg, nil, root, request, nil)
		if err != nil {
			t.Fatalf("computeScope(a %s hub) error = %v; want nil", hub, err)
		}
		for _, number := range others {
			if share, held := derived.tiers[number]; held {
				t.Errorf("derive(a %s hub) gave %s, of another language, the share %+v; want none", hub, tierName(number), share)
			}
			if !sc.forTier(number).whole {
				t.Errorf("computeScope(a %s hub) narrows %s, of another language; want it whole", hub, tierName(number))
			}
		}
	}
}
