// moverecord.go holds the move record an anchor change leaves in its weft's lock directory, and the stop it raises.

package fabricengine

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/state"
)

const moveLockFile = "anchor-move.lock"

// moveLockPath returns the lock the process carrying out an anchor change holds for the whole change.
func moveLockPath(weftPath string) string {
	return filepath.Join(fabriclayout.RecordsLockDirPath(weftPath), moveLockFile)
}

// moveRecordStateLockPath returns the lock that guards reads and writes of the record file itself.
func moveRecordStateLockPath(weftPath string) string {
	return fabriclayout.MoveRecordPath(weftPath) + ".lock"
}

// ReadMoveRecord reads the move record of the weft worktree at weftPath.
// An absent record reports found false and creates nothing on disk.
func ReadMoveRecord(weftPath string) (record fabriclayout.MoveRecord, found bool, err error) {
	path := fabriclayout.MoveRecordPath(weftPath)
	if _, statErr := os.Stat(path); os.IsNotExist(statErr) {
		return fabriclayout.MoveRecord{}, false, nil
	}
	record, found, err = state.ReadJSON[fabriclayout.MoveRecord](path, moveRecordStateLockPath(weftPath))
	if err != nil {
		return fabriclayout.MoveRecord{}, false, fmt.Errorf("fabricengine: read the move record in %s: %w", weftPath, err)
	}
	return record, found, nil
}

// RemoveMoveRecord removes the move record of the weft worktree at weftPath, and does nothing when none exists.
func RemoveMoveRecord(weftPath string) error {
	if err := os.Remove(fabriclayout.MoveRecordPath(weftPath)); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("fabricengine: remove the move record in %s: %w", weftPath, err)
	}
	return nil
}

// MoveInProgress reports whether the weft worktree at weftPath, the weft of the worktree slug, carries a move record.
// With one it returns the way forward.
// The choice depends on whether the move lock is held and whether the record names its live holder.
func MoveInProgress(slug, weftPath string) (wayForward string, standing bool, err error) {
	record, found, err := ReadMoveRecord(weftPath)
	if err != nil || !found {
		return "", false, err
	}
	moveLock, acquired, err := lock.TryAcquireWriteLock(moveLockPath(weftPath))
	if err != nil {
		return "", false, fmt.Errorf("fabricengine: probe the move lock in %s: %w", weftPath, err)
	}
	if acquired {
		if err := moveLock.Release(); err != nil {
			return "", false, fmt.Errorf("fabricengine: release the move lock probe in %s: %w", weftPath, err)
		}
	}
	holderLive := !acquired && recordNamesLiveHolder(record)
	return fabriccore.MoveRecordWayForward(slug, record, !acquired, holderLive), true, nil
}

// recordNamesLiveHolder reports whether the process and start time in record are a live process.
// A record left by a killed run, or not yet rewritten by the run now holding the lock, names none.
func recordNamesLiveHolder(record fabriclayout.MoveRecord) bool {
	return parentlock.ProcessAlive(record.PID, record.StartTime)
}

// moveRecordStop returns the stop for a weft worktree that carries a move record, and nil when it does not.
func moveRecordStop(weftPath string) (*AnchorStopError, error) {
	slug, ok := fabriclayout.WeftWarpSlug(filepath.Base(weftPath))
	if !ok {
		return nil, fmt.Errorf("fabricengine: %s is no weft sibling worktree", weftPath)
	}
	wayForward, standing, err := MoveInProgress(slug, weftPath)
	if err != nil || !standing {
		return nil, err
	}
	return &AnchorStopError{
		Reason:     "a change of the weft's anchor stands",
		WayForward: wayForward,
	}, nil
}
