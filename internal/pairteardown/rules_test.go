// rules_test.go pins the choices of a pair teardown, one row per rule over plain facts.

package pairteardown

import (
	"reflect"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// quietAnswer holds quietFrom's two results as one value.
type quietAnswer struct {
	quiet  bool
	driver string
}

func quietOf(f probeFacts) quietAnswer {
	quiet, driver := quietFrom(f)
	return quietAnswer{quiet, driver}
}

func TestTeardownRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	done, active := "done", boardengine.RunStatus("running", "Implement")
	draft := boardengine.StatusDraft
	ownerStrands := []probeStrand{{name: "old", driver: true, live: true, retiring: true}, {name: "worker", live: true}}
	freeProbe := probeFacts{runLockFree: true, loopLockFree: true, driverLockFree: true, strands: ownerStrands}
	busyProbe := freeProbe
	busyProbe.strands = []probeStrand{{name: "hub:slug:driver", driver: true, live: true}}
	landingBatten := shedengine.Status{CurrentProducer: landRow}
	runningChild := shedengine.Status{State: shedengine.StateRunning}
	probed := func(attempt int, refuse bool) quietWaitFacts {
		return quietWaitFacts{probed: true, attempt: attempt, quietWait: 4 * time.Second, interval: 2 * time.Second, refuseWhenBusy: refuse}
	}

	tests := []struct {
		name string
		got  any
		want any
	}{
		{"SkipNothingRead", skipDriverChecks(skipFacts{}), false},
		{"SkipEnded", skipDriverChecks(skipFacts{verdict: fabriclayout.EntryEnded}), true},
		{"SkipOwnedElsewhere", skipDriverChecks(skipFacts{verdict: fabriclayout.EntryOwnedElsewhere}), true},
		{"SkipPaused", skipDriverChecks(skipFacts{paused: true}), true},
		{"SkipDoneClaim", skipDriverChecks(skipFacts{claimFound: true, claimStatus: &done}), true},
		{"SkipLandedWithoutBatten", skipDriverChecks(skipFacts{landed: true, battenRead: true}), true},
		{"SkipNotWithBattenUnread", skipDriverChecks(skipFacts{landed: true}), false},
		{"SkipNotWithLiveBatten", skipDriverChecks(skipFacts{landed: true, battenRead: true, battenAlive: true}), false},
		{"SkipQuietAtQuestion", skipDriverChecks(skipFacts{quietAtQuestion: true, atQuestion: true}), true},
		{"StoppedHolderNotByAQuestionThatDoesNotCount", skipDriverChecks(skipFacts{atQuestion: true}), false},

		{"SessionDownDoneClaim", sessionDownSettled(sessionDownFacts{claimFound: true, claimStatus: &done}), true},
		{"SessionDownLanded", sessionDownSettled(sessionDownFacts{landed: true, battenRead: true}), true},
		{"SessionDownLiveBatten", sessionDownSettled(sessionDownFacts{landed: true, battenRead: true, battenAlive: true}), false},
		{"SessionDownParkedIgnoresLanded", sessionDownSettled(sessionDownFacts{landed: true, parked: true, battenRead: true}), false},
		{"SessionDownNotRunning", sessionDownSettled(sessionDownFacts{battenRead: true, quietRead: true}), true},
		{"SessionDownLiveDriver", sessionDownSettled(sessionDownFacts{battenRead: true, quietRead: true, driver: "d"}), false},
		{"SessionDownLiveLoop", sessionDownSettled(sessionDownFacts{battenRead: true, quietRead: true, loop: true}), false},
		{"SessionDownGoDriver", sessionDownSettled(sessionDownFacts{battenRead: true, quietRead: true, goDriver: true}), false},

		{"WaitNotForGoneWorktree", nextQuietWaitStep(quietWaitFacts{gone: true}), quietWaitNothing},
		{"WaitRunLockWhenSkipped", nextQuietWaitStep(quietWaitFacts{skipped: true}), quietWaitAwaitRunLock},
		{"WaitProbes", nextQuietWaitStep(quietWaitFacts{}), quietWaitProbe},
		{"WaitQuiet", nextQuietWaitStep(quietWaitFacts{probed: true, quiet: true}), quietWaitProceed},
		{"WaitRetries", nextQuietWaitStep(probed(1, true)), quietWaitSleep},
		{"WaitSpentRefuses", nextQuietWaitStep(probed(2, true)), quietWaitRefuse},
		{"WaitSpentEndsDriver", nextQuietWaitStep(probed(2, false)), quietWaitEndDriver},

		{"ProbeQuiet", quietOf(freeProbe), quietAnswer{quiet: true}},
		{"ProbeLiveDriver", quietOf(busyProbe), quietAnswer{driver: "hub:slug:driver"}},
		{"ProbeRunLock", quietOf(probeFacts{loopLockFree: true, driverLockFree: true}), quietAnswer{}},
		{"ProbeLoopLock", quietOf(probeFacts{runLockFree: true, driverLockFree: true}), quietAnswer{}},
		{"ProbeDriverLock", quietOf(probeFacts{runLockFree: true, loopLockFree: true}), quietAnswer{}},

		{"LockPrimeAlone", ownedEndAnswer(ownedEndFacts{takingRecordsLocks: true}), ownedEndLockPrime},
		{"LockPrimeAndPair", ownedEndAnswer(ownedEndFacts{takingRecordsLocks: true, pairRecordsExist: true}), ownedEndLockPrimeAndPair},
		{"LockNotHeld", ownedEndAnswer(ownedEndFacts{recordsLockRefused: true}), ownedEndRefuseRecordsLock},
		{"EndFailed", ownedEndAnswer(ownedEndFacts{endFailed: true}), ownedEndFail},
		{"SurvivorsRefuse", ownedEndAnswer(ownedEndFacts{survivors: true, refuseWhenBusy: true}), ownedEndRefuseSurvivors},
		{"SurvivorsToleratedReadTheLock", ownedEndAnswer(ownedEndFacts{survivors: true}), ownedEndReadDriverLock},
		{"EndOfGoneWorktree", ownedEndAnswer(ownedEndFacts{gone: true}), ownedEndContinue},
		{"DriverLockFree", ownedEndAnswer(ownedEndFacts{lockRead: true}), ownedEndContinue},
		{"DriverLockRefuses", ownedEndAnswer(ownedEndFacts{lockRead: true, lockHeld: true, refuseWhenBusy: true}), ownedEndRefuseDriverLock},
		{"DriverLockTolerated", ownedEndAnswer(ownedEndFacts{lockRead: true, lockHeld: true}), ownedEndPastDriverLock},

		{"CancelStandingWorktree", nextCancelStep(cancelFacts{}), cancelStopPairAndLoop},
		{"CancelGoneWorktree", nextCancelStep(cancelFacts{gone: true}), cancelEndSessionOnly},
		{"CancelBusyRetries", nextCancelStep(cancelFacts{gone: true, hookBusy: true}), cancelEndAndHookAgain},
		{"CancelStillBusy", nextCancelStep(cancelFacts{hookBusy: true, retried: true}), cancelRefuseBusy},
		{"CancelReleaseEnded", nextCancelStep(cancelFacts{sessionRan: true}), cancelReleaseLoopEnded},
		{"CancelReleaseKept", nextCancelStep(cancelFacts{sessionRan: true, keep: true}), cancelReleaseLoopRestoring},
		{"CancelReleaseFailed", nextCancelStep(cancelFacts{sessionRan: true, sessionFailed: true}), cancelReleaseLoopRestoring},

		{"ClaimNoEntry", chooseClaimWrite(claimFacts{}), claimOutcomeNothing},
		{"ClaimNoRunStatus", chooseClaimWrite(claimFacts{found: true, status: &done}), claimOutcomeNothing},
		// An entry a run released as draft is left for its next release, whatever batten's run reads.
		{"ClaimDraftKeptOverDoneBatten", chooseClaimWrite(claimFacts{found: true, status: &draft, battenRead: true, seeded: true, battenState: "done"}), claimOutcomeNothing},
		{"ClaimDraftKeptOverUnseededBatten", chooseClaimWrite(claimFacts{found: true, status: &draft, battenRead: true}), claimOutcomeNothing},
		{"ClaimLanded", chooseClaimWrite(claimFacts{found: true, status: &active, landed: true}), claimOutcomeWriteDone},
		{"ClaimReadsBatten", chooseClaimWrite(claimFacts{found: true, status: &active}), claimOutcomeReadBatten},
		{"ClaimUnseeded", chooseClaimWrite(claimFacts{found: true, status: &active, battenRead: true}), claimOutcomeWriteDraft},
		{"ClaimReadsAlive", chooseClaimWrite(claimFacts{found: true, status: &active, battenRead: true, seeded: true, battenState: "running"}), claimOutcomeReadAlive},
		{"ClaimRunning", chooseClaimWrite(claimFacts{found: true, status: &active, battenRead: true, seeded: true, battenState: "running", aliveRead: true, battenAlive: true}), claimOutcomeWarnHeld},
		{"ClaimRunningProcessGone", chooseClaimWrite(claimFacts{found: true, status: &active, battenRead: true, seeded: true, battenState: "running", aliveRead: true}), claimOutcomeWarnHeldGone},

		{"RemoveNotReview", removeSteps(removeFacts{force: true}), []removeStep(nil)},
		{"RemoveReview", removeSteps(removeFacts{review: true}), []removeStep{removeLocally}},
		{"RemoveLandedReview", removeSteps(removeFacts{review: true, landed: true}), []removeStep{removeLocally, removeOverUncommitted}},
		{"RemoveForcedReview", removeSteps(removeFacts{review: true, force: true}), []removeStep{removeLocally, removeOverUncommitted}},
		{"LandedLocalReadsNothing", removeSteps(removeFacts{stage: removeStageLanded, local: true}), []removeStep(nil)},
		{"LandedClaimLeft", removeSteps(removeFacts{stage: removeStageLanded, leaveClaim: true}), []removeStep(nil)},
		{"LandedReadsGone", removeSteps(removeFacts{stage: removeStageLanded}), []removeStep{removeReadGone}},
		{"LandedReadsTheRun", removeSteps(removeFacts{stage: removeStageLanded, goneRead: true}), []removeStep{removeReadLanded}},
		{"LandedGoneSettles", removeSteps(removeFacts{stage: removeStageLanded, goneRead: true, gone: true}), []removeStep{removeSettleClaim}},
		{"LandedReadFailed", removeSteps(removeFacts{stage: removeStageLanded, goneRead: true, readFailed: true}), []removeStep(nil)},
		{"SandboxAbsent", removeSteps(removeFacts{stage: removeStageSandbox}), []removeStep(nil)},
		{"SandboxStands", removeSteps(removeFacts{stage: removeStageSandbox, sandboxStands: true}), []removeStep{removeClearSandbox}},
		{"ClearFailed", removeSteps(removeFacts{stage: removeStageCleared, clearFailed: true}), []removeStep{removeRefuseClear}},
		{"StrayAfterRemoval", removeSteps(removeFacts{stage: removeStageStray}), []removeStep{removeDeleteStray}},
		{"StrayPairNotFound", removeSteps(removeFacts{stage: removeStageStray, removalFailed: true, pairNotFound: true}), []removeStep{removeDeleteStray}},
		{"StrayKept", removeSteps(removeFacts{stage: removeStageStray, removalFailed: true, strayKept: true}), []removeStep{removeDeleteStray, removeForgiveStrayKept}},
		{"StrayOtherFailure", removeSteps(removeFacts{stage: removeStageStray, removalFailed: true}), []removeStep(nil)},
		{"RemovedSettlesLast", removeSteps(removeFacts{stage: removeStageRemoved}), []removeStep{removeDropRunMail, removeDropLedger, removeDropAccount, removeSettleClaim}},
		{"RemovedUnreadLanded", removeSteps(removeFacts{stage: removeStageRemoved, readFailed: true}), []removeStep{removeDropRunMail, removeDropLedger, removeDropAccount}},
		{"RemovalFailed", removeSteps(removeFacts{stage: removeStageRemoved, removalFailed: true}), []removeStep(nil)},

		{"EndedRequest", endedRequest(endedFacts{quiet: true}), endedAnswer{local: true, refuseWhenBusy: true, verdict: fabriclayout.EntryEnded}},
		{"EndedWakeHeld", endedRequest(endedFacts{quiet: true, wakeHeld: true, canLiftWakeHold: true}), endedAnswer{local: true, force: true, snapshot: true, liftWakeHold: true, verdict: fabriclayout.EntryEnded}},
		{"EndedEarlierSnapshot", endedRequest(endedFacts{quiet: true, earlierSnapshot: true, canLiftWakeHold: true}), endedAnswer{local: true, force: true, snapshot: true, verdict: fabriclayout.EntryEnded}},
		{"EndedDriverBusy", endedRequest(endedFacts{driverBusy: true}).busyOn, fabriclayout.BusyOnDriver},
		{"EndedPairBusy", endedRequest(endedFacts{pairBusy: true}).busyOn, fabriclayout.BusyOnLock},
		{"LiveWhenNotQuiet", endedRequest(endedFacts{}).live, true},
		{"PausedIsNotLive", endedRequest(endedFacts{hubPaused: true}).live, false},

		{"BattenProcess", battenAliveFrom(battenFacts{registeredBatten: true}), true},
		{"BattenDobbyBetweenPasses", battenAliveFrom(battenFacts{state: "running", liveDobby: true}), true},
		{"BattenCancelling", battenAliveFrom(battenFacts{state: "running", cancelling: true, liveDobby: true}), false},
		{"BattenNotRunning", battenAliveFrom(battenFacts{state: "paused", liveDobby: true}), false},

		{"ReadCancelledTaskBranch", nextRunReadStep(runReadFacts{battenFound: true, batten: shedengine.Status{State: shedengine.StateCancelled}}), runReadTaskBranch},
		{"ReadChildFromPair", nextRunReadStep(runReadFacts{at: runReadAtPair, pairHere: true}), runReadChildHere},
		{"ReadChildFromOrigin", nextRunReadStep(runReadFacts{at: runReadAtPair}), runReadChildOrigin},
		{"ReadParkFromPair", nextRunReadStep(runReadFacts{at: runReadAtChild, pairHere: true, childFound: true, child: runningChild}), runReadParkHere},
		{"ReadParkFromOrigin", nextRunReadStep(runReadFacts{at: runReadAtChild, childFound: true, child: runningChild}), runReadParkOrigin},
		{"ReadNoParkOfStoppedChild", nextRunReadStep(runReadFacts{at: runReadAtChild, childFound: true}), runReadNothing},
		{"ReadLocalTip", nextRunReadStep(runReadFacts{at: runReadAtTip, tipMissing: true, pairHere: true}), runReadLocalTip},
		{"TipHeldLocally", nextRunReadStep(runReadFacts{at: runReadAtTip, tipMissing: true, pairHere: true, tipRead: true, tipHeld: true}), runReadNothing},
		{"TipMissing", nextRunReadStep(runReadFacts{at: runReadAtTip, tipMissing: true}), runReadTipMissing},
		{"MergePastWithPairGone", nextRunReadStep(runReadFacts{at: runReadAtMerge, battenFound: true, batten: landingBatten}), runReadMergePast},
		{"MergeReadsParentsAtLanding", nextRunReadStep(runReadFacts{at: runReadAtMerge, battenFound: true, batten: landingBatten, pairHere: true}), runReadMergeParents},
		{"MergeJudgedFromFinalize", nextRunReadStep(runReadFacts{at: runReadAtMerge, childFound: true, pairHere: true}), runReadMergeFinalize},
		{"ParentFromOrigin", nextRunReadStep(runReadFacts{at: runReadAtParent}), runReadOriginParent},
		{"ParentLocalUnderPushSkip", nextRunReadStep(runReadFacts{at: runReadAtParent, skipPush: true}), runReadLocalParent},
		{"ParentLocalWhenOriginLacksIt", nextRunReadStep(runReadFacts{at: runReadAtParent, originRead: true}), runReadLocalParent},
		{"ParentOriginHolds", nextRunReadStep(runReadFacts{at: runReadAtParent, originRead: true, originHolds: true}), runReadNothing},
		{"StartedAtRunShed", runReadFacts{battenFound: true, batten: shedengine.Status{CurrentProducer: runShedRow}}.battenStarted(), true},
		{"LandingByChildFinalize", runReadFacts{childFound: true, child: shedengine.Status{CurrentProducer: loomshed.NameFinalize}}.childLanding(), true},
		{"LandingByDoneChild", runReadFacts{childFound: true, child: shedengine.Status{State: shedengine.StateDone}}.childLanding(), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if !reflect.DeepEqual(tt.got, tt.want) {
				t.Errorf("%s = %+v; want %+v", tt.name, tt.got, tt.want)
			}
		})
	}
}
