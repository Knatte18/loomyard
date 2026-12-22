// rules.go holds the choices of a pair teardown as pure functions over what it has read.
// Each takes plain facts and answers a choice or the next step, so the caller keeps every read and effect.

package pairteardown

import (
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// skipFacts holds what has been read to decide whether a pair has nothing left to do.
// A read that has not been made leaves its fields at their zero value.
type skipFacts struct {
	verdict     fabriclayout.EntryState
	paused      bool
	claimFound  bool
	claimStatus *string
	landed      bool
	// battenRead is true once battenAlive has been read.
	battenRead  bool
	battenAlive bool
	// quietAtQuestion is true when a question counts as quiet, and atQuestion when the agents are idle at one.
	quietAtQuestion bool
	atQuestion      bool
}

// skipDriverChecks reports whether what has been read already shows that the pair's driver needs no quiet wait.
// A verdict of ended or owned elsewhere, a pause or a done claim each suffices.
// So does a landed run with no live batten, and so do agents at a question that counts as quiet.
func skipDriverChecks(f skipFacts) bool {
	switch {
	case f.verdict == fabriclayout.EntryEnded, f.verdict == fabriclayout.EntryOwnedElsewhere:
		return true
	case f.paused:
		return true
	case claimReadsDone(f.claimFound, f.claimStatus):
		return true
	case f.landed && f.battenRead && !f.battenAlive:
		return true
	}
	return f.quietAtQuestion && f.atQuestion
}

// claimReadsDone reports whether a board entry was found with the done status.
func claimReadsDone(found bool, status *string) bool {
	return found && status != nil && *status == "done"
}

// sessionDownFacts holds what has been read to decide whether a run with no pause has nothing left to do.
// A read that has not been made leaves its fields at their zero value.
type sessionDownFacts struct {
	claimFound  bool
	claimStatus *string
	landed      bool
	parked      bool
	// battenRead is true once battenAlive has been read.
	// For a parked run it holds only whether a batten process is registered.
	battenRead  bool
	battenAlive bool
	// quietRead is true once the driver, loop and Go driver have been read.
	quietRead bool
	goDriver  bool
	loop      bool
	driver    string
}

// sessionDownSettled reports whether what has been read shows that the run has nothing left to do.
// A done claim suffices, as does a landed run that is not parked and has no live batten.
// A run with no live batten, no driver, no loop and no Go driver suffices too.
func sessionDownSettled(f sessionDownFacts) bool {
	switch {
	case claimReadsDone(f.claimFound, f.claimStatus):
		return true
	case !f.battenRead || f.battenAlive:
		return false
	case !f.parked && f.landed:
		return true
	}
	return f.quietRead && !f.goDriver && !f.loop && f.driver == ""
}

// quietWaitFacts holds what the quiet wait knows: first whether it runs at all, then one probe's answer.
type quietWaitFacts struct {
	gone    bool
	skipped bool
	// probed is true once a probe has answered, and quiet is its answer.
	probed bool
	quiet  bool
	// attempt counts the probes already answered before this one.
	attempt        int
	quietWait      time.Duration
	interval       time.Duration
	refuseWhenBusy bool
}

// quietWaitStep is what the quiet wait does next.
type quietWaitStep int

const (
	// quietWaitNothing waits for nothing, since the task worktree is gone.
	quietWaitNothing quietWaitStep = iota
	// quietWaitAwaitRunLock skips the quiet wait and waits for the run lock instead.
	quietWaitAwaitRunLock
	// quietWaitProbe probes the driver.
	quietWaitProbe
	// quietWaitProceed goes on with a quiet driver.
	quietWaitProceed
	// quietWaitSleep pauses and probes again.
	quietWaitSleep
	// quietWaitRefuse refuses the teardown as busy.
	quietWaitRefuse
	// quietWaitEndDriver goes on and ends the driver that is not quiet.
	quietWaitEndDriver
)

// nextQuietWaitStep answers what the quiet wait does next.
// A driver that stays busy for every probe the wait allows is refused or ended as the caller's policy says.
func nextQuietWaitStep(f quietWaitFacts) quietWaitStep {
	switch {
	case f.gone:
		return quietWaitNothing
	case f.skipped:
		return quietWaitAwaitRunLock
	case !f.probed:
		return quietWaitProbe
	case f.quiet:
		return quietWaitProceed
	case f.attempt < int(f.quietWait/f.interval):
		return quietWaitSleep
	case f.refuseWhenBusy:
		return quietWaitRefuse
	}
	return quietWaitEndDriver
}

// ownedEndFacts holds what surrounds the end of a pair's owned processes.
// The records write locks come before the end; its result and the driver lock come after it.
type ownedEndFacts struct {
	// takingRecordsLocks is true while choosing which records write locks to take.
	// pairRecordsExist is true when the pair's records worktree stands.
	takingRecordsLocks bool
	pairRecordsExist   bool
	// recordsLockRefused is true when a records write lock was not held at the bound.
	recordsLockRefused bool
	endFailed          bool
	survivors          bool
	refuseWhenBusy     bool
	gone               bool
	// lockRead is true once the driver lock has been read, and lockHeld is its answer.
	lockRead bool
	lockHeld bool
}

// ownedEndStep is what follows from the facts around the end of a pair's owned processes.
type ownedEndStep int

const (
	// ownedEndContinue goes on with the teardown.
	ownedEndContinue ownedEndStep = iota
	// ownedEndLockPrime takes the prime's records write lock alone.
	ownedEndLockPrime
	// ownedEndLockPrimeAndPair takes the prime's records write lock and the pair's.
	ownedEndLockPrimeAndPair
	// ownedEndRefuseRecordsLock refuses as busy on a records write lock.
	ownedEndRefuseRecordsLock
	// ownedEndFail returns the failure of the end.
	ownedEndFail
	// ownedEndRefuseSurvivors refuses as busy on surviving processes.
	ownedEndRefuseSurvivors
	// ownedEndReadDriverLock reads the driver lock.
	ownedEndReadDriverLock
	// ownedEndRefuseDriverLock refuses as busy on the driver lock.
	ownedEndRefuseDriverLock
	// ownedEndPastDriverLock goes on although the driver lock is held.
	ownedEndPastDriverLock
)

// ownedEndAnswer answers what follows from the facts around the end of a pair's owned processes.
// Survivors and a held driver lock refuse only a caller that refuses a busy driver.
func ownedEndAnswer(f ownedEndFacts) ownedEndStep {
	switch {
	case f.recordsLockRefused:
		return ownedEndRefuseRecordsLock
	case f.takingRecordsLocks && f.pairRecordsExist:
		return ownedEndLockPrimeAndPair
	case f.takingRecordsLocks:
		return ownedEndLockPrime
	case f.endFailed:
		return ownedEndFail
	case f.survivors && f.refuseWhenBusy:
		return ownedEndRefuseSurvivors
	case f.gone:
		return ownedEndContinue
	case !f.lockRead:
		return ownedEndReadDriverLock
	case !f.lockHeld:
		return ownedEndContinue
	case f.refuseWhenBusy:
		return ownedEndRefuseDriverLock
	}
	return ownedEndPastDriverLock
}

// removeStage is the point of the removal that removeFacts describes.
type removeStage int

const (
	// removeStageRequest is the choice of how the pair is removed.
	removeStageRequest removeStage = iota
	// removeStageLanded is the reading of whether the pair's work landed, ahead of the removal.
	removeStageLanded
	// removeStageSandbox is the clearing of a sandbox root ahead of the removal.
	removeStageSandbox
	// removeStageCleared is the point after that clearing was tried.
	removeStageCleared
	// removeStageStray is the deletion of a stray directory after the removal.
	removeStageStray
	// removeStageRemoved is the point after the removal.
	removeStageRemoved
)

// removeFacts holds what has been read at one stage of the removal.
type removeFacts struct {
	stage removeStage
	// review, landed and force describe the request; landed is also the landed answer so far.
	review     bool
	landed     bool
	force      bool
	local      bool
	leaveClaim bool
	// goneRead and landedRead are true once that read was made; readFailed is true when either failed.
	goneRead   bool
	gone       bool
	landedRead bool
	readFailed bool
	// sandboxStands is true when a sandbox root directory stands, and clearFailed when clearing it failed.
	sandboxStands bool
	clearFailed   bool
	removalFailed bool
	pairNotFound  bool
	strayKept     bool
}

// removeStep is one step of the removal.
type removeStep int

const (
	// removeLocally removes the pair with no origin step.
	removeLocally removeStep = iota
	// removeOverUncommitted forces the removal and keeps the uncommitted paths under a snapshot tag.
	removeOverUncommitted
	// removeReadGone reads whether the task worktree is gone.
	removeReadGone
	// removeReadLanded reads whether the run landed.
	removeReadLanded
	// removeClearSandbox clears the sandbox root.
	removeClearSandbox
	// removeRefuseClear returns the failed clear with its way forward and keeps the worktree.
	removeRefuseClear
	// removeDeleteStray deletes the stray directory.
	removeDeleteStray
	// removeForgiveStrayKept reports the removal as succeeded although it kept the stray path.
	removeForgiveStrayKept
	// removeDropRunMail drops the run's unread mail.
	removeDropRunMail
	// removeDropLedger removes the pair's push ledger entry.
	removeDropLedger
	// removeDropAccount drops the pair's account row.
	removeDropAccount
	// removeSettleClaim settles the pair's board claim.
	removeSettleClaim
)

// removeSteps answers the steps due at the stage the facts describe, in the order they are taken.
func removeSteps(f removeFacts) []removeStep {
	switch f.stage {
	case removeStageRequest:
		switch {
		case !f.review:
			return nil
		case f.landed || f.force:
			return []removeStep{removeLocally, removeOverUncommitted}
		}
		return []removeStep{removeLocally}
	case removeStageLanded:
		switch {
		case f.local || f.leaveClaim || f.readFailed:
			return nil
		case !f.landed && !f.goneRead:
			return []removeStep{removeReadGone}
		case !f.landed && !f.gone && !f.landedRead:
			return []removeStep{removeReadLanded}
		}
		return []removeStep{removeSettleClaim}
	case removeStageSandbox:
		if !f.sandboxStands {
			return nil
		}
		return []removeStep{removeClearSandbox}
	case removeStageCleared:
		if f.clearFailed {
			return []removeStep{removeRefuseClear}
		}
		return nil
	case removeStageStray:
		switch {
		case f.removalFailed && !f.pairNotFound && !f.strayKept:
			return nil
		case f.strayKept:
			return []removeStep{removeDeleteStray, removeForgiveStrayKept}
		}
		return []removeStep{removeDeleteStray}
	}
	if f.removalFailed {
		return nil
	}
	steps := []removeStep{removeDropRunMail, removeDropLedger, removeDropAccount}
	// A claim is settled only when the landed answer was read without failure.
	if !f.local && !f.leaveClaim && !f.readFailed {
		steps = append(steps, removeSettleClaim)
	}
	return steps
}

// claimFacts holds what has been read to settle a removed pair's board entry.
type claimFacts struct {
	found  bool
	status *string
	landed bool
	// battenRead and aliveRead are true once batten's run and its registered processes have been read.
	battenRead  bool
	seeded      bool
	battenState string
	aliveRead   bool
	battenAlive bool
}

// claimOutcome is the next read of a claim settlement, or what it does with the board entry.
type claimOutcome int

const (
	// claimOutcomeNothing writes nothing.
	claimOutcomeNothing claimOutcome = iota
	// claimOutcomeReadBatten reads batten's run.
	claimOutcomeReadBatten
	// claimOutcomeReadAlive reads whether batten's run has a live process.
	claimOutcomeReadAlive
	// claimOutcomeWarnHeld writes nothing and warns that batten's run is still running.
	claimOutcomeWarnHeld
	// claimOutcomeWarnHeldGone writes nothing and warns that batten's running run has no live process.
	claimOutcomeWarnHeldGone
	// claimOutcomeWriteDone marks the entry done.
	claimOutcomeWriteDone
	// claimOutcomeWriteDraft writes the draft status over the claim.
	claimOutcomeWriteDraft
)

// chooseClaimWrite answers the next read a claim settlement needs, or what it does with the entry.
// Batten's run is read only for an unlanded run status, and its processes only while it reads running.
func chooseClaimWrite(f claimFacts) claimOutcome {
	if !f.found {
		return claimOutcomeNothing
	}
	if !f.landed && boardengine.IsRunStatus(f.status) {
		if !f.battenRead {
			return claimOutcomeReadBatten
		}
		if f.battenState == string(shedengine.StateRunning) && !f.aliveRead {
			return claimOutcomeReadAlive
		}
	}
	switch settleClaim(f.status, f.landed, f.seeded, f.battenState, f.battenAlive) {
	case claimHeld:
		return claimOutcomeWarnHeld
	case claimHeldGone:
		return claimOutcomeWarnHeldGone
	case claimDone:
		return claimOutcomeWriteDone
	case claimClear:
		return claimOutcomeWriteDraft
	}
	return claimOutcomeNothing
}

// endedFacts holds what is known about an ended entry's pair.
// That is its holds before the removal, the removal's refusal after it, and the live probe.
type endedFacts struct {
	wakeHeld        bool
	earlierSnapshot bool
	canLiftWakeHold bool
	driverBusy      bool
	pairBusy        bool
	hubPaused       bool
	quiet           bool
}

// endedAnswer holds the request for an ended entry's removal and the busy report of its refusal.
// It also holds whether the pair reads live.
type endedAnswer struct {
	local          bool
	refuseWhenBusy bool
	force          bool
	snapshot       bool
	verdict        fabriclayout.EntryState
	liftWakeHold   bool
	busy           bool
	busyOn         string
	live           bool
}

// endedRequest answers how an ended entry's pair is removed and reported, and whether a pair reads live.
// A wake hold or an earlier snapshot forces the removal and snapshots it; a paused pair is never live.
func endedRequest(f endedFacts) endedAnswer {
	a := endedAnswer{local: true, refuseWhenBusy: true, verdict: fabriclayout.EntryEnded, live: !f.hubPaused && !f.quiet}
	if f.wakeHeld || f.earlierSnapshot {
		a.refuseWhenBusy, a.force, a.snapshot = false, true, true
	}
	a.liftWakeHold = f.wakeHeld && f.canLiftWakeHold
	switch {
	case f.driverBusy:
		a.busy, a.busyOn = true, fabriclayout.BusyOnDriver
	case f.pairBusy:
		a.busy, a.busyOn = true, fabriclayout.BusyOnLock
	}
	return a
}

// battenFacts holds what has been read to decide whether a run has a live lifecycle owner.
type battenFacts struct {
	registeredBatten bool
	state            string
	cancelling       bool
	liveDobby        bool
}

// running reports whether batten's status reads running.
func (f battenFacts) running() bool { return f.state == string(shedengine.StateRunning) }

// dobbyDecides reports whether a live dobby under the run's parent would make the run alive.
func (f battenFacts) dobbyDecides() bool { return !f.registeredBatten && f.running() && !f.cancelling }

// battenAliveFrom reports whether the run has a live owner.
// A registered batten process is one, as is a live dobby of a running run with no cancel under way.
func battenAliveFrom(f battenFacts) bool {
	return f.registeredBatten || (f.dobbyDecides() && f.liveDobby)
}

// probeStrand is one reed strand as the quiet probe reads it.
type probeStrand struct {
	name     string
	driver   bool
	live     bool
	retiring bool
}

// probeFacts holds one quiet probe's reads.
type probeFacts struct {
	runLockFree    bool
	loopLockFree   bool
	driverLockFree bool
	// strands is empty for a parked driver.
	strands []probeStrand
}

// quietFrom reports whether the probe reads quiet, and names the live driver strand that blocks it, if any.
func quietFrom(f probeFacts) (bool, string) {
	var driver string
	for _, s := range f.strands {
		if s.driver && s.live && !s.retiring {
			driver = s.name
			break
		}
	}
	return f.runLockFree && f.loopLockFree && f.driverLockFree && driver == "", driver
}

// cancelFacts holds what the cancel phase knows at one of its choices.
type cancelFacts struct {
	gone bool
	// hookBusy is true when the caller's hook reports a lock still held, and retried once the end has run again.
	hookBusy bool
	retried  bool
	// sessionRan is true once the session end has run.
	sessionRan    bool
	sessionFailed bool
	keep          bool
}

// cancelStep is what the cancel phase does next.
type cancelStep int

const (
	// cancelStopPairAndLoop stops the strands, closes the pull request and seizes the loop of a standing worktree.
	cancelStopPairAndLoop cancelStep = iota
	// cancelEndSessionOnly ends the session by name, the worktree being gone.
	cancelEndSessionOnly
	// cancelEndAndHookAgain ends the owned processes and runs the hook once more.
	cancelEndAndHookAgain
	// cancelRefuseBusy refuses on the lock the hook reports.
	cancelRefuseBusy
	// cancelReleaseLoopEnded releases the loop lock and keeps the teardown's mark.
	cancelReleaseLoopEnded
	// cancelReleaseLoopRestoring releases the loop lock and withdraws the teardown's mark.
	cancelReleaseLoopRestoring
)

// nextCancelStep answers what the cancel phase does next.
// A busy hook gets one retry, and the teardown's mark stays only after a session end that succeeded on a pair not kept.
func nextCancelStep(f cancelFacts) cancelStep {
	switch {
	case f.sessionRan && !f.sessionFailed && !f.keep:
		return cancelReleaseLoopEnded
	case f.sessionRan:
		return cancelReleaseLoopRestoring
	case f.hookBusy && !f.retried:
		return cancelEndAndHookAgain
	case f.hookBusy:
		return cancelRefuseBusy
	case f.gone:
		return cancelEndSessionOnly
	}
	return cancelStopPairAndLoop
}

// runReadPoint is the point of a run's read that runReadFacts describes.
type runReadPoint int

const (
	// runReadAtBatten follows the read of batten's record.
	runReadAtBatten runReadPoint = iota
	// runReadAtPair follows the read of whether the pair stands here.
	runReadAtPair
	// runReadAtChild follows the read of the child's record.
	runReadAtChild
	// runReadAtTip follows the read of the code tip.
	runReadAtTip
	// runReadAtMerge is the choice of how to read whether the work reached its parent.
	runReadAtMerge
	// runReadAtParent is the read of the parent branches.
	runReadAtParent
)

// runReadFacts holds what a run's read has found by one of its points.
type runReadFacts struct {
	at          runReadPoint
	battenFound bool
	batten      shedengine.Status
	pairHere    bool
	childFound  bool
	child       shedengine.Status
	tipMissing  bool
	// tipRead is true once the local code branch was asked for the tip, and tipHeld is its answer.
	tipRead bool
	tipHeld bool
	// skipPush is true when origin never holds the parent merge.
	skipPush    bool
	originRead  bool
	originHolds bool
}

// battenAtLanding reports whether batten's run is at its landing or worktree teardown.
func (f runReadFacts) battenAtLanding() bool {
	row := f.batten.CurrentProducer
	return f.battenFound && (row == landRow || row == worktreeTeardownRow)
}

// battenStarted reports whether batten's run has reached the run of its child.
func (f runReadFacts) battenStarted() bool {
	row := f.batten.CurrentProducer
	return f.battenFound && (row == runShedRow || row == closeWindowRow || f.battenAtLanding())
}

// childLanding reports whether the run is landing or has landed, by batten's row or the child's record.
func (f runReadFacts) childLanding() bool {
	return f.battenAtLanding() ||
		(f.childFound && (f.child.CurrentProducer == loomshed.NameFinalize || f.child.State == shedengine.StateDone))
}

// runReadStep is a conditional read of a run, or a conclusion that needs none.
type runReadStep int

const (
	// runReadNothing has nothing to read at this point.
	runReadNothing runReadStep = iota
	// runReadTaskBranch reads whether the task branch is on origin.
	runReadTaskBranch
	// runReadChildHere reads the child's record from the task worktree.
	runReadChildHere
	// runReadChildOrigin reads the child's record from origin.
	runReadChildOrigin
	// runReadParkHere reads the park mark from the task worktree.
	runReadParkHere
	// runReadParkOrigin reads the park mark from origin.
	runReadParkOrigin
	// runReadLocalTip asks the local code branch for the code tip.
	runReadLocalTip
	// runReadTipMissing concludes that the code tip is missing.
	runReadTipMissing
	// runReadMergePast concludes that the work reached its parent.
	runReadMergePast
	// runReadMergeParents reads the parent branches.
	runReadMergeParents
	// runReadMergeFinalize judges the merge from the child's Finalize.
	runReadMergeFinalize
	// runReadOriginParent reads origin's parent branch.
	runReadOriginParent
	// runReadLocalParent reads the local parent branch.
	runReadLocalParent
)

// nextRunReadStep answers the read due at the point the facts describe.
func nextRunReadStep(f runReadFacts) runReadStep {
	switch f.at {
	case runReadAtBatten:
		if f.battenFound && f.batten.State == shedengine.StateCancelled {
			return runReadTaskBranch
		}
	case runReadAtPair:
		if f.pairHere {
			return runReadChildHere
		}
		return runReadChildOrigin
	case runReadAtChild:
		// A park leaves the child running, so only a running child's park mark is read.
		switch {
		case !f.childFound || f.child.State != shedengine.StateRunning:
			return runReadNothing
		case f.pairHere:
			return runReadParkHere
		}
		return runReadParkOrigin
	case runReadAtTip:
		// A pair here whose code branch holds the tip owes it to origin.
		// Its own pusher pushes the code side after the records side.
		switch {
		case !f.tipMissing:
			return runReadNothing
		case f.pairHere && !f.tipRead:
			return runReadLocalTip
		case !f.tipHeld:
			return runReadTipMissing
		}
	case runReadAtMerge:
		switch {
		// A pair is removed only once origin holds the work, so there is no parent read left to make.
		case f.battenAtLanding() && !f.pairHere:
			return runReadMergePast
		case f.battenAtLanding():
			return runReadMergeParents
		case f.childFound && f.pairHere:
			return runReadMergeFinalize
		}
	case runReadAtParent:
		// A local landing reaches the local parent first, and origin's only once the parent's push is made.
		// Either one holding the work puts the run past its merge, so a resume never drives the merge again.
		switch {
		case !f.skipPush && !f.originRead:
			return runReadOriginParent
		case !f.originHolds:
			return runReadLocalParent
		}
	}
	return runReadNothing
}
