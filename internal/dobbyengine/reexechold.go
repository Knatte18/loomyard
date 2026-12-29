// reexechold.go holds the bound of an owed re-exec's hold on every pass, and the hold of a replaced lym binary.
// It also posts the notice of a re-exec that could not take its lock.

package dobbyengine

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

// reexecHoldBound is how long one hold of an owed re-exec on every pass lasts at most.
// A replaced lym binary owes such a re-exec, and so does a pass that panicked or was given up.
// A deploy follows every landing, and the re-exec waits for every pass in flight.
// Without a bound, each landing would hold every run's next pass until the longest pass in flight ends.
// The bound sits between the common short holds and the long ones a long pass in flight causes,
// so it cuts only the long ones.
const reexecHoldBound = 4 * time.Minute

// holdsPassesForReexec reports whether a replaced lym binary holds the passes of the tick at now.
// A hold starts at a tick that reads the binary replaced and lasts at most a set bound.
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
		if d.passesHeld && !d.reexecHeldSince.IsZero() {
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

// postRefusedReexec posts the notice for a re-exec that could not take its lock.
// It posts nothing when the state record no longer holds this pid, which means another dobby runs.
func (d *daemon) postRefusedReexec(ctx context.Context) {
	record, found, err := ReadState(d.geom.StatePath)
	if err != nil {
		logger.Warn("dobbyengine: the state record is unreadable after a refused re-exec; no notice is posted", "worktree", d.geom.WorktreeName, "error", err)
		return
	}
	if found && record.PID == os.Getpid() {
		d.post(ctx, d.geom.WorktreeName+": the dobby could not take its lock after a re-exec; way forward: run lym beam status, and once it shows the dobby not alive, run lym beam start")
	}
}
