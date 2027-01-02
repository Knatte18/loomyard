// scopediffonly.go narrows the tiers that a gate key of scope all runs whole to the diff from the parent merge base.
// It covers the tiers set to run over their diff only, and every tier under a change ranked low in risk.

package gatecli

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// narrowDiffOnlyTiers returns sc with narrower shares for the diff_only tiers it runs whole.
// Each language of the hub narrows its own tiers, through its own scoper.
// A source file of another language of the hub that a tier's row cannot place runs that row's narrowed tiers whole.
// The narrower share is the scoper's share of the diff from the merge base with the parent branch:
// the impacted Go packages, or the test projects and classes or the test files the change reaches.
// Such a tier's tests cost too much to run over the whole tree, so a --gate call runs them only where its change reaches.
// On the finalize key, a change ranked low under gate.risk narrows every tier the call runs whole in the same way.
// That holds whether or not the tier sets gate.tiers.<tier>.diff_only.
// On every key, one ranked high narrows none.
// Each case says so on request.stderr.
// A scope it narrows takes form base.
// A narrowed Go tier plans a guard step, which takes the guard tests the narrowed share leaves out.
// A call without --gate, a --no-carry call and a scope that runs nothing return sc as it is.
// A tier of the none scoper is not narrowed.
// A tier whose command takes no targets runs whole and is not narrowed.
// A worktree with no parent branch, an unreadable merge base and a share that falls back leave the tiers whole.
// So does a change to a tier's declared further input, for that tier.
// Each of those cases prints its reason on request.stderr.
func narrowDiffOnlyTiers(ctx context.Context, cfg gateslot.Config, location *lymcwd.Location, root string, request testRequest, sc scope) (scope, error) {
	var narrowable []gatecore.DiffOnlyTier
	for _, name := range cfg.HubLanguages() {
		narrowable = append(narrowable, narrowableTiers(cfg.ViewOf(name), request, sc)...)
	}
	slices.SortFunc(narrowable, func(a, b gatecore.DiffOnlyTier) int { return a.Number - b.Number })
	if len(narrowable) == 0 {
		return sc, nil
	}
	numbers, riskLine := gatecore.DiffOnlyTiers(narrowable, diffOnlyRisk(ctx, cfg, location, root, request))
	if riskLine != "" {
		printLine(request.stderr, riskLine)
	}
	if len(numbers) == 0 {
		return sc, nil
	}
	base, ok, err := parentMergeBase(location)
	parentError := ""
	if err != nil {
		parentError = err.Error()
	}
	if line := gatecore.DiffOnlyParentLine(numbers, tierKeyName("<tier>", tierDiffOnlyLeaf), parentError, ok); line != "" {
		printLine(request.stderr, line)
		return sc, nil
	}
	if numbers = withoutTiers(numbers, inputTiers(ctx, cfg, root, base, numbers, request.stderr)); len(numbers) == 0 {
		return sc, nil
	}
	for _, name := range cfg.HubLanguages() {
		view := cfg.ViewOf(name)
		own := hubTiersAmong(view, numbers)
		if len(own) == 0 {
			continue
		}
		narrow := narrowTiersByDir
		if scopeKindOf(view).diffShare == nil {
			narrow = narrowTiersByGoPackages
		}
		if sc, err = narrow(ctx, view, root, request, sc, base, own); err != nil {
			return scope{}, err
		}
	}
	return sc, nil
}

// narrowableTiers returns the kept tiers of cfg's own language that a --gate call may narrow to its diff.
// They are none when the language's scope kind derives no share of a diff for a key of scope all.
func narrowableTiers(cfg gateslot.Config, request testRequest, sc scope) []gatecore.DiffOnlyTier {
	kind := scopeKindOf(cfg)
	var kept []gatecore.DiffOnlyTier
	for _, number := range hubKeptTiers(cfg, request) {
		if tier, err := cfg.Tier(number); err == nil {
			kept = append(kept, gatecore.DiffOnlyTier{
				Number: number, DiffOnly: tier.DiffOnly, HoldsTargets: gateslot.HoldsTargets(tier.Command), RunsWhole: sc.forTier(number).whole,
			})
		}
	}
	return gatecore.NarrowableTiers(request.gate != "", request.noCarry, kind.narrowsAllForm || kind.diffShare != nil, kept)
}

// narrowTiersByGoPackages returns sc with tiers of cfg's own language narrowed to the Go packages a diff impacts.
// numbers names the tiers, and base is the commit the diff starts from.
// The narrowed scope takes form base and plans a guard step.
// A derivation that falls back leaves the tiers whole and prints the reason on request.stderr.
func narrowTiersByGoPackages(ctx context.Context, cfg gateslot.Config, root string, request testRequest, sc scope, base string, numbers []int) (scope, error) {
	var derived gatecore.Derivation
	if !allInertSince(ctx, cfg, root, base) {
		targets, err := impactset.DeriveTargets(ctx, root, base, scopeAllPathRules(cfg, root))
		if err != nil {
			if impactset.IsGuardScanError(err) {
				return scope{}, errors.New(guardScanRefusal(root, err))
			}
			return scope{}, fmt.Errorf("gate test: cannot derive the impacted set of the diff from %s: %w; way forward: re-run the same command", base, err)
		}
		derived = coreDerivation(targets, nil)
	}
	result := gatecore.DiffOnlyShare(base, numbers, derived)
	printLines(request.stderr, result.Lines)
	if result.Whole {
		return sc, nil
	}
	share := scopeShare(result.Share)
	if sc.guardDir == "" {
		moduleTier, err := hubModuleTier(cfg)
		if err != nil {
			return scope{}, err
		}
		sc.guardDir = moduleTier.Dir
	}
	sc.form, sc.guardStep = scopeBase, true
	tiers := maps.Clone(sc.tiers)
	if tiers == nil {
		tiers = map[int]tierScope{}
	}
	for _, number := range numbers {
		tiers[number] = share
	}
	sc.tiers = tiers
	return sc, nil
}

// narrowTiersByDir returns sc with tiers of cfg's own language narrowed to their directory's share of a diff.
// numbers names the tiers, and base is the commit the diff starts from.
// A share that selects no test runs a tier not at all, bar the shared build of a gate.tiers.<tier>.shared_build tier.
// Under a kind whose change reaching several test projects counts as a shared-type change, such a share is whole.
// Each tier keeps of a dotnet share only the classes its test filter may select.
// A share that falls back leaves its tiers whole and prints the reason on request.stderr;
// sc takes form base once some share narrows.
func narrowTiersByDir(ctx context.Context, cfg gateslot.Config, root string, request testRequest, sc scope, base string, numbers []int) (scope, error) {
	kind := scopeKindOf(cfg)
	tiers := maps.Clone(sc.tiers)
	if tiers == nil {
		tiers = map[int]tierScope{}
	}
	narrowed := false
	for _, group := range groupByDir(cfg, numbers) {
		derived, err := kind.diffShare(ctx, cfg, request.tents.tent, root, group.dir, base, scopeAllPathRules(cfg, root))
		if err != nil {
			return scope{}, fmt.Errorf("gate test: cannot derive the scope of the diff from %s: %w; way forward: re-run the same command", base, err)
		}
		printLine(request.stderr, fmt.Sprintf("gate test: diff scope from %s for %s", base, tierNames(group.tiers)))
		spread := gatecore.SharedTypeFacts{WholeAcrossProjects: kind.wholeAcrossProjects, Projects: len(derived.share.modules)}
		if gatecore.DecideSharedType(spread) == gatecore.SpreadSharedType {
			derived = sharedTypeShare(derived.share.modules)
		}
		assignShare(cfg, root, tiers, group, derived, request)
		for _, number := range group.tiers {
			tier, _ := cfg.Tier(number)
			tiers[number] = shareUnderTierFilter(number, tier, request, tiers[number])
			narrowed = narrowed || !tiers[number].whole
		}
	}
	if !narrowed {
		return sc, nil
	}
	sc.form, sc.tiers = scopeBase, tiers
	return sc, nil
}

// sharedTypeShare returns the whole share of a change that selects tests in each of the test projects of modules.
// Its reason names those projects.
func sharedTypeShare(modules []moduleTargets) derivedShare {
	var projects []string
	for _, module := range modules {
		projects = append(projects, module.targets...)
	}
	return derivedShare{
		share:    tierScope{whole: true},
		fallback: fmt.Sprintf("the change reaches the test projects %s, and one that reaches more than one counts as a shared-type change", strings.Join(projects, ", ")),
	}
}

// diffOnlyRisk returns how gate.risk ranks the task's change, for a --gate call's narrowing to its diff.
// A hub with no risk pattern, a worktree with no parent branch and a diff that cannot be read rank it at neither level.
// Only the finalize key takes a low ranking.
func diffOnlyRisk(ctx context.Context, cfg gateslot.Config, location *lymcwd.Location, root string, request testRequest) gatecore.DiffOnlyRisk {
	risk := gatecore.DiffOnlyRisk{
		Gate: request.gate, HighKeyName: gateslot.RiskHighPathsKeyName(), LowKeyName: gateslot.RiskLowPathsKeyName(),
		DiffOnlyKeyName: tierKeyName("<tier>", tierDiffOnlyLeaf),
	}
	if len(cfg.Risk.HighPaths) == 0 && len(cfg.Risk.LowPaths) == 0 {
		return risk
	}
	paths, ok := taskChangePaths(ctx, location, root, request, gateslot.RiskKeyName(), "keeps its diff_only tiers as they are")
	if ok {
		level := cfg.RiskOf(paths)
		risk.High = level == gateslot.RiskHigh
		risk.Low = level == gateslot.RiskLow && request.gate == gateslot.FinalizeGateKey
	}
	return risk
}
