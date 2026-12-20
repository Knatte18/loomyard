// innerrun_rules.go holds the inner run's decisions as pure functions over facts the producer has read:
// the binary re-step, the awaiting arm, the done wait, the respawn cap and stop-hold eligibility.
// A fact the producer did not read holds its zero value, which the rule then never consults.

package battenshed

import (
	"time"

	"github.com/Knatte18/loomyard/internal/shedengine"
)

// restepAction is what a due binary re-step check does with a driverless halted child.
type restepAction int

const (
	// restepUnchanged skips a child whose build did not change.
	restepUnchanged restepAction = iota
	// restepAlreadyDone skips a halt and build the marker already records.
	restepAlreadyDone
	// restepDirtyTree skips a task pair with uncommitted paths.
	restepDirtyTree
	// restepSpent gives up on a halt and build whose spawns reached the attempt cap.
	restepSpent
	// restepSpawn re-steps the child.
	restepSpawn
)

// binaryRestepAction chooses the end of a binary re-step check, the earlier constant of restepAction winning.
func binaryRestepAction(changed, recorded, dirty bool, attempts int) restepAction {
	switch {
	case !changed:
		return restepUnchanged
	case recorded:
		return restepAlreadyDone
	case dirty:
		return restepDirtyTree
	case attempts >= binaryRestepAttemptCap:
		return restepSpent
	}
	return restepSpawn
}

// awaitingFacts is what the awaiting arm read about a child halted at a human hand-off.
type awaitingFacts struct {
	// decided is whether a decision record exists, and identity is that decision's marker line.
	decided  bool
	identity string
	// actedIdentity, actedLen and hasActedLen are the parsed marker of the decision last resumed on.
	actedIdentity string
	actedLen      int
	hasActedLen   bool
	// historyLen is the length of the child's history now.
	historyLen int
}

// awaitingAction is what the awaiting arm does with a child.
type awaitingAction int

const (
	// awaitingHandsOff reports the hand-off, there being no decision.
	awaitingHandsOff awaitingAction = iota
	// awaitingDelivered waits for the driver to re-step after a delivered resume.
	awaitingDelivered
	// awaitingDecideAgain asks for a new decision, the child awaiting again.
	awaitingDecideAgain
	// awaitingResume resumes the child on the decision.
	awaitingResume
)

// awaitingActionOf resumes a child once per decision.
// A decision already acted on is told apart by the child's history length against the length recorded at the resume:
// an equal length means the resume was delivered,
// and the child's driver has not re-stepped yet.
// Any other length, or a marker with no length, means the child is awaiting again.
// The length is a clock-free discriminator:
// a re-await appends at least the child's own Awaiting entry, which the history fold never folds onto.
func awaitingActionOf(f awaitingFacts) awaitingAction {
	switch {
	case !f.decided:
		return awaitingHandsOff
	case f.actedIdentity != f.identity:
		return awaitingResume
	case f.hasActedLen && f.historyLen == f.actedLen:
		return awaitingDelivered
	}
	return awaitingDecideAgain
}

// resumeFailure is why a resume of an awaiting child was refused.
type resumeFailure int

const (
	// resumeOtherError is any failure with no handling of its own.
	resumeOtherError resumeFailure = iota
	// resumeNotParked is a child whose driver has not parked yet.
	resumeNotParked
	// resumeDriverBusy is a parked driver whose pane holds a draft or an active operator.
	resumeDriverBusy
	// resumeOwnedElsewhere is a run another machine owns.
	resumeOwnedElsewhere
)

// resumeFailureEnd reports how a refused resume ends: retried at the next probe, or held for the owning machine.
// Neither means a hard error.
func resumeFailureEnd(kind resumeFailure) (retry, hold bool) {
	switch kind {
	case resumeNotParked, resumeDriverBusy:
		return true, false
	case resumeOwnedElsewhere:
		return false, true
	}
	return false, false
}

// doneAction is what the done arm does with a done child.
type doneAction int

const (
	// doneFinish ends the wait, the driver being dead.
	doneFinish doneAction = iota
	// doneFinishLate ends the wait with a warning, the grace having passed.
	doneFinishLate
	// doneRestartGrace waits on a grace that starts now, no first sight being readable.
	doneRestartGrace
	// doneWait waits for the driver to end.
	doneWait
)

// doneActionOf is the done wait for a driver to end.
// known is whether the liveness read succeeded; a failed read never finishes on the driver's account.
// seen is when the child was first seen done, and is consulted only when seenRead.
func doneActionOf(known, alive, seenRead bool, seen, now time.Time, grace time.Duration) doneAction {
	if known && !alive {
		return doneFinish
	}
	if !seenRead {
		seen = now
	}
	switch {
	case now.Sub(seen) >= grace:
		return doneFinishLate
	case !seenRead:
		return doneRestartGrace
	}
	return doneWait
}

// respawnCap is the most respawns of a running child with no driver at work.
// Past it the producer leaves the child to the operator.
// A write to the child's status file or progress record, or a change of its state, starts the count again.
const respawnCap = 3

// respawnFacts is what one check read that bears on the respawn count.
type respawnFacts struct {
	// running is whether the child's state is running.
	running bool
	// progressed is whether the child wrote its status file or progress record since the last respawn.
	progressed bool
	// respawns is the count so far.
	respawns int
}

// respawnStep returns the respawn count after a check, and whether that count stops another respawn.
// The count starts again on a state other than running and on progress.
func respawnStep(f respawnFacts) (respawns int, capped bool) {
	if !f.running || f.progressed {
		return 0, false
	}
	return f.respawns, f.respawns >= respawnCap
}

// stopHoldFacts is what decides whether a stop's notice can be held for the arbiter at all.
type stopHoldFacts struct {
	// state is the child's state.
	state shedengine.State
	// unreadable is whether reading the arbiter's facts of the stop failed.
	unreadable bool
}

// stopHoldEligibleOf reports whether the stop can be held: a blocked or awaiting child whose arbiter facts can be read.
// Error stops are therefore never held.
func stopHoldEligibleOf(f stopHoldFacts) bool {
	halted := f.state == shedengine.StateBlocked || f.state == shedengine.StateAwaiting
	return halted && !f.unreadable
}
