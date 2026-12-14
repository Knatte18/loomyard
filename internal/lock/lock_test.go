// lock_test.go holds the unit tests for file locking in lock.go.
// They cover acquire and release, and exclusive-lock contention between holders.

package lock_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestAcquireWriteLock(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tmpDir := t.TempDir()

	t.Run("acquires lock and creates lock file", func(t *testing.T) {
		lockPath := filepath.Join(tmpDir, "test.lock")

		lock, err := lock.AcquireWriteLock(lockPath)
		if err != nil {
			t.Fatalf("AcquireWriteLock failed: %v", err)
		}
		defer lock.Release()

		_, err = os.Stat(lockPath)
		if err != nil {
			t.Fatalf("lock file not created: %v", err)
		}
	})

	t.Run("release succeeds after acquire", func(t *testing.T) {
		lockPath := filepath.Join(tmpDir, "test2.lock")

		lock, err := lock.AcquireWriteLock(lockPath)
		if err != nil {
			t.Fatalf("AcquireWriteLock failed: %v", err)
		}

		if err := lock.Release(); err != nil {
			t.Fatalf("Release failed: %v", err)
		}
	})

	t.Run("acquire after release succeeds", func(t *testing.T) {
		lockPath := filepath.Join(tmpDir, "test3.lock")

		lock1, err := lock.AcquireWriteLock(lockPath)
		if err != nil {
			t.Fatalf("first AcquireWriteLock failed: %v", err)
		}
		if err := lock1.Release(); err != nil {
			t.Fatalf("first Release failed: %v", err)
		}

		lock2, err := lock.AcquireWriteLock(lockPath)
		if err != nil {
			t.Fatalf("second AcquireWriteLock failed: %v", err)
		}
		defer lock2.Release()
	})
}

// TestTryAcquireWriteLock verifies non-blocking acquisition and contention reporting.
func TestTryAcquireWriteLock(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tmpDir := t.TempDir()

	// The no-follow acquire is built for Linux only.
	if runtime.GOOS == "linux" {
		t.Run("a no-follow acquire refuses a symlink and creates nothing at its target", func(t *testing.T) {
			dir := t.TempDir()
			target := filepath.Join(t.TempDir(), "planted")
			if err := os.Symlink(target, filepath.Join(dir, "linked.lock")); err != nil {
				t.Fatalf("Symlink() = %v", err)
			}

			held, err := lock.AcquireWriteLockNoFollow(dir, "linked.lock")

			if err == nil {
				held.Release()
				t.Fatalf("AcquireWriteLockNoFollow() over a symlink = nil error; want a refusal")
			}
			if _, statErr := os.Lstat(target); !os.IsNotExist(statErr) {
				t.Errorf("the link's target stands after the refusal (Lstat error = %v); want it absent", statErr)
			}
		})
	}

	t.Run("succeeds and creates the lock file", func(t *testing.T) {
		lockPath := filepath.Join(tmpDir, "try1.lock")

		l, ok, err := lock.TryAcquireWriteLock(lockPath)
		if err != nil {
			t.Fatalf("TryAcquireWriteLock() error = %v; want nil", err)
		}
		if !ok {
			t.Fatalf("TryAcquireWriteLock() ok = false; want true on an unheld path")
		}
		defer l.Release()

		if _, err := os.Stat(lockPath); err != nil {
			t.Fatalf("lock file not created: %v", err)
		}
	})

	t.Run("fails fast, without an error, against an already-held path", func(t *testing.T) {
		lockPath := filepath.Join(tmpDir, "try2.lock")

		first, ok, err := lock.TryAcquireWriteLock(lockPath)
		if err != nil || !ok {
			t.Fatalf("first TryAcquireWriteLock() = (%v, %v, %v); want (lock, true, nil)", first, ok, err)
		}
		defer first.Release()

		second, ok, err := lock.TryAcquireWriteLock(lockPath)
		if err != nil {
			t.Errorf("second TryAcquireWriteLock() error = %v; want nil (contention is not an error)", err)
		}
		if ok {
			t.Errorf("second TryAcquireWriteLock() ok = true; want false while the first lock is held")
		}
		if second != nil {
			t.Errorf("second TryAcquireWriteLock() lock = %v; want nil", second)
		}
	})

	t.Run("re-acquirable after release", func(t *testing.T) {
		lockPath := filepath.Join(tmpDir, "try3.lock")

		first, ok, err := lock.TryAcquireWriteLock(lockPath)
		if err != nil || !ok {
			t.Fatalf("first TryAcquireWriteLock() = (%v, %v, %v); want (lock, true, nil)", first, ok, err)
		}
		if err := first.Release(); err != nil {
			t.Fatalf("Release() error = %v; want nil", err)
		}

		second, ok, err := lock.TryAcquireWriteLock(lockPath)
		if err != nil || !ok {
			t.Fatalf("second TryAcquireWriteLock() = (%v, %v, %v); want (lock, true, nil) after release", second, ok, err)
		}
		defer second.Release()
	})
}

// TestAcquireWriteLockWithin verifies bounded acquisition.
// It succeeds on a free or released path, and expires without an error on a held one.
func TestAcquireWriteLockWithin(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name         string
		held         bool
		releaseAfter time.Duration
		wait         time.Duration
		wantLocked   bool
	}{
		{name: "free lock is acquired within the wait", wait: time.Minute, wantLocked: true},
		{name: "held lock expires without an error", held: true, wait: 50 * time.Millisecond, wantLocked: false},
		{name: "lock released during the wait is acquired", held: true, releaseAfter: 20 * time.Millisecond, wait: 2 * time.Second, wantLocked: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			lockPath := filepath.Join(t.TempDir(), "within.lock")
			if tt.held {
				holder, err := lock.AcquireWriteLock(lockPath)
				if err != nil {
					t.Fatalf("AcquireWriteLock() error = %v; want nil", err)
				}
				if tt.releaseAfter > 0 {
					time.AfterFunc(tt.releaseAfter, func() { holder.Release() })
				} else {
					defer holder.Release()
				}
			}

			got, ok, err := lock.AcquireWriteLockWithin(lockPath, tt.wait)
			if err != nil {
				t.Fatalf("AcquireWriteLockWithin() error = %v; want nil", err)
			}
			if ok != tt.wantLocked {
				t.Fatalf("AcquireWriteLockWithin() ok = %v; want %v", ok, tt.wantLocked)
			}
			if (got != nil) != tt.wantLocked {
				t.Fatalf("AcquireWriteLockWithin() lock = %v; want non-nil only when acquired", got)
			}
			if got != nil {
				got.Release()
			}
		})
	}
}

// TestTryAcquireReadLock verifies that shared holders coexist.
// An exclusive holder makes the attempt report false without an error,
// and the lock is acquirable once the exclusive holder releases.
func TestTryAcquireReadLock(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	lockPath := filepath.Join(t.TempDir(), "tryread.lock")

	first, ok, err := lock.TryAcquireReadLock(lockPath)
	if err != nil || !ok {
		t.Fatalf("first TryAcquireReadLock() = (%v, %v, %v); want (lock, true, nil)", first, ok, err)
	}
	second, ok, err := lock.TryAcquireReadLock(lockPath)
	if err != nil || !ok {
		t.Fatalf("second TryAcquireReadLock() = (%v, %v, %v); want (lock, true, nil) beside a shared holder", second, ok, err)
	}
	if err := first.Release(); err != nil {
		t.Fatalf("Release() error = %v; want nil", err)
	}
	if err := second.Release(); err != nil {
		t.Fatalf("Release() error = %v; want nil", err)
	}

	writer, err := lock.AcquireWriteLock(lockPath)
	if err != nil {
		t.Fatalf("AcquireWriteLock() error = %v; want nil", err)
	}
	blocked, ok, err := lock.TryAcquireReadLock(lockPath)
	if err != nil {
		t.Errorf("TryAcquireReadLock() error = %v; want nil (contention is not an error)", err)
	}
	if ok || blocked != nil {
		t.Errorf("TryAcquireReadLock() = (%v, %v); want (nil, false) against an exclusive holder", blocked, ok)
	}
	if err := writer.Release(); err != nil {
		t.Fatalf("Release() error = %v; want nil", err)
	}

	after, ok, err := lock.TryAcquireReadLock(lockPath)
	if err != nil || !ok {
		t.Fatalf("TryAcquireReadLock() after the exclusive release = (%v, %v, %v); want (lock, true, nil)", after, ok, err)
	}
	defer after.Release()
}

func TestAcquireReadLock(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tmpDir := t.TempDir()

	t.Run("acquires read lock and creates lock file", func(t *testing.T) {
		lockPath := filepath.Join(tmpDir, "read.lock")

		lock, err := lock.AcquireReadLock(lockPath)
		if err != nil {
			t.Fatalf("AcquireReadLock failed: %v", err)
		}
		defer lock.Release()

		_, err = os.Stat(lockPath)
		if err != nil {
			t.Fatalf("lock file not created: %v", err)
		}
	})

	t.Run("release succeeds after acquire read lock", func(t *testing.T) {
		lockPath := filepath.Join(tmpDir, "read2.lock")

		lock, err := lock.AcquireReadLock(lockPath)
		if err != nil {
			t.Fatalf("AcquireReadLock failed: %v", err)
		}

		if err := lock.Release(); err != nil {
			t.Fatalf("Release failed: %v", err)
		}
	})
}

// NOTE: gofrs/flock's OS-level implementation guarantees that locks are automatically released on process death.
// It uses flock on Unix and LockFileEx on Windows, so no subprocess test is required to verify this property.
