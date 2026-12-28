// wait.go holds the waits on a capture another process runs or has queued for its gate slot.

package driftengine

import (
	"context"
	"time"

	"github.com/Knatte18/loomyard/internal/lock"
)

// `captureWaitFloor` and `captureWaitCeiling` bound the sleep between probes of the capture's locks.
const (
	captureWaitFloor   = time.Second
	captureWaitCeiling = 30 * time.Second
)

// awaitCaptureEnd waits until no capture runs or is queued for its gate slot, or until ctx ends.
// The wait has no bound of its own, since a capture enforces its timeout and releases its locks on exit.
// The calling process must hold no capture of its own.
func awaitCaptureEnd(ctx context.Context, p Paths, sleep func(context.Context, time.Duration) error) error {
	return waitWhile(ctx, sleep, func() (bool, error) { return captureUnderway(p) })
}

// awaitQueuedCapture waits while a capture is queued for its gate slot, or until ctx ends.
// It reports whether a capture holds the capture lock then; false means that no capture runs or is queued.
// The calling process must hold no capture of its own.
func awaitQueuedCapture(ctx context.Context, p Paths, sleep func(context.Context, time.Duration) error) (running bool, err error) {
	err = waitWhile(ctx, sleep, func() (bool, error) {
		var err error
		if running, err = lock.Held(p.CaptureLock); err != nil || running {
			return false, err
		}
		return lock.Held(p.CaptureMarker)
	})
	return running, err
}

// captureUnderway reports whether a capture runs or is queued for its gate slot.
func captureUnderway(p Paths) (bool, error) {
	for _, path := range []string{p.CaptureMarker, p.CaptureLock} {
		held, err := lock.Held(path)
		if err != nil || held {
			return held, err
		}
	}
	return false, nil
}

// waitWhile sleeps for as long as holds reports true, doubling each sleep up to the ceiling.
// It ends with the error of holds, of sleep or of ctx.
func waitWhile(ctx context.Context, sleep func(context.Context, time.Duration) error, holds func() (bool, error)) error {
	wait := captureWaitFloor
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		held, err := holds()
		if err != nil || !held {
			return err
		}
		if err := sleep(ctx, wait); err != nil {
			return err
		}
		wait = min(wait*2, captureWaitCeiling)
	}
}
