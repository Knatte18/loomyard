// persist.go implements the run loop's status-file writes: one merge write per transition of the run,
// and which marks each kind of transition records.

package shedengine

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/state"
)

// persist writes one transition of the run to the status file: current_producer, state, error, history and activity.
// It clears the transient class, refusal kind, halt kind, parent notice and pause_reason.
// When consumePause is true, it also clears pause_requested and pause_requested_by.
// routedTo is the row a Stuck verdict was just routed to, and it is empty for every other write;
// it selects the "<producer> → bounced to <routedTo>" wording of activity.last.
// A write that appends or folds no history entry keeps the file's activity.last,
// so a pause right after a bounce keeps the bounce wording, and a resume after a halt keeps "<producer> → stuck".
// The product field, keys Status does not know and, unless consumePause is true, a concurrent pause request survive.
// A concurrent writer is safe only if it takes the same StatusLockPath, because that lock is advisory.
// Every write then calls CommitStatus, when set, with nextCurrentProducer and nextState,
// even when current_producer is unchanged, since state, history and error can change without it.
func (s *Shed) persist(nextCurrentProducer string, nextState State, nextError string, nextHistory []HistoryEntry, consumePause bool, routedTo string) error {
	return s.persistTransient(nextCurrentProducer, nextState, nextError, nextHistory, consumePause, false, routedTo, "", "", "")
}

// recordedVerdict reports whether writing next records a verdict against cur, the current history.
// A verdict is a longer history, or an equal-length one whose last entry's Repeats changed, which is a fold.
func recordedVerdict(cur, next []HistoryEntry) bool {
	if len(next) > len(cur) {
		return true
	}
	if len(next) == 0 || len(next) != len(cur) {
		return false
	}
	return next[len(next)-1].Repeats != cur[len(cur)-1].Repeats
}

// persistTransient writes the status file, recording the transient class and the parent notice.
// Every write sets Transient and ParentNotice, so a later step never carries a stale class or notice.
// Set clearConditions only for the write that records paused for a fired condition;
// when it is false, a recorded condition is carried through unchanged.
// A write that appends a history entry hands the pending caller label to the appended entry and clears it;
// a write that appends none carries the label through.
// pauseReason is recorded as pause_reason when nextState is StatePaused.
// It keeps the entered row, so a resume or a halt re-calls the row without evaluating its entry gate.
func (s *Shed) persistTransient(nextCurrentProducer string, nextState State, nextError string, nextHistory []HistoryEntry, consumePause, clearConditions bool, routedTo string, transient TransientClass, parentNotice, pauseReason string) error {
	return s.persistMarked(false, nextCurrentProducer, nextState, nextError, nextHistory, consumePause, clearConditions, routedTo, transient, "", parentNotice, pauseReason, false, "", false)
}

// persistFailed writes the failed status of a producer error, recording its transient class and refusal kind.
// It keeps the entered row, so a resume re-calls the row without evaluating its entry gate.
func (s *Shed) persistFailed(currentProducer, errorText string, nextHistory []HistoryEntry, transient TransientClass, refusal RefusalKind) error {
	return s.persistMarked(false, currentProducer, StateFailed, errorText, nextHistory, false, false, "", transient, refusal, "", "", false, "", false)
}

// persistHalt writes the blocked status of a Stuck that blocks the run at its own row.
// It records haltKind as the status's halt kind.
// When clearPauseAfter is set, the same write clears a pause_after naming the row, with its label.
// It keeps the entered row, so a resume re-calls the row without evaluating its entry gate.
func (s *Shed) persistHalt(currentProducer, reason string, nextHistory []HistoryEntry, haltKind string, clearPauseAfter bool) error {
	return s.persistMarked(false, currentProducer, StateBlocked, reason, nextHistory, false, false, "", "", "", "", "", false, haltKind, clearPauseAfter)
}

// persistRouted writes a routed running outcome or a skip, with an empty error, transient class and parent notice.
// It clears the entered row, so a row is entered only between its entry evaluation and its verdict;
// a route back into it evaluates its gate again.
// It records ResumedBy as the pending caller label, since a skip can be the first write of a resumed run.
func (s *Shed) persistRouted(nextCurrentProducer string, nextState State, nextHistory []HistoryEntry, clearConditions bool, routedTo, pauseReason string) error {
	return s.persistMarked(true, nextCurrentProducer, nextState, "", nextHistory, false, clearConditions, routedTo, "", "", "", pauseReason, true, "", false)
}

// persistMarked writes the status file for one transition of the run.
// When markResume is true, it records ResumedBy as the pending caller label.
// It does so only over a blocked, failed or awaiting status with no label pending.
// A write recording StatePaused sets pause_reason to pauseReason, and every other write clears it.
// Every write sets the refusal kind to refusal and the halt kind to haltKind, so a later write never carries a stale one.
// Consuming pause_requested also clears pause_requested_by.
// Clearing the conditions clears both condition labels.
// A write that appends a skipped entry keeps a pending label for the next verdict's entry instead of the skipped one.
// clearEntered clears the entered row in the same write.
// clearPauseAfter clears pause_after and its label, only while pause_after names nextCurrentProducer.
func (s *Shed) persistMarked(markResume bool, nextCurrentProducer string, nextState State, nextError string, nextHistory []HistoryEntry, consumePause, clearConditions bool, routedTo string, transient TransientClass, refusal RefusalKind, parentNotice, pauseReason string, clearEntered bool, haltKind string, clearPauseAfter bool) error {
	// Never write the status file from an in-memory copy: it has other writers, whose changes must survive.
	err := state.UpdateJSON(s.StatusPath, s.StatusLockPath, func(cur Status, found bool) (Status, error) {
		// Without this guard, a status file deleted mid-run would be silently re-created from a zero value,
		// and Shed never seeds a status file.
		if !found {
			return Status{}, fmt.Errorf("shedengine: status file %q vanished mid-run; Shed refuses to create one", s.StatusPath)
		}
		cur, nextHistory = resumeMarks(cur, nextHistory, markResume, s.ResumedBy)
		prevLast := cur.Activity.Last
		recorded := recordedVerdict(cur.History, nextHistory)
		cur.CurrentProducer = nextCurrentProducer
		cur.State = nextState
		cur.Error = nextError
		cur.Transient = string(transient)
		cur.Refusal = string(refusal)
		cur.HaltKind = haltKind
		cur.ParentNotice = parentNotice
		cur.PauseReason = ""
		if nextState == StatePaused {
			cur.PauseReason = pauseReason
		}
		cur.History = nextHistory
		cur.Activity = composeActivity(nextCurrentProducer, nextHistory, nextState, nextError, routedTo)
		if !recorded {
			cur.Activity.Last = prevLast
		}
		if clearEntered {
			cur.EnteredRow = ""
		}
		if consumePause {
			cur.PauseRequested = false
			cur.PauseRequestedBy = ""
		}
		if clearConditions {
			cur.PauseBefore = ""
			cur.PauseAfter = ""
			cur.PauseBeforeBy = ""
			cur.PauseAfterBy = ""
		}
		if clearPauseAfter && cur.PauseAfter == nextCurrentProducer {
			cur.PauseAfter, cur.PauseAfterBy = "", ""
		}
		return cur, nil
	})
	if err != nil {
		return err
	}
	// Never call CommitStatus from inside the callback above:
	// a synchronous network push made while StatusLockPath is held would block every reader of the status file,
	// and stall "lym loom status --watch" for its duration.
	// The status write must be durable before CommitStatus runs,
	// at the cost of a brief window in which a reader sees the new state on disk before it is committed.
	if s.CommitStatus == nil {
		return nil
	}
	return s.CommitStatus(nextCurrentProducer, string(nextState))
}
