// rustscope.go computes the scope of a call under the rust scoper: the crates each listed tier narrows to.
// It also finds the crates that a call's explicit targets name by path.

package gatecli

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/rustimpact"
	"github.com/Knatte18/loomyard/internal/tentrun"
)

// rustShares derives the shares of the rust scoper: the crates of a Rust workspace that a change reaches.
var rustShares = dirShares{
	noun: "crates",
	cards: func(ctx context.Context, cfg gateslot.Config, tent *tentrun.Tent, root, dir string, seeds []planparser.Seed, rules impactset.PathRules) (derivedShare, error) {
		derived, err := rustimpact.DeriveCards(ctx, tent, root, dir, seeds, cfg.Language(), rules)
		return rustShare(dir, derived), err
	},
	diff: func(ctx context.Context, cfg gateslot.Config, tent *tentrun.Tent, root, dir, base string, rules impactset.PathRules) (derivedShare, error) {
		derived, err := rustimpact.DeriveDiff(ctx, tent, root, dir, base, cfg.Language(), rules)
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

// crateTargets returns the `--package` words of the crates that targets name, each once, after the options among targets.
// Targets are paths typed from runDir, an absolute directory of the worktree at root, or options.
// An option is kept as typed.
// A path names the crates that own it and those below it, in the workspace cargo reads in runDir.
// A path that names no crate gives an error that refuses the call:
// cargo-nextest would read the path as a part of a test's name, and match none.
// cargo runs in tent, or outside for a nil one.
func crateTargets(ctx context.Context, tent *tentrun.Tent, root, runDir string, targets []string) ([]string, error) {
	var words, paths []string
	for _, target := range targets {
		if strings.HasPrefix(target, "-") {
			words = append(words, target)
		} else {
			paths = append(paths, target)
		}
	}
	if len(paths) == 0 {
		return words, nil
	}
	dir, err := filepath.Rel(root, runDir)
	if err != nil {
		return nil, err
	}
	workspace, err := rustimpact.ReadMembers(ctx, tent, root, filepath.ToSlash(dir))
	if err != nil {
		return nil, fmt.Errorf("gate test: cannot read which crates own the targets %s: %w; way forward: make `cargo metadata` pass in %s, then re-run the same command",
			renderTargetList(paths, " ", "targets"), err, runDir)
	}
	var unowned []string
	for _, target := range paths {
		var crates []string
		if rel, found := targetPath(root, runDir, target); found {
			crates = workspace.PackagesAt(rel).Targets()
		}
		if len(crates) == 0 {
			unowned = append(unowned, target)
		}
		for _, crate := range crates {
			if !slices.Contains(words, crate) {
				words = append(words, crate)
			}
		}
	}
	if len(unowned) > 0 {
		return nil, fmt.Errorf("gate test: no crate of the Cargo workspace owns the targets %s; way forward: name a crate's directory or a file in it, "+
			"or select tests by name with --all -- -E '<filterset>', then re-run the command", renderTargetList(unowned, " ", "targets"))
	}
	return words, nil
}
