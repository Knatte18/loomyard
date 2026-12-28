// Package pacedwait holds the waits a loop makes between two looks at what it watches.
// Pause waits for a timer or a change, and keeps two wakes a least time apart however often changes come.
// Pacer.Next doubles the wait while nothing moves.
// Sleep is a wait that ends with its context.
// The package imports the standard library only.
package pacedwait

import (
	"context"
	"time"
)

// Pacer is how a loop waits between two wakes; every field is required.
type Pacer struct {
	// Sleep waits d, or returns the context's error when ctx ends first.
	Sleep func(ctx context.Context, d time.Duration) error
	// Now returns the current time.
	Now func() time.Time
	// Floor is the least time between two wakes, and the wait a loop returns to when something moved.
	Floor time.Duration
	// Ceiling is the longest wait while nothing moves.
	Ceiling time.Duration
}

// Next returns the wait that follows current.
// It is Floor once something moved, and otherwise twice current, kept between Floor and Ceiling.
func (p Pacer) Next(current time.Duration, moved bool) time.Duration {
	if moved {
		return p.Floor
	}
	return min(max(current*2, p.Floor), p.Ceiling)
}

// Wake is what a pause learned of its channel.
type Wake struct {
	// Changed reports whether the channel delivered a change.
	Changed bool
	// Closed reports whether the channel is closed, so that it can deliver no further change.
	Closed bool
}

// Pause waits wait, a time of at least p.Floor, or until changes delivers.
// A change still waits out the rest of p.Floor since lastWake.
// A nil or closed changes leaves the whole wait to the timer.
// An error is the one p.Sleep returned, or that of an ended ctx.
func Pause[E any](ctx context.Context, p Pacer, wait time.Duration, lastWake time.Time, changes <-chan E) (Wake, error) {
	if changes == nil {
		return Wake{}, p.Sleep(ctx, wait)
	}
	sleepCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	slept := make(chan error, 1)
	go func() { slept <- p.Sleep(sleepCtx, wait) }()
	select {
	case err := <-slept:
		return pendingWake(changes), err
	case _, open := <-changes:
		if !open {
			return Wake{Closed: true}, <-slept
		}
		cancel()
		if err := <-slept; err == nil {
			// The whole wait passed beside the change, so the floor has passed too.
			return Wake{Changed: true}, nil
		}
		if err := ctx.Err(); err != nil {
			return Wake{Changed: true}, err
		}
		if rest := p.Floor - p.Now().Sub(lastWake); rest > 0 {
			return Wake{Changed: true}, p.Sleep(ctx, rest)
		}
		return Wake{Changed: true}, nil
	}
}

// pendingWake takes a change that waits in changes, and reports what changes holds without waiting for one.
func pendingWake[E any](changes <-chan E) Wake {
	select {
	case _, open := <-changes:
		return Wake{Changed: open, Closed: !open}
	default:
		return Wake{}
	}
}

// Sleep waits d, or returns the context's error when ctx ends first.
func Sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
