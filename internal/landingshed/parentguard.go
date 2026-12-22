// parentguard.go implements the guard that takes, frees and re-checks the parent lock for the rows that land on it.

package landingshed

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/landingcore"
	"github.com/Knatte18/loomyard/internal/landingwait"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/parentlock"
)

// parentGuard holds the lock seams, the parent branch and the wait mark one row takes the lock through.
type parentGuard struct {
	lock         ParentLockDeps
	parentBranch string
	waitMark     func(label string, start time.Time) error
	// sleep replaces the queue wait's timer; nil waits on the real one.
	sleep func(ctx context.Context, d time.Duration) error
	// onWaitEnd, when set, is told each stretch of a lock wait as it ends: its landing wait kind and its bounds.
	onWaitEnd func(kind string, from, to time.Time)
}

// newParentGuard builds a parentGuard from deps' told values.
func newParentGuard(deps Deps) parentGuard {
	return parentGuard{
		lock:         deps.Lock,
		parentBranch: deps.ParentBranch,
		waitMark:     deps.VerifyWaitMark,
		sleep:        deps.Lock.Sleep,
	}
}

// ensure takes the parent lock for the run, waiting in the queue while another run holds it.
// When front is set, the run waits at the front of the queue.
// While it waits it keeps the run's wait record and the driver strand's pane mark, and removes both on every way out.
// It logs the wait's start, each change of holder and the wait's end.
// The end line carries the wall-clock and the awake time waited.
// A gap between them points to a wall-clock step, or to a host suspend where the monotonic clock pauses in suspend.
// Each stretch of the wait between two changes of holder goes to onWaitEnd as it ends.
// It is a lock_queue stretch while the lock is free but another run's turn comes first,
// and a parent_lock stretch while another run holds the lock.
//
// It returns "" once the lock is held.
// It returns a non-empty reason when the operator halted the wait or the lock record is unreadable,
// and a caller returns it as a Stuck with Halt set.
// A wait the operator's pause ended returns its reason together with parentlock.ErrPaused,
// so the caller's halt can spend the pause.
// A cancellation and every other failure are returned as an error.
// A guard with no lock store takes no lock.
func (g parentGuard) ensure(ctx context.Context, producer string, front bool) (string, error) {
	if g.lock.Store == nil {
		return "", nil
	}
	owner, err := g.lock.Owner()
	if err != nil {
		return "", fmt.Errorf("landingshed: %s: resolve the parent lock owner: %w", producer, err)
	}

	label := "parent lock " + g.parentBranch
	var waiting bool
	var waitStarted time.Time
	var holderSlug string
	var pauseFailures logger.Episode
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
			g.markWait(label, time.Now())
		},
		Paused: func() bool { return g.pauseRequested(&pauseFailures) },
		Sleep:  g.sleep,
		Front:  front,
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
		g.markWait("", time.Time{})
	}

	facts := landingcore.LockWaitFacts{Producer: producer, Branch: g.parentBranch, HolderSlug: holderSlug}
	switch {
	case err == nil:
	case errors.Is(err, parentlock.ErrPaused):
		facts.AcquirePaused = true
	case errors.Is(err, parentlock.ErrUnreadable):
		facts.UnreadableError = err
	default:
		facts.AcquireFailed = true
	}
	stop := landingcore.LockWait(facts).Stop
	switch {
	case stop.Kind == landingcore.StopFail:
		return "", fmt.Errorf("landingshed: %s: take the parent lock on %q: %w", producer, g.parentBranch, err)
	case facts.AcquirePaused:
		return stop.Reason, parentlock.ErrPaused
	}
	return stop.Reason, nil
}

// lockWaitKind returns the landing wait kind of a lock wait stretch whose attempt found holder.
// An attempt that found the lock free but another run's turn first carries the zero record.
func lockWaitKind(holder parentlock.Record) string {
	return landingcore.LockWait(landingcore.LockWaitFacts{
		LockFree:       holder.Owner == (parentlock.Owner{}),
		LockQueueKind:  landingwait.KindLockQueue,
		ParentLockKind: landingwait.KindParentLock,
	}).WaitKind
}

// release frees the run's own parent lock record, leaving a record another process owns alone.
// A failure is only logged, since release returns no error.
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
// A record that no longer names the run, or none, means something released the lock:
// another machine's ownership of the run, whose hand-over releases it, or an operator's `lym batten lock release`.
// An unreadable record is a reason too, not an error.
// Both reasons open with LandingStopPrefix, so only the orch's `lym loom resume` lifts the halt they make,
// and each comes with its landing-halt kind.
// A guard with no lock store holds no lock and checks none.
// Any other failure is returned as an error.
func (g parentGuard) stillHeld(producer string) (HaltKind, string, error) {
	if g.lock.Store == nil {
		return "", "", nil
	}
	owner, err := g.lock.Owner()
	if err != nil {
		return "", "", fmt.Errorf("landingshed: %s: resolve the parent lock owner: %w", producer, err)
	}
	record, found, err := g.lock.Store.Read(g.parentBranch)
	facts := landingcore.LockRecheckFacts{
		Branch:         g.parentBranch,
		Prefix:         LandingStopPrefix,
		UnreadableKind: string(HaltLockUnreadable),
		NotOwnedKind:   string(HaltLockNotOwned),
	}
	switch {
	case errors.Is(err, parentlock.ErrUnreadable):
		facts.ReadError = err
	case err != nil:
		return "", "", fmt.Errorf("landingshed: %s: re-read the parent lock on %q: %w", producer, g.parentBranch, err)
	default:
		facts.Found, facts.SameRun = found, found && record.Owner.SameRun(owner)
	}
	verdict := landingcore.LockRecheck(facts)
	return HaltKind(verdict.HaltKind), verdict.Reason, nil
}

// pauseRequested reads the told pause seam, which reports a `--after` naming the waiting row.
// A read error counts as not paused.
// The wait polls it, so failures is the episode of its read errors:
// a Warn at the first, Debug while it repeats and an Info at the next good read.
func (g parentGuard) pauseRequested(failures *logger.Episode) bool {
	if g.lock.PauseRequested == nil {
		return false
	}
	paused, err := g.lock.PauseRequested()
	if err != nil {
		failures.Fail("landingshed: could not read the pause flag during the parent lock wait", "cause", err)
	} else {
		failures.Recover("landingshed: the pause flag reads again during the parent lock wait")
	}
	return landingcore.LockWait(landingcore.LockWaitFacts{PauseSet: paused, PauseError: err}).Paused
}

// markWait sets the driver strand's pane mark to label, started at start, and clears it when label is empty.
// A failure is logged: the mark is display only.
func (g parentGuard) markWait(label string, start time.Time) {
	if g.waitMark == nil {
		return
	}
	if err := g.waitMark(label, start); err != nil {
		logger.Warn("landingshed: could not set the parent lock wait mark", "label", label, "cause", err)
	}
}
