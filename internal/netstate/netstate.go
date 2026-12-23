// netstate.go returns the release and peer places of the current user.
// It also holds and probes the lock that says a production deploy that signs releases is installing and signing.

package netstate

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/peerengine"
)

// ReleaseDirs returns the current user's directories a release is kept, pinned and signed from.
// It returns an error when the environment names no state directory.
func ReleaseDirs() (lymrelease.Dirs, error) {
	state, err := standalonestate.UserStateDir()
	if err != nil {
		return lymrelease.Dirs{}, err
	}
	return lymrelease.UserDirs(state), nil
}

// PeerDirs returns the current user's places of the peer record, the keys and the policy file.
// It returns an error when the environment names no state directory.
func PeerDirs() (peerengine.Dirs, error) {
	state, err := standalonestate.UserStateDir()
	if err != nil {
		return peerengine.Dirs{}, fmt.Errorf("resolve peer directories: %w", err)
	}
	return peerengine.UserDirs(state), nil
}

// DeployLockPath returns the current user's lock that a signing production deploy holds while it installs and signs.
// It returns an error when the environment names no state directory.
func DeployLockPath() (string, error) {
	state, err := standalonestate.UserStateDir()
	if err != nil {
		return "", fmt.Errorf("resolve the deploy lock: %w", err)
	}
	return filepath.Join(state, lymdirs.DeployDirName, lymdirs.DeployLockName), nil
}

// HoldDeployLock takes the deploy lock at path shared, so that deploys running at once each hold it.
// The lock is free again once it is released or its process ends.
func HoldDeployLock(path string) (*lock.FileLock, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("make the deploy lock's directory: %w", err)
	}
	return lock.AcquireReadLock(path)
}

// DeployRunning reports whether a deploy holds the deploy lock at path, as it does while it installs and signs.
// A path with no lock file, the empty path among them, has no holder.
func DeployRunning(path string) (bool, error) {
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, fmt.Errorf("stat the deploy lock: %w", err)
	}
	probe, free, err := lock.TryAcquireWriteLock(path)
	if err != nil {
		return false, fmt.Errorf("probe the deploy lock: %w", err)
	}
	if !free {
		return true, nil
	}
	return false, probe.Release()
}
