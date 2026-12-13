// foreignwaits.go reads the dobby's waits on other hubs' board entries:
// it refreshes the board's record of them and lists the waits of the entries one dobby drives.

package battencli

import (
	"fmt"
	"maps"
	"slices"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// DobbyForeignWaits returns the read of the waits on other hubs' entries of one dobby:
// the dobby of the beam beamSlug, or the prime's for an empty beamSlug.
// Each read refreshes the record of the other hubs' entries that dobby waits on.
// Those are the waits of the open entries it drives among the entries of the board at boardDir.
// It reads each such hub's board from that hub's Bolt checkout, found through this machine's record of hubs;
// it writes nothing to that hub.
// The record is saved on the board of the hub of prime, and a changed one renders its board files again.
// The read returns the waits of the open entries that dobby drives, in depends_on value order.
// It returns them beside the error of a read that saved the record and could not render the board files.
func DobbyForeignWaits(prime *lymcwd.Location, boardDir, beamSlug string) func() ([]dobbyengine.ForeignWait, error) {
	return func() ([]dobbyengine.ForeignWait, error) {
		entries, err := boardengine.ReadTasks(boardDir)
		if err != nil {
			return nil, fmt.Errorf("read the board: %w", err)
		}
		board, err := boardengine.OpenHub(prime.HubPath)
		if err != nil {
			return nil, fmt.Errorf("open the board: %w", err)
		}
		record, err := board.RefreshForeignWaits(readHubBoard, func(entries []boardengine.Task) []string {
			return slices.Sorted(maps.Keys(driverWaiters(entries, beamSlug)))
		})
		if err != nil {
			err = fmt.Errorf("refresh the waits on other hubs' entries: %w", err)
			if record.Entries == nil {
				return nil, err
			}
		}
		return driverWaits(entries, record, beamSlug), err
	}
}

// driverWaiters returns the open entries the dobby of the beam beamSlug drives that wait on another hub's entry.
// They are keyed by depends_on value.
func driverWaiters(entries []boardengine.Task, beamSlug string) map[string][]string {
	waiters := map[string][]string{}
	for _, entry := range entries {
		if boardengine.IsDoneStatus(entry.Status) || boardengine.DrivingBeam(entries, entry.Slug) != beamSlug {
			continue
		}
		for _, dep := range entry.DependsOn {
			if _, _, foreign := boardengine.ParseForeignRef(dep); foreign {
				waiters[dep] = append(waiters[dep], entry.Slug)
			}
		}
	}
	return waiters
}

// driverWaits returns the waits on other hubs' entries of the open entries the dobby of the beam beamSlug drives.
// Each carries what record holds of its entry, and they come in depends_on value order.
func driverWaits(entries []boardengine.Task, record boardengine.ForeignRecord, beamSlug string) []dobbyengine.ForeignWait {
	waiters := driverWaiters(entries, beamSlug)
	waits := make([]dobbyengine.ForeignWait, 0, len(waiters))
	for _, ref := range slices.Sorted(maps.Keys(waiters)) {
		entry := record.Entries[ref]
		waits = append(waits, dobbyengine.ForeignWait{Ref: ref, Handle: entry.Handle, State: entry.State, Waiters: waiters[ref]})
	}
	return waits
}

// readHubBoard reads the entries of the board of the hub whose shortname this machine's record of hubs resolves.
func readHubBoard(hub string) ([]boardengine.Task, error) {
	hubPath, err := creelcli.HubPathOf(hub)
	if err != nil {
		return nil, err
	}
	return boardengine.ReadTasks(fabriclayout.BoardDir(hubPath))
}
