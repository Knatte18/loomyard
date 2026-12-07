// pythonscope.go computes the scope of a call under the python scoper: the pytest test files each listed tier narrows to.

package gatecli

import (
	"context"
	"fmt"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/pythonimpact"
)

// pythonScope returns the scope of the computed, --base or --card form under the python scoper.
// A computed or --base scope groups the listed tiers by base and derives once per base and tier directory;
// a --card scope derives once per tier directory from seeds, the Python seeds of the named cards.
// A derivation that cannot narrow gives its tiers a whole share, naming the reason on request.stderr.
// A narrowed share runs the tier once in its directory, over the selected test files relative to it.
// A derivation that selects no test file gives its tiers a share with no test.
// A cancelled ctx is returned as the derivation's error.
func pythonScope(ctx context.Context, cfg gateslot.Config, location *lymcwd.Location, root string, request testRequest, form string, seeds []planparser.PythonSeed, green *greenRun) (scope, error) {
	if form == scopeCard {
		shares := map[int]tierScope{}
		for _, group := range groupByDir(cfg, keptTiers(cfg, request)) {
			derived, err := pythonimpact.DeriveCards(ctx, root, group.dir, seeds, cfg.Language(), cfg.Inert)
			if err != nil {
				return scope{}, fmt.Errorf("gate test: cannot derive the test files of the cards: %w; way forward: re-run the same command", err)
			}
			assignShare(shares, group, pythonShare(group.dir, derived), request)
		}
		return scope{form: form, tiers: shares}, nil
	}
	return diffScopeByDir(ctx, cfg, location, root, request, form, green, func(ctx context.Context, dir, base string) (derivedShare, error) {
		derived, err := pythonimpact.DeriveDiff(ctx, root, dir, base, cfg.Language(), cfg.Inert)
		return pythonShare(dir, derived), err
	})
}

// pythonShare returns the share of the tiers that run in dir, from a python derivation.
// A narrowed share holds dir as its one module, with the selected test files as its targets.
func pythonShare(dir string, derived pythonimpact.Scope) derivedShare {
	switch {
	case derived.Whole:
		return derivedShare{share: tierScope{whole: true}, fallback: derived.Fallback}
	case derived.NoTestFile:
		return derivedShare{share: tierScope{noTests: true}}
	case len(derived.Files) == 0:
		return derivedShare{}
	}
	return derivedShare{share: tierScope{modules: []moduleTargets{{dir: dir, targets: derived.Files}}}}
}
