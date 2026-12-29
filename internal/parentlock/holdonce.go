// holdonce.go holds a branch's parent lock over one short action, without waiting for the lock.

package parentlock

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
)

// holdOnceCalls numbers the holds this process makes, so two of them at once exclude each other.
var holdOnceCalls atomic.Int64

// HoldOnce runs act while this process holds branch's lock as slug, and releases the lock afterwards.
// It does not wait: a lock another owner holds returns an error naming the holder,
// and a lock another owner is queued for returns an error saying so; act runs in neither case.
// A lock whose live owner callerHolds accepts already covers the caller, so act runs under it and it is left held.
func (s *Store) HoldOnce(branch, slug string, callerHolds func(Owner) bool, act func() error) error {
	record, found, err := s.Read(branch)
	if err != nil {
		return fmt.Errorf("read the parent lock of %s: %w", branch, err)
	}
	if found && s.alive(record.Owner) && callerHolds(record.Owner) {
		return act()
	}

	process := proc.SelfRecord()
	// The owner names no pair path, so a lookup of the lock a run in that pair holds never takes this record for it.
	owner := Owner{
		Slug:      slug,
		RunID:     fmt.Sprintf("parent-reset-%d-%d", process.PID, holdOnceCalls.Add(1)),
		PID:       process.PID,
		StartTime: process.StartTime,
	}
	var holder string
	once := Waiter{
		OnWait: func(record Record) { holder = record.Owner.Slug },
		// Reporting a pause at once keeps the call from waiting for the lock and leaves no ticket behind.
		Paused: func() bool { return true },
	}
	_, err = s.Acquire(context.Background(), branch, owner, once)
	if errors.Is(err, ErrPaused) {
		if holder == "" {
			return fmt.Errorf("the parent lock of %s is not free: another run is queued for it", branch)
		}
		return fmt.Errorf("the parent lock of %s is not free (holder %q)", branch, holder)
	}
	if err != nil {
		return fmt.Errorf("take the parent lock of %s: %w", branch, err)
	}
	defer func() {
		if _, err := s.Release(branch, owner); err != nil {
			logger.Warn("parentlock: the lock held for one action is not released", "branch", branch, "error", err)
		}
	}()
	return act()
}
