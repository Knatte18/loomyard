// teardown_helper_test.go holds the lock helper that tests of more than one tier share.

package pairteardown

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/lock"
)

// mustHoldLock takes the exclusive lock at lockPath and fails the test when it cannot.
func mustHoldLock(t *testing.T, lockPath string) *lock.FileLock {
	t.Helper()
	held, ok, err := lock.TryAcquireWriteLock(lockPath)
	if err != nil || !ok {
		t.Fatalf("TryAcquireWriteLock(%s) = %v, %v; want the lock", lockPath, ok, err)
	}
	return held
}
