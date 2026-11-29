// stopcount.go holds the two counts the settlement table reads at a stop:
// the halt count at the stop's row and lym's settles of the stop's class there, both over the run's whole history.

package sheddriver

import (
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// CountAtRow returns the halt count at row over a run's whole history, and lym's settles of class at row.
// Each stop at the row counts once, through what it left:
//
//   - a halt entry, a Stuck at the row with no routed_to, counts one plus its repeats;
//   - an Awaiting entry at the row counts once when a hand-back of a review escalation names it;
//   - a stop that left no history entry counts once through its stop identity, when its class is one a halt counts.
//
// A settle record adds no stop of its own, so a retry, a resume or a fresh start counts through the stop it settled.
// A stop of no class, such as a network wait or a re-step of an interrupted step, counts nothing.
// A pause, a verb's wait for the driver to park, a dead driver and a hand-over to a newer build count nothing either.
// lym's settles are the rule table's re-steps of class at the row.
// Neither count ever restarts, so a wake that restarts the repair count restores no bound the table set.
func CountAtRow(history []shedengine.HistoryEntry, records []SettleRecord, row string, class stopclass.Class) (haltsAtRow, lymSettles int) {
	for index, entry := range history {
		if entry.Producer != row {
			continue
		}
		switch {
		case entry.Outcome == shedengine.Stuck && entry.RoutedTo == "":
			haltsAtRow += 1 + entry.Repeats
		case entry.Outcome == shedengine.Awaiting && escalationHandedOn(records, row, index):
			haltsAtRow++
		}
	}
	entryless := map[string]bool{}
	for _, record := range records {
		if record.StopKey.CurrentProducer != row {
			continue
		}
		if record.StopID != "" && record.HistoryIndex == nil && countsAsHalt(stopclass.Class(record.Class)) {
			entryless[record.StopID] = true
		}
		if class != "" && record.Class == string(class) && record.Settler == shedrun.SettlerGoRule && record.Action == shedrun.SettleRestep {
			lymSettles++
		}
	}
	return haltsAtRow + len(entryless), lymSettles
}

// escalationHandedOn reports whether a hand-back of a review escalation at row names the history entry at index.
func escalationHandedOn(records []SettleRecord, row string, index int) bool {
	for _, record := range records {
		if record.StopKey.CurrentProducer != row || record.Action != shedrun.SettleHandBack || record.HistoryIndex == nil || *record.HistoryIndex != index {
			continue
		}
		switch stopclass.Class(record.Class) {
		case stopclass.ClassReviewEscalation, stopclass.ClassBudgetEscalation:
			return true
		}
	}
	return false
}

// countsAsHalt reports whether a stop of class counts toward the halt count at its row.
// A stop of no class is outside the settlement table, and the waits that end on their own count nothing.
func countsAsHalt(class stopclass.Class) bool {
	switch class {
	case "", stopclass.ClassPause, stopclass.ClassDriverNotParked, stopclass.ClassDeadDriver, stopclass.ClassStaleBuild:
		return false
	}
	return true
}
