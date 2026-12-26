// waitingrecord.go holds the waiting record of the issues that wait for the operator's vetting.
// It tells since when the operator can have read each one, and when an import of it was refused for an edit.

package intakeagent

import (
	"time"

	"github.com/Knatte18/loomyard/internal/state"
)

// waitingRecord is the record of the issues named as waiting for the operator's vetting.
type waitingRecord struct {
	// ReadableSince maps an issue number to the earliest time a reading by the operator counts from.
	ReadableSince map[int]time.Time `json:"readable_since"`
	// RefusedAt maps an issue number to the time of the standing refusal of its import for an edit.
	RefusedAt map[int]time.Time `json:"refused_at"`
}

// NameWaiting records in the waiting record at path that the issues numbered numbers were named as waiting at at.
// An issue named before keeps its earlier time, since the operator may have read it since then.
// An issue whose import was refused is not named anew, since its edits would then count as read.
func NameWaiting(path string, numbers []int, at time.Time) error {
	return updateWaiting(path, func(record *waitingRecord) {
		for _, number := range numbers {
			_, named := record.ReadableSince[number]
			_, refused := record.RefusedAt[number]
			if !named && !refused {
				record.ReadableSince[number] = at
			}
		}
	})
}

// RecordRefusal records in the waiting record at path that an import of issue number was refused at at for edits.
// The latest of those edits was made at latestEdit.
// It returns the time the issue's refusal then stands at.
// A standing time later than latestEdit is kept, since that refusal already named every such edit.
func RecordRefusal(path string, number int, at, latestEdit time.Time) (time.Time, error) {
	var standing time.Time
	err := updateWaiting(path, func(record *waitingRecord) {
		earlier, refused := record.RefusedAt[number]
		if !refused || !latestEdit.Before(earlier) {
			record.RefusedAt[number] = at
		}
		standing = record.RefusedAt[number]
	})
	return standing, err
}

// ReadingTimes returns two times of issue number by the waiting record at path.
// readableSince is the earliest time a reading counts from, and refusedAt the time its import's refusal stands at.
// Each is zero when the record holds none.
func ReadingTimes(path string, number int) (readableSince, refusedAt time.Time, err error) {
	record, _, err := state.ReadJSON[waitingRecord](path, lockPath(path))
	return record.ReadableSince[number], record.RefusedAt[number], err
}

// updateWaiting rewrites the waiting record at path with change applied to it, its maps never nil.
// It creates the record when none stands.
func updateWaiting(path string, change func(record *waitingRecord)) error {
	return state.UpdateJSON(path, lockPath(path), func(record waitingRecord, _ bool) (waitingRecord, error) {
		if record.ReadableSince == nil {
			record.ReadableSince = map[int]time.Time{}
		}
		if record.RefusedAt == nil {
			record.RefusedAt = map[int]time.Time{}
		}
		change(&record)
		return record, nil
	})
}
