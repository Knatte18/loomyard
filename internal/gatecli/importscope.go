// importscope.go computes the scope of a call under a scope kind that narrows by import closure:
// the test files each listed tier narrows to.

package gatecli

import (
	"context"
	"fmt"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/importimpact"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/planparser"
)

// importDerivations are the derivations of a scope kind that narrows by import closure.
// Each derives the share of the tiers of one directory.
type importDerivations struct {
	// cards derives the scope of a plan's card seeds.
	cards func(ctx context.Context, worktree, dir string, seeds []planparser.Seed, row langtable.Row, inert func(rel string) bool) (importimpact.Scope, error)
	// diff derives the scope of the diff from base.
	diff func(ctx context.Context, worktree, dir, base string, row langtable.Row, inert func(rel string) bool) (importimpact.Scope, error)
}

// deriveImportScope returns the scope derivation of a kind that narrows through derivations.
// A --card call whose plan seeds nothing on the hub's row runs whole and names the reason.
// An empty seed list would run no test.
func deriveImportScope(derivations importDerivations) func(ctx context.Context, call scopeCall) (scope, error) {
	return func(ctx context.Context, call scopeCall) (scope, error) {
		seeds, whole, err := cardSeeds(call)
		if err != nil {
			return scope{}, err
		}
		if whole {
			return scope{form: call.form, whole: true}, nil
		}
		return importScope(ctx, call.cfg, call.location, call.root, call.request, call.form, seeds, call.green, derivations)
	}
}

// importScope returns the scope of the computed, --base or --card form under a kind that narrows through derivations.
// A computed or --base scope groups the listed tiers by base and derives once per base and tier directory;
// a --card scope derives once per tier directory from seeds, the seeds of the named cards.
// A derivation that cannot narrow gives its tiers a whole share, naming the reason on request.stderr.
// A narrowed share runs the tier once in its directory, over the selected test files relative to it.
// A derivation that selects no test file gives its tiers a share with no test.
// A cancelled ctx is returned as the derivation's error.
func importScope(ctx context.Context, cfg gateslot.Config, location *lymcwd.Location, root string, request testRequest, form string,
	seeds []planparser.Seed, green *greenRun, derivations importDerivations) (scope, error) {
	if form == scopeCard {
		shares := map[int]tierScope{}
		for _, group := range groupByDir(cfg, keptTiers(cfg, request)) {
			derived, err := derivations.cards(ctx, root, group.dir, seeds, cfg.Language(), cfg.Inert)
			if err != nil {
				return scope{}, fmt.Errorf("gate test: cannot derive the test files of the cards: %w; way forward: re-run the same command", err)
			}
			assignShare(shares, group, importShare(group.dir, derived), request)
		}
		return scope{form: form, tiers: shares}, nil
	}
	diffShare := importDiffShare(derivations.diff)
	return diffScopeByDir(ctx, cfg, location, root, request, form, green, func(ctx context.Context, dir, base string) (derivedShare, error) {
		return diffShare(ctx, cfg, root, dir, base)
	})
}

// importDiffShare returns the derivation, through diff, of the share of the tiers of one directory from a base's diff.
func importDiffShare(diff func(ctx context.Context, worktree, dir, base string, row langtable.Row, inert func(rel string) bool) (importimpact.Scope, error),
) func(ctx context.Context, cfg gateslot.Config, root, dir, base string) (derivedShare, error) {
	return func(ctx context.Context, cfg gateslot.Config, root, dir, base string) (derivedShare, error) {
		derived, err := diff(ctx, root, dir, base, cfg.Language(), cfg.Inert)
		return importShare(dir, derived), err
	}
}

// importShare returns the share of the tiers that run in dir, from an import-closure derivation.
// A narrowed share holds dir as its one module, with the selected test files as its targets.
func importShare(dir string, derived importimpact.Scope) derivedShare {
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
