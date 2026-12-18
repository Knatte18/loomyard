// persist.go implements the run loop's status-file writes: one merge write per transition of the run,
// and the thin wrappers that fix which marks each kind of transition records.

package shedengine

import (
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/state"
)

// persist is the single write path for the loop.
// It runs one state.UpdateJSON call whose mutate overwrites the Shed-owned fields:
// current_producer, state, error, history, and activity.
// composeActivity recomputes activity from the values being written.
// When consumePause is true, persist also writes pause_requested as false;
// otherwise pause_requested is left as re-read.
// persist never touches product.
//
// routedTo is the row a Stuck verdict was just routed to, and it is empty for every other write.
// It selects the "<producer> → bounced to <routedTo>" wording of activity.last.
// A persist that appends or folds a history entry recomposes activity.last.
// A persist that records no verdict carries the file's existing activity.last forward, read inside the mutate.
// Those are the pause writes and the step-3b resume write.
// So a pause right after a bounce keeps the bounce wording, and a resume after a halt keeps "<producer> → stuck".
//
// The merge exists rather than a whole-file rewrite from an in-memory copy because Shed is not the
// status file's only writer: a pause requested during a long producer call, and an external
// product update, must both survive.
// The merge is safe against a concurrent external writer that takes the same StatusLockPath.
// It is safe against no other writer, because internal/state's lock is advisory and keyed on the caller-supplied path.
//
// The found guard is not defensive noise.
// state.UpdateJSON treats a missing file as a non-error and writes whatever the mutate returns.
// Without the guard, a status file deleted mid-run would be silently re-created from a zero value.
// That would contradict the rule that Shed never seeds a status file.
//
// The persist keeps every key its type does not know, through internal/state.
// A key an external actor wrote, or a newer binary added, survives each write.
// Malformed JSON still fails loud on this path.
//
// persist calls s.CommitStatus only after the write, once UpdateJSON has returned and released StatusLockPath.
// It passes the transition's nextCurrentProducer and string(nextState).
// It never calls CommitStatus from inside the mutate callback.
// A synchronous network push made while StatusLockPath is held would block every ReadJSON reader on that path.
// Such a push would stall "lym loom status --watch" for its duration, which is the observability the seam serves.
// A nil CommitStatus is a no-op.
// A non-nil error the closure returns propagates out of persist and so halts Run,
// but the status-file write has already happened and is durable; that ordering is load-bearing.
// The accepted cost is a millisecond-scale window in which a reader sees the new state on disk
// before git carries it.
//
// The engine calls CommitStatus on every persist and never skips a call.
// It does not skip one because nextCurrentProducer equals the producer that just ran.
// State, history and error can all change while current_producer does not,
// and the pause and resume writes happen outside any producer call.
// Whether a closure skips some of its calls is the caller's decision, outside this package's guarantee.
// The batten seam (`internal/battencli`) skips its commit when the (producer, state) pair is unchanged,
// so it is blind to a call whose history or error changed while producer and state did not.
// That blindness is safe there because the one transition it skips is the still-running self-bounce.
// That is `battenrecipe.NameRunShed`, whose error is empty by construction:
// it is a Stuck verdict rather than a hard error.
// The history it leaves behind is committed by the next transition that changes producer or state.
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
// clearConditions is true only for the write that records paused for a fired condition;
// every other write through here carries a recorded condition through unchanged.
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
// The first label of a resumed run therefore stands, and a resume from paused records nothing.
// A write recording StatePaused sets pause_reason to pauseReason, and every other write clears it.
// Every write sets the refusal kind to refusal and the halt kind to haltKind, so a later write never carries a stale one.
// Consuming pause_requested also clears pause_requested_by.
// Clearing the conditions clears both condition labels.
// A write that appends a skipped entry keeps a pending label for the next verdict's entry instead of the skipped one.
// clearEntered clears the entered row in the same write.
// clearPauseAfter clears pause_after and its label, only while pause_after names nextCurrentProducer.
func (s *Shed) persistMarked(markResume bool, nextCurrentProducer string, nextState State, nextError string, nextHistory []HistoryEntry, consumePause, clearConditions bool, routedTo string, transient TransientClass, refusal RefusalKind, parentNotice, pauseReason string, clearEntered bool, haltKind string, clearPauseAfter bool) error {
	err := state.UpdateJSON(s.StatusPath, s.StatusLockPath, func(cur Status, found bool) (Status, error) {
		if !found {
			return Status{}, fmt.Errorf("shedengine: status file %q vanished mid-run; Shed refuses to create one", s.StatusPath)
		}
		if len(nextHistory) > len(cur.History) && cur.PendingBy != "" && nextHistory[len(nextHistory)-1].Outcome != OutcomeSkipped {
			nextHistory = slices.Clone(nextHistory)
			nextHistory[len(nextHistory)-1].By = cur.PendingBy
			cur.PendingBy = ""
		}
		if markResume && s.ResumedBy != "" && cur.PendingBy == "" && resumableHalt(cur.State) {
			cur.PendingBy = s.ResumedBy
		}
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
	if s.CommitStatus == nil {
		return nil
	}
	return s.CommitStatus(nextCurrentProducer, string(nextState))
}
