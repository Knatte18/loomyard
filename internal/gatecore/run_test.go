// run_test.go covers the decisions of a gate call's tier runs: starts, exits, the shared build and the small refusals.

package gatecore_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestStartsTests(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		facts gatecore.StartFacts
		want  bool
	}{
		{"ACachedTierOfAPlainCallReusesTheTestCache", gatecore.StartFacts{}, false},
		{"ACallThatMustRunLiveStartsEveryTest", gatecore.StartFacts{RunsLive: true}, true},
		{"ATierThatIsNeverCarriedStartsItsTests", gatecore.StartFacts{Tier: gatecore.TierDeclaration{NoCarry: true}}, true},
		{"AManualTierStartsItsTests", gatecore.StartFacts{Tier: gatecore.TierDeclaration{Manual: true}}, true},
		{"TheBilledTierStartsItsTests", gatecore.StartFacts{Tier: gatecore.TierDeclaration{Billed: true}}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := gatecore.StartsTests(tt.facts); got != tt.want {
				t.Errorf("StartsTests(%+v) = %t; want %t", tt.facts, got, tt.want)
			}
		})
	}
}

func TestRunsLive(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		facts gatecore.LiveFacts
		want  bool
	}{
		{"ACallWithManualFlagsReusesTheTestCache", gatecore.LiveFacts{}, false},
		{"ANoCarryCallRunsLive", gatecore.LiveFacts{NoCarry: true}, true},
		{"ACopiesCallRunsLive", gatecore.LiveFacts{Copies: 2}, true},
		{"AGateKeyThatReusesPassesRunsNoLive", gatecore.LiveFacts{GateKeySet: true, KeyReuses: true}, false},
		{"AGateKeyThatOptsOutOfReuseRunsLive", gatecore.LiveFacts{GateKeySet: true}, true},
		{"ACallNamingNoKeyIsNotMadeLiveByAKeyReuseFlag", gatecore.LiveFacts{KeyReuses: false}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := gatecore.RunsLive(tt.facts); got != tt.want {
				t.Errorf("RunsLive(%+v) = %t; want %t", tt.facts, got, tt.want)
			}
		})
	}
}

func TestTimedOut(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		facts gatecore.TimeoutFacts
		want  bool
	}{
		{"ANonZeroExitUnderTheTimeoutBoundTimedOut", gatecore.TimeoutFacts{CauseIsTimeout: true, Exit: 137}, true},
		{"AZeroExitUnderTheTimeoutBoundFinishedInTime", gatecore.TimeoutFacts{CauseIsTimeout: true, Exit: 0}, false},
		{"AFailureWithTheBoundUnpassedDidNotTimeOut", gatecore.TimeoutFacts{Exit: 1}, false},
		{"ACancelledCallDidNotTimeOut", gatecore.TimeoutFacts{CallCancelled: true, CauseIsTimeout: true, Exit: 1}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := gatecore.TimedOut(tt.facts); got != tt.want {
				t.Errorf("TimedOut(%+v) = %t; want %t", tt.facts, got, tt.want)
			}
		})
	}
}

func TestExitAfterSignal(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name   string
		signal int
		code   int
		want   int
	}{
		{"ACallNoSignalEndedKeepsItsCode", 0, 7, 7},
		{"ASIGTERMEndsTheCallWith143", 15, 0, 143},
		{"ASIGINTEndsTheCallWith130OverAFailure", 2, 7, 130},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := gatecore.ExitAfterSignal(tt.signal, tt.code); got != tt.want {
				t.Errorf("ExitAfterSignal(%d, %d) = %d; want %d", tt.signal, tt.code, got, tt.want)
			}
		})
	}
}

func TestPreTierExpired(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name          string
		callCancelled bool
		ceilingPassed bool
		want          bool
	}{
		{"WorkInsideTheCeilingHasNotExpired", false, false, false},
		{"WorkPastTheCeilingHasExpired", false, true, true},
		{"ACallASignalEndedHasNoExpiry", true, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := gatecore.PreTierExpired(tt.callCancelled, tt.ceilingPassed); got != tt.want {
				t.Errorf("PreTierExpired(%t, %t) = %t; want %t", tt.callCancelled, tt.ceilingPassed, got, tt.want)
			}
		})
	}
}

func TestForcedExit(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		facts gatecore.ExitFacts
		want  int
	}{
		{"ACleanRunKeepsItsZero", gatecore.ExitFacts{}, 0},
		{"AFailingRunKeepsItsOwnCode", gatecore.ExitFacts{Exit: 7}, 7},
		{"ATimeoutForcesOneOverTheKillCode", gatecore.ExitFacts{Exit: 137, TimedOut: true}, 1},
		{"ATimeoutForcesOneOverAZeroExit", gatecore.ExitFacts{TimedOut: true}, 1},
		{"TheProcessCapForcesOneOverAZeroExit", gatecore.ExitFacts{ProcessCapped: true}, 1},
		{"TheProcessCapKeepsAFailingRunsCode", gatecore.ExitFacts{Exit: 7, ProcessCapped: true}, 7},
		{"AMemoryStopForcesOneOverAZeroExit", gatecore.ExitFacts{MemoryStopped: true}, 1},
		{"AMemoryStopKeepsAFailingRunsCode", gatecore.ExitFacts{Exit: 3, MemoryStopped: true}, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := gatecore.ForcedExit(tt.facts); got != tt.want {
				t.Errorf("ForcedExit(%+v) = %d; want %d", tt.facts, got, tt.want)
			}
		})
	}
}

func TestRunOutcome(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		exit int
		want string
	}{
		{"AZeroExitPassed", 0, "passed"},
		{"AnyOtherExitFailed", 134, "failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := gatecore.RunOutcome(tt.exit); got != tt.want {
				t.Errorf("RunOutcome(%d) = %q; want %q", tt.exit, got, tt.want)
			}
		})
	}
}

func TestPlanBuild(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		facts gatecore.BuildFacts
		want  gatecore.BuildPlan
	}{
		{"TheFirstTierThatOptsInRunsTheBuild", gatecore.BuildFacts{OptsIn: true}, gatecore.BuildPlan{Needed: true, Runs: true}},
		{"ALaterTierThatOptsInFindsTheBuildDone", gatecore.BuildFacts{OptsIn: true, Done: true}, gatecore.BuildPlan{Needed: true}},
		{"ATierThatDoesNotOptInNeedsNoBuild", gatecore.BuildFacts{}, gatecore.BuildPlan{}},
		{"ATierThatDoesNotOptInStillRunsAfterABuildFailed", gatecore.BuildFacts{Done: true, Failed: true}, gatecore.BuildPlan{}},
		{
			"ATierThatOptsInIsBlockedByAFailedBuild",
			gatecore.BuildFacts{OptsIn: true, Done: true, Failed: true},
			gatecore.BuildPlan{Needed: true, Blocked: true},
		},
		{"AGuardStepOfAnOptedInTierBuildsNothing", gatecore.BuildFacts{OptsIn: true, GuardStep: true}, gatecore.BuildPlan{}},
		{"AVetStepOfAnOptedInTierBuildsNothing", gatecore.BuildFacts{OptsIn: true, VetStep: true}, gatecore.BuildPlan{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(tt.want, gatecore.PlanBuild(tt.facts)); diff != "" {
				t.Errorf("PlanBuild(%+v) mismatch (-want +got):\n%s", tt.facts, diff)
			}
		})
	}
}

func TestClassifyCall(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		facts gatecore.CallFacts
		want  gatecore.CallKind
	}{
		{"ACallInAHubRuns", gatecore.CallFacts{HubTiers: 3}, gatecore.CallRuns},
		{"APlainWorktreeCallWithTargetsRuns", gatecore.CallFacts{PlainWorktree: true, Targets: 1, HubTiers: 3}, gatecore.CallRuns},
		{"APlainWorktreeCallWithNoTargetsIsRefused", gatecore.CallFacts{PlainWorktree: true, HubTiers: 3}, gatecore.CallPlainNeedsTargets},
		{"AGateKeyOverAHubWithTiersRuns", gatecore.CallFacts{GateKeySet: true, HubTiers: 3}, gatecore.CallRuns},
		{"AGateKeyOverAHubWithNoTierRunsItsLintsOnly", gatecore.CallFacts{GateKeySet: true}, gatecore.CallKeyLintsOnly},
		{"ACallNamingNoKeyOverAHubWithNoTierRuns", gatecore.CallFacts{}, gatecore.CallRuns},
		{
			"APlainWorktreeCallWithNoTargetsIsRefusedBeforeAKeyRunsItsLints",
			gatecore.CallFacts{PlainWorktree: true, GateKeySet: true},
			gatecore.CallPlainNeedsTargets,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := gatecore.ClassifyCall(tt.facts); got != tt.want {
				t.Errorf("ClassifyCall(%+v) = %d; want %d", tt.facts, got, tt.want)
			}
		})
	}
}

func TestAcquireOutcome(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name          string
		acquireFailed bool
		callCancelled bool
		want          gatecore.SlotAcquire
	}{
		{"AnAcquireThatSucceededHoldsTheSlots", false, false, gatecore.SlotHeld},
		{"AnAcquireThatFailedRefusesTheCall", true, false, gatecore.SlotRefused},
		{"AnAcquireThatFailedOnACancelledCallEndsItWithoutARefusal", true, true, gatecore.SlotCancelled},
		{"AnAcquireThatSucceededJustAsTheCallWasCancelledHoldsTheSlots", false, true, gatecore.SlotHeld},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := gatecore.AcquireOutcome(tt.acquireFailed, tt.callCancelled); got != tt.want {
				t.Errorf("AcquireOutcome(%t, %t) = %d; want %d", tt.acquireFailed, tt.callCancelled, got, tt.want)
			}
		})
	}
}

func TestGuardStepArgs(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name         string
		guards       map[string][]string
		callerArgs   []string
		wantPackages []string
		wantArgs     []string
	}{
		{
			"TwoDirectoriesComeSortedWithTheirNamesInOneRunFilter",
			map[string][]string{"h": {"TestGuardH"}, "g": {"TestGuard"}},
			nil,
			[]string{"./g", "./h"},
			[]string{"-run", "^(TestGuard|TestGuardH)$"},
		},
		{
			"TheRootPackageIsTheDotPackage",
			map[string][]string{".": {"TestGuardRoot"}},
			nil,
			[]string{"."},
			[]string{"-run", "^(TestGuardRoot)$"},
		},
		{
			"TheCallersWordsPrecedeTheGuardsOwnRunFilter",
			map[string][]string{"g": {"TestGuard"}},
			[]string{"-run", "X"},
			[]string{"./g"},
			[]string{"-run", "X", "-run", "^(TestGuard)$"},
		},
		{
			"ANameTwoDirectoriesShareIsListedOnce",
			map[string][]string{"a": {"TestB", "TestA"}, "b": {"TestA"}},
			nil,
			[]string{"./a", "./b"},
			[]string{"-run", "^(TestA|TestB)$"},
		},
		{
			"ADirectoryWithNoGuardNameIsLeftOut",
			map[string][]string{"a": {"TestA"}, "b": {}},
			nil,
			[]string{"./a"},
			[]string{"-run", "^(TestA)$"},
		},
		{"NoGuardLeavesNoPackageAndAnEmptyFilter", nil, nil, nil, []string{"-run", "^()$"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			packages, args := gatecore.GuardStepArgs(tt.guards, tt.callerArgs)
			if diff := cmp.Diff(tt.wantPackages, packages); diff != "" {
				t.Errorf("GuardStepArgs(%v, %v) packages mismatch (-want +got):\n%s", tt.guards, tt.callerArgs, diff)
			}
			if diff := cmp.Diff(tt.wantArgs, args); diff != "" {
				t.Errorf("GuardStepArgs(%v, %v) args mismatch (-want +got):\n%s", tt.guards, tt.callerArgs, diff)
			}
		})
	}
}
