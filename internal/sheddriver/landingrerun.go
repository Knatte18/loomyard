// landingrerun.go decides lym's one re-run of a landing halted on a transient kind.
// A restarted driver grants no second re-run in the same visit of the row.

package sheddriver

import (
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// landingRerunDue reports whether lym re-runs the landing halt at stop once.
// stop must be a blocked hand-back.
// status, read at stop's key, must record a halt kind the told check marks transient.
// It reports false when records hold a re-run in the row's current visit.
// It also reports false when the row's halt count makes the stop a repeating one.
// status and found are the status read for the stop's facts, and records the run's settle records.
func (d *goDriver) landingRerunDue(stop Stop, status shedengine.Status, found bool, records []SettleRecord) bool {
	key := stop.Key()
	if d.deps.TransientLandingHalt == nil || !stop.HandBack || key.State != string(shedengine.StateBlocked) {
		return false
	}
	if !found || StopKeyOf(status) != key || !d.deps.TransientLandingHalt(status.HaltKind) {
		return false
	}
	if rerunInVisit(status.History, records, key) {
		return false
	}
	halts, _ := CountAtRow(status.History, records, key.CurrentProducer, stopclass.ClassLanding)
	return !stopclass.RepeatingStop(halts)
}

// rerunInVisit reports whether records hold a landing re-run at key's row in the visit of key's halt entry.
// A visit is the run of history entries at the row that ends at the halt entry.
// A goto that moved the run onto the row starts it.
// A halt entry history does not hold makes every re-run at the row count.
func rerunInVisit(history []shedengine.HistoryEntry, records []SettleRecord, key StopKey) bool {
	start := 0
	if last := key.HistoryLength - 1; last >= 0 && last < len(history) {
		start = last
		for start > 0 && history[start].Outcome != shedengine.OutcomeGoto && history[start-1].Producer == key.CurrentProducer {
			start--
		}
	}
	for _, record := range records {
		if record.Action == shedrun.SettleLandingRerun && record.StopKey.CurrentProducer == key.CurrentProducer && record.StopKey.HistoryLength > start {
			return true
		}
	}
	return false
}
