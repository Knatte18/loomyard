// guards_test.go covers which guard tests a call's guard step takes and which packages its listed runs cover.
// It also covers the refusal texts of a failed guard scan and an unknown card.

package gatecore_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRunTiers(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	declared := []gatecore.TierFacts{{Number: 0}, {Number: 1, Covers: []int{0}}, {Number: 2, Covers: []int{0, 1}}}
	tests := []struct {
		name    string
		numbers []int
		want    []int
	}{
		{"ATierThatCoversNoneRunsItsOwnTests", []int{0}, []int{0}},
		{"ATierRunsItsOwnTestsThenThoseItCovers", []int{1}, []int{1, 0}},
		{"EachTierAddsItsCoveredTiersAfterAllTheNumbers", []int{1, 2}, []int{1, 2, 0, 0, 1}},
		{"AnUndeclaredTierCoversNothing", []int{5}, []int{5}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := gatecore.RunTiers(declared, tt.numbers); !cmp.Equal(got, tt.want) {
				t.Errorf("RunTiers(%v) = %v; want %v", tt.numbers, got, tt.want)
			}
		})
	}
}

func TestSkippedInside(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	inside := map[string][]gatecore.GuardTest{
		"a": {{Name: "TestZero", Tier: 0}, {Name: "TestOne", Tier: 1}},
		"b": {{Name: "TestZeroToo", Tier: 0}},
	}
	tests := []struct {
		name string
		run  []int
		want map[string][]gatecore.GuardTest
	}{
		{"TestsOfTheRunTiersAreNotLeftOut", []int{0, 1}, map[string][]gatecore.GuardTest{}},
		{
			"ATestOfATierTheRunsSkipIsLeftOutPerDirectory", []int{0},
			map[string][]gatecore.GuardTest{"a": {{Name: "TestOne", Tier: 1}}},
		},
		{
			"EveryTestIsLeftOutWhenNoTierRuns", nil,
			map[string][]gatecore.GuardTest{
				"a": {{Name: "TestZero", Tier: 0}, {Name: "TestOne", Tier: 1}}, "b": {{Name: "TestZeroToo", Tier: 0}},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(tt.want, gatecore.SkippedInside(tt.run, inside)); diff != "" {
				t.Errorf("SkippedInside() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestOwnPackageTiers(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	kept := []gatecore.TierFacts{
		{Number: 0, HoldsTargets: true},
		{Number: 1, HoldsTargets: true},
		{Number: 2, HoldsTargets: true, Covers: []int{0}},
		{Number: 3, HoldsTargets: true, NoCarry: true},
		{Number: 4},
		{Number: 5, HoldsTargets: true, Covers: []int{1}},
	}
	fromTier1 := []gatecore.TierFacts{
		{Number: 1, HoldsTargets: true},
		{Number: 2, HoldsTargets: true},
		{Number: 3, HoldsTargets: true, Covers: []int{1}},
	}
	tests := []struct {
		name           string
		batchKey       bool
		noCarryCall    bool
		dependentsTier int
		kept           []gatecore.TierFacts
		want           []int
	}{
		{"TheBatchKeyNarrowsTheTiersAboveTier0ThatDoNotCoverIt", true, false, 0, kept, []int{1, 5}},
		{"TheDependentsTierAndATierCoveringItStayWide", true, false, 1, fromTier1, []int{2}},
		{"AnyOtherKeyNarrowsNone", false, false, 0, kept, nil},
		{"ANoCarryCallRunsEveryTierWhole", true, true, 0, kept, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := gatecore.OwnPackageTiers(tt.batchKey, tt.noCarryCall, tt.dependentsTier, tt.kept)
			if diff := cmp.Diff(tt.want, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("OwnPackageTiers() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestListedPackages(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	lib := []gatecore.ModuleTargets{{Dir: ".", Targets: []string{"./lib", "./user/"}}, {Dir: "nested", Targets: []string{"."}}}
	tests := []struct {
		name     string
		guardDir string
		runs     []gatecore.ListedRun
		want     map[int]map[string]bool
	}{
		{
			name:     "ARunCoversItsOwnTierAndEveryTierItCoversInTheGuardModulesPackages",
			guardDir: ".",
			runs:     []gatecore.ListedRun{{Number: 1, Covers: []int{0}, Modules: lib}},
			want: map[int]map[string]bool{
				0: {"lib": true, "user": true},
				1: {"lib": true, "user": true},
			},
		},
		{
			name:     "AModuleOtherThanTheGuardModuleAddsNothing",
			guardDir: "nested",
			runs:     []gatecore.ListedRun{{Number: 0, Modules: lib}},
			want:     map[int]map[string]bool{0: {".": true}},
		},
		{
			name:     "TheGuardDirectoryMatchesAfterCleaning",
			guardDir: "./nested/",
			runs:     []gatecore.ListedRun{{Number: 0, Modules: []gatecore.ModuleTargets{{Dir: "nested", Targets: []string{"./n"}}}}},
			want:     map[int]map[string]bool{0: {"n": true}},
		},
		{
			name:     "RunsAddTheirPackagesUnderTheSameTier",
			guardDir: ".",
			runs: []gatecore.ListedRun{
				{Number: 0, Modules: []gatecore.ModuleTargets{{Dir: ".", Targets: []string{"./a"}}}},
				{Number: 1, Covers: []int{0}, Modules: []gatecore.ModuleTargets{{Dir: ".", Targets: []string{"./b"}}}},
			},
			want: map[int]map[string]bool{0: {"a": true, "b": true}, 1: {"b": true}},
		},
		{name: "NoRunCoversNothing", guardDir: ".", want: map[int]map[string]bool{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(tt.want, gatecore.ListedPackages(tt.guardDir, tt.runs)); diff != "" {
				t.Errorf("ListedPackages() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestGuardsLeftOut(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	all := map[string][]gatecore.GuardTest{
		"lib":  {{Name: "TestLib", Tier: 0}},
		"user": {{Name: "TestUser", Tier: 0}, {Name: "TestUserOne", Tier: 1}},
	}
	listed := map[int]map[string]bool{0: {"lib": true}}
	tests := []struct {
		name       string
		guardTiers []int
		listed     map[int]map[string]bool
		want       map[string][]gatecore.GuardTest
	}{
		{
			name:   "AGuardTestInAListedRunsPackageIsCoveredAndTheRestAreLeftOut",
			listed: listed,
			want:   map[string][]gatecore.GuardTest{"user": {{Name: "TestUser", Tier: 0}, {Name: "TestUserOne", Tier: 1}}},
		},
		{
			name:   "ANilGuardTierListKeepsEveryTier",
			listed: map[int]map[string]bool{0: {"lib": true, "user": true}},
			want:   map[string][]gatecore.GuardTest{"user": {{Name: "TestUserOne", Tier: 1}}},
		},
		{
			name:       "AGuardTestOfATierOutsideTheGuardTiersIsDropped",
			guardTiers: []int{0},
			listed:     listed,
			want:       map[string][]gatecore.GuardTest{"user": {{Name: "TestUser", Tier: 0}}},
		},
		{
			name: "AWholeScopeLeavesEveryGuardTestOut",
			want: map[string][]gatecore.GuardTest{
				"lib": {{Name: "TestLib", Tier: 0}}, "user": {{Name: "TestUser", Tier: 0}, {Name: "TestUserOne", Tier: 1}},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(tt.want, gatecore.GuardsLeftOut(tt.guardTiers, tt.listed, all)); diff != "" {
				t.Errorf("GuardsLeftOut() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestGuardsByTier(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name   string
		guards map[string][]gatecore.GuardTest
		want   map[int]map[string][]string
	}{
		{
			"TestsAreGroupedByTierThenDirectory",
			map[string][]gatecore.GuardTest{
				"a": {{Name: "TestA", Tier: 0}, {Name: "TestB", Tier: 1}},
				"b": {{Name: "TestC", Tier: 0}},
			},
			map[int]map[string][]string{0: {"a": {"TestA"}, "b": {"TestC"}}, 1: {"a": {"TestB"}}},
		},
		{"NoGuardIsAScannedEmptyGroup", nil, map[int]map[string][]string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(tt.want, gatecore.GuardsByTier(tt.guards)); diff != "" {
				t.Errorf("GuardsByTier() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestGuardScanRefusal(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		facts gatecore.ScanFacts
		want  string
	}{
		{
			name:  "AFailureOutsideATestFileNamesTheModule",
			facts: gatecore.ScanFacts{Kind: gatecore.ScanFailed, Message: "go list failed", ModuleDir: "/mod"},
			want: "gate test: the guard step cannot list the packages of /mod: go list failed; " +
				`way forward: make the directory readable or fix the module until "go list ./..." succeeds there, ` +
				"then re-run the same command",
		},
		{
			name:  "AMarkerFailureNamesTheFileAndLineAndKeepsItsOwnWayForward",
			facts: gatecore.ScanFacts{Kind: gatecore.ScanMarker, File: "other/o_test.go", Line: 3, Message: "impactset: misplaced"},
			want: "gate test: the guard step cannot use the marker at other/o_test.go:3: impactset: misplaced; " +
				"then re-run the same command",
		},
		{
			name:  "AGuardMarkerInATierAboveTier1NamesTheFileAndLine",
			facts: gatecore.ScanFacts{Kind: gatecore.ScanWrongTier, File: "a/a_test.go", Line: 7},
			want: "gate test: the guard step found a //lym:guard marker at a/a_test.go:7 in a file of a tier above tier1; " +
				"way forward: move the marked test into a tier0 or tier1 file, then re-run the same command",
		},
		{
			name:  "AFileThatDoesNotParseNamesTheFileAloneWhenTheParserReportsNoLine",
			facts: gatecore.ScanFacts{Kind: gatecore.ScanUnparsed, File: "a/bad_test.go", Message: "expected declaration"},
			want: "gate test: the guard step cannot parse a/bad_test.go: expected declaration; " +
				"way forward: make the file readable or fix it until it parses, then re-run the same command",
		},
		{
			name:  "AFileThatDoesNotParseNamesTheLineTheParserReports",
			facts: gatecore.ScanFacts{Kind: gatecore.ScanUnparsed, File: "a/bad_test.go", Line: 4, Message: "expected declaration"},
			want: "gate test: the guard step cannot parse a/bad_test.go:4: expected declaration; " +
				"way forward: make the file readable or fix it until it parses, then re-run the same command",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := gatecore.GuardScanRefusal(tt.facts); got != tt.want {
				t.Errorf("GuardScanRefusal(%+v) = %q; want %q", tt.facts, got, tt.want)
			}
		})
	}
}

func TestCardMatches(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		id   string
		want bool
	}{
		{"TheNumberAloneNamesTheCard", "7", true},
		{"LeadingZerosAreIgnored", "007", true},
		{"TheNumberAndSlugNameTheCard", "7-span", true},
		{"AWrongSlugNamesNone", "7-other", false},
		{"AnotherNumberNamesNone", "8", false},
		{"ANonNumberNamesNone", "span", false},
		{"AnEmptyIDNamesNone", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := gatecore.CardMatches(7, "span", tt.id); got != tt.want {
				t.Errorf("CardMatches(7, span, %q) = %v; want %v", tt.id, got, tt.want)
			}
		})
	}
}

func TestUnknownCardRefusal(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	got := gatecore.UnknownCardRefusal("9", []string{"1-span", "2-edge"})
	want := `gate test: --card "9" names no card of the plan; way forward: pass one of 1-span, 2-edge, then re-run the same command`
	if got != want {
		t.Errorf("UnknownCardRefusal() = %q; want %q", got, want)
	}
}
