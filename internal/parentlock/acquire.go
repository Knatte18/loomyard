// acquire.go implements the unbounded queue wait for a parent lock.

package parentlock

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"

	"github.com/Knatte18/loomyard/internal/fswatch"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pacedwait"
)

const (
	// acquireWakeFloor is the first poll delay, the delay a holder change resets to, and the least gap between two wakes.
	acquireWakeFloor = time.Second
	// acquireWakeCeiling is the longest poll delay while the holder is unchanged.
	acquireWakeCeiling = 30 * time.Second
)

// ErrPaused is returned when a queue wait ends because the caller reports a pause.
var ErrPaused = errors.New("parent lock wait paused")

// ErrNotNeeded is returned when a queue wait ends because the caller reports that it no longer needs the lock.
var ErrNotNeeded = errors.New("parent lock no longer needed")

// Waiter carries the caller's hooks and options for a queue wait; each field is optional.
type Waiter struct {
	// OnWait is called once when the wait starts and again whenever the holder changes, so the caller can record the wait.
	OnWait func(holder Record)
	// Paused is read before every sleep; a true result ends the wait with a pause error.
	Paused func() bool
	// NotNeeded is read before every attempt; a true result ends the wait with ErrNotNeeded, even while the lock is free.
	NotNeeded func() bool
	// Sleep replaces the timer wait; it returns the context's error when ctx ends first.
	Sleep func(ctx context.Context, d time.Duration) error
	// Now replaces the clock the least time between two wakes is measured on.
	Now func() time.Time
	// Front queues the caller ahead of tickets not at the front, for a run retaking a lock it freed to work outside it.
	Front bool
	// Watch opens the watch on the lock record; nil uses the package's default watch.
	Watch func(dir string, names ...string) (*fswatch.Watcher, error)
}

// pacer returns how the queue wait paces its wakes, on a real timer and clock where the waiter names none.
func (w Waiter) pacer() pacedwait.Pacer {
	pacer := pacedwait.Pacer{Sleep: w.Sleep, Now: w.Now, Floor: acquireWakeFloor, Ceiling: acquireWakeCeiling}
	if pacer.Sleep == nil {
		pacer.Sleep = pacedwait.Sleep
	}
	if pacer.Now == nil {
		pacer.Now = time.Now
	}
	return pacer
}

// Acquire attempts branch's lock for owner until it is granted, waiting in the queue with no time limit, and returns the granted record.
// A cancelled context, a pause, a lock no longer needed and an attempt error each return with owner's ticket removed.
// It only waits and takes: it never frees another owner's live record.
func (s *Store) Acquire(ctx context.Context, branch string, owner Owner, w Waiter) (Record, error) {
	var lastHolder Owner
	var delay time.Duration
	var changes <-chan fswatch.Event
	pacer := w.pacer()
	for first := true; ; first = false {
		wokeAt := pacer.Now()
		if err := ctx.Err(); err != nil {
			return Record{}, s.abandonTicket(branch, owner, err)
		}
		if w.NotNeeded != nil && w.NotNeeded() {
			return Record{}, s.abandonTicket(branch, owner, ErrNotNeeded)
		}
		attempt, err := s.tryAcquire(branch, owner, w.Front)
		if err != nil {
			return Record{}, s.abandonTicket(branch, owner, err)
		}
		if attempt.Granted {
			record, _, err := s.Read(branch)
			return record, err
		}
		if first {
			watch := w.Watch
			if watch == nil {
				watch = fswatch.Watch
			}
			watcher, err := watch(s.Dir, s.recordName(branch))
			if err != nil {
				logger.Warn("parentlock: could not watch the lock record, polling only", "branch", branch, "cause", err)
			} else {
				defer watcher.Close()
				changes = watcher.Events()
			}
		}
		moved := first || attempt.Holder.Owner != lastHolder
		if moved {
			lastHolder = attempt.Holder.Owner
			if w.OnWait != nil {
				w.OnWait(attempt.Holder)
			}
		}
		delay = pacer.Next(delay, moved)
		if w.Paused != nil && w.Paused() {
			return Record{}, s.abandonTicket(branch, owner, ErrPaused)
		}
		wake, err := pacedwait.Pause(ctx, pacer, delay, wokeAt, changes)
		if wake.Closed {
			changes = nil
		}
		if err != nil {
			return Record{}, s.abandonTicket(branch, owner, err)
		}
	}
}

// abandonTicket removes owner's ticket and returns cause, joined with any removal failure.
func (s *Store) abandonTicket(branch string, owner Owner, cause error) error {
	if err := os.Remove(s.ticketPath(branch, owner)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return errors.Join(cause, fmt.Errorf("remove parent lock ticket: %w", err))
	}
	return cause
}
