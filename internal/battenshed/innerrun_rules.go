// innerrun_rules.go holds the inner run's decisions as pure functions over facts the producer has read:
// the binary re-step, the done wait, the respawn cap and stop-hold eligibility.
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

// doneActionOf chooses what the done wait for a driver to end does next.
// ended is whether the driver is known to have ended;
// a check that did not read it, or failed to, never finishes on the driver's account.
// seen is when the child was first seen done, and is consulted only when seenRead.
func doneActionOf(ended, seenRead bool, seen, now time.Time, grace time.Duration) doneAction {
	if ended {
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
func stopHoldEligibleOf(f stopHoldFacts) bool {
	halted := f.state == shedengine.StateBlocked || f.state == shedengine.StateAwaiting
	return halted && !f.unreadable
}
