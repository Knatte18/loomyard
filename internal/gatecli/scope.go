// scope.go computes the scope of one `lym gate test` call.
// It names the targets each listed tier runs over, and the guard tests the guard step runs.
// This holds for the computed, --base and --card forms.

package gatecli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/Knatte18/loomyard/internal/dotnetimpact"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/planparser"
)

// The scope forms computeScope adds to the explicit-targets and --all forms.
const (
	scopeComputed = "computed"
	scopeBase     = "base"
	scopeCard     = "card"
)

// moduleTargets holds the targets one module runs in a narrower scope.
// They are its Go package arguments, or what a derivation that selects tests names.
// That is the test project of a dotnet share, or the test files of a python share.
type moduleTargets struct {
	// dir is the module directory relative to the worktree root, "." for the root module.
	dir string
	// targets are relative to dir: package arguments, a dotnet share's one project path, or a python share's test files.
	targets []string
	// terms are the class filter terms of a dotnet share's project; nil under every other scoper.
	terms []string
	// project is a dotnet share's test project, whose classes a tier's test filter may narrow; zero under every other scoper.
	project dotnetimpact.Project
}

// tierScope is the narrowing one tier runs under when a diff scope takes its base per tier.
type tierScope struct {
	// whole means the tier runs over its all_targets.
	whole bool
	// modules are the tier's per-module targets; empty for the empty set.
	modules []moduleTargets
	// noTests means the derivation found changes but selected no test for them.
	noTests bool
	// skip names the `//lym:watch` tests of modules that the tier's diff leaves alone, sorted.
	skip []string
}

// scope is what a call's tiers run over.
type scope struct {
	// form labels the scope in each tier's summary line and run record.
	form string
	// whole means every listed tier runs over its all_targets.
	whole bool
	// modules are the per-module targets of a narrower scope; empty with whole and for the empty set, which runs nothing.
	modules []moduleTargets
	// noTests means the derivation found changes but selected no test for them; set from the tier's share.
	noTests bool
	// tiers holds the share of each listed tier of a diff scope, which derives one impacted set per base.
	// A tier it does not name takes whole and modules.
	tiers map[int]tierScope
	// guardStep means the scope plans a guard step:
	// a computed, --base or --card scope under the go scoper, or a --gate key of scope all that narrows a tier.
	guardStep bool
	// guardTiers are the tiers whose guard tests the guard step takes; nil takes every tier.
	// A --card scope under the card key takes the tiers its listed runs are or cover, unless the call has --guards,
	// so a card's gate runs the cheap repository-wide guards and leaves a higher tier's guards to the batch gate.
	guardTiers []int
	// guardDir is the run directory of that guard step, relative to the worktree root.
	// Empty means the directory of each guard group's own tier.
	guardDir string
	// guards maps a tier number to each directory that holds guard tests of it for the guard step, and to their names.
	// The directories are relative to guardDir; nil when no scan has run.
	guards map[int]map[string][]string
	// listedPackages maps a tier number to the guard module's packages in which a --card scope's listed runs run its tests.
	// Each kept listed tier and the edited tier add their share's packages under their own number and every tier they cover.
	// A guard test outside the packages of its tier is left to the guard step, even in a package of the scope.
	listedPackages map[int]map[string]bool
	// tagTiers are the declared tiers, ascending, whose build tag adds a file to a --card scope's package.
	// A build without tags leaves that file out, so the vet step is planned over these tiers.
	tagTiers []int
	// editedTiers holds tier1 when a --card scope runs it beside its listed tiers, over its share in tiers:
	// no listed tier is or covers tier1, and a package of the scope holds tier1 tests where the change edits a test file.
	editedTiers []int
	// skip names the `//lym:watch` tests of modules that the scope's changed files leave alone, sorted.
	// Each listed tier's run skips them.
	skip []string
	// changed holds the worktree-relative paths a --card scope's changes are read as, when changesRead is set.
	// The guard scan drops the watched guard tests they leave alone.
	changed     []string
	changesRead bool
}

// forTier returns s with the narrowing of tier number in place of its own whole, modules, noTests and skip.
func (s scope) forTier(number int) scope {
	if share, ok := s.tiers[number]; ok {
		s.whole, s.modules, s.noTests, s.skip = share.whole, share.modules, share.noTests, share.skip
	}
	return s
}

// withGateScope returns request with the scope form its --gate key names in place of the scope flags.
// A key of scope all is the --all form, or the computed form under --diff.
// A key of scope diff or own is the computed form.
// A key of scope card keeps the --card ids; the other scopes drop them.
// Explicit targets replace the key's scope, bar scope marked, and a call with no key is returned unchanged.
func withGateScope(cfg gateslot.Config, request testRequest) testRequest {
	if request.gate == "" || len(request.targets) > 0 {
		return request
	}
	switch cfg.Gates[request.gate].Scope {
	case "all":
		request.all = !request.diff
		request.cards = nil
	case "diff", gateslot.ScopeOwn, gateslot.ScopeMarked:
		request.cards = nil
	}
	return request
}

// isMarkedCall reports whether request runs a --gate key of scope marked.
// Explicit targets do not replace that scope: they narrow it to the marked tests of the packages they name.
func isMarkedCall(cfg gateslot.Config, request testRequest) bool {
	return request.gate != "" && cfg.Gates[request.gate].Scope == gateslot.ScopeMarked
}

// skippedInside returns the guard tests of inside whose tier is none of numbers, nor a tier one of them covers.
// The runs of numbers leave such a test out although its package is in their set, so the guard step takes it.
func skippedInside(cfg gateslot.Config, numbers []int, inside map[string][]impactset.GuardTest) map[string][]impactset.GuardTest {
	left := gatecore.SkippedInside(runTiers(cfg, numbers), coreGuards(inside))
	skipped := make(map[string][]impactset.GuardTest, len(left))
	for dir, tests := range left {
		for _, test := range tests {
			skipped[dir] = append(skipped[dir], impactset.GuardTest(test))
		}
	}
	return skipped
}

// runTiers returns numbers followed by every tier one of them covers: the tiers whose tests the runs of numbers run.
func runTiers(cfg gateslot.Config, numbers []int) []int {
	return gatecore.RunTiers(tierFacts(cfg, numbers), numbers)
}

// tierFacts returns the card planning facts of each of numbers that cfg declares.
func tierFacts(cfg gateslot.Config, numbers []int) []gatecore.TierFacts {
	var facts []gatecore.TierFacts
	for _, number := range numbers {
		if tier, err := cfg.Tier(number); err == nil {
			facts = append(facts, gatecore.TierFacts{
				Number: number, Covers: tier.Covers, NoCarry: tier.NoCarry, HoldsTargets: gateslot.HoldsTargets(tier.Command),
			})
		}
	}
	return facts
}

// coreGuards returns guards as the guard tests gatecore decides over.
func coreGuards(guards map[string][]impactset.GuardTest) map[string][]gatecore.GuardTest {
	converted := make(map[string][]gatecore.GuardTest, len(guards))
	for dir, tests := range guards {
		for _, test := range tests {
			converted[dir] = append(converted[dir], gatecore.GuardTest(test))
		}
	}
	return converted
}

// coreModules returns modules as the module targets gatecore decides over.
func coreModules(modules []moduleTargets) []gatecore.ModuleTargets {
	converted := make([]gatecore.ModuleTargets, len(modules))
	for i, module := range modules {
		converted[i] = gatecore.ModuleTargets{Dir: module.dir, Targets: module.targets}
	}
	return converted
}

// coreDerivation returns what impactset derived as the derivation gatecore folds into shares.
// leftInside are the guard tests inside the set that the runs leave out.
func coreDerivation(targets impactset.Targets, leftInside map[string][]gatecore.GuardTest) gatecore.Derivation {
	modules := make([]gatecore.ModuleTargets, len(targets.Modules))
	for i, module := range targets.Modules {
		modules[i] = gatecore.ModuleTargets{Dir: module.Dir, Targets: module.Packages}
	}
	return gatecore.Derivation{
		Whole: targets.Whole, Fallback: targets.Fallback, Modules: modules, Skip: skipNames(targets.Unwatched),
		Guards: coreGuards(targets.Guards), LeftInside: leftInside,
	}
}

// scopeShare returns share as the narrowing one tier runs under.
func scopeShare(share gatecore.TierShare) tierScope {
	scoped := tierScope{whole: share.Whole, skip: share.Skip}
	if share.Modules != nil {
		scoped.modules = make([]moduleTargets, len(share.Modules))
		for i, module := range share.Modules {
			scoped.modules[i] = moduleTargets{dir: module.Dir, targets: module.Targets}
		}
	}
	return scoped
}

// scopeShares returns shares as the narrowing each tier runs under.
func scopeShares(shares map[int]gatecore.TierShare) map[int]tierScope {
	scoped := make(map[int]tierScope, len(shares))
	for number, share := range shares {
		scoped[number] = scopeShare(share)
	}
	return scoped
}

// printLines writes each of lines to w.
func printLines(w io.Writer, lines []string) {
	for _, line := range lines {
		printLine(w, line)
	}
}

// computeScope returns the scope of request over the worktree at root, for the config cfg.
// Explicit targets take no computation, and --all takes only allScope's inert check.
// A --gate key of scope all under --tier0-base takes that check, then tier0BaseScope's narrowing of tier0.
// Either --all form then takes narrowDiffOnlyTiers's narrowing.
// It reaches the tiers that set gate.tiers.<tier>.diff_only or that gate.risk moves.
// Otherwise the form is --card when a card is named, --base when a base is given, and the computed form otherwise.
// The computed form takes its base per listed tier.
// A computed tier's base is the newest ancestor of HEAD that green holds whole-green for the tier.
// Failing that, it is the merge base of HEAD with the parent branch the pair's fabric origin record names.
// A tier with neither runs whole.
// A call of Finalize's gate key takes no green-ancestor base.
// green is nil for a dirty worktree, which takes the merge base.
// A --card is read from the plan first, unless the scoper runs it as the diff scope.
// An unknown id, or a worktree with no plan, is refused before any slot.
// Under the none scoper each of the three forms is whole, except for a hub with gate.inert_paths.
// There, the tiers of a computed or --base group whose diff is inert-only get the empty share.
// That share plans no guard step.
// Under the dotnet scoper dotnetScope derives them, and under a scoper that narrows by import closure importScope does.
// Under the go scoper a computed or --base scope is the impacted set of the diff from its base.
// The set is derived once per base and shared by the tiers that land on it.
// Under a --gate key of scope own the set is the changed packages alone, and request.stderr says so;
// the guard step then takes the guard tests of the packages that depend on them.
// A change touching a gate.risk.high_paths pattern's path widens a key of scope own to the dependents.
// A change whose every file a gate.risk.low_paths pattern matches narrows a key of scope diff.
// That key then runs the changed packages alone.
// Each derivation is named on request.stderr.
// A base group whose diff is inert-only under gate.inert_paths gets the empty share and is not derived.
// It leaves the guard tests to the module scan, as a whole tier does.
// A set that cannot be narrowed falls back to whole, naming the reason on request.stderr.
// A --card scope is the cards' packages per module.
// Under the card key it holds them alone at every tier.
// Its guard step takes only the guard tests of the tiers its listed runs are or cover.
// It takes every guard test when request.guards asks for them, and says so on request.stderr.
// Otherwise it holds every package of that module whose build or tests reach one of them too.
// With request.mainPackages it also holds every package main of tier0's module, listed once.
// Under the batch key, each listed tier above tier0 that does not cover tier0 runs the cards' packages alone.
// A tier that runs whole is not narrowed.
// That narrower set holds the main packages when asked, and request.stderr names the narrowed tiers.
// It adds the declared tiers whose build tag brings a file into one of those packages.
// It also runs tier1 over the packages that hold tier1 tests where the change edits a test file.
// A narrowed share, and a --card scope, skip the `//lym:watch` tests of their packages that no changed file concerns.
// A --card scope reads its changed files as the diff from the merge base with the parent branch.
// With no parent branch or an unreadable diff it skips none.
// A narrowed share's guard step also takes each guard test inside its set whose tier no tier of its base is or covers.
// A --gate key of scope marked takes markedScope instead, whatever the scoper and explicit targets included.
// A guard or watch scan error refuses with its file, line and way forward.
// ctx bounds the derivation, so a stalled `go list` is killed when it ends.
func computeScope(ctx context.Context, cfg gateslot.Config, location *lymcwd.Location, root string, request testRequest, green *greenRun) (scope, error) {
	request = withGateScope(cfg, request)
	if isMarkedCall(cfg, request) {
		return markedScope(cfg, request)
	}
	switch {
	case len(request.targets) > 0:
		if request.tier0Base != "" {
			printLine(request.stderr, fmt.Sprintf("gate test: explicit targets replace the scope of --gate %s, so --%s narrows nothing", request.gate, gateslot.Tier0BaseFlag))
		}
		return scope{form: scopeTargets}, nil
	case request.all:
		sc := allScope(ctx, cfg, location, root, request)
		if request.tier0Base != "" && sc.whole {
			var err error
			if sc, err = tier0BaseScope(ctx, cfg, root, request); err != nil {
				return scope{}, err
			}
		}
		return narrowDiffOnlyTiers(ctx, cfg, location, root, request, sc)
	}
	form := scopeComputed
	if request.base != "" {
		form = scopeBase
	}
	if len(request.cards) > 0 && cfg.Language().Gate.CardAsDiff {
		printLine(request.stderr, fmt.Sprintf("gate test: the %s scoper derives no scope from plan cards, so --card runs the diff scope", cfg.Scoper))
		request.cards = nil
	}
	if len(request.cards) > 0 {
		form = scopeCard
	}
	return scopeKindOf(cfg).derive(ctx, scopeCall{cfg: cfg, location: location, root: root, request: request, form: form, green: green})
}

// goPackagesScope returns the computed, --base or --card scope over the Go packages a change reaches.
// cardModules hold a --card call's cards' packages per module, and are nil for the other forms.
// A guard or watch scan error refuses with its file, line and way forward.
func goPackagesScope(ctx context.Context, cfg gateslot.Config, location *lymcwd.Location, root string, request testRequest, form string, green *greenRun, cardModules []planparser.ModulePackages) (scope, error) {
	tier0, err := cfg.Tier(0)
	if err != nil {
		return scope{}, fmt.Errorf("gate test: %w", err)
	}
	if form == scopeCard {
		// The main packages are listed first, so a refused call names no narrowed scope.
		mainsDir := moduleKey(root, tier0.Dir)
		var mains []string
		if request.mainPackages {
			if mains, err = impactset.ModuleMainPackages(ctx, resolveRunDir(root, tier0.Dir)); err != nil {
				return scope{}, fmt.Errorf("gate test: --%s cannot list the main packages of the module at %s: %w; way forward: fix the module until \"go list ./...\" succeeds there, then re-run the same command", gateslot.MainPackagesFlag, mainsDir, err)
			}
		}
		// The batch key's call after the batch's last card runs the dependent packages and every guard test,
		// so the card key's call leaves the dependents and a higher tier's guard tests to it.
		ownOnly := request.gate == gateslot.CardGateKey
		modules := make([]moduleTargets, len(cardModules))
		own := make([]moduleTargets, len(cardModules))
		for i, module := range cardModules {
			modules[i] = moduleTargets{dir: module.Dir, targets: slices.Clone(module.Packages)}
			if !ownOnly {
				modules[i].targets = cardDependents(ctx, root, module, request.stderr)
			}
			own[i] = moduleTargets{dir: module.Dir, targets: slices.Clone(module.Packages)}
		}
		modules = withMainPackages(modules, mainsDir, mains)
		own = withMainPackages(own, mainsDir, mains)
		sc := scope{form: form, modules: modules, guardStep: true, guardDir: tier0.Dir, tagTiers: tagTiers(cfg, root, modules)}
		if ownOnly {
			guardsRun := "every guard test"
			if !request.guards {
				sc.guardTiers = slices.Compact(slices.Sorted(slices.Values(runTiers(cfg, keptTiers(cfg, request)))))
				guardsRun = "the guard tests of " + tierNames(sc.guardTiers)
			}
			printLine(request.stderr, fmt.Sprintf("gate test: --gate %s runs the cards' packages alone and %s; --gate %s runs the packages that depend on them and every guard test", request.gate, guardsRun, gateslot.BatchGateKey))
		}
		ownTiers := ownPackageTiers(cfg, request)
		var ownSkip []string
		sc.changed, sc.changesRead = cardChanges(ctx, location, root)
		if sc.changesRead {
			if sc.skip, err = watchedSkip(root, existingDirs(root, modules), sc.changed); err != nil {
				return scope{}, err
			}
			if len(ownTiers) > 0 {
				if ownSkip, err = watchedSkip(root, existingDirs(root, own), sc.changed); err != nil {
					return scope{}, err
				}
			}
		}
		if len(ownTiers) > 0 {
			sc.tiers = map[int]tierScope{}
			for _, number := range ownTiers {
				sc.tiers[number] = tierScope{modules: own, skip: ownSkip}
			}
			printLine(request.stderr, fmt.Sprintf("gate test: --gate %s runs %s over the cards' packages alone, not the packages that depend on them", request.gate, tierNames(ownTiers)))
		}
		sc = withEditedTiers(cfg, request, root, sc)
		sc.listedPackages = listedPackages(cfg, request, sc)
		return sc, nil
	}

	groups, wholeTiers := diffBaseGroups(cfg, location, root, request, form, green)
	derive := impactset.DeriveTargets
	ownScope := request.gate != "" && cfg.Gates[request.gate].Scope == gateslot.ScopeOwn && !cfg.Language().Gate.OwnAsDiff && !highRiskChange(ctx, cfg, location, root, request)
	if ownScope || lowRiskChange(ctx, cfg, location, root, request) {
		derive = impactset.DeriveChangedTargets
	}
	ownLinePending := true
	outcomes := make([]gatecore.GroupOutcome, 0, len(groups))
	for _, group := range groups {
		facts := gatecore.GroupFacts{Base: group.Base, Tiers: group.Tiers, Gate: request.gate, OwnScope: ownScope, OwnLinePending: ownLinePending}
		if allInertSince(ctx, cfg, root, group.Base) {
			facts.InertOnly = true
		} else {
			targets, err := derive(ctx, root, group.Base)
			if err != nil {
				if impactset.IsGuardScanError(err) {
					return scope{}, errors.New(guardScanRefusal(root, err))
				}
				return scope{}, fmt.Errorf("gate test: cannot derive the scope of the diff from %s: %w; way forward: re-run the same command", group.Base, err)
			}
			facts.Derived = coreDerivation(targets, coreGuards(skippedInside(cfg, group.Tiers, targets.InsideGuards)))
		}
		outcome := gatecore.FoldGroup(facts)
		printLines(request.stderr, outcome.Lines)
		ownLinePending = ownLinePending && !outcome.OwnLinePrinted
		outcomes = append(outcomes, outcome)
	}
	fold := gatecore.FoldGoScope(tier0.Dir, outcomes, wholeTiers)
	if fold.Whole {
		return scope{form: form, whole: true, guardStep: true, guardDir: fold.GuardDir}, nil
	}
	return scope{form: form, tiers: scopeShares(fold.Shares), guardStep: true, guardDir: fold.GuardDir, guards: fold.Guards}, nil
}

// highRiskChange reports whether the task's change touches a path a gate.risk.high_paths pattern matches.
// Such a change widens a --gate key of scope own to the packages that depend on its changed packages.
// A warning on request.stderr says so.
// The change is the diff from the merge base with the parent branch to the working tree, untracked files included.
// A hub with no high-risk pattern, a worktree with no parent branch and a diff that cannot be read report false.
// A read failure is logged at Warn.
func highRiskChange(ctx context.Context, cfg gateslot.Config, location *lymcwd.Location, root string, request testRequest) bool {
	facts := gatecore.RiskFacts{Applies: true, Patterns: len(cfg.Risk.HighPaths) > 0, Gate: request.gate, KeyName: gateslot.RiskHighPathsKeyName()}
	if facts.NeedsChange() {
		paths, ok := taskChangePaths(ctx, location, root, request, facts.KeyName, "scope own")
		facts.ChangeRead = ok
		facts.Ranked = ok && cfg.RiskOf(paths) == gateslot.RiskHigh
	}
	widened, line := gatecore.WidenOwnScope(facts)
	if widened {
		printLine(request.stderr, line)
	}
	return widened
}

// lowRiskChange reports whether a --gate key of scope diff runs a change confined to gate.risk.low_paths.
// Such a change narrows that key to the changed packages alone, and a line on request.stderr says so.
// It reports false for a key of another scope and for a hub with no low-risk pattern.
// It reports false for a worktree with no parent branch and for a change touching any other path.
// It reports false for a diff that cannot be read.
// A read failure is logged at Warn.
func lowRiskChange(ctx context.Context, cfg gateslot.Config, location *lymcwd.Location, root string, request testRequest) bool {
	facts := gatecore.RiskFacts{
		Applies:  request.gate != "" && cfg.Gates[request.gate].Scope == "diff",
		Patterns: len(cfg.Risk.LowPaths) > 0, Gate: request.gate, KeyName: gateslot.RiskLowPathsKeyName(),
	}
	if facts.NeedsChange() {
		paths, ok := taskChangePaths(ctx, location, root, request, facts.KeyName, "scope diff")
		facts.ChangeRead = ok
		facts.Ranked = ok && cfg.RiskOf(paths) == gateslot.RiskLow
	}
	narrowed, line := gatecore.NarrowDiffScope(facts)
	if narrowed {
		printLine(request.stderr, line)
	}
	return narrowed
}

// taskChangePaths returns the paths of the task's change, from the merge base with the parent branch to the working tree.
// Untracked files are included.
// It reports false for a worktree with no parent branch and for a diff that cannot be read, which is logged at Warn.
// The warning names rankKey, the key the change is ranked under, and kept, the scope the gate key keeps.
func taskChangePaths(ctx context.Context, location *lymcwd.Location, root string, request testRequest, rankKey, kept string) ([]string, bool) {
	base, ok, err := parentMergeBase(location)
	if err != nil {
		logger.Warn("gate test: could not read the merge base with the parent branch to rank the change under "+rankKey+"; the key keeps "+kept, "gate", request.gate, "cause", err)
		return nil, false
	}
	if !ok {
		return nil, false
	}
	paths, err := impactset.ChangedPaths(ctx, root, base)
	if err != nil {
		logger.Warn("gate test: could not read the changed files to rank them under "+rankKey+"; the key keeps "+kept, "gate", request.gate, "base", base, "cause", err)
		return nil, false
	}
	return paths, true
}

// cardDependents returns module's packages and every package of that module whose build or tests reach one of them.
// A test outside the cards' packages that asserts on what a card changes then runs in the same call.
// When the module's packages cannot be listed it returns the cards' packages alone.
// It then names the narrowing and its cause in the log and on stderr.
func cardDependents(ctx context.Context, root string, module planparser.ModulePackages, stderr io.Writer) []string {
	dependents, err := impactset.DependentPackages(ctx, resolveRunDir(root, module.Dir), module.Packages)
	if err != nil {
		logger.Warn("gate test: could not list the packages that depend on the cards' packages; the card scope holds the cards' packages alone", "module", module.Dir, "cause", err)
		printLine(stderr, fmt.Sprintf("gate test: the card scope holds the cards' packages alone: cannot list the packages that depend on them in %s: %v", module.Dir, err))
		return module.Packages
	}
	return dependents
}

// ownPackageTiers returns the kept listed tiers of a batch key call that run the cards' packages alone, ascending.
// They are the tiers above tier0 that do not cover tier0, so tier0 alone runs the packages that depend on the cards.
// The slower tests of the dependent packages are left to the runs over the whole tree.
// Those happen once per plan, not once per batch.
// A tier that runs whole is not narrowed:
// a `carry: false` tier, every tier of a --no-carry call, and one whose command takes no targets.
// A call of any other key returns none.
func ownPackageTiers(cfg gateslot.Config, request testRequest) []int {
	return gatecore.OwnPackageTiers(request.gate == gateslot.BatchGateKey, request.noCarry, tierFacts(cfg, keptTiers(cfg, request)))
}

// listedPackages returns, per tier number, the guard module's packages in which the listed runs of sc run its tests.
// A kept listed tier and the edited tier of sc each run their own tests and those of every tier they cover.
// They run them over their share of sc.
// The packages are module-relative directories.
func listedPackages(cfg gateslot.Config, request testRequest, sc scope) map[int]map[string]bool {
	var runs []gatecore.ListedRun
	for _, number := range slices.Concat(keptTiers(cfg, request), sc.editedTiers) {
		run := gatecore.ListedRun{Number: number, Modules: coreModules(sc.forTier(number).modules)}
		if tier, err := cfg.Tier(number); err == nil {
			run.Covers = tier.Covers
		}
		runs = append(runs, run)
	}
	return gatecore.ListedPackages(sc.guardDir, runs)
}

// existingDirs returns the worktree-relative directories of the packages of modules that exist under root.
// A card may name a package it has yet to create, which is left out.
func existingDirs(root string, modules []moduleTargets) []string {
	var dirs []string
	for _, module := range modules {
		for _, target := range module.targets {
			dir := path.Join(module.dir, strings.TrimPrefix(target, "./"))
			if info, err := os.Stat(filepath.Join(root, filepath.FromSlash(dir))); err == nil && info.IsDir() {
				dirs = append(dirs, dir)
			}
		}
	}
	return dirs
}

// watchedSkip returns the sorted names of the `//lym:watch` tests in dirs that no path of changed concerns.
// A watch scan error is returned as the refusal.
func watchedSkip(root string, dirs, changed []string) ([]string, error) {
	watched, err := impactset.FindWatchedTests(root, dirs)
	if err != nil {
		return nil, errors.New(guardScanRefusal(root, err))
	}
	return skipNames(impactset.UnwatchedTests(watched, changed)), nil
}

// withMainPackages returns modules with mains, the main packages of the module at dir, added to that module's targets.
// A package the cards already name is not added twice, and a module the cards leave out joins the list last.
func withMainPackages(modules []moduleTargets, dir string, mains []string) []moduleTargets {
	if len(mains) == 0 {
		return modules
	}
	index := slices.IndexFunc(modules, func(module moduleTargets) bool { return path.Clean(module.dir) == dir })
	if index < 0 {
		return append(modules, moduleTargets{dir: dir, targets: mains})
	}
	for _, pkg := range mains {
		if !slices.Contains(modules[index].targets, pkg) {
			modules[index].targets = append(modules[index].targets, pkg)
		}
	}
	return modules
}

// noneScope returns the computed or --base scope under the none scoper for a hub with gate.inert_paths:
// the tiers of a base group whose diff is inert-only get the empty share, and every other tier runs whole.
// A call with no inert-only group is the whole scope, and no scope of this scoper plans a guard step.
// A diff that cannot be read leaves its group whole, since allInertSince then reports false.
func noneScope(ctx context.Context, cfg gateslot.Config, location *lymcwd.Location, root string, request testRequest, form string, green *greenRun) scope {
	groups, wholeTiers := diffBaseGroups(cfg, location, root, request, form, green)
	verdicts := make([]gatecore.BaseVerdict, len(groups))
	for i, group := range groups {
		verdicts[i] = gatecore.BaseVerdict{Base: group.Base, Tiers: group.Tiers, InertOnly: allInertSince(ctx, cfg, root, group.Base)}
	}
	result := gatecore.NoneScopeShares(verdicts, wholeTiers)
	printLines(request.stderr, result.Lines)
	if !result.Narrowed {
		return scope{form: form, whole: true}
	}
	return scope{form: form, tiers: scopeShares(result.Shares)}
}

// allScope returns the scope of an --all call, which is whole.
// A --gate key of scope all gets the empty scope instead when every changed file is inert.
// The diff is taken from the merge base with the parent branch.
// A change of inert files alone then runs no tier at any gate key.
// A worktree with no parent branch, a merge base that cannot be read and an explicit --all stay whole.
func allScope(ctx context.Context, cfg gateslot.Config, location *lymcwd.Location, root string, request testRequest) scope {
	facts := gatecore.AllScopeFacts{Gate: request.gate, InertConfigured: len(cfg.InertPaths) > 0}
	if gatecore.AllScopeChecksDiff(facts.Gate, facts.InertConfigured) {
		base, ok, err := parentMergeBase(location)
		switch {
		case err != nil:
			facts.ParentError = err.Error()
		case ok:
			facts.ParentKnown, facts.Base = true, base
			facts.AllInert = allInertSince(ctx, cfg, root, base)
		}
	}
	decision := gatecore.DecideAllScope(facts)
	if decision.Line != "" {
		printLine(request.stderr, decision.Line)
	}
	if decision.Empty {
		return scope{form: scopeAll}
	}
	return scope{form: scopeAll, whole: true}
}

// tier0BaseScope returns the scope of a --gate key of scope all under --tier0-base.
// Under the go scoper tier0 runs the impacted set of the diff from the revision to the working tree,
// and every other listed tier runs whole.
// The guard step then runs the tier0 guard tests outside that set.
// tier0's share is empty when that diff is inert-only.
// A derivation that falls back runs every tier whole, naming the reason on request.stderr.
// So does a call whose kept tiers hold no tier0, and a hub under another scoper.
// A guard or watch scan error refuses with its file, line and way forward.
func tier0BaseScope(ctx context.Context, cfg gateslot.Config, root string, request testRequest) (scope, error) {
	whole := scope{form: scopeAll, whole: true}
	numbers := keptTiers(cfg, request)
	if !gatecore.Tier0BaseApplies(scopeKindOf(cfg).narrowsAllForm, numbers) {
		return whole, nil
	}
	tier0, err := cfg.Tier(0)
	if err != nil {
		return scope{}, fmt.Errorf("gate test: %w", err)
	}
	base := request.tier0Base
	facts := gatecore.Tier0BaseFacts{Base: base, KeptTiers: numbers, Inert: allInertSince(ctx, cfg, root, base)}
	if !facts.Inert {
		targets, err := impactset.DeriveTargets(ctx, root, base)
		if err != nil {
			if impactset.IsGuardScanError(err) {
				return scope{}, errors.New(guardScanRefusal(root, err))
			}
			return scope{}, fmt.Errorf("gate test: cannot derive the impacted set of the diff from %s: %w; way forward: re-run the same command", base, err)
		}
		facts.Derived = coreDerivation(targets, nil)
	}
	result := gatecore.Tier0BaseShares(facts)
	printLines(request.stderr, result.Lines)
	if result.Whole {
		return whole, nil
	}
	// The tiers that run whole leave the guard tests outside tier0's set to the module scan.
	return scope{form: scopeBase, tiers: scopeShares(result.Shares), guardStep: true, guardDir: tier0.Dir}, nil
}

// narrowDiffOnlyTiers returns sc with narrower shares for the kept gate.tiers.<tier>.diff_only tiers it runs whole.
// That share is the scoper's share of the diff from the merge base with the parent branch:
// the impacted Go packages, or the test projects and classes or the test files the change reaches.
// Such a tier's tests cost too much to run over the whole tree, so a --gate call runs them only where its change reaches.
// On the finalize key, a change ranked low under gate.risk narrows every tier the call runs whole in the same way.
// That holds whether or not the tier sets gate.tiers.<tier>.diff_only.
// On every key, one ranked high narrows none.
// Each case says so on request.stderr.
// A scope it narrows takes form base.
// Under the go scoper it plans a guard step, which takes the guard tests the narrowed share leaves out.
// A call without --gate, a --no-carry call, a hub under the none scoper and a scope that runs nothing return sc as it is.
// A tier whose command takes no targets runs whole and is not narrowed.
// A worktree with no parent branch, an unreadable merge base and a share that falls back leave the tiers whole.
// Each of those cases prints its reason on request.stderr.
// A guard or watch scan error refuses with its file, line and way forward.
func narrowDiffOnlyTiers(ctx context.Context, cfg gateslot.Config, location *lymcwd.Location, root string, request testRequest, sc scope) (scope, error) {
	kind := scopeKindOf(cfg)
	var kept []gatecore.DiffOnlyTier
	for _, number := range keptTiers(cfg, request) {
		if tier, err := cfg.Tier(number); err == nil {
			kept = append(kept, gatecore.DiffOnlyTier{
				Number: number, DiffOnly: tier.DiffOnly, HoldsTargets: gateslot.HoldsTargets(tier.Command), RunsWhole: sc.forTier(number).whole,
			})
		}
	}
	narrowable := gatecore.NarrowableTiers(request.gate != "", request.noCarry, kind.narrowsAllForm || kind.diffShare != nil, kept)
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
	if kind.diffShare != nil {
		return narrowTiersByDir(ctx, cfg, root, request, sc, kind, base, numbers)
	}
	targets, err := impactset.DeriveTargets(ctx, root, base)
	if err != nil {
		if impactset.IsGuardScanError(err) {
			return scope{}, errors.New(guardScanRefusal(root, err))
		}
		return scope{}, fmt.Errorf("gate test: cannot derive the impacted set of the diff from %s: %w; way forward: re-run the same command", base, err)
	}
	result := gatecore.DiffOnlyShare(base, numbers, coreDerivation(targets, nil))
	printLines(request.stderr, result.Lines)
	if result.Whole {
		return sc, nil
	}
	share := scopeShare(result.Share)
	if sc.guardDir == "" {
		tier0, err := cfg.Tier(0)
		if err != nil {
			return scope{}, fmt.Errorf("gate test: %w", err)
		}
		sc.guardDir = tier0.Dir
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

// narrowTiersByDir returns sc with the tiers numbers narrowed to kind's share of the diff from base.
// It derives that share once per tier directory.
// A share that selects no test runs a tier not at all, bar the shared build of a gate.tiers.<tier>.shared_build tier.
// Under a kind whose change reaching several test projects counts as a shared-type change, such a share is whole.
// Each tier keeps of a dotnet share only the classes its test filter may select.
// A share that falls back leaves its tiers whole and prints the reason on request.stderr;
// sc takes form base once some share narrows.
// A derive error, a cancelled ctx, is returned.
func narrowTiersByDir(ctx context.Context, cfg gateslot.Config, root string, request testRequest, sc scope, kind scopeKind, base string, numbers []int) (scope, error) {
	tiers := maps.Clone(sc.tiers)
	if tiers == nil {
		tiers = map[int]tierScope{}
	}
	narrowed := false
	for _, group := range groupByDir(cfg, numbers) {
		derived, err := kind.diffShare(ctx, cfg, root, group.dir, base)
		if err != nil {
			return scope{}, fmt.Errorf("gate test: cannot derive the scope of the diff from %s: %w; way forward: re-run the same command", base, err)
		}
		printLine(request.stderr, fmt.Sprintf("gate test: diff scope from %s for %s", base, tierNames(group.tiers)))
		if kind.wholeAcrossProjects && len(derived.share.modules) > 1 {
			derived = sharedTypeShare(derived.share.modules)
		}
		assignShare(tiers, group, derived, request)
		for _, number := range group.tiers {
			tier, _ := cfg.Tier(number)
			share := shareUnderTierFilter(number, tier, request, tiers[number])
			// The run planning runs a tier without a shared build whole over a share that selects no test,
			// so such a tier takes the empty share, which runs nothing.
			if share.noTests && !tier.SharedBuild {
				share = tierScope{}
			}
			tiers[number] = share
		}
		narrowed = narrowed || !derived.share.whole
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
	paths, ok := taskChangePaths(ctx, location, root, request, gateslot.RiskKeyName(), "its diff_only tiers as they are")
	if ok {
		level := cfg.RiskOf(paths)
		risk.High = level == gateslot.RiskHigh
		risk.Low = level == gateslot.RiskLow && request.gate == gateslot.FinalizeGateKey
	}
	return risk
}

// allInertSince reports whether every changed file matches the hub's gate.inert_paths.
// The changed files are those that differ between base and the working tree, untracked files included.
// A hub with no gate.inert_paths, an empty diff and a diff that cannot be read report false.
// A diff that cannot be read is logged at Warn, and the scope stays as it is.
func allInertSince(ctx context.Context, cfg gateslot.Config, root, base string) bool {
	if len(cfg.InertPaths) == 0 {
		return false
	}
	paths, err := impactset.ChangedPaths(ctx, root, base)
	if err != nil {
		logger.Warn("gate test: could not read the changed files to check them against "+keyName(inertPathsKey)+"; the scope stays as it is", "base", base, "cause", err)
		return false
	}
	return cfg.AllInert(paths)
}

// diffBaseGroups groups the tiers the request lists by the base their diff starts from.
// Groups keep the order in which each base first appears.
// The second result holds the tiers with no base, which run whole.
// A --base call gives every tier its one base.
// Under the computed form, a tier's base is the newest ancestor of HEAD that the green record holds whole-green for it.
// Only an entry that held back no test the request runs counts for this.
// With no such ancestor, the base is the merge base with the parent branch.
// A dirty worktree holds no green record, so every tier takes the merge base.
// A call of Finalize's gate key takes no green-ancestor base, which is a pass of another tree.
func diffBaseGroups(cfg gateslot.Config, location *lymcwd.Location, root string, request testRequest, form string, green *greenRun) (groups []gatecore.BaseGroup, wholeTiers []int) {
	numbers := keptTiers(cfg, request)
	facts := gatecore.BaseFacts{Tiers: make([]gatecore.TierBase, len(numbers))}
	for i, number := range numbers {
		facts.Tiers[i].Number = number
	}
	if form == scopeBase {
		facts.ExplicitBase = request.base
		return gatecore.GroupTiersByBase(facts)
	}

	isAncestor := func(commit, of string) bool {
		held, err := gitrepo.New(root).IsAncestor(commit, of)
		return err == nil && held
	}
	// The parent merge base is read only when a tier has no green ancestor or the call lists no tier.
	needParent := len(numbers) == 0
	for i, number := range numbers {
		if tier, err := cfg.Tier(number); err == nil && green != nil && !green.exactTreeOnly {
			if entry, ok := green.record.newestWholeAncestor(green.fingerprint(tier), moduleKey(root, tier.Dir), request.held, false, isAncestor); ok {
				facts.Tiers[i].Green = entry.Commit
			}
		}
		needParent = needParent || facts.Tiers[i].Green == ""
	}
	if needParent {
		parent, ok, err := parentMergeBase(location)
		if err != nil {
			printLine(request.stderr, fmt.Sprintf("gate test: the computed scope falls back to whole: cannot read the merge base with the parent branch: %v", err))
			ok = false
		}
		facts.Parent, facts.ParentKnown = parent, ok
	}
	return gatecore.GroupTiersByBase(facts)
}

// keptTiers returns the tiers the request lists that no other listed tier covers, in ascending order.
// It writes nothing to stderr.
func keptTiers(cfg gateslot.Config, request testRequest) []int {
	silent := request
	silent.stderr = nil
	listed := listedTiers(cfg, silent)
	declared := make(map[int]gateslot.Tier, len(listed))
	for _, number := range listed {
		if tier, err := cfg.Tier(number); err == nil {
			declared[number] = tier
		}
	}
	return dropCovered(listed, declared, silent)
}

// tierNames returns the names of the tiers numbers, joined by commas.
func tierNames(numbers []int) string {
	names := make([]string, len(numbers))
	for i, number := range numbers {
		names[i] = tierName(number)
	}
	return strings.Join(names, ", ")
}

// skipNames returns the test names of unwatched, sorted and without repeats.
func skipNames(unwatched map[string][]string) []string {
	var names []string
	for _, dirNames := range unwatched {
		names = append(names, dirNames...)
	}
	sort.Strings(names)
	return slices.Compact(names)
}

// cardChanges returns the worktree-relative paths that differ from the parent branch's merge base.
// The comparison is against the working tree.
// It reports false when the worktree has no parent branch or the diff cannot be read.
// Every watched test of the scope then runs.
func cardChanges(ctx context.Context, location *lymcwd.Location, root string) ([]string, bool) {
	base, ok, err := parentMergeBase(location)
	if err != nil {
		logger.Warn("gate test: could not read the merge base with the parent branch; every watched test of the card scope runs", "cause", err)
		return nil, false
	}
	if !ok {
		return nil, false
	}
	paths, err := impactset.ChangedPaths(ctx, root, base)
	if err != nil {
		logger.Warn("gate test: could not read the files changed since the merge base; every watched test of the card scope runs", "base", base, "cause", err)
		return nil, false
	}
	return paths, true
}

// moduleRelative returns the paths of changed that lie under the module at dir, made relative to it.
// changed and the result are slash-separated, and dir resolves against root.
func moduleRelative(root, dir string, changed []string) []string {
	prefix := moduleKey(root, dir)
	if prefix == "." {
		return changed
	}
	relative := []string{}
	for _, changedPath := range changed {
		if rest, ok := strings.CutPrefix(changedPath, prefix+"/"); ok {
			relative = append(relative, rest)
		}
	}
	return relative
}

// cardPackages returns the Go packages of the named cards per module, read from the plan at the worktree's anchor.
func cardPackages(location *lymcwd.Location, root string, ids []string) ([]planparser.ModulePackages, error) {
	plan, cards, err := readCards(location, ids)
	if err != nil {
		return nil, err
	}
	return planparser.CardPackages(plan, cards, root), nil
}

// readCards reads the plan at the worktree's anchor and returns it with the named cards, in the order of ids.
// An id is a card's number, or its number and slug as `N-slug`, with leading zeros ignored.
// An unknown id is refused naming the plan's ids,
// and a worktree with no plan is refused naming --all and explicit targets.
func readCards(location *lymcwd.Location, ids []string) (*planparser.Plan, []planparser.Card, error) {
	planDir := planparser.PlanDir(location.AnchorPath())
	if _, err := os.Stat(planparser.PlanOverview(location.AnchorPath())); errors.Is(err, fs.ErrNotExist) {
		return nil, nil, fmt.Errorf("gate test: --card needs the plan at %s, which this worktree does not hold; way forward: run the call from the task worktree that holds the plan, or use --all or explicit targets, then re-run the same command", planDir)
	}
	plan, err := planparser.ParsePlan(planDir)
	if err != nil {
		return nil, nil, fmt.Errorf("gate test: cannot read the plan at %s: %w; way forward: fix the plan, or use --all or explicit targets, then re-run the same command", planDir, err)
	}
	var cards []planparser.Card
	for _, id := range ids {
		index := slices.IndexFunc(plan.Cards, func(card planparser.Card) bool { return cardMatches(card, id) })
		if index < 0 {
			known := make([]string, len(plan.Cards))
			for i, card := range plan.Cards {
				known[i] = card.ID()
			}
			return nil, nil, errors.New(gatecore.UnknownCardRefusal(id, known))
		}
		cards = append(cards, plan.Cards[index])
	}
	return plan, cards, nil
}

// cardMatches reports whether id names card: its number alone, or its number and slug as `N-slug`, leading zeros ignored.
func cardMatches(card planparser.Card, id string) bool {
	return gatecore.CardMatches(card.Number, card.Slug, id)
}

// parentMergeBase returns the merge base of HEAD with the parent branch the pair's fabric origin record names.
// A worktree with no origin record or no parent branch, such as the prime on main, reports false.
func parentMergeBase(location *lymcwd.Location) (string, bool, error) {
	origin, found, err := fabricengine.ReadOrigin(location)
	if err != nil {
		return "", false, err
	}
	if !found || origin.ParentBranch == "" {
		logger.Info("gate test: no parent branch to diff from", "worktree", location.WorktreePath())
		return "", false, nil
	}
	fabric, err := fabricengine.Open(location)
	if err != nil {
		return "", false, err
	}
	base, err := fabric.MergeBase(origin.ParentBranch)
	if err != nil {
		return "", false, fmt.Errorf("merge base with %s: %w", origin.ParentBranch, err)
	}
	return base, true, nil
}
