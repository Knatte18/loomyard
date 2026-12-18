// nofollow.go acquires exclusive locks on lock files that sit in a directory another process writes.
// The lock file is opened without following a symlink, and excludes the holders of the other exclusive acquires.

package lock

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/lock/oslock"
)

// AcquireWriteLockNoFollow acquires an exclusive lock on the file rel below dir, blocking until available.
// It follows no symlink in opening the file, and refuses one standing at the lock path or on the way to it.
func AcquireWriteLockNoFollow(dir, rel string) (*FileLock, error) {
	held, _, err := acquireNoFollow(dir, rel, true)
	return held, err
}

// TryAcquireWriteLockNoFollow is AcquireWriteLockNoFollow without blocking.
// It reports (lock, true, nil) on success, and (nil, false, nil) when already held.
func TryAcquireWriteLockNoFollow(dir, rel string) (*FileLock, bool, error) {
	return acquireNoFollow(dir, rel, false)
}

func acquireNoFollow(dir, rel string, wait bool) (*FileLock, bool, error) {
	if err := refuseTrackedTree(filepath.Join(dir, rel)); err != nil {
		return nil, false, err
	}
	file, err := fsx.OpenBelow(dir, rel, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, false, fmt.Errorf("acquire write lock: %w", err)
	}
	held, locked, err := oslock.LockFile(file, wait)
	if err != nil || !locked {
		file.Close()
		return nil, false, err
	}
	return held, true, nil
}
