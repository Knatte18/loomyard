// green_test.go covers when a call opens the green record, reuses a pass and records a new one.

package gatecore_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestUsesGreen(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name   string
		copies int
		want   bool
	}{
		{"ACallWithoutCopiesKeepsItsGreenRecord", 0, true},
		{"ACopiesCallGetsNone", 2, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := gatecore.UsesGreen(tt.copies); got != tt.want {
				t.Errorf("UsesGreen(%d) = %t; want %t", tt.copies, got, tt.want)
			}
		})
	}
}

func TestReuses(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		facts gatecore.ReuseFacts
		want  bool
	}{
		{"ACarriedTierReusesAnEarlierPass", gatecore.ReuseFacts{}, true},
		{"ACallWhoseKeyOptsOutReusesNothing", gatecore.ReuseFacts{NoReuse: true}, false},
		{"ATierThatIsNeverCarriedReusesNothing", gatecore.ReuseFacts{Tier: gatecore.TierDeclaration{NoCarry: true}}, false},
		{"AManualTierReusesNothing", gatecore.ReuseFacts{Tier: gatecore.TierDeclaration{Manual: true}}, false},
		{"TheBilledTierReusesNothing", gatecore.ReuseFacts{Tier: gatecore.TierDeclaration{Billed: true}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := gatecore.Reuses(tt.facts); got != tt.want {
				t.Errorf("Reuses(%+v) = %t; want %t", tt.facts, got, tt.want)
			}
		})
	}
}

func TestOpenGreen(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		facts gatecore.OpenFacts
		want  gatecore.GreenOpening
	}{
		{"ACleanCallOutsideAHubReadsTheWorktreesRecordOnly", gatecore.OpenFacts{}, gatecore.GreenOpening{Open: true}},
		{"ACleanCallInAHubAlsoReadsTheHubsRecord", gatecore.OpenFacts{InHub: true}, gatecore.GreenOpening{Open: true, ReadsHub: true}},
		{"ADirtyWorktreeOpensNoRecord", gatecore.OpenFacts{Dirty: true, InHub: true, GateKeySet: true}, gatecore.GreenOpening{}},
		{
			"AKeyThatReusesPassesCarriesAsUsual",
			gatecore.OpenFacts{GateKeySet: true, KeyReuses: true},
			gatecore.GreenOpening{Open: true},
		},
		{
			"AKeyThatOptsOutOfReuseOpensARecordItCarriesNothingFrom",
			gatecore.OpenFacts{GateKeySet: true},
			gatecore.GreenOpening{Open: true, NoReuse: true},
		},
		{
			"TheKeyThatLandsAChangeStandsOnlyOnItsExactTree",
			gatecore.OpenFacts{GateKeySet: true, KeyReuses: true, FinalizeKey: true},
			gatecore.GreenOpening{Open: true, ExactTreeOnly: true},
		},
		{"ACallNamingNoKeyOptsOutOfNothing", gatecore.OpenFacts{KeyReuses: false}, gatecore.GreenOpening{Open: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(tt.want, gatecore.OpenGreen(tt.facts)); diff != "" {
				t.Errorf("OpenGreen(%+v) mismatch (-want +got):\n%s", tt.facts, diff)
			}
		})
	}
}

func TestCarriesOverInert(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name   string
		change func(*gatecore.InertCarryFacts)
		want   bool
	}{
		{"AWholeInvocationOfATiersOwnRunMayCarry", func(*gatecore.InertCarryFacts) {}, true},
		{"AHubWithNoInertPathsCarriesNothing", func(f *gatecore.InertCarryFacts) { f.InertConfigured = false }, false},
		{"ARunWithArgsCarriesNothing", func(f *gatecore.InertCarryFacts) { f.HasArgs = true }, false},
		{"TheGuardStepCarriesNothing", func(f *gatecore.InertCarryFacts) { f.GuardStep = true }, false},
		{"AVetRunCarriesNothing", func(f *gatecore.InertCarryFacts) { f.VetStep = true }, false},
		{"APartialInvocationCarriesNothing", func(f *gatecore.InertCarryFacts) { f.Partial = true }, false},
		{"AnInvocationOutsideTheTiersModuleCarriesNothing", func(f *gatecore.InertCarryFacts) { f.InTierModule = false }, false},
		{"AnInvocationOfSelectedTargetsCarriesNothing", func(f *gatecore.InertCarryFacts) { f.RanAllTargets = false }, false},
		{
			"ACommandThatTakesNoTargetsCarriesWhateverItRan",
			func(f *gatecore.InertCarryFacts) {
				f.HoldsTargets, f.InTierModule, f.RanAllTargets = false, false, false
			},
			true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			facts := gatecore.InertCarryFacts{InertConfigured: true, HoldsTargets: true, InTierModule: true, RanAllTargets: true}
			tt.change(&facts)

			if got := gatecore.CarriesOverInert(facts); got != tt.want {
				t.Errorf("CarriesOverInert(%+v) = %t; want %t", facts, got, tt.want)
			}
		})
	}
}

func TestRecordsPass(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		facts gatecore.PassFacts
		want  bool
	}{
		{"ACleanPassWithARecordIsRecorded", gatecore.PassFacts{GreenOpen: true}, true},
		{"AFailedRunIsNotRecorded", gatecore.PassFacts{ExitCode: 1, GreenOpen: true}, false},
		{"AHaltedRunIsNotRecorded", gatecore.PassFacts{Halted: true, GreenOpen: true}, false},
		{"APassWhoseTestSkippedForAMissingProgramIsNotRecorded", gatecore.PassFacts{ToolSkipped: true, GreenOpen: true}, false},
		{"APassWhoseBudgetRerunCouldNotRunIsNotRecorded", gatecore.PassFacts{BudgetUnconfirmed: true, GreenOpen: true}, false},
		{"APassInWhichTheCallsPicksSelectedNoTestIsNotRecorded", gatecore.PassFacts{NothingSelected: true, GreenOpen: true}, false},
		{"APassOnADirtyWorktreeHasNoRecordToGoTo", gatecore.PassFacts{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := gatecore.RecordsPass(tt.facts); got != tt.want {
				t.Errorf("RecordsPass(%+v) = %t; want %t", tt.facts, got, tt.want)
			}
		})
	}
}

func TestStillOnTree(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name       string
		startTree  string
		headTree   string
		unreadable bool
		dirty      bool
		want       bool
	}{
		{"ACleanHeadWithTheStartTreeIsStillOnIt", "abc", "abc", false, false, true},
		{"AHeadWithAnotherTreeHasMoved", "abc", "def", false, false, false},
		{"AnUncommittedChangeLeavesTheStartTree", "abc", "abc", false, true, false},
		{"AWorktreeThatCannotBeReadIsNotKnownToBeOnIt", "abc", "", true, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := gatecore.StillOnTree(tt.startTree, tt.headTree, tt.unreadable, tt.dirty); got != tt.want {
				t.Errorf("StillOnTree(%q, %q, %t, %t) = %t; want %t", tt.startTree, tt.headTree, tt.unreadable, tt.dirty, got, tt.want)
			}
		})
	}
}

func TestEntryForPass(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// change turns the facts of a go-scoped run of every target of its tier's module into the row's facts.
		change func(*gatecore.EntryFacts)
		want   gatecore.PassEntry
	}{
		{"ARunOfEveryTargetOfItsTiersModuleWritesAWholeEntry", func(*gatecore.EntryFacts) {}, gatecore.PassEntry{Kind: gatecore.EntryWhole}},
		{
			"ATierThatIsNeverCarriedWritesNothing",
			func(f *gatecore.EntryFacts) { f.NoCarry = true },
			gatecore.PassEntry{Kind: gatecore.EntrySkipped},
		},
		{
			"APartialInvocationWritesNothing",
			func(f *gatecore.EntryFacts) { f.Partial = true },
			gatecore.PassEntry{Kind: gatecore.EntrySkipped},
		},
		{
			"AGuardStepWritesThePackagesItRan",
			func(f *gatecore.EntryFacts) { f.GuardStep = true },
			gatecore.PassEntry{Kind: gatecore.EntryGuardPackages},
		},
		{
			"AGuardStepWritesPackagesEvenOverEveryTarget",
			func(f *gatecore.EntryFacts) { f.GuardStep, f.RanAllTargets = true, true },
			gatecore.PassEntry{Kind: gatecore.EntryGuardPackages},
		},
		{
			"ACommandThatTakesNoTargetsWritesAWholeEntry",
			func(f *gatecore.EntryFacts) { f.HoldsTargets, f.RanAllTargets, f.InTierModule = false, false, false },
			gatecore.PassEntry{Kind: gatecore.EntryWhole},
		},
		{
			"ARunOfASelectionOfTargetsWritesThePackagesItListed",
			func(f *gatecore.EntryFacts) { f.RanAllTargets = false },
			gatecore.PassEntry{Kind: gatecore.EntryListedPackages},
		},
		{
			"ARunOfEveryTargetOfAnotherModuleWritesThePackagesItListed",
			func(f *gatecore.EntryFacts) { f.InTierModule = false },
			gatecore.PassEntry{Kind: gatecore.EntryListedPackages},
		},
		{
			"ARunOfEveryTargetBesideCarriedPackagesWritesThePackagesAndChecksWhetherTheyCoverAll",
			func(f *gatecore.EntryFacts) { f.CarriedPackages = 2 },
			gatecore.PassEntry{Kind: gatecore.EntryListedPackages, CheckWhole: true},
		},
		{
			"ARemainderBesideCarriedPackagesOfAnotherModuleChecksNoCover",
			func(f *gatecore.EntryFacts) { f.CarriedPackages, f.RanAllTargets, f.InTierModule = 2, false, false },
			gatecore.PassEntry{Kind: gatecore.EntryListedPackages},
		},
		{
			"ASelectionUnderAScoperThatIsNotGosWritesNothing",
			func(f *gatecore.EntryFacts) { f.RanAllTargets, f.ScoperGo = false, false },
			gatecore.PassEntry{Kind: gatecore.EntrySkipped},
		},
		{
			"EveryTargetUnderAScoperThatIsNotGosStillWritesAWholeEntry",
			func(f *gatecore.EntryFacts) { f.ScoperGo = false },
			gatecore.PassEntry{Kind: gatecore.EntryWhole},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			facts := gatecore.EntryFacts{HoldsTargets: true, RanAllTargets: true, InTierModule: true, ScoperGo: true}
			tt.change(&facts)

			if diff := cmp.Diff(tt.want, gatecore.EntryForPass(facts)); diff != "" {
				t.Errorf("EntryForPass(%+v) mismatch (-want +got):\n%s", facts, diff)
			}
		})
	}
}
