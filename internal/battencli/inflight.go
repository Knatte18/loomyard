// inflight.go reads a child's in-flight arbiter and tackler markers against its pair's reed directory.
// They show whether an agent is still settling the child's stop, for the batten notice hold.

package battencli

import (
	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/sheddriver"
)

// arbiterInFlightFrom returns the child's in-flight arbiter, with the deadline of the marker readMarker reads,
// and reports whether it was found.
// It is not found when the task worktree is absent, which a false present says, or when the marker is absent.
// Alive is true when a live row of the pair's reed directory, whose rows directory lists,
// carries the marker's strand guid;
// a directory with no live row, as with no reed session, reads as not alive.
// A marker with no strand guid also reads alive:
// it is written before the agent starts and gets its strand only once the start returns.
func arbiterInFlightFrom(present bool, readMarker func() (loomengine.ArbiterMarker, bool, error), directory func() ([]reedengine.DirectoryRow, error)) (battenshed.ChildArbiter, bool, error) {
	if !present {
		return battenshed.ChildArbiter{}, false, nil
	}
	marker, found, err := readMarker()
	if err != nil || !found {
		return battenshed.ChildArbiter{}, false, err
	}
	if marker.StrandGUID == "" {
		return battenshed.ChildArbiter{Deadline: marker.Deadline, Alive: true}, true, nil
	}
	rows, err := directory()
	if err != nil {
		return battenshed.ChildArbiter{}, false, err
	}
	for _, row := range rows {
		if row.Live && row.GUID == marker.StrandGUID {
			return battenshed.ChildArbiter{Deadline: marker.Deadline, Alive: true}, true, nil
		}
	}
	return battenshed.ChildArbiter{Deadline: marker.Deadline}, true, nil
}

// readTacklerAsArbiterMarker reads the tackler marker at path as an arbiter marker of its attempt, strand and deadline.
func readTacklerAsArbiterMarker(path string) (loomengine.ArbiterMarker, bool, error) {
	marker, found, err := sheddriver.ReadTacklerMarker(path)
	if err != nil || !found {
		return loomengine.ArbiterMarker{}, false, err
	}
	return loomengine.ArbiterMarker{Attempt: marker.Attempt, StrandGUID: marker.StrandGUID, Deadline: marker.Deadline}, true, nil
}
