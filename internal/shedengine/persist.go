// persist.go implements the run loop's status-file writes: one merge write per transition of the run,
// and which marks each kind of transition records.

package shedengine

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/state"
)

// transition is one status write of the run loop.
// Every write replaces the error, transient class, refusal kind, halt kind, parent notice and pause reason,
// so a field left zero clears what an earlier write recorded.
type transition struct {
	// producer is the row the status names as current after the write.
	producer  string
	state     State
	errorText string
	// history is the whole history after the write.
	history []HistoryEntry
	// bouncedTo is the row a Stuck verdict was just routed to, empty for every other write.
	bouncedTo    string
	transient    TransientClass
	refusal      RefusalKind
	haltKind     string
	parentNotice string
	// pauseReason is recorded only when state is StatePaused.
	pauseReason string

	// markResume records ResumedBy as the pending caller label.
	// It does so only over a blocked, failed or awaiting status with no label pending.
	markResume bool
	// consumePause clears a pause request with its label.
	consumePause bool
	// clearConditions clears both pause conditions with their labels, for the write that records a fired condition.
	clearConditions bool
	// clearPauseAfter clears pause_after with its label, only while it names producer.
	clearPauseAfter bool
	// clearEntered clears the entered row.
	// A write that keeps it lets a resume re-call the row without evaluating its entry gate.
	clearEntered bool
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

// persistRouted writes t as a routed running outcome or a skip.
// It clears the entered row, so a row is entered only between its entry evaluation and its verdict;
// a route back into it evaluates its gate again.
// It records ResumedBy as the pending caller label, since a skip can be the first write of a resumed run.
func (s *Shed) persistRouted(t transition) error {
	t.markResume = true
	t.clearEntered = true
	return s.persist(t)
}

// persist writes one transition of the run to the status file.
// A write that appends or folds no history entry keeps the file's activity.last,
// so a pause right after a bounce keeps the bounce wording, and a resume after a halt keeps "<producer> → stuck".
// A write that appends a history entry hands the pending caller label to the appended entry and clears it;
// a write that appends none, or a skipped entry, carries the label through.
// The product field, keys Status does not know and, unless t clears it, a concurrent pause request survive.
// A concurrent writer is safe only if it takes the same StatusLockPath, because that lock is advisory.
// Every write then calls CommitStatus, when set, with the producer and state of t.
// It does so even when current_producer is unchanged, since state, history and error can change without it.
func (s *Shed) persist(t transition) error {
	// Never write the status file from an in-memory copy: it has other writers, whose changes must survive.
	err := state.UpdateJSON(s.StatusPath, s.StatusLockPath, func(cur Status, found bool) (Status, error) {
		// Without this guard, a status file deleted mid-run would be silently re-created from a zero value,
		// and Shed never seeds a status file.
		if !found {
			return Status{}, fmt.Errorf("shedengine: status file %q vanished mid-run; Shed refuses to create one", s.StatusPath)
		}
		var history []HistoryEntry
		cur, history = resumeMarks(cur, t.history, t.markResume, s.ResumedBy)
		prevLast := cur.Activity.Last
		recorded := recordedVerdict(cur.History, history)
		cur.CurrentProducer = t.producer
		cur.State = t.state
		cur.Error = t.errorText
		cur.Transient = string(t.transient)
		cur.Refusal = string(t.refusal)
		cur.HaltKind = t.haltKind
		cur.ParentNotice = t.parentNotice
		cur.PauseReason = ""
		if t.state == StatePaused {
			cur.PauseReason = t.pauseReason
		}
		cur.History = history
		cur.Activity = composeActivity(t.producer, history, t.state, t.errorText, t.bouncedTo)
		if !recorded {
			cur.Activity.Last = prevLast
		}
		if t.clearEntered {
			cur.EnteredRow = ""
		}
		if t.consumePause {
			cur.PauseRequested = false
			cur.PauseRequestedBy = ""
		}
		if t.clearConditions {
			cur.PauseBefore = ""
			cur.PauseAfter = ""
			cur.PauseBeforeBy = ""
			cur.PauseAfterBy = ""
		}
		if t.clearPauseAfter && cur.PauseAfter == t.producer {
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
	return s.CommitStatus(t.producer, string(t.state))
}
