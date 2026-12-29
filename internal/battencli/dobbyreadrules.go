// dobbyreadrules.go holds the pure rules of what a dobby's run listing reads off a run:
// whether its child drives, whether an action holds its landing and whether a reading of it still stands.

package battencli

import (
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
)

// driveFacts is what was read of a run before judging whether its child drives.
// A fact left unread is false.
type driveFacts struct {
	// running reports that the run is running, and childRunning that the child's status is found and reads running.
	running, childRunning bool
	// lockHeld reports that the child's driver lock or its run lock is held.
	lockHeld bool
	// driverLive reports that the beat of the child's loop waiter is live.
	driverLive bool
	// watchesNothing reports that no parent lock record names the run and its batten-watched marker is in step.
	watchesNothing bool
}

// childDrives reports whether the child of a run drives: it is at work,
// and the run is owed no batten pass.
func childDrives(f driveFacts) bool {
	return f.running && f.childRunning && (f.lockHeld || f.driverLive) && f.watchesNothing
}

// landingHeld reports whether the run behind task stands at Finalize while an action of entries holds its landing.
// entries are the board's entries.
func landingHeld(entries []boardengine.Task, task boardengine.Task) bool {
	row, isRun := boardengine.RunStatusProducer(task.Status)
	return isRun && row == loomshed.NameFinalize && len(boardengine.HoldingActions(entries, task.Slug)) > 0
}

// statusSteady reports whether a judgment stands:
// the child status's modification time did not move from before the judgment to after it.
func statusSteady(before, after time.Time) bool {
	return after.Equal(before)
}

// listingCurrent reports whether a live dobby's saved run listing is used in place of a read of the run files.
// It is when the reader does not ignore it, a listing was found,
// and its pid and start ticks are the process record's.
func listingCurrent(alive, ignore, found bool, listingPID, recordPID int, listingTicks, recordTicks string) bool {
	return alive && !ignore && found && listingPID == recordPID && listingTicks == recordTicks
}
