package filelock_test

import (
	"errors"
	"io/fs"
	"path/filepath"
	"testing"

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

	exclusive, err := filelock.Acquire(path)
	if err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	requireExclusive(false)
	release(t, exclusive)
	requireExclusive(true)

	var shared []*filelock.Lock
	for range 2 {
		lock, err := filelock.AcquireShared(path)
		if err != nil {
			t.Fatalf("AcquireShared: %v", err)
		}
		shared = append(shared, lock)
	}
	requireExclusive(false)
	for _, lock := range shared {
		release(t, lock)
	}

	_, err = filelock.Acquire(filepath.Join(t.TempDir(), "missing", "lock"))
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Acquire in a missing directory = %v; want fs.ErrNotExist", err)
	}
}

func release(t *testing.T, lock *filelock.Lock) {
	t.Helper()
	if err := lock.Release(); err != nil {
		t.Fatalf("Release: %v", err)
	}
}
