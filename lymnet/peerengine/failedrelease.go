// failedrelease.go keeps the record of the release whose farm server failed to start on this machine.

package peerengine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Knatte18/lymnet/internal/records"
	"github.com/Knatte18/lymnet/netdirs"
)

// FailedRelease is a release that was put in for the farm user and whose farm server failed to start.
type FailedRelease struct {
	// Serial is the release's serial.
	Serial uint64 `json:"serial"`
	// Cause says why the server failed to start.
	Cause string `json:"cause"`
}

// failedReleasePath returns the path of the record of the failed release, which lies beside the peer record.
func (d Dirs) failedReleasePath() string {
	return filepath.Join(d.State, netdirs.PeersDirName, netdirs.FarmFailedReleaseName)
}

// ReadFailedRelease returns the failed release this machine holds a record of, and reports whether it holds one.
func ReadFailedRelease(dirs Dirs) (FailedRelease, bool, error) {
	return readDocument[FailedRelease](dirs.failedReleasePath(), "failed release record")
}

// RecordFailedRelease records failed in place of any release recorded before.
func RecordFailedRelease(dirs Dirs, failed FailedRelease) error {
	path := dirs.failedReleasePath()
	if err := records.WriteJSON(path, path+".lock", failed); err != nil {
		return fmt.Errorf("write the failed release record: %w", err)
	}
	return nil
}

// LiftFailedRelease removes the record of a failed release, when there is one.
func LiftFailedRelease(dirs Dirs) error {
	if err := os.Remove(dirs.failedReleasePath()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("lift the failed release: %w", err)
	}
	return nil
}
