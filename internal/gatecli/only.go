// only.go reads the `//lym:only` tests of a `--gate` call.
// These are the tests the call's key holds back, and the tests a marked scope runs.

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
	"strings"

	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/logger"
)

// scopeMarked labels the scope of a key whose scope is gateslot.ScopeMarked.
const scopeMarked = "marked"

// withOnlyTests returns request with held and marked filled from the `//lym:only` tests of the module the call scans.
// That module is the -C directory of the explicit targets, else the tier 0 directory.
// A call without a gate and a directory with no go.mod hold nothing back.
// Nor does a call in a hub none of whose languages takes Go's extras.
// Neither does a call whose test arguments carry a filter flag.
// A test that shares its name with one the call runs in another package is not held back either, and a line says so.
// ctx bounds the package listing.
func withOnlyTests(ctx context.Context, cfg gateslot.Config, request testRequest) (testRequest, error) {
	if request.gate == "" || !cfg.GoExtras() {
		return request, nil
	}
	dir, err := guardScanDir(cfg, request, scope{})
	if err != nil {
		return request, err
	}
	moduleDir := resolveRunDir(request.root, dir)
	if _, err := os.Stat(filepath.Join(moduleDir, "go.mod")); err != nil {
		return request, nil
	}
	only, packageDirs, err := impactset.ModuleOnlyTests(ctx, moduleDir)
	if err != nil {
		if impactset.IsGuardScanError(err) || isMarkedCall(cfg, request) {
			return request, errors.New(guardScanRefusal(moduleDir, err))
		}
		logger.Warn("gate test: could not list the //lym:only tests; no test is held back", "module", moduleDir, "cause", err)
		printLine(request.stderr, fmt.Sprintf("gate test: cannot list the //lym:only tests of %s, so --gate %q holds no test back: %v", moduleDir, request.gate, err))
		return request, nil
	}
	facts := gatecore.OnlyFacts{
		Gate: request.gate, GateKeys: slices.Collect(maps.Keys(cfg.Gates)), GatesKey: keyName(gatesKey),
		// A call with a filter of its own holds no test back, in the listed runs and the guard step alike.
		CallerFilters: slices.ContainsFunc(request.args, isFilterFlag),
	}
	for _, packageDir := range slices.Sorted(maps.Keys(only)) {
		pkg := gatecore.OnlyPackage{Dir: packageDir}
		for _, test := range only[packageDir] {
			pkg.Tests = append(pkg.Tests, gatecore.OnlyTest{Name: test.Name, Tier: test.Tier, Keys: test.Keys})
		}
		facts.Packages = append(facts.Packages, pkg)
	}
	partition := gatecore.PartitionOnlyTests(facts)
	if partition.Refusal != "" {
		return request, errors.New(partition.Refusal)
	}
	skippable, err := skippableHeld(ctx, cfg, request.root, moduleDir, packageDirs, partition.Held)
	if err != nil {
		return request, errors.New(guardScanRefusal(moduleDir, err))
	}
	request.marked, request.held = partition.Marked, skipNames(skippable)
	shared := slices.DeleteFunc(skipNames(partition.Held), func(name string) bool { return slices.Contains(request.held, name) })
	if len(shared) > 0 {
		printLine(request.stderr, fmt.Sprintf("gate test: --gate %q holds back no test named %s, since another package of the hub declares a test of that name that is not held back and a skip goes by name alone;"+
			" way forward: give the test marked //lym:only a name of its own", request.gate, strings.Join(shared, " or ")))
	}
	return request, nil
}

// skippableHeld returns held without the names a skip by name alone would take from a test the call has to run.
// Such a test lies in the module at moduleDir or in any other module the hub's Go tiers run in.
// held and packageDirs name package directories relative to moduleDir.
// The result names them relative to root.
// Another module whose packages cannot be listed is passed over, which is logged at Warn.
func skippableHeld(ctx context.Context, cfg gateslot.Config, root, moduleDir string, packageDirs []string, held map[string][]string) (map[string][]string, error) {
	if len(held) == 0 {
		return nil, nil
	}
	var dirs []string
	leftOut := map[string][]string{}
	own := moduleKey(root, moduleDir)
	for _, dir := range packageDirs {
		dirs = append(dirs, path.Join(own, dir))
	}
	for dir, names := range held {
		leftOut[path.Join(own, dir)] = names
	}
	for _, other := range goTierModuleDirs(cfg, root) {
		key := moduleKey(root, other)
		if key == own {
			continue
		}
		if _, err := os.Stat(filepath.Join(other, "go.mod")); err != nil {
			continue
		}
		listed, err := impactset.PackageDirs(ctx, other)
		if err != nil {
			logger.Warn("gate test: could not list the packages of a module; a test of it may be skipped by a held name", "module", other, "cause", err)
			continue
		}
		for _, dir := range listed {
			dirs = append(dirs, path.Join(key, dir))
		}
	}
	return impactset.SkippableByName(root, dirs, leftOut)
}

// goTierModuleDirs returns the directories of the modules that the hub's tiers of Go's extras run in.
// They are sorted, and each is listed once.
func goTierModuleDirs(cfg gateslot.Config, root string) []string {
	nested, _ := nestedModuleDirs(cfg, root, io.Discard)
	var dirs []string
	for _, number := range cfg.TierNumbers() {
		tier := cfg.Tiers[tierName(number)]
		if !cfg.TakesGoExtras(tier) {
			continue
		}
		dirs = append(dirs, resolveRunDir(root, tier.Dir))
		for _, module := range nested[tier.Dir] {
			dirs = append(dirs, filepath.Join(root, filepath.FromSlash(module)))
		}
	}
	slices.Sort(dirs)
	return slices.Compact(dirs)
}

// markedScope returns the scope of a key whose scope is marked: no listed tier runs a package,
// and the tests marked for the key run, each under its file's tier.
// Explicit targets narrow those tests to the packages the targets name.
// A narrowed call names on stderr the tests it keeps and the targets that name no package holding one.
// It also says there that a `-run` among the test arguments is replaced.
// The key's listed tiers limit only the marked tests of a manual tier:
// every other marked test runs whatever the key lists, so a hub never sets them to reach a higher tier.
func markedScope(cfg gateslot.Config, request testRequest) (scope, error) {
	if refusal := gatecore.MarkedLanguageRefusal(cfg.GoExtras(), request.gate, gateslot.LanguagesKeyName(), languageNames(cfg)); refusal != "" {
		return scope{}, configRefusal("%s", refusal)
	}
	dir, err := guardScanDir(cfg, request, scope{})
	if err != nil {
		return scope{}, err
	}
	moduleDir := resolveRunDir(request.root, dir)
	typed := request.targets
	request.targets = request.targetsIn(moduleDir)
	if !slices.Equal(typed, request.targets) {
		printLine(request.stderr, rerootedLine("the marked scope", dir, typed, request.targets))
	}
	_, statErr := os.Stat(filepath.Join(moduleDir, "go.mod"))
	gateTiers := cfg.Gates[request.gate].Tiers
	tiers := map[int]gatecore.MarkedTier{}
	// A manual tier runs only when named, such as one that spends tokens, so a marker alone never starts it.
	for _, number := range slices.Concat(gateTiers, slices.Collect(maps.Keys(request.marked))) {
		tier := cfg.Tiers[tierName(number)]
		tiers[number] = gatecore.MarkedTier{Covers: tier.Covers, Manual: tier.Manual}
	}
	slashTargets := make([]string, len(request.targets))
	for i, target := range request.targets {
		slashTargets[i] = filepath.ToSlash(target)
	}
	outcome := gatecore.PlanMarkedScope(gatecore.MarkedFacts{
		Gate: request.gate, ModuleDir: moduleDir, GoModPresent: statErr == nil, Marked: request.marked,
		SlashTargets: slashTargets, TargetsText: renderTargetList(request.targets, " ", "targets"),
		GateTiers: gateTiers, Tiers: tiers, Tier0DirKey: tierKeyName(tierName(0), tierDirLeaf),
		GateKeyPath: keyName(gatesKey + "." + request.gate),
	})
	if refusal := outcome.Refusal; refusal.Text != "" {
		if refusal.Config {
			return scope{}, configRefusal("%s", refusal.Text)
		}
		return scope{}, errors.New(refusal.Text)
	}
	request.marked = outcome.Marked
	if len(request.targets) > 0 {
		printLine(request.stderr, narrowedLine(request))
	}
	return scope{form: scopeMarked, guardStep: true, guardDir: dir, guards: request.marked}, nil
}

// narrowedLine returns the line of a marked scope that explicit targets narrowed to request.marked.
// It names the tests kept, the targets that name no package holding one and a replaced `-run` of the caller.
func narrowedLine(request testRequest) string {
	slashTargets := make([]string, len(request.targets))
	for i, target := range request.targets {
		slashTargets[i] = filepath.ToSlash(target)
	}
	kept := gatecore.SummarizeNarrowed(request.marked, slashTargets)
	line := fmt.Sprintf("gate test: --gate %q has scope %s, so these targets narrow it to %s", request.gate, gateslot.ScopeMarked, strings.Join(kept.Names, ", "))
	if len(kept.Unmatched) > 0 {
		unmatched := make([]string, len(kept.Unmatched))
		for i, index := range kept.Unmatched {
			unmatched[i] = request.targets[index]
		}
		line += fmt.Sprintf("; no package that %s names holds a test marked //lym:only %s", renderTargetList(unmatched, " ", "targets"), request.gate)
	}
	if slices.ContainsFunc(request.args, func(arg string) bool { return testFlagName(arg) == "run" }) {
		line += "; the guard step's -run over those names replaces the caller's -run; way forward for any other test: " + gatecore.OneTestCall
	}
	return line
}

// withoutHeld returns guards with the held test names removed, dropping a directory or tier left with none.
// A nil guards stays nil, since nil marks a scope that has not been scanned.
func withoutHeld(guards map[int]map[string][]string, held []string) map[int]map[string][]string {
	if guards == nil || len(held) == 0 {
		return guards
	}
	kept := map[int]map[string][]string{}
	for number, byDir := range guards {
		for dir, names := range byDir {
			rest := slices.DeleteFunc(slices.Clone(names), func(name string) bool { return slices.Contains(held, name) })
			if len(rest) == 0 {
				continue
			}
			if kept[number] == nil {
				kept[number] = map[string][]string{}
			}
			kept[number][dir] = rest
		}
	}
	return kept
}

// printHeldLine names on stderr the held tests a tier run skips, since the //lym:only markers do not name the call's key.
func printHeldLine(stderr io.Writer, number int, gate string, held []string) {
	printLine(stderr, fmt.Sprintf("gate test: %s skips %s, since their //lym:only markers do not name --gate %q", tierName(number), strings.Join(held, ", "), gate))
}
