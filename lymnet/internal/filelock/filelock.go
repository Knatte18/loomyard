// Package filelock holds the module's advisory file locks, exclusive and shared, that processes take to coordinate.
// The module writes no tracked tree, so an acquire takes any path and refuses none for where it lies.
package filelock

import (
	"fmt"

	"github.com/gofrs/flock"
)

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
