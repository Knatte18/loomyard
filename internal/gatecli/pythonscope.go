// pythonscope.go computes the scope of a call under the python scoper: the pytest test files each listed tier narrows to.

package gatecli

import (
	"context"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pythonimpact"
)

// pythonScope returns the scope of the computed or --base form under the python scoper.
// It derives once per base and tier directory; a --card call reaches it as the diff scope.
// A narrowed share runs the tier once in its directory, over the selected test files relative to it.
// A derivation that selects no test file gives its tiers a share with no test.
func pythonScope(ctx context.Context, cfg gateslot.Config, location *lymcwd.Location, root string, request testRequest, form string, green *greenRun) (scope, error) {
	return diffScopeByDir(ctx, cfg, location, root, request, form, green, func(ctx context.Context, dir, base string) (derivedShare, error) {
		derived, err := pythonimpact.DeriveDiff(ctx, root, dir, base, cfg.Inert)
		switch {
		case derived.Whole:
			return derivedShare{share: tierScope{whole: true}, fallback: derived.Fallback}, err
		case derived.NoTestFile:
			return derivedShare{share: tierScope{noTests: true}}, err
		case len(derived.Files) == 0:
			return derivedShare{}, err
		}
		return derivedShare{share: tierScope{modules: []moduleTargets{{dir: dir, targets: derived.Files}}}}, err
	})
}
