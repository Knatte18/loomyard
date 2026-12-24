// teardown_helper_test.go holds the lock helper for tests of more than one tier.

package pairteardown

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/lock"
)

// mustHoldLock takes the exclusive lock at lockPath.
func mustHoldLock(t *testing.T, lockPath string) *lock.FileLock {
	t.Helper()
	held, ok, err := lock.TryAcquireWriteLock(lockPath)
	if err != nil || !ok {
		t.Fatalf("TryAcquireWriteLock(%s) = %v, %v; want the lock", lockPath, ok, err)
	}
	return held
}
