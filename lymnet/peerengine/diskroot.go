// diskroot.go holds what the farm machine's operator allows its farm on disk, and the bound that follows from it.

package peerengine

import (
	"time"

	"github.com/Knatte18/lymnet/internal/records"
)

// DefaultDiskRootBoundMB is the most MB the farm's disk root may hold on a machine whose operator set no bound.
// Half of the disk's free space bounds the root instead where that is less.
const DefaultDiskRootBoundMB = 200 << 10

// DiskRootSettings is what a farm machine allows its farm to keep on disk.
// The zero DiskRootSettings allows disk within the default bound.
type DiskRootSettings struct {
	// Off keeps every hub's files in RAM, also those of a hub that wants disk.
	Off bool `json:"off,omitempty"`
	// SetBoundMB is the bound in MB the operator set, 0 for the default one.
	SetBoundMB int64 `json:"bound_mb,omitempty"`
	// EmptyBefore is when the operator last asked for an empty disk root, zero while no one has.
	// What was last used before it goes, except what a run under way may use.
	// A server can be running when it is set.
	// Its first clean-up with no run on disk beside it then also removes what was used after this time.
	EmptyBefore time.Time `json:"empty_before,omitzero"`
}

// BoundMB returns the most MB the disk root may hold, the files of its runs included.
// availableMB is the disk's free space together with what the root holds already.
// So a root that fills does not lower its own bound.
func (s DiskRootSettings) BoundMB(availableMB int64) int64 {
	if s.SetBoundMB > 0 {
		return s.SetBoundMB
	}
	return min(DefaultDiskRootBoundMB, availableMB/2)
}

// SetDiskRoot records what change makes of this machine's disk root settings.
// It rewrites the policy in the same step.
// It returns the record as this call wrote it.
func SetDiskRoot(dirs Dirs, change func(DiskRootSettings) DiskRootSettings, farmUser bool) (Record, PolicyWrite, error) {
	var written PolicyWrite
	var result Record
	err := records.UpdateJSON(dirs.RecordPath(), dirs.recordLockPath(), func(current Record, _ bool) (Record, error) {
		next := current
		next.DiskRoot = change(current.DiskRoot)
		var err error
		if written, err = writePolicy(dirs, next, farmUser); err != nil {
			return Record{}, err
		}
		result = next
		return next, nil
	})
	if err != nil {
		return Record{}, PolicyNone, err
	}
	return result, written, nil
}
