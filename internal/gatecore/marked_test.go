// marked_test.go covers which tests a --gate key holds back or runs from the `//lym:only` markers.
// It also covers when a call of a key of scope marked is refused or narrowed by its targets.

package gatecore_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestPartitionOnlyTests(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	packages := []gatecore.OnlyPackage{
		{Dir: "heldpkg", Tests: []gatecore.OnlyTest{
			{Name: "TestHeld", Tier: 0, Keys: []string{"upkeep"}},
			{Name: "TestLandingGuard", Tier: 0, Keys: []string{"finalize"}},
			{Name: "TestHeldTierOne", Tier: 1, Keys: []string{"upkeep"}},
		}},
		{Dir: "samename", Tests: []gatecore.OnlyTest{{Name: "TestHeld", Tier: 0, Keys: []string{"finalize"}}}},
		{Dir: "nested", Tests: []gatecore.OnlyTest{{Name: "TestBoth", Tier: 0, Keys: []string{"finalize", "upkeep"}}}},
	}
	tests := []struct {
		name string
		gate string
		args bool
		pkgs []gatecore.OnlyPackage
		keys []string
		want gatecore.OnlyPartition
	}{
		{
			name: "AKeyRunsTheTestsItsMarkerNamesAndHoldsBackTheRestPerPackage",
			gate: "upkeep", pkgs: packages, keys: []string{"upkeep", "finalize"},
			want: gatecore.OnlyPartition{
				Held: map[string][]string{"heldpkg": {"TestLandingGuard"}, "samename": {"TestHeld"}},
				Marked: map[int]map[string][]string{
					0: {"heldpkg": {"TestHeld"}, "nested": {"TestBoth"}},
					1: {"heldpkg": {"TestHeldTierOne"}},
				},
			},
		},
		{
			name: "AMarkerNamingTwoKeysIsMarkedForEach",
			gate: "finalize", pkgs: packages[2:], keys: []string{"upkeep", "finalize"},
			want: gatecore.OnlyPartition{Marked: map[int]map[string][]string{0: {"nested": {"TestBoth"}}}},
		},
		{
			name: "AFilterOfTheCallersOwnHoldsNothingBack",
			gate: "finalize", args: true, pkgs: packages[:1], keys: []string{"upkeep", "finalize"},
			want: gatecore.OnlyPartition{Marked: map[int]map[string][]string{0: {"heldpkg": {"TestLandingGuard"}}}},
		},
		{
			name: "NoMarkedTestGivesAnEmptyMarkedMap",
			gate: "upkeep", keys: []string{"upkeep"},
			want: gatecore.OnlyPartition{Marked: map[int]map[string][]string{}},
		},
		{
			name: "AMarkerNamingAKeyTheConfigDoesNotHoldRefusesTheCall",
			gate: "finalize", pkgs: []gatecore.OnlyPackage{{Dir: "heldpkg", Tests: []gatecore.OnlyTest{{Name: "TestHeld", Keys: []string{"nosuch"}}}}},
			keys: []string{"finalize"},
			want: gatecore.OnlyPartition{
				Marked: map[int]map[string][]string{},
				Refusal: `gate test: the //lym:only marker of TestHeld in heldpkg names the gate key "nosuch", ` +
					"which gate.gates does not hold; way forward: name a key gate.gates holds in the marker, then re-run the same command",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			facts := gatecore.OnlyFacts{Gate: tt.gate, GateKeys: tt.keys, GatesKey: "gate.gates", Packages: tt.pkgs, CallerFilters: tt.args}
			if diff := cmp.Diff(tt.want, gatecore.PartitionOnlyTests(facts), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("PartitionOnlyTests() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestMarkedLanguageRefusal(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		goExtras bool
		want     string
	}{
		{"AHubWithGoExtrasIsNotRefused", true, ""},
		{
			"AHubWithoutGoExtrasIsRefused", false,
			`--gate "upkeep" has scope marked, which needs a tier of the go row to find the //lym:only tests, but no tier is of that row and the hub's languages in gate.languages are "dotnet, python"; ` +
				"set the key's scope to diff or all, or list go in gate.languages and set gate.tiers.<tier>.scoper to go on a tier of Go tests",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := gatecore.MarkedLanguageRefusal(tt.goExtras, "upkeep", "gate.languages", "dotnet, python"); got != tt.want {
				t.Errorf("MarkedLanguageRefusal() = %q; want %q", got, tt.want)
			}
		})
	}
}

func TestPlanMarkedScope(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	marked := map[int]map[string][]string{
		0: {"heldpkg": {"TestHeld"}, "deep/inner": {"TestInner"}, "nested": {"TestNested"}},
		1: {"heldpkg": {"TestHeldTierOne"}},
	}
	heldOnly := map[int]map[string][]string{0: {"heldpkg": {"TestHeld"}}, 1: {"heldpkg": {"TestHeldTierOne"}}}
	manualOne := map[int]gatecore.MarkedTier{0: {}, 1: {Manual: true}, 6: {Covers: []int{1}}}
	const targetsNone = `gate test: --gate "upkeep" has scope marked and would run no test: ` +
		"no package that ./lib names in the module at /mod holds a test marked //lym:only upkeep; " +
		"way forward: name as targets the packages that hold such a test, " +
		"or drop the targets to run all of them, then re-run the same command; " +
		"a target names a package only by its path relative to the module, " +
		"such as ./internal/x or ./internal/x/..., so name the package that way; " +
		"a test not marked for the key runs through lym gate test --tier <its tier> <its package> -- -run '^<its name>$', " +
		"which holds no test back"
	tests := []struct {
		name        string
		change      func(*gatecore.MarkedFacts)
		want        map[int]map[string][]string
		wantRefusal gatecore.MarkedRefusal
	}{
		{"AKeyWithNoTargetsRunsEveryMarkedTest", func(*gatecore.MarkedFacts) {}, marked, gatecore.MarkedRefusal{}},
		{
			"ATargetNamingADirectoryKeepsItsTestsOfEveryTier",
			func(f *gatecore.MarkedFacts) { f.SlashTargets = []string{"./heldpkg"} }, heldOnly, gatecore.MarkedRefusal{},
		},
		{
			"ATrailingSlashNamesTheDirectory",
			func(f *gatecore.MarkedFacts) { f.SlashTargets = []string{"./heldpkg/"} }, heldOnly, gatecore.MarkedRefusal{},
		},
		{
			"ADirectoryPatternNamesTheDirectory",
			func(f *gatecore.MarkedFacts) { f.SlashTargets = []string{"./heldpkg/..."} }, heldOnly, gatecore.MarkedRefusal{},
		},
		{
			"APatternNamesEveryDirectoryBelow",
			func(f *gatecore.MarkedFacts) { f.SlashTargets = []string{"./deep/..."} },
			map[int]map[string][]string{0: {"deep/inner": {"TestInner"}}}, gatecore.MarkedRefusal{},
		},
		{
			"TheRootPatternNamesEveryPackage",
			func(f *gatecore.MarkedFacts) { f.SlashTargets = []string{"./..."} }, marked, gatecore.MarkedRefusal{},
		},
		{
			"ALaterTargetMatchesWhenTheFirstDoesNot",
			func(f *gatecore.MarkedFacts) { f.SlashTargets = []string{"./lib", "./nested"} },
			map[int]map[string][]string{0: {"nested": {"TestNested"}}}, gatecore.MarkedRefusal{},
		},
		{
			"DotNamesTheModuleRootAloneSoTheCallIsRefused",
			func(f *gatecore.MarkedFacts) { f.SlashTargets = []string{"."} }, nil,
			gatecore.MarkedRefusal{Text: targetsNone},
		},
		{
			"ANamePrefixingTheDirectoryNamesNoneSoTheCallIsRefused",
			func(f *gatecore.MarkedFacts) { f.SlashTargets = []string{"./held/..."} }, nil,
			gatecore.MarkedRefusal{Text: targetsNone},
		},
		{
			"APathWithoutDotSlashNamesNoneSoTheCallIsRefused",
			func(f *gatecore.MarkedFacts) { f.SlashTargets = []string{"heldpkg"} }, nil,
			gatecore.MarkedRefusal{Text: targetsNone},
		},
		{
			"AnImportPathNamesNoneSoTheCallIsRefused",
			func(f *gatecore.MarkedFacts) { f.SlashTargets = []string{"example.com/scopes/heldpkg"} }, nil,
			gatecore.MarkedRefusal{Text: targetsNone},
		},
		{
			"AModuleWithNoGoModIsRefusedAsAConfigFault",
			func(f *gatecore.MarkedFacts) { f.Marked, f.GoModPresent = nil, false }, nil,
			gatecore.MarkedRefusal{Config: true, Text: `--gate "upkeep" has scope marked and would run no test, ` +
				"since /mod holds no go.mod to scan for marked tests; set gate.tiers.tier0.dir to the module that holds them"},
		},
		{
			"AModuleWithNoMarkedTestIsRefused",
			func(f *gatecore.MarkedFacts) { f.Marked = nil }, nil,
			gatecore.MarkedRefusal{Text: `gate test: --gate "upkeep" has scope marked and would run no test: ` +
				"no test of the module at /mod is marked //lym:only upkeep; " +
				"way forward: mark a test of the module `//lym:only upkeep`, then re-run the same command"},
		},
		{
			"AMarkedTestOfAManualTierTheKeyDoesNotListIsRefusedAsAConfigFault",
			func(f *gatecore.MarkedFacts) { f.Tiers = manualOne }, nil,
			gatecore.MarkedRefusal{Config: true, Text: `--gate "upkeep" marks TestHeldTierOne in tier1, ` +
				"which is manual and runs only when the key lists it or a tier that covers it; list tier1 in gate.gates.upkeep"},
		},
		{
			"AManualTierTheKeyListsRunsItsMarkedTests",
			func(f *gatecore.MarkedFacts) { f.Tiers, f.GateTiers = manualOne, []int{0, 1} }, marked, gatecore.MarkedRefusal{},
		},
		{
			"AManualTierACoveringListedTierCoversRunsItsMarkedTests",
			func(f *gatecore.MarkedFacts) { f.Tiers, f.GateTiers = manualOne, []int{6} }, marked, gatecore.MarkedRefusal{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			facts := gatecore.MarkedFacts{
				Gate: "upkeep", ModuleDir: "/mod", GoModPresent: true, Marked: marked, TargetsText: "./lib",
				GateTiers: []int{0}, Tiers: map[int]gatecore.MarkedTier{0: {}, 1: {}},
				Tier0DirKey: "gate.tiers.tier0.dir", GateKeyPath: "gate.gates.upkeep",
			}
			tt.change(&facts)
			got := gatecore.PlanMarkedScope(facts)
			if diff := cmp.Diff(tt.want, got.Marked, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("PlanMarkedScope() marked mismatch (-want +got):\n%s", diff)
			}
			if got.Refusal != tt.wantRefusal {
				t.Errorf("PlanMarkedScope() refusal = %+v; want %+v", got.Refusal, tt.wantRefusal)
			}
		})
	}
}

func TestSummarizeNarrowed(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	marked := map[int]map[string][]string{0: {"heldpkg": {"TestHeld"}}, 1: {"heldpkg": {"TestHeld", "TestHeldTierOne"}}}
	tests := []struct {
		name    string
		targets []string
		want    gatecore.NarrowedMarked
	}{
		{"EveryTargetMatching", []string{"./heldpkg"}, gatecore.NarrowedMarked{Names: []string{"TestHeld", "TestHeldTierOne"}}},
		{
			"ATargetNamingNoPackageIsUnmatchedByIndex", []string{"./heldpkg", "./lib", "heldpkg"},
			gatecore.NarrowedMarked{Names: []string{"TestHeld", "TestHeldTierOne"}, Unmatched: []int{1, 2}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(tt.want, gatecore.SummarizeNarrowed(marked, tt.targets)); diff != "" {
				t.Errorf("SummarizeNarrowed() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
