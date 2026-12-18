// Package oslock holds plain advisory file locks, exclusive and shared, with no rule on where a lock file sits.
//
// The lock package builds every lym lock on these and adds its refusal of a lock file in a tracked tree.
// That refusal reads lym's directory names.
// A package whose lock files sit only in the system temp directory takes its locks here and imports none of them.
//
// The package imports only the standard library and gofrs/flock.
package oslock

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/gofrs/flock"
)

// boundedWaitRetryDelay is the pause between acquisition attempts while a bounded wait polls a held lock.
const boundedWaitRetryDelay = 10 * time.Millisecond

// Lock is a held file-based advisory lock, exclusive or shared.
// Being an OS file lock, it coordinates across processes, since each lym command runs as one short-lived process.
type Lock struct {
	// fl holds a lock taken by path; it is nil for a lock taken on an open file.
	fl *flock.Flock
	// release gives up a lock taken on an open file, and is nil otherwise.
	release func() error
}

// AcquireWrite acquires an exclusive lock on the file at lockPath, blocking until available.
func AcquireWrite(lockPath string) (*Lock, error) {
	fl := flock.New(lockPath)
	if err := fl.Lock(); err != nil {
		return nil, fmt.Errorf("acquire write lock: %w", err)
	}
	return &Lock{fl: fl}, nil
}

// TryAcquireWrite attempts to acquire an exclusive lock on the file at lockPath without blocking.
// It reports (lock, true, nil) on success, and (nil, false, nil) when already held (not an error).
func TryAcquireWrite(lockPath string) (*Lock, bool, error) {
	fl := flock.New(lockPath)
	locked, err := fl.TryLock()
	if err != nil {
		return nil, false, fmt.Errorf("try acquire write lock: %w", err)
	}
	if !locked {
		return nil, false, nil
	}
	return &Lock{fl: fl}, true, nil
}

// AcquireWriteWithin acquires an exclusive lock on the file at lockPath, waiting at most wait for it.
// It reports (lock, true, nil) on success.
// It reports (nil, false, nil) when the lock is still held once wait runs out, and that is not an error.
func AcquireWriteWithin(lockPath string, wait time.Duration) (*Lock, bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()

	fl := flock.New(lockPath)
	_, err := fl.TryLockContext(ctx, boundedWaitRetryDelay)
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("acquire write lock within %s: %w", wait, err)
	}
	return &Lock{fl: fl}, true, nil
}

// AcquireRead acquires a shared lock on the file at lockPath, blocking until available.
func AcquireRead(lockPath string) (*Lock, error) {
	fl := flock.New(lockPath)
	if err := fl.RLock(); err != nil {
		return nil, fmt.Errorf("acquire read lock: %w", err)
	}
	return &Lock{fl: fl}, nil
}

// TryAcquireRead attempts to acquire a shared lock on the file at lockPath without blocking.
// It reports (lock, true, nil) on success, and (nil, false, nil) when an exclusive holder has it (not an error).
func TryAcquireRead(lockPath string) (*Lock, bool, error) {
	fl := flock.New(lockPath)
	locked, err := fl.TryRLock()
	if err != nil {
		return nil, false, fmt.Errorf("try acquire read lock: %w", err)
	}
	if !locked {
		return nil, false, nil
	}
	return &Lock{fl: fl}, true, nil
}

// Release gives up the lock, so that another holder can acquire it.
func (l *Lock) Release() error {
	release := l.release
	if release == nil {
		release = l.fl.Unlock
	}
	if err := release(); err != nil {
		return fmt.Errorf("release lock: %w", err)
	}
	return nil
}
