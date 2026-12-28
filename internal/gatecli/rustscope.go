// rustscope.go computes the scope of a call under the rust scoper: the crates each listed tier narrows to.

package gatecli

import (
	"context"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/rustimpact"
)

// rustShares derives the shares of the rust scoper: the crates of a Rust workspace that a change reaches.
var rustShares = dirShares{
	noun: "crates",
	cards: func(ctx context.Context, cfg gateslot.Config, root, dir string, seeds []planparser.Seed, rules impactset.PathRules) (derivedShare, error) {
		derived, err := rustimpact.DeriveCards(ctx, root, dir, seeds, cfg.Language(), rules)
		return rustShare(dir, derived), err
	},
	diff: func(ctx context.Context, cfg gateslot.Config, root, dir, base string, rules impactset.PathRules) (derivedShare, error) {
		derived, err := rustimpact.DeriveDiff(ctx, root, dir, base, cfg.Language(), rules)
		return rustShare(dir, derived), err
	},
}

// rustShare returns the share of the tiers that run in dir, from a crate derivation.
// A narrowed share holds dir as its one module, with the reached crates' `--package` words as its targets.
func rustShare(dir string, derived rustimpact.Scope) derivedShare {
	switch {
	case derived.Whole:
		return derivedShare{share: tierScope{whole: true}, fallback: derived.Fallback}
	case len(derived.Packages) == 0:
		return derivedShare{}
	}
	return derivedShare{share: tierScope{modules: []moduleTargets{{dir: dir, targets: derived.Targets()}}}}
}
