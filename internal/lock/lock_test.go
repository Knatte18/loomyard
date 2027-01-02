// lock_test.go holds the unit tests for file locking in lock.go.
// They cover acquire and release, and exclusive-lock contention between holders.

package lock_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// errReadContext is a context that closes checked once its error has been read for the first time.
type errReadContext struct {
	context.Context
	checked chan struct{}
	once    sync.Once
}

// Err implements context.Context.
func (c *errReadContext) Err() error {
	err := c.Context.Err()
	c.once.Do(func() { close(c.checked) })
	return err
}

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

	t.Run("a cancelled wait returns and never keeps the lock", func(t *testing.T) {
		lockPath := filepath.Join(tmpDir, "test4.lock")

		holder, err := lock.AcquireWriteLock(lockPath)
		if err != nil {
			t.Fatalf("AcquireWriteLock failed: %v", err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		watched := &errReadContext{Context: ctx, checked: make(chan struct{})}
		waited := make(chan error, 1)
		go func() {
			_, err := lock.AcquireWriteLockContext(watched, lockPath)
			waited <- err
		}()
		// The cancel comes after the wait's own read of the context, so only the wait itself can end on it.
		select {
		case <-watched.checked:
		case <-time.After(time.Minute):
			t.Fatal("AcquireWriteLockContext() never read its context")
		}
		cancel()
		select {
		case err := <-waited:
			if !errors.Is(err, context.Canceled) {
				t.Errorf("AcquireWriteLockContext() error = %v; want context.Canceled", err)
			}
		case <-time.After(time.Minute):
			t.Fatal("AcquireWriteLockContext() did not return on the cancel")
		}

		if err := holder.Release(); err != nil {
			t.Fatalf("Release failed: %v", err)
		}
		next, acquired, err := lock.AcquireWriteLockWithin(lockPath, time.Minute)
		if err != nil || !acquired {
			t.Fatalf("AcquireWriteLockWithin() = _, %v, %v; want the lock free once its holder released it", acquired, err)
		}
		defer next.Release()
	})
}

func TestTryAcquireWriteLock(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tmpDir := t.TempDir()

	t.Run("succeeds, creates the lock file and writes no holder record through a symlink", func(t *testing.T) {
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

		// A holder is recorded on Linux only.
		if runtime.GOOS != "linux" {
			return
		}
		kept := filepath.Join(t.TempDir(), "kept")
		if err := os.WriteFile(kept, []byte("keep me"), 0o600); err != nil {
			t.Fatalf("WriteFile() = %v", err)
		}
		link := filepath.Join(t.TempDir(), "by-path.lock")
		if err := os.Symlink(kept, link); err != nil {
			t.Fatalf("Symlink() = %v", err)
		}
		byPath, ok, err := lock.TryAcquireWriteLock(link)
		if err != nil {
			t.Fatalf("TryAcquireWriteLock() over a symlink = %v; want nil", err)
		}
		if ok {
			defer byPath.Release()
		}
		content, err := os.ReadFile(kept)
		if err != nil || string(content) != "keep me" {
			t.Errorf("the link's target reads %q (error %v); want it unchanged", content, err)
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
		if held, err := lock.Held(lockPath); err != nil || !held {
			t.Errorf("Held() = %v, %v; want true, nil while the first lock is held", held, err)
		}
	})

	t.Run("re-acquirable after release", func(t *testing.T) {
		missingDir := filepath.Join(tmpDir, "absent")
		if held, err := lock.Held(filepath.Join(missingDir, "try3.lock")); err != nil || held {
			t.Errorf("Held() in a missing directory = %v, %v; want false, nil", held, err)
		}
		if _, err := os.Stat(missingDir); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("Stat() of the missing directory after Held() = %v; want nothing created", err)
		}

		lockPath := filepath.Join(tmpDir, "try3.lock")

		first, ok, err := lock.TryAcquireWriteLock(lockPath)
		if err != nil || !ok {
			t.Fatalf("first TryAcquireWriteLock() = (%v, %v, %v); want (lock, true, nil)", first, ok, err)
		}
		if err := first.Release(); err != nil {
			t.Fatalf("Release() error = %v; want nil", err)
		}
		if held, err := lock.Held(lockPath); err != nil || held {
			t.Errorf("Held() = %v, %v; want false, nil after the release", held, err)
		}

		second, ok, err := lock.TryAcquireWriteLock(lockPath)
		if err != nil || !ok {
			t.Fatalf("second TryAcquireWriteLock() = (%v, %v, %v); want (lock, true, nil) after release", second, ok, err)
		}
		defer second.Release()
	})
}

func TestAcquireWriteLockWithin(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// The expected note of an exclusive holder in this process, cut before its command line, which the record may shorten.
	thisProcessNote := fmt.Sprintf("held by pid %d running `", os.Getpid())
	// A holder is recorded on Linux only.
	if runtime.GOOS != "linux" {
		thisProcessNote = "no holder is recorded"
	}

	tests := []struct {
		name         string
		held         bool
		sharedHolder bool
		releaseAfter time.Duration
		wait         time.Duration
		wantLocked   bool
		// wantNotePrefix is what the holder note starts with once the wait ran out; empty asserts nothing.
		wantNotePrefix string
	}{
		{name: "free lock is acquired within the wait", wait: time.Minute, wantLocked: true},
		{name: "free lock is acquired when the wait has already run out", wait: 0, wantLocked: true},
		{name: "held lock expires without an error and names its holder", held: true, wait: 50 * time.Millisecond, wantLocked: false, wantNotePrefix: thisProcessNote},
		{name: "lock released during the wait is acquired", held: true, releaseAfter: 20 * time.Millisecond, wait: 2 * time.Second, wantLocked: true},
		{name: "a lock only a shared holder holds names no holder, once an exclusive holder released it", sharedHolder: true, wait: 50 * time.Millisecond, wantLocked: false, wantNotePrefix: "no holder is recorded"},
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
			if tt.sharedHolder {
				earlier, err := lock.AcquireWriteLock(lockPath)
				if err != nil {
					t.Fatalf("AcquireWriteLock() error = %v; want nil", err)
				}
				if err := earlier.Release(); err != nil {
					t.Fatalf("Release() error = %v; want nil", err)
				}
				shared, err := lock.AcquireReadLock(lockPath)
				if err != nil {
					t.Fatalf("AcquireReadLock() error = %v; want nil", err)
				}
				defer shared.Release()
			}

			got, ok, err := lock.AcquireWriteLockWithin(lockPath, tt.wait)
			if tt.wantNotePrefix != "" {
				if note := lock.HolderNote(lockPath); !strings.HasPrefix(note, tt.wantNotePrefix) {
					t.Errorf("HolderNote() = %q; want it to start with %q", note, tt.wantNotePrefix)
				}
			}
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
			// Each row that keeps its holder keeps it past the grace too.
			synctest.Test(t, func(t *testing.T) {
				if held, err := lock.HeldPastProbe(lockPath, 0); err != nil || held == tt.wantLocked {
					t.Errorf("HeldPastProbe() = %v, %v; want %v, nil", held, err, !tt.wantLocked)
				}
			})
		})
	}
}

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

// NOTE: the operating system, Unix or Windows, guarantees that locks are automatically released on process death,
// so no subprocess test is required to verify this property.
