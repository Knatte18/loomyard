// watcher_compact.go is the compact cycle's compacting phase.
// It injects `/compact`, completes on a compaction boundary and enters the reload.
// It aborts a compact that never completed.

package orchengine

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// The abort reasons of a compact that never completed.
const (
	// abortCompactEnded is a turn end read after the typed `/compact` with no compaction boundary.
	// An interrupted compact ends this way.
	abortCompactEnded = "the compact ended without completing"
	// abortCompactTimedOut is a compact with no boundary past the handoff timeout.
	abortCompactTimedOut = "compaction timed out"
)

// startCompacting renders the focus first, so a stencil failure changes nothing, then persists compacting.
// The caller must have seen the note gate pass, so the note becomes LastHandoff.
// The `/compact` itself is sent by the next tickCompacting.
func (w *Watcher) startCompacting(st State, now time.Time) error {
	if _, err := RenderCompactFocus(w.stencilsDir); err != nil {
		return err
	}
	st.LastHandoff = st.PendingHandoff
	if _, err := w.enter(st, PhaseCompacting, now); err != nil {
		return err
	}
	w.newest = nil
	return nil
}

// reloadAfterCompaction renders the role file and the resume pointer naming the cycle's note.
// It then enters the reload sequence.
// A stencil failure returns to idle with the reason.
func (w *Watcher) reloadAfterCompaction(st State, now time.Time) error {
	oweRoleReread(&st)
	if err := w.renderRoleFile(); err != nil {
		return w.toIdle(st, err.Error())
	}
	resume, err := RenderResumePrompt(w.stencilsDir, w.paths.RolePath, st.LastHandoff)
	if err != nil {
		return w.toIdle(st, fmt.Sprintf("resume stencil %s failed to render: %v", resumeStencilName, err))
	}
	st.PendingResume = WithLaunchFacts(w.paths, resume)
	return w.startReload(st, now, true)
}

// withdrawQueuedCompact withdraws the `/compact` inject still queued after the session compacted on its own.
// This keeps the session from compacting a second time.
// The inject counts as still queued when its step is pending and not yet typed.
// That holds when creel never answered its send, or when creel reads it queued or sending.
// The withdraw is receiver-wide: it also removes any other queued watcher item to the orch.
// Creel's withdraw leaves an inject a delivery attempt holds,
// and a busy attempt puts it back in the queue,
// so the outcome is read again after the withdraw.
// One still queued or sending keeps the step pending and answers errCompactInFlight, so the next call withdraws again.
// Past the handoff timeout from the phase entry, such a step is dropped with a warning.
// A resume line the withdraw removed has its pause-record mark cleared;
// a failed clear drops a withdrawn step, keeps the line in State.ResumeLineWithdrawn, and fails the call,
// and a later call clears the mark although no withdraw runs.
// A creel failure is recorded through creelFailed.
// It is answered with errCompactWithdrawHeld, which leaves the phase as it was for the next call to retry.
// A failure of the read after the withdraw also keeps a withdrawn resume line in State.ResumeLineWithdrawn.
func (w *Watcher) withdrawQueuedCompact(st *State) error {
	if st.Pending == nil || st.PhaseInjected {
		return w.clearWithdrawnResumeLine(st)
	}
	queued := st.Pending.ID == 0
	if !queued {
		outcome, err := w.creel.InjectOutcome(st.Pending.ID)
		if err != nil {
			return w.holdOnCreelFailure(st, err)
		}
		queued = outcome.State == CreelQueued || outcome.State == CreelSending
	}
	if !queued {
		return w.clearWithdrawnResumeLine(st)
	}
	name, err := w.orchName(*st)
	if err != nil {
		return w.holdOnCreelFailure(st, err)
	}
	withdrawn, err := w.creel.Withdraw(name)
	if err != nil {
		return w.holdOnCreelFailure(st, err)
	}
	inFlight := false
	if st.Pending.ID != 0 {
		outcome, err := w.creel.InjectOutcome(st.Pending.ID)
		if err != nil {
			st.ResumeLineWithdrawn = st.ResumeLineWithdrawn || slices.ContainsFunc(withdrawn, func(message CreelWithdrawn) bool { return message.Subject == pauserecord.ResumeLine })
			if saveErr := w.save(*st); saveErr != nil {
				return saveErr
			}
			return w.holdOnCreelFailure(st, err)
		}
		inFlight = outcome.State == CreelQueued || outcome.State == CreelSending
	}
	if inFlight && w.clock.Now().Sub(st.PhaseEnteredAt) >= w.cfg.HandoffTimeout() {
		logger.Warn("orch: the queued compact stayed in a delivery attempt past the handoff timeout; the reload goes on", "strandGUID", st.Strand, "id", st.Pending.ID)
		inFlight = false
	}
	if !inFlight {
		st.Pending = nil
	}
	if w.pause != nil {
		if st.ResumeLineWithdrawn {
			withdrawn = append(withdrawn, CreelWithdrawn{Subject: pauserecord.ResumeLine})
		}
		if err := ClearResumeNoticed(w.pause.RecordPath, st.Strand, withdrawn, w.clock.Now()); err != nil {
			st.ResumeLineWithdrawn = slices.ContainsFunc(withdrawn, func(message CreelWithdrawn) bool { return message.Subject == pauserecord.ResumeLine })
			if saveErr := w.save(*st); saveErr != nil {
				return saveErr
			}
			return err
		}
		st.ResumeLineWithdrawn = false
	}
	if inFlight {
		logger.Debug("orch: the queued compact is in a delivery attempt; withdrawing again at the next tick", "strandGUID", st.Strand, "id", st.Pending.ID)
		return errCompactInFlight
	}
	return nil
}

// clearWithdrawnResumeLine retries the pause-record mark clear of a resume line that an earlier withdraw removed.
// On success it unsets State.ResumeLineWithdrawn.
// It does nothing when no such line is recorded.
func (w *Watcher) clearWithdrawnResumeLine(st *State) error {
	if !st.ResumeLineWithdrawn || w.pause == nil {
		return nil
	}
	if err := ClearResumeNoticed(w.pause.RecordPath, st.Strand, []CreelWithdrawn{{Subject: pauserecord.ResumeLine}}, w.clock.Now()); err != nil {
		return err
	}
	st.ResumeLineWithdrawn = false
	return nil
}

// holdOnCreelFailure records a failed creel call through creelFailed and answers errCompactWithdrawHeld;
// when saving the record fails, it answers that save error instead.
func (w *Watcher) holdOnCreelFailure(st *State, err error) error {
	if saveErr := w.creelFailed(st, err); saveErr != nil {
		return saveErr
	}
	return errCompactWithdrawHeld
}

// tickCompacting searches the transcript from State.ReadingTurnEnd for a compaction boundary on every tick.
// It searches every tick because a compaction ends without a turn end.
// The boundary is searched for rather than read off the newest entry.
// A message answered right after the boundary would hide it there.
// The phase completes on a boundary after the phase was entered, whatever follows it;
// an earlier boundary never completes it.
// With no such boundary, the compact never completed once a turn end is read after its typing.
// It never completed either past the handoff timeout.
// The phase then returns to idle with the reason.
// It sets LastDeferral, which holds the next automatic trigger for the soft idle.
// It also sets RestAfterAbort, so a pending request starts without waiting for a fresh turn end.
// The `/compact` is injected once: an expired one is queued again,
// and an unconfirmed one keeps the search going for the boundary.
func (w *Watcher) tickCompacting(st State, now time.Time) error {
	var boundary shuttleengine.CompactionBoundary
	qualifying := false
	if st.ReadingTurnEnd != nil {
		var err error
		if boundary, qualifying, err = w.session.CompactedSince(st.Strand, *st.ReadingTurnEnd, st.PhaseEnteredAt); err != nil {
			return err
		}
	}
	storeReadingThrough := func(turnEnd *shuttleengine.Event) error {
		if turnEnd == nil {
			return nil
		}
		reading, err := w.session.ContextTokens(st.Strand, *turnEnd)
		if err != nil {
			return err
		}
		storeReading(&st, reading, *turnEnd)
		return nil
	}
	abort := func(reason string, turnEnd *shuttleengine.Event) error {
		if err := storeReadingThrough(turnEnd); err != nil {
			return err
		}
		st.LastDeferral, st.RestAfterAbort = now, true
		return w.toIdle(st, reason)
	}

	if qualifying {
		logger.Info("orch: compaction boundary found", "strandGUID", st.Strand, "boundaryAt", boundary.At)
		if err := w.withdrawQueuedCompact(&st); err != nil {
			if errors.Is(err, errCompactWithdrawHeld) || errors.Is(err, errCompactInFlight) {
				return nil
			}
			return err
		}
		if err := storeReadingThrough(st.ReadingTurnEnd); err != nil {
			return err
		}
		st.CycleCount++
		st.PointerMarkSince = st.CompactionBaseline
		st.CompactionBaseline = boundary.At
		if err := w.removeSatisfiedRequest(CycleCompact, boundary.At); err != nil {
			return err
		}
		return w.reloadAfterCompaction(st, now)
	}
	outcome, typed, err := w.stepOutcome(&st)
	if err != nil {
		return err
	}
	if outcome.State == CreelWithdrawnState {
		return w.toIdle(st, "the compact was withdrawn")
	}
	if typed {
		st.Pending, st.PhaseInjected, st.CompactSendingAt = nil, true, outcome.SendingAt
		if err := w.save(st); err != nil {
			return err
		}
	}
	if st.PhaseInjected {
		if turnEnd, ended := w.turnEndAfterSending(st.CompactSendingAt); ended {
			logger.Warn("orch: a turn ended after the compact with no compaction boundary", "strandGUID", st.Strand, "sendingAt", st.CompactSendingAt)
			return abort(abortCompactEnded, &turnEnd)
		}
	}
	if now.Sub(st.PhaseEnteredAt) >= w.cfg.HandoffTimeout() {
		return abort(abortCompactTimedOut, st.ReadingTurnEnd)
	}
	if st.Pending != nil || st.PhaseInjected {
		return nil
	}
	focus, err := RenderCompactFocus(w.stencilsDir)
	if err != nil {
		return err
	}
	return w.sendStep(&st, false, CreelStep{Command: commandCompact, Argument: focus}, "", now)
}
