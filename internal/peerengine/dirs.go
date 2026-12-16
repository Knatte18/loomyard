// dirs.go names the directories and files the peer record, its locks and the policy file live in.

package peerengine

import (
	"fmt"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/lymrelease"
)

// recordLockSuffix follows the record's path in the name of the lock that guards it.
const recordLockSuffix = ".lock"

// Dirs holds the places the package reads and writes.
type Dirs struct {
	// Release holds the credential directory that keeps this machine's keys, and the pin and release key it trusts.
	Release lymrelease.Dirs
	// State is the per-user lym state directory the peer record lies under.
	State string
	// PolicyFile is the path of the policy file a farm-user machine keeps apart from the record.
	PolicyFile string
}

// UserDirs resolves the places of the current user.
// It returns an error when the environment names no state directory.
func UserDirs() (Dirs, error) {
	release, err := lymrelease.UserDirs()
	if err != nil {
		return Dirs{}, fmt.Errorf("resolve peer directories: %w", err)
	}
	return Dirs{
		Release:    release,
		State:      release.State,
		PolicyFile: filepath.Join(lymdirs.FarmPolicyDir, lymdirs.FarmPolicyFileName),
	}, nil
}

// RecordPath returns the path of the machine-wide peer record.
func (d Dirs) RecordPath() string {
	return filepath.Join(d.State, lymdirs.PeersDirName, lymdirs.PeerRecordName)
}

func (d Dirs) recordLockPath() string {
	return d.RecordPath() + recordLockSuffix
}
