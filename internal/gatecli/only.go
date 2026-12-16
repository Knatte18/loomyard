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
// That module is the -C directory of explicit targets, else tier0's dir.
// A call without --gate, a call under a scoper without Go's extras and a directory with no go.mod hold nothing back.
// Neither does a call whose words after `--` carry a filter flag.
// A marker naming a key the config does not hold refuses the call, as does a marker the scan rejects.
// A module whose packages cannot be listed holds nothing back, naming why on stderr, so the tiers report the break;
// a key of scope marked, which would then run nothing, is refused instead.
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
	only, err := impactset.ModuleOnlyTests(ctx, moduleDir)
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
	request.marked, request.held = partition.Marked, partition.Held
	return request, nil
}

// markedScope returns the scope of a key whose scope is gateslot.ScopeMarked: no listed tier runs a package,
// and the guard step runs the tests marked for the key, each under its file's tier.
// Explicit targets narrow those tests to the packages the targets name.
// A narrowed call names on request.stderr the tests it keeps and the targets that name no package holding one.
// It also says there that a `-run` among the words after `--` is replaced.
// The key's listed tiers limit only the marked tests of a manual tier:
// every other marked test runs whatever the key lists, so a hub never sets them to reach a higher tier.
// It refuses a marked test of a manual tier that the key neither lists nor covers through a listed tier.
// It also refuses a module with no test marked for the key, and targets that name no package holding one.
// A scoper without Go's extras is refused, since the scan is Go's.
func markedScope(cfg gateslot.Config, request testRequest) (scope, error) {
	if refusal := gatecore.MarkedScoperRefusal(cfg.GoExtras(), request.gate, keyName(scoperKey), cfg.Scoper); refusal != "" {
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
// A nil guards stays nil, so a scope that has not scanned still reads as unscanned.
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
