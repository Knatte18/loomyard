// filelock_test.go tests how exclusive and shared file locks exclude each other.

package filelock_test

import (
	"errors"
	"io/fs"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/internal/filelock"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestLocksExcludeEachOther(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	path := filepath.Join(t.TempDir(), "lock")
	requireExclusive := func(wantTaken bool) {
		t.Helper()
		lock, taken, err := filelock.TryAcquire(path)
		if err != nil || taken != wantTaken {
			t.Fatalf("TryAcquire = %v, %v; want %v, nil", taken, err, wantTaken)
		}
		if taken {
			release(t, lock)
		}
	}

	requireShared := func(wantTaken bool) {
		t.Helper()
		lock, taken, err := filelock.TryAcquireShared(path)
		if err != nil || taken != wantTaken {
			t.Fatalf("TryAcquireShared = %v, %v; want %v, nil", taken, err, wantTaken)
		}
		if taken {
			release(t, lock)
		}
	}

	exclusive, err := filelock.Acquire(path)
	if err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	requireExclusive(false)
	requireShared(false)
	if _, taken, err := filelock.AcquireWithin(path, 20*time.Millisecond); err != nil || taken {
		t.Fatalf("AcquireWithin beside a holder that stays = %v, %v; want false, nil", taken, err)
	}

	released := make(chan error, 1)
	go func() { released <- exclusive.Release() }()
	within, taken, err := filelock.AcquireWithin(path, time.Minute)
	if err != nil || !taken {
		t.Fatalf("AcquireWithin beside a holder that releases = %v, %v; want true, nil", taken, err)
	}
	if err := <-released; err != nil {
		t.Fatalf("Release: %v", err)
	}
	release(t, within)
	requireExclusive(true)

	spent, taken, err := filelock.AcquireWithin(path, 0)
	if err != nil || !taken {
		t.Fatalf("AcquireWithin of a free lock with no wait left = %v, %v; want true, nil", taken, err)
	}
	release(t, spent)

	var shared []*filelock.Lock
	for range 2 {
		lock, err := filelock.AcquireShared(path)
		if err != nil {
			t.Fatalf("AcquireShared: %v", err)
		}
		shared = append(shared, lock)
	}
	requireExclusive(false)
	requireShared(true)
	for _, lock := range shared {
		release(t, lock)
	}

	_, err = filelock.Acquire(filepath.Join(t.TempDir(), "missing", "lock"))
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Acquire in a missing directory = %v; want fs.ErrNotExist", err)
	}
}

// release releases lock, and ends the test on an error.
func release(t *testing.T, lock *filelock.Lock) {
	t.Helper()
	if err := lock.Release(); err != nil {
		t.Fatalf("Release: %v", err)
	}
}
