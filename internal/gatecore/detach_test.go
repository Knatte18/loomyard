// detach_test.go covers the decisions of a capped call's front: the cap, the lock, the run, the claim and the answers.

package gatecore_test

import (
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestMayCap(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// change turns the facts of an agent's call that may be capped into the row's facts.
		change func(*gatecore.CapEntryFacts)
		want   bool
	}{
		{"AnAgentsCallMayBeCapped", func(*gatecore.CapEntryFacts) {}, true},
		{"ACallWithWaitIsNotCapped", func(f *gatecore.CapEntryFacts) { f.Wait = true }, false},
		{"ACallUnderNoStrandIsNotCapped", func(f *gatecore.CapEntryFacts) { f.HasStrand = false }, false},
		{"ACallWithMalformedFlagsIsNotCapped", func(f *gatecore.CapEntryFacts) { f.FlagShapeRefused = true }, false},
		{"ATmuxTierCallNamingNoPackageIsNotCapped", func(f *gatecore.CapEntryFacts) { f.TmuxTierWithoutPackage = true }, false},
		{"ACallWhoseDirectoryDoesNotResolveIsNotCapped", func(f *gatecore.CapEntryFacts) { f.DirUnresolved = true }, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			facts := gatecore.CapEntryFacts{HasStrand: true}
			tt.change(&facts)

			if got := gatecore.MayCap(facts); got != tt.want {
				t.Errorf("MayCap(%+v) = %v; want %v", facts, got, tt.want)
			}
		})
	}
}

func TestPlaceCall(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		facts gatecore.PlacementFacts
		want  gatecore.Placement
	}{
		{"ACallInAHubRunsInIt", gatecore.PlacementFacts{InHub: true}, gatecore.Placement{InHub: true}},
		{
			"ACallInAHubWhoseSlotIsInheritedIsBarred",
			gatecore.PlacementFacts{InHub: true, InheritedSlot: true},
			gatecore.Placement{Bar: gatecore.CapBarInheritedSlot, InHub: true},
		},
		{"ACallWhoseHubDoesNotResolveIsBarred", gatecore.PlacementFacts{HubUnresolved: true, InHub: true}, gatecore.Placement{Bar: gatecore.CapBarHubUnresolved}},
		{"ACallOutsideEveryHubRunsOutside", gatecore.PlacementFacts{}, gatecore.Placement{}},
		{
			"AWorktreeOutsideEveryHubThatDoesNotResolveIsBarred",
			gatecore.PlacementFacts{WorktreeUnresolved: true},
			gatecore.Placement{Bar: gatecore.CapBarWorktreeUnresolved},
		},
		{
			"APlainWorktreeOfAHubsRepositoryRunsUnderTheHub",
			gatecore.PlacementFacts{PlainOfHub: true},
			gatecore.Placement{InHub: true, PlainWorktree: true},
		},
		{
			"APlainWorktreeOfAHubsRepositoryWhoseSlotIsInheritedIsBarred",
			gatecore.PlacementFacts{PlainOfHub: true, InheritedSlot: true},
			gatecore.Placement{Bar: gatecore.CapBarInheritedSlot, InHub: true, PlainWorktree: true},
		},
		{"AnInheritedSlotOutsideEveryHubBarsNothing", gatecore.PlacementFacts{InheritedSlot: true}, gatecore.Placement{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(tt.want, gatecore.PlaceCall(tt.facts)); diff != "" {
				t.Errorf("PlaceCall(%+v) mismatch (-want +got):\n%s", tt.facts, diff)
			}
		})
	}
}

func TestCapByKeepWarm(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		facts gatecore.KeepWarmFacts
		want  gatecore.KeepWarmVerdict
	}{
		{"APositiveCapCapsTheCall", gatecore.KeepWarmFacts{Cap: time.Second}, gatecore.KeepWarmVerdict{Capped: true}},
		{"AZeroCapLeavesTheCallUncapped", gatecore.KeepWarmFacts{}, gatecore.KeepWarmVerdict{}},
		{"ANegativeCapLeavesTheCallUncapped", gatecore.KeepWarmFacts{Cap: -time.Second}, gatecore.KeepWarmVerdict{}},
		{
			"AFallbackAnswerStillCapsAndWarns",
			gatecore.KeepWarmFacts{Cap: 2 * time.Minute, Fallback: true},
			gatecore.KeepWarmVerdict{Capped: true, WarnFallback: true},
		},
		{"AFallbackAnswerOfZeroWarnsAndLeavesTheCallUncapped", gatecore.KeepWarmFacts{Fallback: true}, gatecore.KeepWarmVerdict{WarnFallback: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := gatecore.CapByKeepWarm(tt.facts); got != tt.want {
				t.Errorf("CapByKeepWarm(%+v) = %+v; want %+v", tt.facts, got, tt.want)
			}
		})
	}
}

func TestDecideLockStep(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const margin = 30 * time.Second
	tests := []struct {
		name      string
		acquired  bool
		remaining time.Duration
		want      gatecore.LockStep
	}{
		{"ATakenLockIsHeld", true, time.Hour, gatecore.LockHold},
		{"ATakenLockIsHeldEvenWithNoCapLeft", true, 0, gatecore.LockHold},
		{"ALockHeldByAnotherRetriesWhileTheCapOutlastsTheMargin", false, margin + time.Second, gatecore.LockRetry},
		{"ALockHeldByAnotherRetriesWhileExactlyTheMarginRemains", false, margin, gatecore.LockRetry},
		{"ALockHeldByAnotherAnswersGoingBelowTheMargin", false, margin - time.Nanosecond, gatecore.LockAnswerGoing},
		{"ALockHeldByAnotherAnswersGoingWhenTheCapPassed", false, -time.Second, gatecore.LockAnswerGoing},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := gatecore.DecideLockStep(tt.acquired, tt.remaining, margin); got != tt.want {
				t.Errorf("DecideLockStep(%v, %s, %s) = %d; want %d", tt.acquired, tt.remaining, margin, got, tt.want)
			}
		})
	}
}

func TestChooseRun(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		facts gatecore.RunFacts
		want  gatecore.RunChoice
	}{
		{"AKeyWithNoCurrentRunStartsFresh", gatecore.RunFacts{}, gatecore.RunStartFresh},
		{"AJoinableCurrentRunIsJoined", gatecore.RunFacts{Found: true, Joinable: true}, gatecore.RunJoin},
		{"ACurrentRunThatCannotBeJoinedIsSuperseded", gatecore.RunFacts{Found: true}, gatecore.RunSupersede},
		{"AJoinableRunThatIsNotFoundStartsFresh", gatecore.RunFacts{Joinable: true}, gatecore.RunStartFresh},
		{"AJoinableRunUnderAChangedTreeIsJoinedAsChanged", gatecore.RunFacts{Found: true, Joinable: true, TreeChanged: true}, gatecore.RunJoinChangedTree},
		{"ARestartJoinsARunOverTheCurrentTree", gatecore.RunFacts{Found: true, Joinable: true, Restart: true}, gatecore.RunJoin},
		{"ARestartSupersedesARunUnderAChangedTree", gatecore.RunFacts{Found: true, Joinable: true, TreeChanged: true, Restart: true}, gatecore.RunSupersede},
		{"ARestartWithNoCurrentRunStartsFresh", gatecore.RunFacts{Restart: true}, gatecore.RunStartFresh},
		{"ARunThatCannotBeJoinedUnderAChangedTreeIsSuperseded", gatecore.RunFacts{Found: true, TreeChanged: true}, gatecore.RunSupersede},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := gatecore.ChooseRun(tt.facts); got != tt.want {
				t.Errorf("ChooseRun(%+v) = %d; want %d", tt.facts, got, tt.want)
			}
		})
	}
}

func TestEndsStrayLine(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// change turns the facts of a dead card-verify runner with a recorded line, whose line ends, into the row's facts.
		change func(*gatecore.StrayLineFacts)
		want   bool
	}{
		{"ADeadCardVerifyRunnersRecordedLineEnds", func(*gatecore.StrayLineFacts) {}, true},
		{"ATestRunHasNoLineToEnd", func(f *gatecore.StrayLineFacts) { f.Verb = "test" }, false},
		{"ALiveRunnerKeepsItsLine", func(f *gatecore.StrayLineFacts) { f.RunnerLive = true }, false},
		{"ARunWithNoRecordedLineEndsNothing", func(f *gatecore.StrayLineFacts) { f.LineRecorded = false }, false},
		{"ARunWhoseRequestCannotBeReadEndsNothing", func(f *gatecore.StrayLineFacts) { f.RequestRead = false }, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			facts := gatecore.StrayLineFacts{RequestRead: true, Verb: gatecore.VerbCardVerify, LineRecorded: true}
			tt.change(&facts)

			if got := gatecore.EndsStrayLine(facts); got != tt.want {
				t.Errorf("EndsStrayLine(%+v) = %v; want %v", facts, got, tt.want)
			}
		})
	}
}

func TestRegistersRunner(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		facts gatecore.RegisterFacts
		want  bool
	}{
		{"APairInAHubRegistersItsRunner", gatecore.RegisterFacts{InHub: true, HasOriginSlug: true}, true},
		{"AWorktreeOutsideEveryHubRegistersNothing", gatecore.RegisterFacts{HasOriginSlug: true}, false},
		{"APlainWorktreeOfAHubsRepositoryRegistersNothing", gatecore.RegisterFacts{InHub: true, PlainWorktree: true, HasOriginSlug: true}, false},
		{"AHubWorktreeWithNoOriginSlugRegistersNothing", gatecore.RegisterFacts{InHub: true}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := gatecore.RegistersRunner(tt.facts); got != tt.want {
				t.Errorf("RegistersRunner(%+v) = %v; want %v", tt.facts, got, tt.want)
			}
		})
	}
}

func TestDecideClaimStep(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		facts gatecore.ClaimFacts
		want  gatecore.ClaimStep
	}{
		{"ALiveRunnerThatHasNotClaimedYetIsWaitedFor", gatecore.ClaimFacts{RunnerAlive: true}, gatecore.ClaimWait},
		{"AProcessFileMeansTheRunnerClaimed", gatecore.ClaimFacts{ProcessFile: true, RunnerAlive: true}, gatecore.ClaimSeen},
		{"AProcessFileOfARunnerThatAlreadyEndedStillMeansClaimed", gatecore.ClaimFacts{ProcessFile: true}, gatecore.ClaimSeen},
		{"AProcessFileAtTheBoundStillMeansClaimed", gatecore.ClaimFacts{ProcessFile: true, RunnerAlive: true, BoundPassed: true}, gatecore.ClaimSeen},
		{"ARunnerThatEndedUnclaimedIsGivenUp", gatecore.ClaimFacts{}, gatecore.ClaimGiveUp},
		{"ALiveRunnerPastTheBoundIsGivenUp", gatecore.ClaimFacts{RunnerAlive: true, BoundPassed: true}, gatecore.ClaimGiveUp},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := gatecore.DecideClaimStep(tt.facts); got != tt.want {
				t.Errorf("DecideClaimStep(%+v) = %d; want %d", tt.facts, got, tt.want)
			}
		})
	}
}

func TestDecideReply(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		facts gatecore.AwaitFacts
		want  gatecore.Reply
	}{
		{"ARunStillGoingAnswersGoing", gatecore.AwaitFacts{}, gatecore.ReplyGoing},
		{"AnEndedRunIsReplayed", gatecore.AwaitFacts{Ended: true}, gatecore.ReplyReplay},
		{"AnAbandonedRunAnswersGoing", gatecore.AwaitFacts{Ended: true, Abandoned: true}, gatecore.ReplyGoing},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := gatecore.DecideReply(tt.facts); got != tt.want {
				t.Errorf("DecideReply(%+v) = %d; want %d", tt.facts, got, tt.want)
			}
		})
	}
}

func TestDecideReplay(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		facts gatecore.ReplayFacts
		want  gatecore.ReplayVerdict
	}{
		{"ARunsCodeIsReplayedAndMarkedDelivered", gatecore.ReplayFacts{Code: 7, BusyExit: 75}, gatecore.ReplayVerdict{Exit: 7, MarkDelivered: true}},
		{"APassIsReplayedAsZero", gatecore.ReplayFacts{BusyExit: 75}, gatecore.ReplayVerdict{MarkDelivered: true}},
		{
			"ARunsOwn75ExitsOneWithTheBusyLine",
			gatecore.ReplayFacts{Code: 75, BusyExit: 75},
			gatecore.ReplayVerdict{Exit: 1, BusyLine: true, MarkDelivered: true},
		},
		{"AnOutputThatCouldNotBeCopiedStaysUndelivered", gatecore.ReplayFacts{Code: 3, BusyExit: 75, CopyFailed: true}, gatecore.ReplayVerdict{Exit: 3}},
		{
			"ABusyCodeWithAFailedCopyStaysUndeliveredAndExitsOne",
			gatecore.ReplayFacts{Code: 75, BusyExit: 75, CopyFailed: true},
			gatecore.ReplayVerdict{Exit: 1, BusyLine: true},
		},
		{
			"ARunUnderAChangedTreeIsReplayedWithTheTreeLine",
			gatecore.ReplayFacts{Code: 3, BusyExit: 75, TreeChanged: true},
			gatecore.ReplayVerdict{Exit: 3, TreeChangedLine: true, MarkDelivered: true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := gatecore.DecideReplay(tt.facts); got != tt.want {
				t.Errorf("DecideReplay(%+v) = %+v; want %+v", tt.facts, got, tt.want)
			}
		})
	}
}

func TestDecideGoing(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const rerun = "; run the same command again in a turn that does nothing else, so the prompt cache stays warm between calls"
	waited := 1500 * time.Millisecond
	holders := []gatecore.Holder{{Worktree: "one", Site: "site one", Tier: "tier0"}, {Worktree: "two", Site: "site two"}}
	tests := []struct {
		name  string
		facts gatecore.GoingFacts
		want  gatecore.Going
	}{
		{
			"ARunningTierNamesItsPhase",
			gatecore.GoingFacts{VerbName: "gate test", State: "running", Tier: "tier0", Waited: waited, HasPool: true, BusyExit: 75},
			gatecore.Going{
				Kind: gatecore.GoingPlain, Phase: "running tier0", Exit: 75,
				Message: "gate test: the run is still going after 1.5s (running tier0)" + rerun,
			},
		},
		{
			"ARunWithNoPhaseFileStartsUp",
			gatecore.GoingFacts{VerbName: "gate test", State: "starting", Waited: waited, BusyExit: 75},
			gatecore.Going{
				Kind: gatecore.GoingPlain, Phase: "starting", Exit: 75,
				Message: "gate test: the run is still going after 1.5s (starting)" + rerun,
			},
		},
		{
			"ARunWaitingForSlotsUnderAPoolNamesTheHolders",
			gatecore.GoingFacts{VerbName: "gate test", State: "slots", Tier: "tier0", Waited: waited, HasPool: true, Holders: holders, BusyExit: 75},
			gatecore.Going{
				Kind: gatecore.GoingOnSlots, Phase: "slots tier0", Holders: holders, Exit: 75,
				Message: "gate test: no gate slot is free yet after 1.5s; held by one (site one), two (site two)" + rerun,
			},
		},
		{
			"ARunWaitingForSlotsWhoseHoldersLeftNamesNone",
			gatecore.GoingFacts{VerbName: "gate test", State: "slots", Tier: "tier0", Waited: waited, HasPool: true, BusyExit: 75},
			gatecore.Going{
				Kind: gatecore.GoingOnSlots, Phase: "slots tier0", Holders: []gatecore.Holder{}, Exit: 75,
				Message: "gate test: no gate slot is free yet after 1.5s; held by " + rerun,
			},
		},
		{
			"ACardLineWaitingForSlotsNamesTheLineInThePhase",
			gatecore.GoingFacts{VerbName: "gate card-verify", State: "slots", Line: "true", Waited: waited, HasPool: true, Holders: holders[:1], BusyExit: 75},
			gatecore.Going{
				Kind: gatecore.GoingOnSlots, Phase: "slots true", Holders: holders[:1], Exit: 75,
				Message: "gate card-verify: no gate slot is free yet after 1.5s; held by one (site one)" + rerun,
			},
		},
		{
			"ARunWaitingForAFarmNamesTheFarmAndNoHolders",
			gatecore.GoingFacts{VerbName: "gate test", State: "slots", Tier: "tier0", Farm: "septim", Waited: waited, HasPool: true, Holders: holders, BusyExit: 75},
			gatecore.Going{
				Kind: gatecore.GoingOnFarm, Phase: "slots tier0", Farm: "septim", Exit: 75,
				Message: "gate test: the run still waits for slots on the farm on septim after 1.5s" + rerun,
			},
		},
		{
			"ARunWaitingForSlotsOutsideAHubIsAPlainAnswer",
			gatecore.GoingFacts{VerbName: "gate test", State: "slots", Tier: "tier0", Waited: waited, BusyExit: 75},
			gatecore.Going{
				Kind: gatecore.GoingPlain, Phase: "slots tier0", Exit: 75,
				Message: "gate test: the run is still going after 1.5s (slots tier0)" + rerun,
			},
		},
		{
			"ARunNamingAStateATierAndALineJoinsAllThreeInThePhase",
			gatecore.GoingFacts{VerbName: "gate test", State: "running", Tier: "tier1", Line: "go test", Waited: waited, BusyExit: 75},
			gatecore.Going{
				Kind: gatecore.GoingPlain, Phase: "running tier1 go test", Exit: 75,
				Message: "gate test: the run is still going after 1.5s (running tier1 go test)" + rerun,
			},
		},
		{
			"ARunNamingNoStateTierOrLineHasAnEmptyPhase",
			gatecore.GoingFacts{VerbName: "gate test", Waited: waited, BusyExit: 75},
			gatecore.Going{
				Kind: gatecore.GoingPlain, Exit: 75,
				Message: "gate test: the run is still going after 1.5s ()" + rerun,
			},
		},
		{
			"AFarmNamedOutsideTheSlotsPhaseIsAPlainAnswer",
			gatecore.GoingFacts{VerbName: "gate test", State: "running", Tier: "tier0", Farm: "septim", Waited: waited, BusyExit: 75},
			gatecore.Going{
				Kind: gatecore.GoingPlain, Phase: "running tier0", Exit: 75,
				Message: "gate test: the run is still going after 1.5s (running tier0)" + rerun,
			},
		},
		{
			"ARunUnderAChangedTreeSaysSoAndNamesTheRestart",
			gatecore.GoingFacts{VerbName: "gate test", State: "running", Tier: "tier0", Waited: waited, TreeChanged: true, BusyExit: 75},
			gatecore.Going{
				Kind: gatecore.GoingPlain, Phase: "running tier0", TreeChanged: true, Exit: 75,
				Message: "gate test: the run is still going after 1.5s (running tier0)" +
					"; the tree changed since the run started, so its result will be for the tree it started over," +
					" and the same command with --restart abandons it and starts over the current tree" + rerun,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(tt.want, gatecore.DecideGoing(tt.facts)); diff != "" {
				t.Errorf("DecideGoing(%+v) mismatch (-want +got):\n%s", tt.facts, diff)
			}
		})
	}
}
