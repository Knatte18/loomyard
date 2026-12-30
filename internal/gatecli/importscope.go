// importscope.go computes the scope of a call under a scope kind that narrows by import closure:
// the test files each listed tier narrows to.

package gatecli

import (
	"context"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/importimpact"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/tentrun"
)

// importDerivations are the derivations of a scope kind that narrows by import closure.
// Each derives the share of the tiers of one directory.
type importDerivations struct {
	// cards derives the scope of a plan's card seeds.
	cards func(ctx context.Context, worktree, dir string, seeds []planparser.Seed, row langtable.Row, inert func(rel string) bool) (importimpact.Scope, error)
	// diff derives the scope of the diff from base.
	diff func(ctx context.Context, worktree, dir, base string, row langtable.Row, inert func(rel string) bool) (importimpact.Scope, error)
}

// importShares returns the shares of a scope kind that narrows through derivations.
// tests finds the test files of its language.
func importShares(derivations importDerivations, tests testPlaces) dirShares {
	return dirShares{
		noun: "test files",
		cards: func(ctx context.Context, cfg gateslot.Config, _ *tentrun.Tent, root, dir string, seeds []planparser.Seed, rules impactset.PathRules) (derivedShare, error) {
			derived, err := derivations.cards(ctx, root, dir, seeds, cfg.Language(), rules.Skips)
			return importShare(dir, derived, tests), err
		},
		diff: func(ctx context.Context, cfg gateslot.Config, _ *tentrun.Tent, root, dir, base string, rules impactset.PathRules) (derivedShare, error) {
			derived, err := derivations.diff(ctx, root, dir, base, cfg.Language(), rules.Skips)
			return importShare(dir, derived, tests), err
		},
	}
}

// importShare returns the share of the tiers that run in dir, from an import-closure derivation.
// A narrowed share holds dir as its one module, with the selected test files as its targets.
// tests compares those files with a tier's targets.
func importShare(dir string, derived importimpact.Scope, tests testPlaces) derivedShare {
	switch {
	case derived.Whole:
		return derivedShare{share: tierScope{whole: true}, fallback: derived.Fallback}
	case derived.NoTestFile:
		return derivedShare{share: tierScope{noTests: true, unselected: changesWithoutTests(derived.Changes, nil)}}
	case len(derived.Files) == 0:
		return derivedShare{}
	}
	return derivedShare{
		share:   tierScope{modules: []moduleTargets{{dir: dir, targets: derived.Files}}},
		reaches: tests.reaches,
		changes: derived.Changes,
	}
}
