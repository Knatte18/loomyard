// lock.go holds the advisory file locks, exclusive and shared, that lym processes take to coordinate with each other.
// Every acquire refuses a lock path inside a tracked lym directory or a tracked directory of the Bolt checkout.
// That keeps every lock file out of the changes a commit stages.

package lock

import (
	"time"

	"github.com/Knatte18/loomyard/internal/lock/oslock"
)

// ProbeGrace is how long an acquirer waits on a held lock before it refuses.
// A read-only probe takes the lock only briefly, to learn whether it is held.
// The wait keeps the acquirer from refusing over that probe.
const ProbeGrace = 250 * time.Millisecond

// FileLock is a held file-based advisory lock, exclusive or shared.
type FileLock = oslock.Lock

// AcquireWriteLock acquires an exclusive lock, blocking until available.
func AcquireWriteLock(lockPath string) (*FileLock, error) {
	if err := refuseTrackedTree(lockPath); err != nil {
		return nil, err
	}
	return oslock.AcquireWrite(lockPath)
}

// TryAcquireWriteLock attempts to acquire an exclusive lock without blocking.
// It reports (lock, true, nil) on success, and (nil, false, nil) when already held (not an error).
func TryAcquireWriteLock(lockPath string) (*FileLock, bool, error) {
	if err := refuseTrackedTree(lockPath); err != nil {
		return nil, false, err
	}
	return oslock.TryAcquireWrite(lockPath)
}

// AcquireWriteLockWithin acquires an exclusive lock, waiting at most wait for it.
// It reports (lock, true, nil) on success.
// It reports (nil, false, nil) when the lock is still held once wait runs out, and that is not an error.
func AcquireWriteLockWithin(lockPath string, wait time.Duration) (*FileLock, bool, error) {
	if err := refuseTrackedTree(lockPath); err != nil {
		return nil, false, err
	}
	return oslock.AcquireWriteWithin(lockPath, wait)
}

// AcquireReadLock acquires a shared lock, blocking until available.
func AcquireReadLock(lockPath string) (*FileLock, error) {
	if err := refuseTrackedTree(lockPath); err != nil {
		return nil, err
	}
	return oslock.AcquireRead(lockPath)
}

// TryAcquireReadLock attempts to acquire a shared lock without blocking.
// It reports (lock, true, nil) on success, and (nil, false, nil) when an exclusive holder has it (not an error).
func TryAcquireReadLock(lockPath string) (*FileLock, bool, error) {
	if err := refuseTrackedTree(lockPath); err != nil {
		return nil, false, err
	}
	return oslock.TryAcquireRead(lockPath)
}
