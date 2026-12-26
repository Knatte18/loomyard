// primewaits.go implements the waits of a step that brings the prime level with origin before a command runs in it:
// for a contended lock, for a prime with no uncommitted tracked paths, and for origin to hold the prime's tip.

package battenshed

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

const (
	// PrimeWaitBound is how long each single step that brings the prime level with origin may take before it gives up.
	PrimeWaitBound = 10 * time.Minute
	// lockPollBase is the first pause between two attempts on a contended lock.
	lockPollBase = time.Second
	// lockPollCeiling is the longest pause between two attempts on a contended lock.
	lockPollCeiling = 30 * time.Second
	// primePollInterval is the pause between two polls of a wait on the prime's state or on origin holding its tip.
	primePollInterval = 5 * time.Second
)

// PrimeWaits holds what the waits of one step read and how that step words its stops.
// Each wait returns a reason when it ended without what it waited for, and an empty one otherwise.
// Its paused result tells a pause honoured in the wait from every other reason.
// Its error is only that of a context cancelled during the wait.
type PrimeWaits struct {
	// Name is the waiting step and Slug the entry it works for;
	// both go into the log lines.
	Name, Slug string
	// Dirty returns the prime code worktree's uncommitted tracked paths.
	Dirty func() ([]string, error)
	// TipOnOrigin reports whether origin's branch holds the prime's HEAD.
	TipOnOrigin func(branch string) (bool, error)
	// PushTip asks for the push of the prime's HEAD.
	PushTip func() error
	// PauseRequested reports a pause the step honours.
	PauseRequested func() (bool, error)
	// PausedReason words the stop of a pause honoured while waiting for what.
	PausedReason func(what string) string
	// Retry says how to try the step again, and ends each way forward of a spent bound.
	Retry string
	// Sleep pauses between two polls and returns early when its context ends.
	Sleep func(ctx context.Context, d time.Duration)
	// Now is the clock the bounds are measured on.
	Now func() time.Time
}

// Lock takes lock, waiting for a contended one until bound is spent;
// a zero bound waits with no time limit.
// label names the lock in the log line and in every reason.
// A non-nil release means the lock is held, and the caller must call it exactly once.
func (w PrimeWaits) Lock(ctx context.Context, lock PrimeLock, label string, bound time.Duration) (release func() error, reason string, paused bool, err error) {
	poll := lockPollBase
	var deadline time.Time
	if bound > 0 {
		deadline = w.Now().Add(bound)
	}
	for attempt := 0; ; attempt++ {
		rel, ok, acquireErr := lock.Acquire()
		if cerr := cancelErr(ctx, w.Name); cerr != nil {
			return nil, "", false, cerr
		}
		if acquireErr != nil {
			return nil, fmt.Sprintf("%s failed: acquire %q: %s", label, lock.Path, acquireErr.Error()), false, nil
		}
		if ok {
			return rel, "", false, nil
		}
		if attempt == 0 {
			logger.Info("battenshed: "+label+" contended, waiting", "producer", w.Name, "path", lock.Path, "slug", w.Slug)
		}
		if bound > 0 && !w.Now().Before(deadline) {
			return nil, fmt.Sprintf("%s failed: %q still held after %s%s", label, lock.Path, bound, holderSuffix(lock)), false, nil
		}
		reason, paused, err := w.pause(ctx, "the "+label, poll)
		if err != nil {
			return nil, "", false, err
		}
		if paused {
			return nil, reason, true, nil
		}
		if reason != "" {
			return nil, fmt.Sprintf("%s failed: %s", label, reason), false, nil
		}
		poll = min(poll*2, lockPollCeiling)
	}
}

// CleanPrime waits, for at most PrimeWaitBound, until the prime has no uncommitted tracked paths.
// The reason of a spent bound names the uncommitted paths.
func (w PrimeWaits) CleanPrime(ctx context.Context) (reason string, paused bool, err error) {
	deadline := w.Now().Add(PrimeWaitBound)
	for {
		dirty, readErr := w.Dirty()
		if cerr := cancelErr(ctx, w.Name); cerr != nil {
			return "", false, cerr
		}
		if readErr != nil {
			return fmt.Sprintf("read the prime's uncommitted paths: %s", readErr.Error()), false, nil
		}
		if len(dirty) == 0 {
			return "", false, nil
		}
		if !w.Now().Before(deadline) {
			return fmt.Sprintf("the prime still has uncommitted tracked paths after %s: %s; way forward: commit or discard them, then %s",
				PrimeWaitBound, strings.Join(dirty, ", "), w.Retry), false, nil
		}
		if reason, paused, err := w.pause(ctx, "a clean prime", primePollInterval); reason != "" || err != nil {
			return reason, paused, err
		}
	}
}

// TipLanded waits, for at most PrimeWaitBound, until origin's branch holds the prime's HEAD.
// It asks once for the push of a HEAD origin lacks.
func (w PrimeWaits) TipLanded(ctx context.Context, branch string) (reason string, paused bool, err error) {
	var deadline time.Time
	for {
		held, readErr := w.TipOnOrigin(branch)
		if cerr := cancelErr(ctx, w.Name); cerr != nil {
			return "", false, cerr
		}
		if readErr != nil {
			return fmt.Sprintf("read whether origin's %s holds the landed tip: %s", branch, readErr.Error()), false, nil
		}
		if held {
			return "", false, nil
		}
		if deadline.IsZero() {
			if pushErr := w.PushTip(); pushErr != nil {
				return fmt.Sprintf("ask for the push of the landed tip: %s", pushErr.Error()), false, nil
			}
			deadline = w.Now().Add(PrimeWaitBound)
			logger.Info("battenshed: origin lacks the landed tip, so the step asked for its push and waits for it", "producer", w.Name, "slug", w.Slug, "parent", branch)
		} else if !w.Now().Before(deadline) {
			return fmt.Sprintf("origin's %s still lacks the landed tip after %s; way forward: from the prime, run `lym loom pusher --worktree . --landing --push-now` and mend what keeps the push from landing; that command pushes only recorded landings, so push or reconcile in the prime by hand a commit on its branch that no landing made, then %s",
				branch, PrimeWaitBound, w.Retry), false, nil
		}
		if reason, paused, err := w.pause(ctx, "origin to hold the landed tip", primePollInterval); reason != "" || err != nil {
			return reason, paused, err
		}
	}
}

// pause sleeps for d between two polls of a wait for what, unless a pause is requested.
// Its results are those of the wait: a non-empty reason ends it.
func (w PrimeWaits) pause(ctx context.Context, what string, d time.Duration) (reason string, paused bool, err error) {
	requested, readErr := w.PauseRequested()
	if cerr := cancelErr(ctx, w.Name); cerr != nil {
		return "", false, cerr
	}
	if readErr != nil {
		return fmt.Sprintf("read the pause flag: %s", readErr.Error()), false, nil
	}
	if requested {
		return w.PausedReason(what), true, nil
	}
	w.Sleep(ctx, d)
	return "", false, cancelErr(ctx, w.Name)
}
