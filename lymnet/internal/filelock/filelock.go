// Package filelock holds the module's advisory file locks, exclusive and shared, that processes take to coordinate.
// An acquire takes any path, wherever it lies.
package filelock

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/gofrs/flock"
)

// ProbeGrace is how long an acquirer waits on a held lock before it gives up.
// It outlasts a probe that holds the lock for a moment to learn whether it is held.
const ProbeGrace = 250 * time.Millisecond

// retryDelay is the pause between attempts while a bounded acquire polls a held lock.
const retryDelay = 10 * time.Millisecond

// Lock is a held advisory file lock, exclusive or shared.
type Lock struct {
	fl *flock.Flock
}

// Acquire takes the exclusive lock on the file at path, creating the file when absent and blocking until it is free.
// The directory must exist.
func Acquire(path string) (*Lock, error) {
	fl := flock.New(path)
	if err := fl.Lock(); err != nil {
		return nil, fmt.Errorf("acquire lock %s: %w", path, err)
	}
	return &Lock{fl: fl}, nil
}

// TryAcquire takes the exclusive lock on the file at path without blocking.
// It reports false with a nil lock and no error when another holder has it.
func TryAcquire(path string) (*Lock, bool, error) {
	fl := flock.New(path)
	locked, err := fl.TryLock()
	if err != nil {
		return nil, false, fmt.Errorf("try to acquire lock %s: %w", path, err)
	}
	if !locked {
		return nil, false, nil
	}
	return &Lock{fl: fl}, true, nil
}

// AcquireWithin takes the exclusive lock on the file at path, waiting at most wait for it.
// It reports false with a nil lock and no error when the lock is still held once wait has passed.
// A free lock is taken however short wait is.
func AcquireWithin(path string, wait time.Duration) (*Lock, bool, error) {
	fl := flock.New(path)
	// TryLockContext makes no attempt under a context that has already ended.
	// On a busy machine a short wait can run out before the first attempt.
	locked, err := fl.TryLock()
	if err == nil && !locked {
		ctx, cancel := context.WithTimeout(context.Background(), wait)
		defer cancel()
		_, err = fl.TryLockContext(ctx, retryDelay)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("acquire lock %s within %s: %w", path, wait, err)
	}
	return &Lock{fl: fl}, true, nil
}

// TryAcquireShared takes a shared lock on the file at path without blocking.
// It reports false with a nil lock and no error while an exclusive holder has it.
func TryAcquireShared(path string) (*Lock, bool, error) {
	fl := flock.New(path)
	locked, err := fl.TryRLock()
	if err != nil {
		return nil, false, fmt.Errorf("try to acquire shared lock %s: %w", path, err)
	}
	if !locked {
		return nil, false, nil
	}
	return &Lock{fl: fl}, true, nil
}

// AcquireShared takes a shared lock on the file at path, blocking while an exclusive holder has it.
func AcquireShared(path string) (*Lock, error) {
	fl := flock.New(path)
	if err := fl.RLock(); err != nil {
		return nil, fmt.Errorf("acquire shared lock %s: %w", path, err)
	}
	return &Lock{fl: fl}, nil
}

// Release gives up the lock, so that another holder can acquire it.
func (l *Lock) Release() error {
	if err := l.fl.Unlock(); err != nil {
		return fmt.Errorf("release lock %s: %w", l.fl.Path(), err)
	}
	return nil
}
