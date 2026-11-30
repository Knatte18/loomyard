// state.go declares the listener's files, its state record with the token digest it holds,
// and the probe of whether a listener runs.

package farmlisten

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/state"
)

// Paths are the listener's files under a hub's never-tracked directory.
type Paths struct {
	State string
	Lock  string
	Log   string
}

// NewPaths returns the listener's files in the farm directory under hubScratchDir.
func NewPaths(hubScratchDir string) Paths {
	dir := filepath.Join(hubScratchDir, lymdirs.FarmDirName)
	return Paths{
		State: filepath.Join(dir, lymdirs.FarmListenerStateName),
		Lock:  filepath.Join(dir, lymdirs.FarmListenerLockName),
		Log:   filepath.Join(dir, lymdirs.FarmListenerLogName),
	}
}

// State is what the listener last recorded about itself.
type State struct {
	PID int `json:"pid"`
	// Address is the listen address as the listener was told it.
	Address string `json:"address"`
	// TokenSHA256 is the digest of the token the listener serves, as TokenDigest returns it.
	TokenSHA256 string `json:"token_sha256"`
	// BindCause says why the listener could not bind, with the way forward; empty once it is bound.
	BindCause string `json:"bind_cause,omitempty"`
	// Farms are the connected farms, ordered by machine.
	Farms []Farm `json:"farms"`
}

// Farm is one connected farm.
type Farm struct {
	Machine  string `json:"machine"`
	BuildID  string `json:"build_id"`
	Protocol int    `json:"protocol_version"`
	Slots    int    `json:"slots"`
	// Since is when the held connection was made.
	Since time.Time `json:"since"`
}

// TokenDigest returns the SHA-256 of a farm token in hex.
// It tells whether a listener serves a given token without recording the token.
func TokenDigest(token []byte) string {
	digest := sha256.Sum256(token)
	return hex.EncodeToString(digest[:])
}

// Held reports whether a running listener holds the lock of paths.
// A state record outlives its listener and names a pid the system may reuse, so only the lock tells.
func Held(paths Paths) (bool, error) {
	if _, err := os.Stat(paths.Lock); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, fmt.Errorf("farmlisten: stat the listener lock: %w", err)
	}
	probe, free, err := lock.TryAcquireReadLock(paths.Lock)
	if err != nil {
		return false, fmt.Errorf("farmlisten: probe the listener lock: %w", err)
	}
	if !free {
		return true, nil
	}
	return false, probe.Release()
}

// ReadState returns the listener's state record.
// It reports false with no error when none exists.
func ReadState(paths Paths) (State, bool, error) {
	return state.ReadJSON[State](paths.State, stateLockPath(paths))
}

// writeState replaces the state record with record, readable by its owner alone.
func writeState(paths Paths, record State) error {
	return state.WriteJSON(paths.State, stateLockPath(paths), record)
}

// stateLockPath returns the lock that guards the state record, which is never tracked and so sits beside it.
func stateLockPath(paths Paths) string {
	return paths.State + ".lock"
}
