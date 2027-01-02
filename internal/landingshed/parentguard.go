// parentguard.go implements the guard that takes, frees and re-checks the parent lock.

package landingshed

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/landingwait"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/parentlock"
)

// parentGuard holds the lock seams and the parent branch one row takes the lock through.
type parentGuard struct {
	lock         ParentLockDeps
	parentBranch string
	// sleep replaces the queue wait's timer; nil waits on the real one.
	sleep func(ctx context.Context, d time.Duration) error
	// onWaitEnd, when set, is told each stretch of a lock wait as it ends: its landing wait kind and its bounds.
	onWaitEnd func(kind string, from, to time.Time)
	// landed, when set, reports whether the run has landed and can finish without the lock.
	landed func() (bool, error)
}

// newParentGuard builds a parentGuard from deps' told values.
func newParentGuard(deps Deps) parentGuard {
	return parentGuard{
		lock:         deps.Lock,
		parentBranch: deps.ParentBranch,
		sleep:        deps.Lock.Sleep,
	}
}

// ensure takes the parent lock for the run, waiting in the queue while another run holds it.
// When front is set, the run waits at the front of the queue.
// While it waits it keeps the run's wait record, and removes it on every way out.
// It logs the wait's start, each change of holder and the wait's end.
// The end line carries the wall-clock and the awake time waited.
// A gap between them points to a wall-clock step, or to a host suspend where the monotonic clock pauses in suspend.
// Each stretch of the wait between two changes of holder goes to onWaitEnd as it ends.
// It is a lock_queue stretch while the lock is free but another run's turn comes first,
// and a parent_lock stretch while another run holds the lock.
//
// It returns "" once the lock is held.
// It returns a non-empty reason when the operator halted the wait or the lock record is unreadable,
// to be returned as a Stuck with Halt set.
// A wait the operator's pause ended returns its reason together with parentlock.ErrPaused,
// so the caller's halt can spend the pause.
// It returns parentlock.ErrNotNeeded, with the lock not held, once landed reports true.
// A guard with no lock store takes no lock.
func (g parentGuard) ensure(ctx context.Context, producer string, front bool) (string, error) {
	if g.lock.Store == nil {
		return "", nil
	}
	owner, err := g.lock.Owner()
	if err != nil {
		return "", fmt.Errorf("landingshed: %s: resolve the parent lock owner: %w", producer, err)
	}

	var waiting bool
	var waitStarted time.Time
	var holderSlug string
	var pauseFailures, landedFailures logger.Episode
	var stretchKind string
	var stretchStarted time.Time
	endStretch := func(at time.Time) {
		if g.onWaitEnd != nil {
			g.onWaitEnd(stretchKind, stretchStarted, at)
		}
	}
	waiter := parentlock.Waiter{
		OnWait: func(holder parentlock.Record) {
			now := time.Now()
			if waiting {
				logger.Info("landingshed: the parent lock changed holder during the wait", "producer", producer, "branch", g.parentBranch, "holder", holder.Owner.Slug)
				endStretch(now)
			} else {
				waitStarted = now
				logger.Info("landingshed: waiting for the parent lock", "producer", producer, "branch", g.parentBranch, "holder", holder.Owner.Slug)
			}
			stretchKind, stretchStarted = lockWaitKind(holder), now
			waiting = true
			holderSlug = holder.Owner.Slug
			if err := parentlock.WriteWait(g.lock.WaitPath, parentlock.NewWait(g.parentBranch, holderSlug)); err != nil {
				logger.Warn("landingshed: could not write the parent lock wait record", "cause", err)
			}
		},
		Paused:    func() bool { return g.pauseRequested(&pauseFailures) },
		NotNeeded: func() bool { return g.runLanded(&landedFailures) },
		Sleep:     g.sleep,
		Front:     front,
	}
	_, err = g.lock.Store.Acquire(ctx, g.parentBranch, owner, waiter)
	if waiting {
		// Round(0) strips the monotonic reading, so the wall-clock difference counts time the host spent suspended.
		ended := time.Now()
		logger.Info("landingshed: the parent lock wait ended", "producer", producer, "branch", g.parentBranch, "holder", holderSlug,
			"granted", err == nil, "waited", ended.Round(0).Sub(waitStarted.Round(0)).Round(time.Second).String(),
			"awake", ended.Sub(waitStarted).Round(time.Second).String())
		endStretch(ended)
		if removeErr := parentlock.RemoveWait(g.lock.WaitPath); removeErr != nil {
			logger.Warn("landingshed: could not remove the parent lock wait record", "cause", removeErr)
		}
	}

	switch {
	case err == nil:
		return "", nil
	case errors.Is(err, parentlock.ErrNotNeeded):
		logger.Info("landingshed: the run has landed, so it finishes without the parent lock", "producer", producer, "branch", g.parentBranch, "cause", err)
		return "", parentlock.ErrNotNeeded
	case errors.Is(err, parentlock.ErrPaused):
		// An empty holder is a wait whose last attempt found the lock free and another run's turn first.
		if holderSlug == "" {
			return fmt.Sprintf("halted while waiting in the parent lock queue on %q behind other runs, as \"lym loom pause --after %s\" asked, and that pause is now cleared; way forward: run \"lym loom resume\", which waits in the queue again until its turn comes", g.parentBranch, producer), parentlock.ErrPaused
		}
		return fmt.Sprintf("halted while waiting for the parent lock on %q held by %s, as \"lym loom pause --after %s\" asked, and that pause is now cleared; way forward: run \"lym loom resume\", which waits in the queue again until %s frees the lock", g.parentBranch, holderSlug, producer, holderSlug), parentlock.ErrPaused
	case errors.Is(err, parentlock.ErrUnreadable):
		return fmt.Sprintf("the parent lock record of %q is unreadable: %v; way forward: run \"lym batten lock release %s\" from the prime, then \"lym loom resume\" in the task worktree", g.parentBranch, err, g.parentBranch), nil
	default:
		return "", fmt.Errorf("landingshed: %s: take the parent lock on %q: %w", producer, g.parentBranch, err)
	}
}

// lockWaitKind returns the landing wait kind of a lock wait stretch whose attempt found holder.
// An attempt that found the lock free but another run's turn first carries the zero record.
func lockWaitKind(holder parentlock.Record) string {
	if holder.Owner == (parentlock.Owner{}) {
		return landingwait.KindLockQueue
	}
	return landingwait.KindParentLock
}

// release frees the run's own parent lock record, leaving a record another process owns alone.
// A failure is only logged.
func (g parentGuard) release(producer string) {
	if g.lock.Store == nil {
		return
	}
	owner, err := g.lock.Owner()
	if err != nil {
		logger.Warn("landingshed: could not resolve the parent lock owner to release it", "producer", producer, "cause", err)
		return
	}
	if _, err := g.lock.Store.Release(g.parentBranch, owner); err != nil {
		logger.Warn("landingshed: could not release the parent lock", "producer", producer, "branch", g.parentBranch, "cause", err)
	}
}

// stillHeld re-reads the parent lock record just before a landing and returns "" when it still names this run.
// A record that no longer names the run, or none, means something released the lock, and comes back as a reason.
// An unreadable record is a reason too, not an error.
// Both reasons open with LandingStopPrefix, so only the orch's `lym loom resume` lifts the halt they make,
// and each comes with its landing-halt kind.
// A guard with no lock store holds no lock and checks none.
func (g parentGuard) stillHeld(producer string) (HaltKind, string, error) {
	if g.lock.Store == nil {
		return "", "", nil
	}
	owner, err := g.lock.Owner()
	if err != nil {
		return "", "", fmt.Errorf("landingshed: %s: resolve the parent lock owner: %w", producer, err)
	}
	record, found, err := g.lock.Store.Read(g.parentBranch)
	switch {
	case errors.Is(err, parentlock.ErrUnreadable):
		return HaltLockUnreadable, fmt.Sprintf("%sthe parent lock record of %q is unreadable before the landing: %v; nothing was landed; way forward: run \"lym batten lock release %s\" from the prime, then \"lym loom resume\" in the task worktree", LandingStopPrefix, g.parentBranch, err, g.parentBranch), nil
	case err != nil:
		return "", "", fmt.Errorf("landingshed: %s: re-read the parent lock on %q: %w", producer, g.parentBranch, err)
	case found && record.Owner.SameRun(owner):
		return "", "", nil
	}
	return HaltLockNotOwned, fmt.Sprintf("%sthe parent lock on %q no longer names this run, so something released it before the landing: another machine's ownership of the run, whose hand-over releases it, or an operator's `lym batten lock release`; nothing was landed; way forward: `lym loom resume` once the run is this machine's, which after an operator's release holds already", LandingStopPrefix, g.parentBranch), nil
}

// pauseRequested reports whether a `--after` pause names the waiting row.
// A read error counts as not paused.
// failures is the episode of the read errors, the same one for every call of one wait.
func (g parentGuard) pauseRequested(failures *logger.Episode) bool {
	if g.lock.PauseRequested == nil {
		return false
	}
	paused, err := g.lock.PauseRequested()
	if err != nil {
		failures.Fail("landingshed: could not read the pause flag during the parent lock wait", "cause", err)
		return false
	}
	failures.Recover("landingshed: the pause flag reads again during the parent lock wait")
	return paused
}

// runLanded reports whether the waiting run has landed and can finish without the lock.
// A read error counts as not landed, and so does a guard that is told no such read.
// failures is the episode of the read errors, the same one for every call of one wait.
func (g parentGuard) runLanded(failures *logger.Episode) bool {
	if g.landed == nil {
		return false
	}
	landed, err := g.landed()
	if err != nil {
		failures.Fail("landingshed: could not read whether the run has landed during the parent lock wait", "cause", err)
		return false
	}
	failures.Recover("landingshed: whether the run has landed reads again during the parent lock wait")
	return landed
}
