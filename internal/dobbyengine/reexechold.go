// reexechold.go bounds how long a replaced lym binary holds every pass while the re-exec waits for the passes in flight.

package dobbyengine

import (
	"fmt"
	"time"
)

// reexecHoldBound is how long one hold of a replaced lym binary on every pass lasts at most.
// A tick that does not read the binary replaced, as after a further deploy or a failed stat, ends the hold,
// and the next replaced reading starts a fresh bound.
// A deploy follows every landing, and the re-exec waits for every pass in flight.
// Without a bound, each landing would hold every run's next pass until the longest pass in flight ends.
// The bound sits between the common short holds and the long ones a long pass in flight causes,
// so it cuts only the long ones.
const reexecHoldBound = 4 * time.Minute

// holdsPassesForReexec reports whether a replaced lym binary holds the passes of the tick at now.
// A hold starts at a tick that reads the binary replaced and lasts reexecHoldBound at most.
// A tick that does not read the binary replaced, as after a further deploy or a failed stat, ends the hold,
// and the next replaced reading starts a fresh bound.
// Past the bound the re-exec waits for the next moment with no pass in flight.
// A failed re-exec holds nothing.
// The hold's start, its lift at the bound and its end on a tick that does not read the binary replaced each log one line,
// and each of the two ending lines names how long the hold stood.
func (d *daemon) holdsPassesForReexec(now time.Time) bool {
	if d.deps.BinaryReplaced == nil || d.reexecFailed {
		d.reexecHeldSince = time.Time{}
		return false
	}
	if !d.deps.BinaryReplaced() {
		if d.passesHeld {
			d.logOwn(now, fmt.Sprintf("the hold for the re-exec ended after %s: the lym binary did not read replaced on this tick", now.Sub(d.reexecHeldSince).Round(time.Second)))
		}
		d.reexecHeldSince = time.Time{}
		return false
	}
	if d.reexecHeldSince.IsZero() {
		d.reexecHeldSince = now
		d.logOwn(now, fmt.Sprintf("a replaced lym binary holds every pass until the re-exec, for %s at most", reexecHoldBound))
	}
	held := now.Sub(d.reexecHeldSince) < reexecHoldBound
	if !held && d.passesHeld {
		d.logOwn(now, fmt.Sprintf("passes start again: the hold for the re-exec stood %s; the re-exec waits for a moment with no pass in flight", now.Sub(d.reexecHeldSince).Round(time.Second)))
	}
	return held
}
