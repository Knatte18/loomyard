// timeoutmin.go bounds a tier run or a build by its timeout_min, counted in the time the host is awake.

package gatecli

import (
	"context"
	"errors"
	"time"
)

// timeoutMinPoll is the longest a gate.tiers.<tier>.timeout_min bound goes without reading the clock.
const timeoutMinPoll = 10 * time.Second

// errTimeoutMinPassed is the cause of a context its gate.tiers.<tier>.timeout_min bound ended.
var errTimeoutMinPassed = errors.New("the timeout_min bound passed")

// withTimeoutMin returns a context under ctx that is bounded by timeout of the time the host is awake.
// The context ends with the cause errTimeoutMinPassed once that much time has passed.
// Time spent suspended, when no command runs, does not count, even where the monotonic clock counts it;
// a suspend no longer than timeoutMinPoll may count.
// elapsed must read the monotonic time passed since the call, and after must wait as time.After does.
// The cancel it returns ends the context and releases what the bound holds.
func withTimeoutMin(ctx context.Context, timeout time.Duration, elapsed func() time.Duration, after func(time.Duration) <-chan time.Time) (context.Context, context.CancelFunc) {
	bounded, cancel := context.WithCancelCause(ctx)
	go func() {
		var awake, last, wait time.Duration
		for {
			now := elapsed()
			step := now - last
			last = now
			// Some platforms' monotonic clock goes on counting through a suspend,
			// so a step that ran this far past its wait counts only the wait.
			if step > wait+timeoutMinPoll {
				step = wait
			}
			awake += step
			left := timeout - awake
			if left <= 0 {
				cancel(errTimeoutMinPassed)
				return
			}
			wait = min(left, timeoutMinPoll)
			select {
			case <-bounded.Done():
				return
			case <-after(wait):
			}
		}
	}()
	return bounded, func() { cancel(context.Canceled) }
}

// elapsedSinceNow returns a reading of the monotonic time passed since this call.
func elapsedSinceNow() func() time.Duration {
	start := time.Now()
	return func() time.Duration { return time.Since(start) }
}

// tierTimeout returns the bound gate.tiers.<tier>.timeout_min puts on run.
func tierTimeout(run tierRun, request testRequest) time.Duration {
	return time.Duration(run.tier.TimeoutMin) * request.timeoutUnit
}
