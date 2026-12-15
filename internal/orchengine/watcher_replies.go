// watcher_replies.go is the watcher's handling of the orch's replies to the note request.
// It honours a `defer` of a soft cycle and refuses one of any other cycle by mail.
// It also keeps the note gate shut while the orch still has such a refusal to act on.
// An unread refusal is withdrawn when the note phase aborts.

package orchengine

import (
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pauserecord"
)

// The two bodies of a reply to the note request the watcher recognises.
const (
	// replyWritten marks a reply the watcher ignores, since the note gate reads the note itself.
	replyWritten = "written"
	// replyDefer declines a soft cycle.
	replyDefer = "defer"
)

// errNotBound reports that the watcher has not yet set its events cursor for the recorded strand.
// It cannot act on a reply until then.
var errNotBound = errors.New("orch: the watcher is not bound to the recorded strand yet")

// readReplies handles the messages of the watcher's creel mailbox before the client acknowledges the read.
// A failure leaves the messages unread.
// Only a reply from the orch strand whose `reply_to` is the pending note request or its newest refusal counts;
// every other message is logged and dropped.
// A `defer` body declines a soft cycle whose note is still unwritten.
// In any other cycle whose note is unwritten it is recorded as a refusal owed, which the handoff phase posts.
// It is ignored once the note is written, since the cycle goes on at the turn's end.
// A body starting with `written` is logged and dropped, since the note gate reads the note itself.
// Any other body is logged and dropped too.
func (w *Watcher) readReplies(messages []CreelMessage) error {
	st, err := LoadState(w.paths)
	if err != nil {
		return err
	}
	if !w.started || w.strand != st.Strand {
		return errNotBound
	}
	now := w.clock.Now()
	for _, message := range messages {
		if st.Phase != PhaseHandoffRequested || st.RequestID == 0 || message.ReplyTo != st.RequestID {
			logger.Info("orch: creel message dropped, it answers no pending request", "messageID", message.ID, "from", message.From, "replyTo", message.ReplyTo)
			continue
		}
		name, err := w.orchName(st)
		if err != nil {
			return err
		}
		if message.From != name {
			logger.Info("orch: creel message dropped, it is not from the orch strand", "messageID", message.ID, "from", message.From, "orch", name)
			continue
		}
		body := strings.TrimSpace(message.Body)
		if body == replyDefer {
			written, err := handoffWritten(st.PendingHandoff)
			if err != nil {
				return err
			}
			if written {
				logger.Info("orch: defer ignored, the note is already written", "messageID", message.ID)
				continue
			}
			if st.CycleTrigger == TriggerSoft {
				st.LastDeferral = now
				return w.toIdle(st, "deferred")
			}
			logger.Info("orch: defer refused, only a soft cycle may be declined", "messageID", message.ID, "trigger", st.CycleTrigger)
			// A refusal still being sent answers this reply too.
			if st.Pending == nil {
				st.DeferRefusal = DeferRefusalOwed
				if err := w.save(st); err != nil {
					return err
				}
			}
			continue
		}
		if strings.HasPrefix(body, replyWritten) {
			logger.Info("orch: a written reply is ignored, the note gate reads the note itself", "messageID", message.ID)
			continue
		}
		logger.Info("orch: reply dropped, only `defer` is acted on", "messageID", message.ID)
	}
	return nil
}

// postDeferRefusal posts the mail telling the orch that its `defer` was refused and the note is still due.
// The mail takes the note request's place as the message a reply answers, so a further `defer` is refused too.
// State.RequestReadAt stays, so refusals never extend the handoff timeout.
func (w *Watcher) postDeferRefusal(st *State, now time.Time) error {
	body, err := RenderDeferRefusal(w.stencilsDir, st.PendingHandoff, w.paths.NoteTemplatePath)
	if err != nil {
		return err
	}
	st.DeferRefusal = DeferRefusalSent
	return w.sendStep(st, true, CreelStep{}, body, now)
}

// settleDeferRefusal reports whether a passed note gate may act, given a refusal posted during the phase.
// A refusal the orch has read starts or continues a turn, so the newest turn end must come after the read.
// The two times are compared in whole seconds.
// A turn end recorded before the read, in the same second included, never counts:
// mail that wakes an idle orch follows the turn end that left it idle, and the note is written in the new turn.
// An unread refusal is withdrawn, so it never reaches the session after its context was cleared or compacted.
// One that creel did not remove is being read, and one with no id yet is still being sent: both answer false.
// A failed creel call is recorded through `creelFailed` and answers false.
func (w *Watcher) settleDeferRefusal(st *State) (bool, error) {
	if st.DeferRefusal != DeferRefusalSent {
		return true, w.clearWithdrawnResumeLine(st)
	}
	if st.Pending != nil {
		return false, nil
	}
	readAt, err := w.creel.MailReadAt(st.RequestID)
	if err != nil {
		return false, w.creelFailed(st, err)
	}
	if !readAt.IsZero() {
		if err := w.clearAndSaveWithdrawnResumeLine(st); err != nil {
			return false, err
		}
		return w.newest.At.Unix() > readAt.Unix(), nil
	}
	removed, held, err := w.withdrawUnreadRefusal(st)
	if err != nil || held {
		return false, err
	}
	return removed, w.clearAndSaveWithdrawnResumeLine(st)
}

// abortHandoff ends the note phase with reason, withdrawing first a refusal the orch has not read.
// Without the withdraw the refusal would later tell the orch that an ended cycle still waits for its note.
// A failed creel call is recorded through `creelFailed` and keeps the phase, so the next tick tries the abort again.
func (w *Watcher) abortHandoff(st State, reason string) error {
	if st.DeferRefusal == DeferRefusalSent && st.RequestID != 0 {
		readAt, err := w.creel.MailReadAt(st.RequestID)
		if err != nil {
			return w.creelFailed(&st, err)
		}
		if readAt.IsZero() {
			if _, held, err := w.withdrawUnreadRefusal(&st); err != nil || held {
				return err
			}
			if err := w.clearAndSaveWithdrawnResumeLine(&st); err != nil {
				return err
			}
		}
	}
	return w.toIdle(st, reason)
}

// withdrawUnreadRefusal withdraws the unread refusal st holds and reports whether creel removed it.
// A refusal an earlier withdraw removed, whose answer or save was lost, counts as removed:
// creel journals it as withdrawn, though a later withdraw no longer lists it.
// The withdraw is receiver-wide, so it can also remove the resume line of a lifted pause;
// State.ResumeLineWithdrawn records that and is saved before any call that can fail.
// A failed creel call is recorded through `creelFailed` and answers held.
func (w *Watcher) withdrawUnreadRefusal(st *State) (removed, held bool, err error) {
	name, err := w.orchName(*st)
	if err != nil {
		return false, true, w.creelFailed(st, err)
	}
	withdrawn, err := w.creel.Withdraw(name)
	if err != nil {
		return false, true, w.creelFailed(st, err)
	}
	if w.pause != nil && slices.ContainsFunc(withdrawn, func(message CreelWithdrawn) bool { return message.Subject == pauserecord.ResumeLine }) {
		st.ResumeLineWithdrawn = true
	}
	removed = slices.ContainsFunc(withdrawn, func(message CreelWithdrawn) bool { return message.ID == st.RequestID })
	if !removed {
		removed, err = w.creel.MailWithdrawn(st.RequestID)
		if err != nil {
			if saveErr := w.save(*st); saveErr != nil {
				return false, true, saveErr
			}
			return false, true, w.creelFailed(st, err)
		}
	}
	if removed {
		st.DeferRefusal = DeferRefusalNone
	}
	// Saved before the mark is cleared: a later withdraw lists neither message again.
	return removed, false, w.save(*st)
}

// clearAndSaveWithdrawnResumeLine retries the mark clear of a withdrawn resume line.
// It saves st when the clear unset State.ResumeLineWithdrawn.
func (w *Watcher) clearAndSaveWithdrawnResumeLine(st *State) error {
	recorded := st.ResumeLineWithdrawn
	if err := w.clearWithdrawnResumeLine(st); err != nil {
		return err
	}
	if recorded && !st.ResumeLineWithdrawn {
		return w.save(*st)
	}
	return nil
}
