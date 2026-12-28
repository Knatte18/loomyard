// scope_test.go covers how a diff scope groups the listed tiers by base and which share each tier runs.
// It also covers when a risk-ranked change moves a gate key's scope.

package gatecore_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestGroupTiersByBase(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name      string
		facts     gatecore.BaseFacts
		want      []gatecore.BaseGroup
		wantWhole []int
	}{
		{
			name:  "AnExplicitBaseIsEveryTiersBase",
			facts: gatecore.BaseFacts{ExplicitBase: "abc", Tiers: []gatecore.TierBase{{Number: 0, Green: "g"}, {Number: 1}}},
			want:  []gatecore.BaseGroup{{Base: "abc", Tiers: []int{0, 1}}},
		},
		{
			name: "TiersGreenAtOneAncestorShareItsGroup",
			facts: gatecore.BaseFacts{
				Tiers: []gatecore.TierBase{{Number: 0, Green: "g1"}, {Number: 1, Green: "g1"}}, Parent: "p", ParentKnown: true,
			},
			want: []gatecore.BaseGroup{{Base: "g1", Tiers: []int{0, 1}}},
		},
		{
			name: "ATierWithNoGreenAncestorTakesTheParentBase",
			facts: gatecore.BaseFacts{
				Tiers: []gatecore.TierBase{{Number: 0, Green: "g1"}, {Number: 1}}, Parent: "p", ParentKnown: true,
			},
			want: []gatecore.BaseGroup{{Base: "g1", Tiers: []int{0}}, {Base: "p", Tiers: []int{1}}},
		},
		{
			name: "AGreenAncestorEqualToTheParentBaseJoinsThatGroup",
			facts: gatecore.BaseFacts{
				Tiers: []gatecore.TierBase{{Number: 0}, {Number: 1, Green: "p"}}, Parent: "p", ParentKnown: true,
			},
			want: []gatecore.BaseGroup{{Base: "p", Tiers: []int{0, 1}}},
		},
		{
			name: "GroupsKeepTheOrderEachBaseFirstAppears",
			facts: gatecore.BaseFacts{
				Tiers: []gatecore.TierBase{{Number: 0, Green: "a"}, {Number: 1, Green: "b"}, {Number: 2, Green: "a"}},
			},
			want: []gatecore.BaseGroup{{Base: "a", Tiers: []int{0, 2}}, {Base: "b", Tiers: []int{1}}},
		},
		{
			name:      "NoParentAndNoGreenAncestorRunsWhole",
			facts:     gatecore.BaseFacts{Tiers: []gatecore.TierBase{{Number: 0}, {Number: 1}}},
			wantWhole: []int{0, 1},
		},
		{
			name:      "NoParentLeavesOnlyTheTiersWithNoGreenAncestorWhole",
			facts:     gatecore.BaseFacts{Tiers: []gatecore.TierBase{{Number: 0, Green: "g"}, {Number: 1}}},
			want:      []gatecore.BaseGroup{{Base: "g", Tiers: []int{0}}},
			wantWhole: []int{1},
		},
		{
			name:  "NoTiersMakeOneGroupOfTheParentBase",
			facts: gatecore.BaseFacts{Parent: "p", ParentKnown: true},
			want:  []gatecore.BaseGroup{{Base: "p"}},
		},
		{
			name:  "NoTiersAndNoParentMakeNoGroup",
			facts: gatecore.BaseFacts{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, gotWhole := gatecore.GroupTiersByBase(tt.facts)
			if diff := cmp.Diff(tt.want, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("GroupTiersByBase() groups mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantWhole, gotWhole, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("GroupTiersByBase() whole tiers mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestNoneScopeShares(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name   string
		groups []gatecore.BaseVerdict
		whole  []int
		want   gatecore.NoneScopeResult
	}{
		{
			name:   "NoInertGroupIsWholeWithNoShares",
			groups: []gatecore.BaseVerdict{{Base: "b", Tiers: []int{0, 1}}},
			whole:  []int{2},
			want:   gatecore.NoneScopeResult{},
		},
		{
			name:   "AnInertGroupGetsTheEmptyShareAndTheTiersWithNoBaseRunWhole",
			groups: []gatecore.BaseVerdict{{Base: "b", Tiers: []int{0}, InertOnly: true}},
			whole:  []int{1},
			want: gatecore.NoneScopeResult{
				Narrowed: true,
				Shares:   map[int]gatecore.TierShare{0: {}, 1: {Whole: true}},
				Lines:    []string{"gate test: diff scope from b for tier0: every changed file is inert, of another language or of another tier's folder, so the scope is empty"},
			},
		},
		{
			name: "OnlyTheInertGroupIsEmptyBesideAWholeGroup",
			groups: []gatecore.BaseVerdict{
				{Base: "g", Tiers: []int{0}}, {Base: "p", Tiers: []int{1, 2}, InertOnly: true},
			},
			want: gatecore.NoneScopeResult{
				Narrowed: true,
				Shares:   map[int]gatecore.TierShare{0: {Whole: true}, 1: {}, 2: {}},
				Lines:    []string{"gate test: diff scope from p for tier1, tier2: every changed file is inert, of another language or of another tier's folder, so the scope is empty"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(tt.want, gatecore.NoneScopeShares(tt.groups, tt.whole), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("NoneScopeShares() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestDecideAllScope(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name   string
		change func(*gatecore.AllScopeFacts)
		want   gatecore.AllScopeDecision
	}{
		{
			"AnInertOnlyDiffFromTheParentBaseIsEmpty", func(*gatecore.AllScopeFacts) {},
			gatecore.AllScopeDecision{
				Empty: true,
				Line:  `gate test: scope all of --gate "finalize": every file changed since abc is inert, so the scope is empty`,
			},
		},
		{"ACallWithNoKeyStaysWhole", func(f *gatecore.AllScopeFacts) { f.Gate = "" }, gatecore.AllScopeDecision{}},
		{"AHubWithNoInertPathsStaysWhole", func(f *gatecore.AllScopeFacts) { f.InertConfigured = false }, gatecore.AllScopeDecision{}},
		{"AWorktreeWithNoParentBranchStaysWhole", func(f *gatecore.AllScopeFacts) { f.ParentKnown = false }, gatecore.AllScopeDecision{}},
		{"ADiffWithANonInertFileStaysWhole", func(f *gatecore.AllScopeFacts) { f.AllInert = false }, gatecore.AllScopeDecision{}},
		{
			"AnUnreadableMergeBaseStaysWholeAndSaysWhy", func(f *gatecore.AllScopeFacts) { f.ParentError = "boom" },
			gatecore.AllScopeDecision{
				Line: `gate test: the scope of --gate "finalize" stays whole: cannot read the merge base with the parent branch: boom`,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			facts := gatecore.AllScopeFacts{Gate: "finalize", InertConfigured: true, ParentKnown: true, Base: "abc", AllInert: true}
			tt.change(&facts)
			if got := gatecore.DecideAllScope(facts); got != tt.want {
				t.Errorf("DecideAllScope(%+v) = %+v; want %+v", facts, got, tt.want)
			}
		})
	}
}

func TestTier0BaseApplies(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name    string
		narrows bool
		kept    []int
		want    bool
	}{
		{"AScoperThatNarrowsWithTier0KeptApplies", true, []int{0, 1}, true},
		{"AScoperThatDoesNotNarrowTheAllFormDoesNot", false, []int{0, 1}, false},
		{"ACallWhoseKeptTiersHoldNoTier0DoesNot", true, []int{1}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := gatecore.Tier0BaseApplies(tt.narrows, tt.kept); got != tt.want {
				t.Errorf("Tier0BaseApplies(%v, %v) = %v; want %v", tt.narrows, tt.kept, got, tt.want)
			}
		})
	}
}

func TestTier0BaseShares(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	narrowed := gatecore.Derivation{Modules: []gatecore.ModuleTargets{{Dir: ".", Targets: []string{"./other"}}}, Skip: []string{"TestW"}}
	tests := []struct {
		name  string
		facts gatecore.Tier0BaseFacts
		want  gatecore.Tier0BaseResult
	}{
		{
			name:  "Tier0RunsOverTheDiffAndTheOtherKeptTiersWhole",
			facts: gatecore.Tier0BaseFacts{Base: "b", KeptTiers: []int{0, 1}, Derived: narrowed},
			want: gatecore.Tier0BaseResult{
				Shares: map[int]gatecore.TierShare{
					0: {Modules: []gatecore.ModuleTargets{{Dir: ".", Targets: []string{"./other"}}}, Skip: []string{"TestW"}},
					1: {Whole: true},
				},
				Lines: []string{"gate test: diff scope from b for tier0"},
			},
		},
		{
			name:  "AnInertOnlyDiffGivesTier0TheEmptyShare",
			facts: gatecore.Tier0BaseFacts{Base: "b", KeptTiers: []int{0, 1}, Inert: true},
			want: gatecore.Tier0BaseResult{
				Shares: map[int]gatecore.TierShare{0: {}, 1: {Whole: true}},
				Lines:  []string{"gate test: diff scope from b for tier0: every changed file is inert, of another language or of another tier's folder, so the scope is empty"},
			},
		},
		{
			name:  "ADerivationThatFallsBackRunsEveryTierWholeAndSaysWhy",
			facts: gatecore.Tier0BaseFacts{Base: "b", KeptTiers: []int{0, 1}, Derived: gatecore.Derivation{Whole: true, Fallback: "base b is not an ancestor of HEAD"}},
			want: gatecore.Tier0BaseResult{
				Whole: true,
				Lines: []string{
					"gate test: diff scope from b for tier0",
					"gate test: the scope falls back to whole: base b is not an ancestor of HEAD",
				},
			},
		},
		{
			name:  "Tier0AloneHasNoOtherShare",
			facts: gatecore.Tier0BaseFacts{Base: "b", KeptTiers: []int{0}, Inert: true},
			want: gatecore.Tier0BaseResult{
				Shares: map[int]gatecore.TierShare{0: {}},
				Lines:  []string{"gate test: diff scope from b for tier0: every changed file is inert, of another language or of another tier's folder, so the scope is empty"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(tt.want, gatecore.Tier0BaseShares(tt.facts), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("Tier0BaseShares() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestDiffOnlyTiers(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tiers := func(change func(*gatecore.DiffOnlyTier)) []gatecore.DiffOnlyTier {
		eligible := gatecore.DiffOnlyTier{Number: 1, DiffOnly: true, HoldsTargets: true, RunsWhole: true}
		change(&eligible)
		return []gatecore.DiffOnlyTier{{Number: 0, HoldsTargets: true, RunsWhole: true}, eligible}
	}
	unchanged := func(*gatecore.DiffOnlyTier) {}
	keys := gatecore.DiffOnlyRisk{Gate: "finalize", HighKeyName: "gate.risk.high_paths", LowKeyName: "gate.risk.low_paths", DiffOnlyKeyName: "gate.tiers.<tier>.diff_only"}
	high, low := keys, keys
	high.High, low.Low = true, true
	tests := []struct {
		name          string
		gateSet       bool
		noCarry       bool
		scoperNarrows bool
		kept          []gatecore.DiffOnlyTier
		risk          gatecore.DiffOnlyRisk
		want          []int
		wantLine      string
	}{
		{"ADiffOnlyTierThatRunsWholeIsNarrowed", true, false, true, tiers(unchanged), keys, []int{1}, ""},
		{"ACallWithNoKeyNarrowsNone", false, false, true, tiers(unchanged), low, nil, ""},
		{"ANoCarryCallNarrowsNone", true, true, true, tiers(unchanged), low, nil, ""},
		{"AScoperThatDerivesNoDiffShareNarrowsNone", true, false, false, tiers(unchanged), low, nil, ""},
		{"ATierWhoseCommandTakesNoTargetsIsLeftWhole", true, false, true, tiers(func(t *gatecore.DiffOnlyTier) { t.HoldsTargets = false }), keys, nil, ""},
		{"ATierAlreadyNarrowedIsLeftAlone", true, false, true, tiers(func(t *gatecore.DiffOnlyTier) { t.RunsWhole = false }), keys, nil, ""},
		{"ATierThatIsNotDiffOnlyIsLeftWhole", true, false, true, tiers(func(t *gatecore.DiffOnlyTier) { t.DiffOnly = false }), keys, nil, ""},
		{
			"AHighRiskChangeKeepsTheDiffOnlyTierWhole", true, false, true, tiers(unchanged), high, nil,
			"gate test: the change touches a path gate.risk.high_paths names, so --gate finalize runs tier1 whole although it sets gate.tiers.<tier>.diff_only",
		},
		{"AHighRiskChangeWithNoDiffOnlyTierSaysNothing", true, false, true, tiers(func(t *gatecore.DiffOnlyTier) { t.DiffOnly = false }), high, nil, ""},
		{
			"ALowRiskChangeNarrowsEveryTierThatRunsWhole", true, false, true, tiers(unchanged), low, []int{0, 1},
			"gate test: the change stays inside the paths gate.risk.low_paths names, so --gate finalize runs tier0 over the diff from the merge base, as gate.tiers.<tier>.diff_only does",
		},
		{"ALowRiskChangeWithOnlyDiffOnlyTiersSaysNothing", true, false, true, tiers(unchanged)[1:], low, []int{1}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, line := gatecore.DiffOnlyTiers(gatecore.NarrowableTiers(tt.gateSet, tt.noCarry, tt.scoperNarrows, tt.kept), tt.risk)
			if diff := cmp.Diff(tt.want, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("DiffOnlyTiers() mismatch (-want +got):\n%s", diff)
			}
			if line != tt.wantLine {
				t.Errorf("DiffOnlyTiers() line = %q; want %q", line, tt.wantLine)
			}
		})
	}
}

func TestDiffOnlyParentLine(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name        string
		parentError string
		parentKnown bool
		want        string
	}{
		{
			"AnUnreadableMergeBaseNamesTheCause", "boom", false,
			"gate test: tier1, tier2 runs whole although it sets gate.tiers.<tier>.diff_only: " +
				"cannot read the merge base with the parent branch: boom",
		},
		{
			"AWorktreeWithNoParentBranchSaysSo", "", false,
			"gate test: tier1, tier2 runs whole although it sets gate.tiers.<tier>.diff_only: " +
				"the worktree names no parent branch to diff from",
		},
		{"AKnownParentBaseSaysNothing", "", true, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := gatecore.DiffOnlyParentLine([]int{1, 2}, "gate.tiers.<tier>.diff_only", tt.parentError, tt.parentKnown)
			if got != tt.want {
				t.Errorf("DiffOnlyParentLine() = %q; want %q", got, tt.want)
			}
		})
	}
}

func TestDiffOnlyShare(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name    string
		derived gatecore.Derivation
		want    gatecore.DiffOnlyResult
	}{
		{
			name:    "ANarrowedSetIsTheTiersShare",
			derived: gatecore.Derivation{Modules: []gatecore.ModuleTargets{{Dir: ".", Targets: []string{"./lib", "./user"}}}, Skip: []string{"TestW"}},
			want: gatecore.DiffOnlyResult{
				Share: gatecore.TierShare{
					Modules: []gatecore.ModuleTargets{{Dir: ".", Targets: []string{"./lib", "./user"}}}, Skip: []string{"TestW"},
				},
				Lines: []string{"gate test: diff scope from b for tier1, tier2"},
			},
		},
		{
			name:    "AFallbackLeavesTheTiersWholeAndSaysWhy",
			derived: gatecore.Derivation{Whole: true, Fallback: "go.mod changed"},
			want: gatecore.DiffOnlyResult{
				Whole: true,
				Lines: []string{"gate test: diff scope from b for tier1, tier2", "gate test: the scope falls back to whole: go.mod changed"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(tt.want, gatecore.DiffOnlyShare("b", []int{1, 2}, tt.derived), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("DiffOnlyShare() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestFoldGroup(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	guard := func(name string, tier int) gatecore.GuardTest { return gatecore.GuardTest{Name: name, Tier: tier} }
	derived := gatecore.Derivation{
		Modules:    []gatecore.ModuleTargets{{Dir: ".", Targets: []string{"./lib"}}},
		Skip:       []string{"TestW"},
		Guards:     map[string][]gatecore.GuardTest{"g": {guard("TestG", 0)}},
		LeftInside: map[string][]gatecore.GuardTest{"lib": {guard("TestIn", 1)}},
	}
	narrowedShare := gatecore.TierShare{Modules: []gatecore.ModuleTargets{{Dir: ".", Targets: []string{"./lib"}}}, Skip: []string{"TestW"}}
	narrowedGuards := map[string][]gatecore.GuardTest{"g": {guard("TestG", 0)}, "lib": {guard("TestIn", 1)}}
	const ownLine = "gate test: --gate darn-write has scope own, so it runs the changed packages alone, " +
		"with each package whose tests name a changed embedded file's variable; " +
		"a key of scope all runs the packages that depend on them"
	tests := []struct {
		name  string
		facts gatecore.GroupFacts
		want  gatecore.GroupOutcome
	}{
		{
			name:  "AnInertOnlyGroupGetsTheEmptyShareAndNoGuards",
			facts: gatecore.GroupFacts{Base: "b", Tiers: []int{0, 1}, InertOnly: true},
			want: gatecore.GroupOutcome{
				Kind: gatecore.GroupInert, Tiers: []int{0, 1},
				Lines: []string{"gate test: diff scope from b for tier0, tier1: every changed file is inert, of another language or of another tier's folder, so the scope is empty"},
			},
		},
		{
			name:  "AFallbackGroupRunsWholeAndSaysWhy",
			facts: gatecore.GroupFacts{Base: "b", Tiers: []int{0}, Derived: gatecore.Derivation{Whole: true, Fallback: "nested/n.go is no package"}},
			want: gatecore.GroupOutcome{
				Kind: gatecore.GroupWhole, Tiers: []int{0}, Share: gatecore.TierShare{Whole: true},
				Lines: []string{"gate test: diff scope from b for tier0", "gate test: the scope falls back to whole: nested/n.go is no package"},
			},
		},
		{
			name:  "ANarrowedGroupTakesItsSetAndLeavesBothKindsOfGuardsToTheGuardStep",
			facts: gatecore.GroupFacts{Base: "b", Tiers: []int{0}, Derived: derived},
			want: gatecore.GroupOutcome{
				Kind: gatecore.GroupNarrowed, Tiers: []int{0}, Share: narrowedShare, Guards: narrowedGuards,
				Lines: []string{"gate test: diff scope from b for tier0"},
			},
		},
		{
			name:  "AScopeOwnCallSaysSoOnItsFirstNarrowedGroup",
			facts: gatecore.GroupFacts{Base: "b", Tiers: []int{0}, Derived: derived, Gate: "darn-write", OwnScope: true, OwnLinePending: true},
			want: gatecore.GroupOutcome{
				Kind: gatecore.GroupNarrowed, Tiers: []int{0}, Share: narrowedShare, Guards: narrowedGuards, OwnLinePrinted: true,
				Lines: []string{"gate test: diff scope from b for tier0", ownLine},
			},
		},
		{
			name:  "AScopeOwnCallSaysSoOnlyOnce",
			facts: gatecore.GroupFacts{Base: "b", Tiers: []int{0}, Derived: derived, Gate: "darn-write", OwnScope: true},
			want: gatecore.GroupOutcome{
				Kind: gatecore.GroupNarrowed, Tiers: []int{0}, Share: narrowedShare, Guards: narrowedGuards,
				Lines: []string{"gate test: diff scope from b for tier0"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(tt.want, gatecore.FoldGroup(tt.facts), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("FoldGroup() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestFoldGoScope(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	narrowed := func(tiers []int, guards map[string][]gatecore.GuardTest) gatecore.GroupOutcome {
		return gatecore.GroupOutcome{
			Kind: gatecore.GroupNarrowed, Tiers: tiers, Guards: guards,
			Share: gatecore.TierShare{Modules: []gatecore.ModuleTargets{{Dir: ".", Targets: []string{"./lib"}}}},
		}
	}
	libShare := gatecore.TierShare{Modules: []gatecore.ModuleTargets{{Dir: ".", Targets: []string{"./lib"}}}}
	tests := []struct {
		name     string
		outcomes []gatecore.GroupOutcome
		whole    []int
		want     gatecore.GoScopeFold
	}{
		{
			name:     "NoNarrowedGroupIsWholeAndScansTheModule",
			outcomes: []gatecore.GroupOutcome{{Kind: gatecore.GroupWhole, Tiers: []int{0}, Share: gatecore.TierShare{Whole: true}}},
			want:     gatecore.GoScopeFold{Whole: true, GuardDir: "src"},
		},
		{
			name:  "NoGroupAndTiersWithNoBaseIsWhole",
			whole: []int{0, 1},
			want:  gatecore.GoScopeFold{Whole: true, GuardDir: "src"},
		},
		{
			name:     "AnInertGroupBesideANarrowedOneLeavesTheGuardsToTheModuleScan",
			outcomes: []gatecore.GroupOutcome{{Kind: gatecore.GroupInert, Tiers: []int{0}}, narrowed([]int{1}, nil)},
			want: gatecore.GoScopeFold{
				Shares:   map[int]gatecore.TierShare{0: {}, 1: libShare},
				GuardDir: "src",
			},
		},
		{
			name:     "ATierWithNoBaseBesideANarrowedGroupRunsWholeAndLeavesTheGuardsToTheModuleScan",
			outcomes: []gatecore.GroupOutcome{narrowed([]int{0}, nil)},
			whole:    []int{1},
			want: gatecore.GoScopeFold{
				Shares:   map[int]gatecore.TierShare{0: libShare, 1: {Whole: true}},
				GuardDir: "src",
			},
		},
		{
			name: "AFallbackGroupBesideANarrowedOneLeavesTheGuardsToTheModuleScan",
			outcomes: []gatecore.GroupOutcome{
				narrowed([]int{0}, nil), {Kind: gatecore.GroupWhole, Tiers: []int{1}, Share: gatecore.TierShare{Whole: true}},
			},
			want: gatecore.GoScopeFold{
				Shares:   map[int]gatecore.TierShare{0: libShare, 1: {Whole: true}},
				GuardDir: "src",
			},
		},
		{
			name: "NarrowedGroupsOnlyTakeTheMergedGuardsByTierFromTheWorktreeRoot",
			outcomes: []gatecore.GroupOutcome{
				narrowed([]int{0}, map[string][]gatecore.GuardTest{"a": {{Name: "TestB", Tier: 0}}, "c": {{Name: "TestC", Tier: 1}}}),
				narrowed([]int{1}, map[string][]gatecore.GuardTest{"a": {{Name: "TestA", Tier: 0}, {Name: "TestB", Tier: 0}}}),
			},
			want: gatecore.GoScopeFold{
				Shares:   map[int]gatecore.TierShare{0: libShare, 1: libShare},
				GuardDir: ".",
				Guards:   map[int]map[string][]string{0: {"a": {"TestA", "TestB"}}, 1: {"c": {"TestC"}}},
			},
		},
		{
			name:     "NarrowedGroupsWithNoGuardsStillCountAsScanned",
			outcomes: []gatecore.GroupOutcome{narrowed([]int{0}, nil)},
			want: gatecore.GoScopeFold{
				Shares:   map[int]gatecore.TierShare{0: libShare},
				GuardDir: ".",
				Guards:   map[int]map[string][]string{},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := gatecore.FoldGoScope("src", tt.outcomes, tt.whole)
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("FoldGoScope() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestDecideFilteredShare(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	narrowed := func(change func(*gatecore.FilteredShareFacts)) gatecore.FilteredShare {
		facts := gatecore.FilteredShareFacts{Modules: 1, FilterHeld: true, Filters: 1}
		change(&facts)
		return gatecore.DecideFilteredShare(facts)
	}
	spread := func(wholeAcrossProjects bool, projects int) gatecore.ProjectSpread {
		return gatecore.DecideSharedType(gatecore.SharedTypeFacts{WholeAcrossProjects: wholeAcrossProjects, Projects: projects})
	}
	tests := []struct {
		name      string
		got, want any
	}{
		{"DecideSharedType_ACountingKindOverOneProject", spread(true, 1), gatecore.SpreadOneProject},
		{"DecideSharedType_ACountingKindOverTwoProjects", spread(true, 2), gatecore.SpreadSharedType},
		{"DecideSharedType_ANonCountingKindOverTwoProjects", spread(false, 2), gatecore.SpreadOneProject},
		{
			"DecideFilteredShare_AWholeShareIsKept",
			narrowed(func(f *gatecore.FilteredShareFacts) { f.Whole = true }),
			gatecore.FilteredShareKept,
		},
		{
			"DecideFilteredShare_NoTestsWithASharedBuildIsKept",
			narrowed(func(f *gatecore.FilteredShareFacts) { f.NoTests, f.Modules, f.SharedBuild = true, 0, true }),
			gatecore.FilteredShareKept,
		},
		{
			"DecideFilteredShare_NoTestsWithNoSharedBuildIsEmpty",
			narrowed(func(f *gatecore.FilteredShareFacts) { f.NoTests, f.Modules = true, 0 }),
			gatecore.FilteredShareEmpty,
		},
		{
			"DecideFilteredShare_NoModuleIsKept",
			narrowed(func(f *gatecore.FilteredShareFacts) { f.Modules = 0 }),
			gatecore.FilteredShareKept,
		},
		{
			"DecideFilteredShare_ACommandWithNoFilterIsKept",
			narrowed(func(f *gatecore.FilteredShareFacts) { f.FilterHeld = false }),
			gatecore.FilteredShareKept,
		},
		{
			"DecideFilteredShare_NoFilterExpressionIsKept",
			narrowed(func(f *gatecore.FilteredShareFacts) { f.Filters = 0 }),
			gatecore.FilteredShareKept,
		},
		{
			"DecideFilteredShare_ASelectedClassIsKept",
			narrowed(func(f *gatecore.FilteredShareFacts) { f.AnySelected = true }),
			gatecore.FilteredShareKept,
		},
		{
			"DecideFilteredShare_NoSelectedClassWithASharedBuildRunsNoTest",
			narrowed(func(f *gatecore.FilteredShareFacts) { f.SharedBuild = true }),
			gatecore.FilteredShareNoTest,
		},
		{
			"DecideFilteredShare_NoSelectedClassWithNoSharedBuildIsEmpty",
			narrowed(func(*gatecore.FilteredShareFacts) {}),
			gatecore.FilteredShareNoTestEmpty,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if tt.got != tt.want {
				t.Errorf("decision = %v; want %v", tt.got, tt.want)
			}
		})
	}
}

func TestRiskDecisions(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		decide   func(gatecore.RiskFacts) (bool, string)
		keyName  string
		wantLine string
	}{
		{
			"HighRiskWidensAScopeOwnKey", gatecore.WidenOwnScope, "gate.risk.high_paths",
			"gate test: the change touches a path gate.risk.high_paths names, " +
				"so --gate darn-write runs the packages that depend on the changed packages too",
		},
		{
			"LowRiskNarrowsAScopeDiffKey", gatecore.NarrowDiffScope, "gate.risk.low_paths",
			"gate test: the change stays inside the paths gate.risk.low_paths names, " +
				"so --gate darn-write runs the changed packages alone, " +
				"with each package whose tests name a changed embedded file's variable",
		},
	}
	moves := []struct {
		name   string
		change func(*gatecore.RiskFacts)
		moved  bool
	}{
		{"WhenTheChangeIsReadAndRanked", func(*gatecore.RiskFacts) {}, true},
		{"NotForAKeyOfAnotherScope", func(f *gatecore.RiskFacts) { f.Applies = false }, false},
		{"NotForAHubWithNoPatterns", func(f *gatecore.RiskFacts) { f.Patterns = false }, false},
		{"NotWhenTheChangeCannotBeRead", func(f *gatecore.RiskFacts) { f.ChangeRead, f.Ranked = false, false }, false},
		{"NotWhenTheChangeRanksElsewhere", func(f *gatecore.RiskFacts) { f.Ranked = false }, false},
	}
	for _, tt := range tests {
		for _, move := range moves {
			t.Run(tt.name+move.name, func(t *testing.T) {
				t.Parallel()
				facts := gatecore.RiskFacts{Applies: true, Patterns: true, ChangeRead: true, Ranked: true, Gate: "darn-write", KeyName: tt.keyName}
				move.change(&facts)
				got, line := tt.decide(facts)
				wantLine := ""
				if move.moved {
					wantLine = tt.wantLine
				}
				if got != move.moved || line != wantLine {
					t.Errorf("decision(%+v) = (%v, %q); want (%v, %q)", facts, got, line, move.moved, wantLine)
				}
			})
		}
	}
}
