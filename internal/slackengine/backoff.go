// backoff.go holds the waits a loop takes between passes and the floor the loops share.

package slackengine

import (
	"sync"
	"time"
)

const (
	// waitFloor is the wait after a pass that did something.
	waitFloor = 5 * time.Second
	// waitCeiling is the longest wait a loop takes between passes.
	waitCeiling = 60 * time.Second
)

// sharedFloor is a shortest wait that several loops share.
// A rate limit met by the outbound loop, or by the wake loop as it drains the inbox, doubles it for the rest of the run,
// up to the longest wait a loop takes between passes.
type sharedFloor struct {
	mu    sync.Mutex
	value time.Duration
}

// newSharedFloor returns a shared floor at its shortest wait.
func newSharedFloor() *sharedFloor {
	return &sharedFloor{value: waitFloor}
}

// get returns the current shortest wait.
func (f *sharedFloor) get() time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.value
}

// rateLimited doubles the floor, up to the longest wait a loop takes between passes.
func (f *sharedFloor) rateLimited() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.value = min(f.value*2, waitCeiling)
}

// loopWait is one loop's wait between passes.
type loopWait struct {
	floor   *sharedFloor
	current time.Duration
}

// newLoopWait returns a loop wait on floor, starting at the floor's current value.
func newLoopWait(floor *sharedFloor) *loopWait {
	return &loopWait{floor: floor, current: floor.get()}
}

// afterActivity returns the wait after a pass that did something: the shared floor.
func (w *loopWait) afterActivity() time.Duration {
	w.current = w.floor.get()
	return w.current
}

// afterIdle returns the wait after a pass that found nothing:
// the last wait doubled, never past the longest wait a loop takes between passes.
func (w *loopWait) afterIdle() time.Duration {
	w.current = min(max(w.current*2, w.floor.get()), waitCeiling)
	return w.current
}

// afterEmptyPoll returns the wait after a long poll that found no mail and lasted elapsed.
// A poll that lasted the shared floor or longer was the wait itself,
// so the next poll starts at once and the wait drops back to the floor.
// A shorter poll doubles the wait as an idle pass does, so a poll that returns early never runs the loop hot.
func (w *loopWait) afterEmptyPoll(elapsed time.Duration) time.Duration {
	if elapsed < w.floor.get() {
		return w.afterIdle()
	}
	w.current = w.floor.get()
	return 0
}

// afterRateLimit raises the shared floor and returns the wait limit asks for.
func (w *loopWait) afterRateLimit(limit *RateLimitError) time.Duration {
	w.floor.rateLimited()
	w.current = w.floor.get()
	return limit.RetryAfter
}
