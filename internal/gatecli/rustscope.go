// rustscope.go computes the scope of a call under the rust scoper: the crates each listed tier narrows to.

package gatecli

import (
	"context"
	"fmt"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/rustimpact"
)

// deriveRustScope returns the scope of a call over the crates of a Rust workspace.
// A computed or --base scope covers the crates that a change from each base reaches.
// A --card scope covers the crates that a change to the files the named cards seed reaches.
// A --card call whose plan seeds nothing on the kind's row runs whole and names the reason.
// A derivation that cannot narrow gives its tiers a whole share, naming the reason on the call's stderr.
// The scope plans no guard step and no vet step.
func deriveRustScope(ctx context.Context, call scopeCall) (scope, error) {
	seeds, whole := cardSeeds(call)
	if whole {
		return scope{form: call.form, whole: true}, nil
	}
	if call.form == scopeCard {
		shares := map[int]tierScope{}
		for _, group := range groupByDir(call.cfg, hubKeptTiers(call.cfg, call.request)) {
			derived, err := rustimpact.DeriveCards(ctx, call.root, group.dir, seeds, call.cfg.Language(), folderPathRules(call.cfg, call.root, group.dir, call.request.stderr))
			if err != nil {
				return scope{}, fmt.Errorf("gate test: cannot derive the crates of the cards: %w; way forward: re-run the same command", err)
			}
			assignShare(shares, group, rustShare(group.dir, derived), call.request)
		}
		return scope{form: call.form, tiers: shares}, nil
	}
	return diffScopeByDir(ctx, call.cfg, call.location, call.root, call.request, call.form, call.green, func(ctx context.Context, dir, base string) (derivedShare, error) {
		return rustDiffShare(ctx, call.cfg, call.root, dir, base, folderPathRules(call.cfg, call.root, dir, call.request.stderr))
	})
}

// rustDiffShare returns the share of the tiers that run in dir from the crates the diff from base reaches.
// The derivation passes over the files rules names.
func rustDiffShare(ctx context.Context, cfg gateslot.Config, root, dir, base string, rules impactset.PathRules) (derivedShare, error) {
	derived, err := rustimpact.DeriveDiff(ctx, root, dir, base, cfg.Language(), rules)
	return rustShare(dir, derived), err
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
