// inflight.go reads a child's in-flight arbiter and tackler markers against its pair's reed directory.
// The batten notice hold uses them to wait on an agent still settling the child's stop.

package battencli

import (
	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/sheddriver"
)

// arbiterInFlightFrom reads the child's in-flight arbiter marker through readMarker and reports its deadline.
// Alive is true when a live row of the pair's reed directory carries the marker's strand guid.
// A marker with no strand guid also reads alive, without reading the directory:
// it is written before the agent starts and gets its strand only once the start returns.
// An absent task worktree and an absent marker are not found;
// a marker read error and a directory read error are returned unchanged.
// A directory with no live row, as with no reed session, reads as not alive.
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
// One reader then serves both in-flight seams.
func readTacklerAsArbiterMarker(path string) (loomengine.ArbiterMarker, bool, error) {
	marker, found, err := sheddriver.ReadTacklerMarker(path)
	if err != nil || !found {
		return loomengine.ArbiterMarker{}, false, err
	}
	return loomengine.ArbiterMarker{Attempt: marker.Attempt, StrandGUID: marker.StrandGUID, Deadline: marker.Deadline}, true, nil
}
