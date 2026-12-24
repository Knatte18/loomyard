// finalize_hold.go keeps a run from landing while something on the board holds its landing.
// The run waits with no parent lock held before it joins the landing queue,
// and a hold found under the lock sends it back to that wait.

package landingshed

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/parentlock"
)

// The poll spacing of the wait for a held landing starts at holdPollBase.
// It doubles to holdPollCeiling while what holds the landing is unchanged.
const (
	holdPollBase    = 5 * time.Second
	holdPollCeiling = 30 * time.Second
)

// landingHold is one read of what holds a run's landing.
// The zero value is a landing nothing holds.
type landingHold struct {
	// actions are the handles of the actions that hold the landing.
	actions []string
	// unread is the error of a failed read, which holds the landing too.
	unread error
}

// read reads what holds the run's landing now; with no seam wired nothing does.
func (d HoldDeps) read() landingHold {
	if d.Actions == nil {
		return landingHold{}
	}
	actions, err := d.Actions()
	return landingHold{actions: actions, unread: err}
}

// stands reports whether the landing is held.
func (h landingHold) stands() bool {
	return h.unread != nil || len(h.actions) > 0
}

// holder names what holds the landing, as in "action A3"; it is empty when nothing does.
func (h landingHold) holder() string {
	switch {
	case h.unread != nil:
		return "an unreadable board"
	case len(h.actions) == 0:
		return ""
	case len(h.actions) == 1:
		return "action " + h.actions[0]
	}
	return "actions " + strings.Join(h.actions, ", ")
}

// holdWait is what a run shows of its wait for a held landing, and where.
type holdWait struct {
	fz *Finalize
	// record is the wait record the run's scratch directory holds, naming the holder shown last.
	record parentlock.Wait
	// status is the detail the run's board status shows, empty for none.
	status                       string
	readFailures, statusFailures logger.Episode
}

// show shows hold on the run's wait record and board status, and reports whether the holder changed.
// A failed read leaves the board status as it is.
// A failed write is logged, and a failed status write is tried again by the next call.
func (w *holdWait) show(hold landingHold) (changed bool) {
	if hold.unread != nil {
		w.readFailures.Fail("landingshed: the board does not read, so it holds the landing until it does", "producer", finalizeName, "cause", hold.unread)
	} else {
		w.readFailures.Recover("landingshed: the board reads again during the wait for a held landing", "producer", finalizeName)
		w.showStatus(strings.Join(hold.actions, ", "))
	}
	if hold.holder() == w.record.Hold {
		return false
	}
	w.record.Hold = hold.holder()
	logger.Info("landingshed: the landing is held, so the run waits with no lock held", "producer", finalizeName, "holder", w.record.Hold)
	if err := parentlock.WriteWait(w.fz.guard.lock.WaitPath, w.record); err != nil {
		logger.Warn("landingshed: could not write the record of the wait for a held landing", "producer", finalizeName, "cause", err)
	}
	w.fz.guard.markWait("landing held by "+w.record.Hold, w.record.Started)
	return true
}

// showStatus makes the run's board status show detail, and restores it for an empty one.
func (w *holdWait) showStatus(detail string) {
	if detail == w.status {
		return
	}
	if err := w.fz.deps.Hold.ShowStatus(detail); err != nil {
		w.statusFailures.Fail("landingshed: could not show the held landing on the board status", "producer", finalizeName, "detail", detail, "cause", err)
		return
	}
	w.statusFailures.Recover("landingshed: the board status shows the held landing again", "producer", finalizeName)
	w.status = detail
}

// end takes the wait off the run's wait record and board status.
func (w *holdWait) end() {
	w.showStatus("")
	if err := parentlock.RemoveWait(w.fz.guard.lock.WaitPath); err != nil {
		logger.Warn("landingshed: could not remove the record of the wait for a held landing", "producer", finalizeName, "cause", err)
	}
	w.fz.guard.markWait("", time.Time{})
	logger.Info("landingshed: the wait for a held landing ended", "producer", finalizeName, "waited", time.Since(w.record.Started).Round(time.Second).String())
}

// waitForHold waits, with no parent lock held, until nothing holds the run's landing.
// The run's board status shows the handles of the actions that hold it meanwhile.
// A failed read of the holds holds the landing too, and is tried again.
// A run with nothing left to land waits for nothing.
// An entry the run already has in the landing queue is kept out of every batch while the run waits.
// An entry with no outcome when the wait began is kept out only until the run joins the queue again.
// It returns nil when the pass goes on, and otherwise how the call ends.
// A pause asking for the run's wait to end halts it and is spent.
func (fz *Finalize) waitForHold(ctx context.Context) *ending {
	hold := fz.deps.Hold.read()
	if !hold.stands() {
		return nil
	}
	if nothing, end := fz.nothingLeftToLand(ctx); nothing || end != nil {
		return end
	}
	keep := func(head string) error { return fz.deps.Queue.FailUntilRejoin(fz.deps.Slug, head) }
	if end := fz.failUndecidedEntry(ctx, keep); end != nil {
		return end
	}
	wait := &holdWait{fz: fz, record: parentlock.NewWait(fz.deps.ParentBranch, "")}
	defer wait.end()
	var pauseFailures logger.Episode
	for pause := holdPollBase; ; pause = min(2*pause, holdPollCeiling) {
		if wait.show(hold) {
			pause = holdPollBase
		}
		if fz.guard.pauseRequested(&pauseFailures) {
			return lockEnding(ctx, finalizeName, holdPausedReason(hold), parentlock.ErrPaused)
		}
		if err := fz.deps.Gather.Sleep(ctx, pause); err != nil {
			if cerr := cancelErr(ctx, finalizeName); cerr != nil {
				return &ending{err: cerr}
			}
			return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: wait for a held landing: %w", finalizeName, err))
		}
		if hold = fz.deps.Hold.read(); !hold.stands() {
			return nil
		}
		if nothing, end := fz.nothingLeftToLand(ctx); nothing || end != nil {
			return end
		}
	}
}

// holdPausedReason is the halt reason of a wait for a held landing that the operator's pause ended.
func holdPausedReason(hold landingHold) string {
	return fmt.Sprintf("halted while the landing was held by %s, as \"lym loom pause --after %s\" asked, and that pause is now cleared; way forward: run \"lym loom resume\", which waits again until nothing holds the landing", hold.holder(), finalizeName)
}

// nothingLeftToLand reports whether the parent branch already holds the run's work or its landing.
// A failed read of whether it holds the work halts as an owner check.
func (fz *Finalize) nothingLeftToLand(ctx context.Context) (bool, *ending) {
	landed, err := fz.landedOnParent()
	if err != nil {
		return false, fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: read whether the run already landed: %w", finalizeName, err))
	}
	if landed {
		return true, nil
	}
	held, err := fz.parentHoldsWork()
	if err != nil {
		return false, halt(ctx, finalizeName, ownerHoldsReadReason(err))
	}
	return held, nil
}

// stopForHold reads the holds again under the parent lock, for a landing that would move the parent next.
// When one stands, it takes the run's queue entry out, frees the lock and reports true.
// The next pass then waits for the hold.
// A non-nil ending, for an entry that could not be taken out, comes with true.
func (fz *Finalize) stopForHold(ctx context.Context) (stopped bool, end *ending) {
	hold := fz.deps.Hold.read()
	if !hold.stands() {
		return false, nil
	}
	if fz.deps.Queue != nil {
		if err := fz.deps.Queue.Remove(fz.deps.Slug); err != nil {
			return true, fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: take a held run out of the landing queue: %w", finalizeName, err))
		}
	}
	logger.Info("landingshed: the landing is held, so the run frees the parent lock with nothing landed", "producer", finalizeName, "holder", hold.holder(), "cause", hold.unread)
	fz.freeLock()
	return true, nil
}
