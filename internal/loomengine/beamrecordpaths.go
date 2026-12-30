// beamrecordpaths.go declares the paths of a beam's ready and landing records and of the locks that guard them.
// Only lym writes these records, so they lie apart from the landing directory, which an agent writes in.

package loomengine

import (
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/agentdirs"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// The names of the directory under `_lym` that holds a beam's records, and of the records in it.
const (
	beamRecordsDirName  = "beam"
	beamReadyFileName   = "beam-ready.json"
	beamLandingFileName = "beam-landing.json"
)

// BeamRecordsDirRel returns the path of the directory of a beam's records, `_lym/beam`, relative to the anchor.
func BeamRecordsDirRel() string {
	return filepath.Join(lymdirs.LymDirName, beamRecordsDirName)
}

// BeamRecordMoves returns the move of each record of a beam from the place an earlier build kept it in.
// The paths are relative to the worktree anchor.
func BeamRecordMoves() []agentdirs.Moved {
	var moves []agentdirs.Moved
	for _, name := range []string{beamReadyFileName, beamLandingFileName} {
		moves = append(moves, agentdirs.Moved{From: filepath.Join(LandingDirRel(), name), To: filepath.Join(BeamRecordsDirRel(), name)})
	}
	return moves
}

// BeamReadyPath returns the path of the ready record of the beam whose pair is at l.
func BeamReadyPath(l *lymcwd.Location) string {
	return beamRecordPath(l, beamReadyFileName)
}

// BeamReadyLockPath returns the lock path that guards the ready record of the beam at l.
// It lies at the mirrored, never-tracked path under the dot-lym directory.
func BeamReadyLockPath(l *lymcwd.Location) string {
	return filepath.Join(l.AnchorPath(), lymdirs.DotLymDirName, beamRecordsDirName, beamReadyFileName+".lock")
}

// BeamLandingPath returns the path of the landing record of the beam whose pair is at l.
func BeamLandingPath(l *lymcwd.Location) string {
	return beamRecordPath(l, beamLandingFileName)
}

// BeamLandingLockPath returns the lock path that guards the landing record of the beam at l.
// It lies under the checkout's never-tracked lock directory.
func BeamLandingLockPath(l *lymcwd.Location) string {
	return lock.TrackedFileLockPath(filepath.Join(l.AnchorPath(), BeamRecordsDirRel(), beamLandingFileName), ".lock")
}

// beamRecordPath returns the path of the record name of the beam at l.
// A record an earlier build left in the landing directory is read there until the beam is settled.
func beamRecordPath(l *lymcwd.Location, name string) string {
	path := filepath.Join(l.AnchorPath(), BeamRecordsDirRel(), name)
	if agentdirs.Settled(l.AnchorPath()) {
		return path
	}
	if _, err := os.Stat(path); err == nil {
		return path
	}
	earlier := filepath.Join(LandingDir(l), name)
	if _, err := os.Stat(earlier); err == nil {
		return earlier
	}
	return path
}
