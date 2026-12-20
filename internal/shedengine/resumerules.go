// resumerules.go decides what a status write records about a run resumed from a halt.

package shedengine

import "slices"

// resumeMarks applies the caller-label rule of one status write.
// cur is the status on disk, and nextHistory is the history being written.
// A pending label moves onto the entry nextHistory appends, never onto a skipped entry, and is then cleared.
// A write with markResume set records resumedBy as the pending label.
// It records that label only over a blocked, failed or awaiting status with no label pending.
// It returns the updated status and history, and leaves the array of the history it was told unchanged.
func resumeMarks(cur Status, nextHistory []HistoryEntry, markResume bool, resumedBy string) (Status, []HistoryEntry) {
	if len(nextHistory) > len(cur.History) && cur.PendingBy != "" && nextHistory[len(nextHistory)-1].Outcome != OutcomeSkipped {
		nextHistory = slices.Clone(nextHistory)
		nextHistory[len(nextHistory)-1].By = cur.PendingBy
		cur.PendingBy = ""
	}
	if markResume && resumedBy != "" && cur.PendingBy == "" && resumableHalt(cur.State) {
		cur.PendingBy = resumedBy
	}
	return cur, nextHistory
}

// resumeWriteDue reports whether a step records the run as running before it calls a producer.
// state is the state read from the status file, and started whether that file names a row.
func resumeWriteDue(state State, started bool) bool {
	return state != StateRunning || !started
}
