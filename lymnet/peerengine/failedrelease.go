// failedrelease.go keeps the record of the release whose farm server failed to start on this machine.
// Beside it lies the mark of the last lift, which tells a start under way that a retry was asked for.

package peerengine

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Knatte18/lymnet/internal/filelock"
	"github.com/Knatte18/lymnet/internal/records"
	"github.com/Knatte18/lymnet/netdirs"
)

const (
	// peersDirMode is the mode of the peers directory a lift makes when it is missing.
	peersDirMode fs.FileMode = 0o755
	// liftMarkMode is the mode of the file that holds the lift mark.
	liftMarkMode fs.FileMode = 0o600
)

// errLiftedSince stops the write of a failed release that was lifted after its start began.
var errLiftedSince = errors.New("the failed release was lifted since the start began")

// FailedRelease is a release that was put in for the farm user and whose farm server failed to start.
type FailedRelease struct {
	Serial uint64 `json:"serial"`

	Cause string `json:"cause"`
}

// LiftMark tells one lift of the failed release from every other.
// The zero LiftMark is that of a machine where nothing was ever lifted.
type LiftMark string

// failedReleasePath returns the path of the record of the failed release, which lies beside the peer record.
func (d Dirs) failedReleasePath() string {
	return filepath.Join(d.State, netdirs.PeersDirName, netdirs.FarmFailedReleaseName)
}

// failedReleaseLockPath returns the path of the lock that every change of the failed release and its lift mark holds.
func (d Dirs) failedReleaseLockPath() string {
	return d.failedReleasePath() + ".lock"
}

// liftMarkPath returns the path of the file that holds the mark of the last lift.
func (d Dirs) liftMarkPath() string {
	return filepath.Join(d.State, netdirs.PeersDirName, netdirs.FarmReleaseLiftName)
}

// ReadFailedRelease returns the failed release this machine holds a record of, and reports whether it holds one.
func ReadFailedRelease(dirs Dirs) (FailedRelease, bool, error) {
	return readDocument[FailedRelease](dirs.failedReleasePath(), "failed release record")
}

// ReadLiftMark returns the mark of the last lift of a failed release on this machine.
func ReadLiftMark(dirs Dirs) (LiftMark, error) {
	mark, err := os.ReadFile(dirs.liftMarkPath())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("read the mark of the last lifted release: %w", err)
	}
	return LiftMark(mark), nil
}

// RecordFailedRelease records failed in place of any release recorded before, and reports whether it did.
// It records nothing when a lift came after the one that before marks.
// The caller reads before ahead of the start that failed.
func RecordFailedRelease(dirs Dirs, failed FailedRelease, before LiftMark) (bool, error) {
	err := records.UpdateJSON(dirs.failedReleasePath(), dirs.failedReleaseLockPath(),
		func(FailedRelease, bool) (FailedRelease, error) {
			last, err := ReadLiftMark(dirs)
			if err != nil {
				return FailedRelease{}, err
			}
			if last != before {
				return FailedRelease{}, errLiftedSince
			}
			return failed, nil
		})
	if errors.Is(err, errLiftedSince) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("write the failed release record: %w", err)
	}
	return true, nil
}

// LiftFailedRelease removes the record of a failed release, when there is one.
// It changes the lift mark also when there is none, so a start under way records no failure afterwards.
func LiftFailedRelease(dirs Dirs) error {
	path := dirs.failedReleasePath()
	if err := os.MkdirAll(filepath.Dir(path), peersDirMode); err != nil {
		return fmt.Errorf("lift the failed release: %w", err)
	}
	lock, err := filelock.Acquire(dirs.failedReleaseLockPath())
	if err != nil {
		return fmt.Errorf("lift the failed release: %w", err)
	}
	defer lock.Release()

	if err := records.WriteFile(dirs.liftMarkPath(), []byte(rand.Text()), liftMarkMode); err != nil {
		return fmt.Errorf("mark the lift of the failed release: %w", err)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("lift the failed release: %w", err)
	}
	return nil
}
