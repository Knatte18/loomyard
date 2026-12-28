// wait.go holds the wait for a running capture to end.

package driftengine

import (
	"context"
	"time"

	"github.com/Knatte18/loomyard/internal/lock"
)

// `captureWaitFloor` and `captureWaitCeiling` bound the sleep between probes of the capture lock.
const (
	captureWaitFloor   = time.Second
	captureWaitCeiling = 30 * time.Second
)

// awaitCaptureEnd waits until the capture lock reads free or ctx ends.
// The wait has no bound of its own, since a capture enforces its timeout and releases the lock on exit.
func awaitCaptureEnd(ctx context.Context, p Paths, sleep func(context.Context, time.Duration) error) error {
	wait := captureWaitFloor
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		held, err := lock.Held(p.CaptureLock)
		if err != nil || !held {
			return err
		}
		if err := sleep(ctx, wait); err != nil {
			return err
		}
		wait = min(wait*2, captureWaitCeiling)
	}
}
