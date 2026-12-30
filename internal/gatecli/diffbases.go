// diffbases.go groups a call's tiers by the base their diff starts from.
// It finds the tiers a diff runs whole for a declared further input, and the diffs that count for no tier of a group.

package gatecli

import (
	"context"
	"fmt"
	"io"
	"slices"

	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// allInertSince reports whether every changed file is inert.
// Such a file matches the hub's gate.inert_paths, and no test may read it.
// The changed files are those that differ between base and the working tree, untracked files included.
// A hub with no gate.inert_paths, an empty diff and a diff that cannot be read report false.
// A diff that cannot be read is logged at Warn, and the scope stays as it is.
func allInertSince(ctx context.Context, cfg gateslot.Config, root, base string) bool {
	return len(cfg.InertPaths) > 0 && allSkippedSince(ctx, root, base, inertIn(cfg, root))
}

// nothingCountsSince reports whether skips holds for every file that differs between base and the working tree.
// skips tells which files count for no tier of cfg's own language.
// A config that passes over no file, an empty diff and a diff that cannot be read report false.
func nothingCountsSince(ctx context.Context, cfg gateslot.Config, root, base string, skips func(rel string) bool) bool {
	return passesOverFiles(cfg) && allSkippedSince(ctx, root, base, skips)
}

// passesOverFiles reports whether some changed file may count for no tier of cfg's own language:
// the hub sets gate.inert_paths, or it holds another language and cfg's row names its own source files.
func passesOverFiles(cfg gateslot.Config) bool {
	return len(cfg.InertPaths) > 0 || len(cfg.HubLanguages()) > 1 && len(cfg.Language().Files.SourceExtensions) > 0
}

// allSkippedSince reports whether skips holds for every file that differs between base and the working tree.
// Untracked files are included.
// An empty diff and a diff that cannot be read report false, and the latter is logged at Warn.
func allSkippedSince(ctx context.Context, root, base string, skips func(rel string) bool) bool {
	paths, err := impactset.ChangedPaths(ctx, root, base)
	if err != nil {
		logger.Warn("gate test: could not read the changed files to check which of them count; the scope stays as it is", "base", base, "cause", err)
		return false
	}
	return len(paths) > 0 && !slices.ContainsFunc(paths, func(rel string) bool { return !skips(rel) })
}

// diffBaseGroups groups numbers, kept tiers of the request, by the base their diff starts from.
// Groups keep the order in which each base first appears.
// The second result holds the tiers that run whole:
// those with no base, and those whose declared further inputs the diff from their base changes.
// A --base call gives every tier its one base.
// Under the computed form, a tier's base is the newest ancestor of HEAD that the green record holds whole-green for it.
// Whole-green there covers the tier's own module and every nested module it covers.
// Only an entry that held back no test the request runs counts for this.
// With no such ancestor, the base is the merge base with the parent branch.
// A dirty worktree holds no green record, so every tier takes the merge base.
// A call of Finalize's gate key takes no green-ancestor base, which is a pass of another tree.
// The third result holds every base a tier takes, also one whose tiers all run whole.
func diffBaseGroups(ctx context.Context, cfg gateslot.Config, location *lymcwd.Location, root string, request testRequest, form string, green *greenRun, numbers []int) (groups []gatecore.BaseGroup, wholeTiers []int, bases []string) {
	facts := gatecore.BaseFacts{Tiers: make([]gatecore.TierBase, len(numbers))}
	for i, number := range numbers {
		facts.Tiers[i].Number = number
	}
	if form == scopeBase {
		facts.ExplicitBase = request.base
	} else {
		readTierBases(cfg, location, root, request, green, &facts)
	}
	based, wholeTiers := gatecore.GroupTiersByBase(facts)
	for _, group := range based {
		bases = append(bases, group.Base)
		touched := inputTiers(ctx, cfg, root, group.Base, group.Tiers, request.stderr)
		if len(touched) == 0 {
			groups = append(groups, group)
			continue
		}
		wholeTiers = append(wholeTiers, touched...)
		group.Tiers = withoutTiers(group.Tiers, touched)
		if len(group.Tiers) > 0 {
			groups = append(groups, group)
		}
	}
	return groups, wholeTiers, bases
}

// changedPathsSince returns the worktree-relative paths that differ between each of bases and the working tree.
// Untracked files are included.
// A base that is no ancestor of HEAD adds none.
func changedPathsSince(ctx context.Context, root string, bases []string) ([]string, error) {
	var changed []string
	for _, base := range bases {
		if _, ancestor := impactset.AncestorBase(root, base); !ancestor {
			continue
		}
		paths, err := impactset.ChangedPaths(ctx, root, base)
		if err != nil {
			return nil, fmt.Errorf("gate test: cannot derive the scope of the diff from %s: %w; way forward: re-run the same command", base, err)
		}
		changed = append(changed, paths...)
	}
	return changed, nil
}

// readTierBases fills facts with the bases of a computed call: each tier's green ancestor and the parent merge base.
func readTierBases(cfg gateslot.Config, location *lymcwd.Location, root string, request testRequest, green *greenRun, facts *gatecore.BaseFacts) {
	isAncestor := func(commit, of string) bool {
		held, err := gitrepo.New(root).IsAncestor(commit, of)
		return err == nil && held
	}
	// The parent merge base is read only when a tier has no green ancestor or the call lists no tier.
	needParent := len(facts.Tiers) == 0
	for i := range facts.Tiers {
		if tier, err := cfg.Tier(facts.Tiers[i].Number); err == nil && green != nil && !green.exactTreeOnly {
			if entry, ok := green.wholeBase(tier, request.held, isAncestor); ok {
				facts.Tiers[i].Green = entry.Commit
			}
		}
		needParent = needParent || facts.Tiers[i].Green == ""
	}
	if !needParent {
		return
	}
	parent, ok, err := parentMergeBase(location)
	if err != nil {
		printLine(request.stderr, fmt.Sprintf("gate test: the computed scope falls back to whole: cannot read the merge base with the parent branch: %v", err))
		ok = false
	}
	facts.Parent, facts.ParentKnown = parent, ok
}

// inputTiers returns the tiers of numbers that run whole for a change to one of their declared further inputs.
// Those are the files a tier's gate.tiers.<tier>.input_paths matches.
// The change is the diff from base to the working tree, untracked files included.
// A line on stderr names each tier and the file.
// A diff that cannot be read is logged at Warn and returns every tier that sets the key.
func inputTiers(ctx context.Context, cfg gateslot.Config, root, base string, numbers []int, stderr io.Writer) []int {
	declaring := slices.DeleteFunc(slices.Clone(numbers), func(number int) bool { return len(cfg.Tiers[tierName(number)].InputPaths) == 0 })
	if len(declaring) == 0 {
		return nil
	}
	paths, err := impactset.ChangedPaths(ctx, root, base)
	if err != nil {
		logger.Warn("gate test: could not read the changed files to match them against "+tierKeyName("<tier>", tierInputPathsLeaf)+"; the tiers that set it run whole", "base", base, "cause", err)
		return declaring
	}
	inert := inertIn(cfg, root)
	return slices.DeleteFunc(declaring, func(number int) bool {
		touched, ok := cfg.InputChange(cfg.Tiers[tierName(number)], paths, inert)
		if ok {
			printLine(stderr, inputLine(number, touched))
		}
		return !ok
	})
}

// withoutTiers returns numbers without the tiers left out.
func withoutTiers(numbers, left []int) []int {
	return slices.DeleteFunc(slices.Clone(numbers), func(number int) bool { return slices.Contains(left, number) })
}

// noneScope returns the computed or --base scope of numbers, tiers no scope kind narrows.
// skips tells which changed files count for none of them.
// The tiers of a base group whose diff holds no other file get the empty share, and every other tier runs whole.
// A call with no such group is the whole scope, and the scope plans no guard step.
// A diff that cannot be read leaves its group whole.
func noneScope(ctx context.Context, call scopeCall, numbers []int, skips func(rel string) bool) scope {
	if !passesOverFiles(call.cfg) {
		return scope{form: call.form, whole: true}
	}
	groups, wholeTiers, _ := diffBaseGroups(ctx, call.cfg, call.location, call.root, call.request, call.form, call.green, numbers)
	verdicts := make([]gatecore.BaseVerdict, len(groups))
	for i, group := range groups {
		verdicts[i] = gatecore.BaseVerdict{Base: group.Base, Tiers: group.Tiers, InertOnly: nothingCountsSince(ctx, call.cfg, call.root, group.Base, skips)}
	}
	result := gatecore.NoneScopeShares(verdicts, wholeTiers)
	printLines(call.request.stderr, result.Lines)
	if !result.Narrowed {
		return scope{form: call.form, whole: true}
	}
	return scope{form: call.form, tiers: scopeShares(result.Shares)}
}
