// scope.go computes the scope of one `lym gate test` call.
// It names the targets each listed tier runs over, and the guard tests the guard step runs.
// This holds for the computed, --base and --card forms.

package gatecli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/Knatte18/loomyard/internal/dotnetimpact"
	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/planparser"
)

// The scope forms beside the explicit-targets and --all forms.
const (
	scopeComputed = "computed"
	scopeBase     = "base"
	scopeCard     = "card"
	// scopeGuardsOnly runs no command of a listed tier, so the guard step alone runs tests.
	scopeGuardsOnly = "guards-only"
)

// moduleTargets holds the targets one module runs in a narrower scope.
// They are its Go package arguments, or what a derivation that selects tests names.
// That is the test project of a dotnet share, the test files of a python share, or the crates of a rust share.
type moduleTargets struct {
	// dir is the module directory relative to the worktree root, "." for the root module.
	dir string
	// targets are relative to dir: package arguments, a dotnet share's one project path, or a python share's test files.
	// A rust share's targets are cargo's `--package=<name>@<version>` words.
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
	// unselected are the changed files that select no test the tier runs, as worktree-relative paths in order.
	// A derivation that does not tell them leaves it nil.
	unselected []string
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
	// unselected are the changed files that select no test the tier runs; set from the tier's share.
	unselected []string
	// tiers holds the share of each listed tier of a diff scope, which derives one impacted set per base.
	// A tier it does not name takes whole and modules.
	tiers map[int]tierScope
	// guardStep means the scope plans a guard step:
	// a computed, --base or --card scope of Go tiers, or a --gate key of scope all that narrows a tier.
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
	// importers are the packages per module that the change can break and no listed run holds:
	// those whose build or tests import the change's packages. A vet run compiles them with their tests.
	importers []moduleTargets
	// recordings maps each guard module's package directory to its tests that replay a recording.
	// The guard step runs them beside the guard tests.
	recordings map[string][]gatecore.GuardTest
	// editedTiers holds tier1 when a --card scope or a --gate key of scope own runs it beside its listed tiers.
	// It runs over its share in tiers.
	// That holds when no listed tier is or covers tier1.
	// A package of the scope must also hold tier1 tests where the change edits a test file.
	editedTiers []int
	// skip names the `//lym:watch` tests of modules that the scope's changed files leave alone, sorted.
	// Each listed tier's run skips them.
	skip []string
	// changed holds the worktree-relative paths a --card scope's changes are read as, when changesRead is set.
	// A --gate key of scope own reads them too, for its edited tier and its unrun changed tests.
	// It does so whatever its scope narrowed to.
	// Its modules then hold the packages of the changed test files alone.
	// A --guards-only scope reads them for its guard scan alone.
	// The guard scan drops the watched guard tests they leave alone.
	changed     []string
	changesRead bool
	// seamChanged holds the worktree-relative paths of the change behind one of these:
	// a computed or --base scope, or a --guards call over explicit targets.
	// The guard scan reads them for the seam tests they concern, and for nothing else.
	seamChanged []string
	// nested maps a tier's dir to the worktree-relative directories of the modules nested in its module.
	// A whole run of the tier and an explicit target reach those modules.
	nested map[string][]string
	// unrunNested maps a tier's dir to the worktree-relative directories of the modules nested in its module.
	// It holds them when the scoper runs none of them, so a run that reaches one names it on stderr.
	unrunNested map[string][]string
	// noCodeTiers are the tiers of whose language the repository holds no code to test.
	noCodeTiers []int
	// otherLanguageTiers are the tiers that explicit targets do not concern, by the language each tests.
	// The plan leaves them out.
	otherLanguageTiers []int
	// noCode is set from the tier's share: such a tier runs nothing when its command takes targets.
	noCode bool
	// packagelessDirs maps a tier number to the run directories where its whole run matches no package.
	// The tier runs no `./...` command in them.
	packagelessDirs map[int][]string
}

// forTier returns s with the narrowing of tier number in place of its own.
func (s scope) forTier(number int) scope {
	s.noCode = slices.Contains(s.noCodeTiers, number)
	if share, ok := s.tiers[number]; ok {
		s.whole, s.modules, s.noTests, s.unselected, s.skip = share.whole, share.modules, share.noTests, share.unselected, share.skip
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

// coreGuards returns guards as gatecore.GuardTest values.
func coreGuards(guards map[string][]impactset.GuardTest) map[string][]gatecore.GuardTest {
	converted := make(map[string][]gatecore.GuardTest, len(guards))
	for dir, tests := range guards {
		for _, test := range tests {
			converted[dir] = append(converted[dir], gatecore.GuardTest(test))
		}
	}
	return converted
}

// coreModules returns modules as gatecore.ModuleTargets values.
func coreModules(modules []moduleTargets) []gatecore.ModuleTargets {
	converted := make([]gatecore.ModuleTargets, len(modules))
	for i, module := range modules {
		converted[i] = gatecore.ModuleTargets{Dir: module.dir, Targets: module.targets}
	}
	return converted
}

// coreDerivation returns targets as a gatecore.Derivation.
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
// Explicit targets take no computation, and an explicit --all stays whole.
// A --gate key of scope all, run without --diff, takes only the check for a change of inert files alone.
// Under --tier0-base it then narrows tier0 by the diff from that revision.
// Such a key also narrows to the change the tiers that set gate.tiers.<tier>.diff_only or that gate.risk moves.
// Under such a key each language of the hub narrows its own tiers through its own row,
// and a source file of another language that a tier's row cannot place runs that row's narrowed tiers whole.
// Otherwise the form is --card when a card is named, --base when a base is given, and the computed form otherwise.
// The computed form takes its base per listed tier.
// A computed tier's base is the newest ancestor of HEAD that green holds whole-green for the tier.
// Failing that, it is the merge base of HEAD with the parent branch the pair's fabric origin record names.
// A tier with neither runs whole.
// A call of Finalize's gate key takes no green-ancestor base.
// green is nil for a dirty worktree, which takes the merge base.
// A --card call must name ids that the worktree's plan holds, checked before any slot is taken,
// unless the scoper runs --card as the diff scope.
// Each language of the hub narrows its own tiers through its own scoper, and the scope joins their shares.
// For the tiers of one language, each changed file counts by the first of these rules that fits it:
// an inert file counts for no tier, and a file gate.tiers.<tier>.input_paths names runs that tier whole.
// A file the scoper places narrows the tiers, and a source file of another language of the hub is passed over.
// So is a file in the folder of another tier that nothing in the tier's own folder names.
// Any other file runs the tiers whole.
// Under --card the go row's tiers run the packages that hold the cards' targets instead,
// so a target in a directory with no Go source gives them none.
// A tier that names no scoper, but whose counter is of another row than the hub's one language, takes no targets.
// It runs whole.
// Under the none scoper each of the three forms is whole, except for a tier for which no changed file counts.
// Such a tier gets the empty share, which plans no guard step.
// Under the dotnet scoper they run the test projects and classes a change reaches,
// and under a scoper that narrows by import closure, the test files it reaches.
// Under the rust scoper they are the crates of a Cargo workspace a change reaches.
// Under the go scoper a computed or --base scope is the impacted set of the diff from its base.
// Under a --gate key of scope own the set is the changed packages alone, and request.stderr says so.
// Each package whose tests name a changed embedded file's variable joins it.
// The guard step then takes the guard tests of the packages that depend on them.
// Such a key also runs tier1 over the packages where the change edits a test file, as a --card scope does.
// It reads the change's files from the parent merge base as a --card scope does.
// That holds whether the derivation narrowed, widened to whole or took explicit targets.
// A --guards call over explicit targets reads none.
// So the call names the changed tests it leaves unrun; explicit targets run no tier1 beside them.
// A change touching a gate.risk.high_paths pattern's path widens a key of scope own to the dependents.
// A change whose every file a gate.risk.low_paths pattern matches narrows a key of scope diff.
// That key then runs the changed packages alone, with each package whose tests name a changed embedded file's variable.
// Each derivation is named on request.stderr.
// A base group whose diff holds no file that counts gets the empty share.
// No inert file counts there, and no file of another language outside every Go module.
// Such a group leaves the guard tests to the module scan, as a whole tier does.
// A set that cannot be narrowed falls back to whole, naming the reason on request.stderr.
// A --card scope is the cards' packages per module.
// Under the card key it holds them alone at every tier.
// Its guard step takes only the guard tests of the tiers its listed runs are or cover.
// It takes every guard test when request.guards asks for them, and says so on request.stderr.
// Otherwise it holds every package of that module whose build or tests reach one of them too.
// With request.mainPackages it also holds every package main of tier0's module, listed once.
// Under the batch key, the lowest declared Go tier runs the packages that depend on the cards.
// Each listed tier above it that does not cover it runs the cards' packages alone.
// A tier that runs whole is not narrowed.
// That narrower set holds the main packages when asked, and request.stderr names the narrowed tiers.
// It adds the declared tiers whose build tag brings a file into one of those packages.
// It also runs tier1 over the packages that hold tier1 tests where the change edits a test file.
// A narrowed share, and a --card scope, skip the `//lym:watch` tests of their packages that no changed file concerns.
// A --card scope reads its changed files as the diff from the merge base with the parent branch.
// With no parent branch or an unreadable diff it skips none.
// A narrowed share's guard step also takes each guard test inside its set whose tier no tier of its base is or covers.
// A --gate key of scope marked gets the scope of its marked tests instead, with explicit targets too,
// and a hub none of whose languages takes Go's extras refuses it.
// A --guards-only call gets the empty scope with a guard step, whatever scope its key has.
// A --guards call over explicit targets widens them to the packages the task's change reaches.
// A scope that runs the change's packages alone names their importers, which a vet run compiles:
// a --card scope under the card key, a key of scope own, and a key a low-risk change narrows.
// Under a --gate key of scope card, diff or own, every computed, --base and --card scope then gives
// each tier that sets gate.tiers.<tier>.watch_paths the share those paths give it.
// ctx bounds the derivation, so a stalled `go list` is killed when it ends.
func computeScope(ctx context.Context, cfg gateslot.Config, location *lymcwd.Location, root string, request testRequest, green *greenRun) (scope, error) {
	request = withGateScope(cfg, request)
	if isMarkedCall(cfg, request) {
		return markedScope(cfg, request)
	}
	switch {
	case request.guardsOnly:
		return guardsOnlyScope(ctx, cfg, location, root, request)
	case len(request.targets) > 0:
		if request.tier0Base != "" {
			printLine(request.stderr, fmt.Sprintf("gate test: explicit targets replace the scope of --gate %s, so --%s narrows nothing", request.gate, gateslot.Tier0BaseFlag))
		}
		if request.guards {
			return targetsReach(ctx, cfg.ExtrasView(), location, root, request)
		}
		return withChangedTests(ctx, cfg.ExtrasView(), location, root, request, scope{form: scopeTargets}), nil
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
	if len(request.cards) > 0 {
		form = scopeCard
	}
	sc, err := deriveTierShares(ctx, scopeCall{cfg: cfg, location: location, root: root, request: request, form: form, green: green})
	if err != nil {
		return scope{}, err
	}
	return withWatchPathTiers(ctx, cfg, location, root, request, sc), nil
}

// guardsOnlyScope returns the scope of a --guards-only call, under which no listed tier runs a command.
// Its guard step takes every guard test of the module bar the watched ones that the task's change leaves alone.
// It takes the seam tests the change concerns too.
// In a hub none of whose languages takes Go's extras there is no guard step, so the call runs no test.
func guardsOnlyScope(ctx context.Context, cfg gateslot.Config, location *lymcwd.Location, root string, request testRequest) (scope, error) {
	if request.tier0Base != "" {
		printLine(request.stderr, fmt.Sprintf("gate test: --%s runs no listed tier, so --%s narrows nothing", gateslot.GuardsOnlyFlag, gateslot.Tier0BaseFlag))
	}
	sc := scope{form: scopeGuardsOnly}
	if !cfg.GoExtras() {
		return sc, nil
	}
	guardDir, err := guardScanDir(cfg, request, sc)
	if err != nil {
		return scope{}, err
	}
	sc.guardStep, sc.guardDir = true, guardDir
	sc.changed, sc.changesRead = cardChanges(ctx, location, root)
	return sc, nil
}

// goPackagesScope returns the computed, --base or --card scope over the Go packages a change reaches.
// It holds for the kept tiers of cfg's own language.
// cardModules hold a --card call's cards' packages per module, and are nil for the other forms.
func goPackagesScope(ctx context.Context, cfg gateslot.Config, location *lymcwd.Location, root string, request testRequest, form string, green *greenRun, cardModules []planparser.ModulePackages) (scope, error) {
	moduleTier, err := hubModuleTier(cfg)
	if err != nil {
		return scope{}, err
	}
	if form == scopeCard {
		// The main packages are listed first, so a refused call names no narrowed scope.
		mainsDir := moduleKey(root, moduleTier.Dir)
		var mains []string
		if request.mainPackages {
			if mains, err = impactset.ModuleMainPackages(ctx, resolveRunDir(root, moduleTier.Dir)); err != nil {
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
		sc := scope{form: form, modules: modules, guardStep: true, guardDir: moduleTier.Dir, tagTiers: tagTiers(cfg, root, modules)}
		if ownOnly {
			sc.importers = importersOf(ctx, root, own, request.stderr)
			guardsRun := "every guard test"
			if !request.guards {
				sc.guardTiers = slices.Compact(slices.Sorted(slices.Values(runTiers(cfg, hubKeptTiers(cfg, request)))))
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

	groups, wholeTiers, bases := diffBaseGroups(ctx, cfg, location, root, request, form, green, hubKeptTiers(cfg, request))
	// A group may be whole or inert, so the seam tests are selected from every base's diff, not from a derivation.
	seamChanged, err := changedPathsSince(ctx, root, bases)
	if err != nil {
		return scope{}, err
	}
	derive := impactset.DeriveTargets
	ownScope := isOwnCall(cfg, request) && !highRiskChange(ctx, cfg, location, root, request)
	changedOnly := ownScope || lowRiskChange(ctx, cfg, location, root, request)
	if changedOnly {
		derive = impactset.DeriveChangedTargets
	}
	var changed []moduleTargets
	ownLinePending := true
	outcomes := make([]gatecore.GroupOutcome, 0, len(groups))
	for _, group := range splitByCount(ctx, cfg, root, groups, request.stderr) {
		facts := gatecore.GroupFacts{Base: group.Base, Tiers: group.Tiers, Gate: request.gate, OwnScope: ownScope, OwnLinePending: ownLinePending}
		if group.nothingCounts {
			facts.InertOnly = true
		} else {
			targets, err := derive(ctx, root, group.Base, pathRules(cfg, root))
			if err != nil {
				if impactset.IsGuardScanError(err) {
					return scope{}, errors.New(guardScanRefusal(root, err))
				}
				return scope{}, fmt.Errorf("gate test: cannot derive the scope of the diff from %s: %w; way forward: re-run the same command", group.Base, err)
			}
			facts.Derived = coreDerivation(targets, coreGuards(skippedInside(cfg, group.Tiers, targets.InsideGuards)))
			if changedOnly && !targets.Whole {
				changed = append(changed, changedModules(targets.Modules)...)
			}
		}
		outcome := gatecore.FoldGroup(facts)
		printLines(request.stderr, outcome.Lines)
		ownLinePending = ownLinePending && !outcome.OwnLinePrinted
		outcomes = append(outcomes, outcome)
	}
	fold := gatecore.FoldGoScope(moduleTier.Dir, outcomes, wholeTiers)
	sc := scope{form: form, whole: true, guardStep: true, guardDir: fold.GuardDir}
	if !fold.Whole {
		sc = scope{form: form, tiers: scopeShares(fold.Shares), guardStep: true, guardDir: fold.GuardDir, guards: fold.Guards}
		if changedOnly {
			sc.importers = importersOf(ctx, root, changed, request.stderr)
		}
	}
	sc.seamChanged = seamChanged
	// A key of scope own reads the change from the parent merge base whatever the derivation narrowed to,
	// so a changed test of a tier the key does not list runs through the edited tier or is named as unrun.
	// Every listed tier runs its own share, so the modules reach only the edited tier.
	sc = withChangedTests(ctx, cfg, location, root, request, sc)
	return withEditedTiers(cfg, request, root, sc), nil
}

// mergedModules returns modules with each module directory once.
// Each holds the targets of all its entries, once each and sorted.
func mergedModules(modules []moduleTargets) []moduleTargets {
	targets := map[string][]string{}
	var dirs []string
	for _, module := range modules {
		if _, seen := targets[module.dir]; !seen {
			dirs = append(dirs, module.dir)
		}
		targets[module.dir] = append(targets[module.dir], module.targets...)
	}
	merged := make([]moduleTargets, len(dirs))
	for i, dir := range dirs {
		merged[i] = moduleTargets{dir: dir, targets: slices.Compact(slices.Sorted(slices.Values(targets[dir])))}
	}
	return merged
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
		paths, ok := taskChangePaths(ctx, location, root, request, facts.KeyName, "keeps scope own")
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
// Such a change narrows that key to the changed packages and those whose tests name a changed embedded file's variable.
// A line on request.stderr says so.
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
		paths, ok := taskChangePaths(ctx, location, root, request, facts.KeyName, "keeps scope diff")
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
// The warning names key, the config key the change is matched against, and outcome, what the gate key does without it.
func taskChangePaths(ctx context.Context, location *lymcwd.Location, root string, request testRequest, key, outcome string) ([]string, bool) {
	base, ok, err := parentMergeBase(location)
	if err != nil {
		logger.Warn("gate test: could not read the merge base with the parent branch to match the change against "+key+"; the key "+outcome, "gate", request.gate, "cause", err)
		return nil, false
	}
	if !ok {
		return nil, false
	}
	paths, err := impactset.ChangedPaths(ctx, root, base)
	if err != nil {
		logger.Warn("gate test: could not read the changed files to match them against "+key+"; the key "+outcome, "gate", request.gate, "base", base, "cause", err)
		return nil, false
	}
	return paths, true
}

// ownPackageTiers returns the kept listed tiers of a batch key call that run the cards' packages alone, ascending.
// The lowest declared tier of cfg's own language runs the packages that depend on the cards.
// The result holds the tiers above it that do not cover it.
// The slower tests of the dependent packages are left to the runs over the whole tree.
// Those happen once per plan, not once per batch.
// A tier that runs whole is not narrowed:
// a `carry: false` tier, every tier of a --no-carry call, and one whose command takes no targets.
// A tier of another language is left out.
// A call of any other key returns none.
func ownPackageTiers(cfg gateslot.Config, request testRequest) []int {
	dependentsTier := 0
	if ofHub := hubTiersAmong(cfg, cfg.TierNumbers()); len(ofHub) > 0 {
		dependentsTier = ofHub[0]
	}
	return gatecore.OwnPackageTiers(request.gate == gateslot.BatchGateKey, request.noCarry, dependentsTier, tierFacts(cfg, hubKeptTiers(cfg, request)))
}

// listedPackages returns, per tier number, the guard module's packages in which the listed runs of sc run its tests.
// A kept listed tier and the edited tier of sc each run their own tests and those of every tier they cover.
// They run them over their share of sc.
// The packages are module-relative directories.
func listedPackages(cfg gateslot.Config, request testRequest, sc scope) map[int]map[string]bool {
	var runs []gatecore.ListedRun
	for _, number := range slices.Concat(hubKeptTiers(cfg, request), sc.editedTiers) {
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
// A name that any other test in dirs shares is left out, so a run of dirs may skip the tests by name.
func watchedSkip(root string, dirs, changed []string) ([]string, error) {
	watched, err := impactset.FindWatchedTests(root, dirs)
	if err != nil {
		return nil, errors.New(guardScanRefusal(root, err))
	}
	skippable, err := impactset.SkippableByName(root, dirs, impactset.UnwatchedTests(watched, changed))
	return skipNames(skippable), err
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
// It narrows only when tier0 is of the go row, whatever other languages the hub has.
// Then tier0 runs the impacted set of the diff from the revision to the working tree,
// and every other listed tier runs whole.
// The guard step then runs the tier0 guard tests outside that set.
// tier0's share is empty when every file of that diff is inert.
// A source file of another language of the hub that no Go package holds counts, so it runs tier0 whole.
// A derivation that falls back runs every tier whole, naming the reason on request.stderr.
// So does a diff that changes a declared further input of tier0.
// So do a call whose kept tiers hold no tier0 and a tier0 of another row.
func tier0BaseScope(ctx context.Context, cfg gateslot.Config, root string, request testRequest) (scope, error) {
	whole := scope{form: scopeAll, whole: true}
	numbers := keptTiers(cfg, request)
	own := cfg.ViewOf(cfg.LanguageOf(cfg.Tiers[tierName(0)]).Name)
	if !gatecore.Tier0BaseApplies(scopeKindOf(own).narrowsAllForm, hubKeptTiers(own, request)) {
		return whole, nil
	}
	tier0, err := cfg.Tier(0)
	if err != nil {
		return scope{}, fmt.Errorf("gate test: %w", err)
	}
	base := request.tier0Base
	if len(inputTiers(ctx, cfg, root, base, []int{0}, request.stderr)) > 0 {
		return whole, nil
	}
	facts := gatecore.Tier0BaseFacts{Base: base, KeptTiers: numbers, Inert: allInertSince(ctx, cfg, root, base)}
	if !facts.Inert {
		targets, err := impactset.DeriveTargets(ctx, root, base, scopeAllPathRules(cfg, root))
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
