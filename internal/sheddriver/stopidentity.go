// stopidentity.go gives each stop the driver steps an identity, kept in the stop record.
// It records the halt facts of a hand-back on the stop record and on the halt's history entry.

package sheddriver

import (
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shedverbs"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// stopIDTimeLayout is the UTC time layout a stop identity opens with.
const stopIDTimeLayout = "20060102T150405.000000000Z"

// pendingStopID is the identity a stop counts under before the driver gives it one of its own.
const pendingStopID = "pending"

// StopRecordPaths names the stop record the driver keeps and the lock guarding it.
type StopRecordPaths struct {
	Path     string
	LockPath string
}

// classOf returns the settlement table's class of stop, decided as decision says with facts.
// It returns "" for a stop outside the table.
// A stop handed over to a newer build is a stale build, whatever left it.
// A stop of a class the rule table settles within the table's bound keeps that class, re-stepped or handed back.
// Otherwise a network failure and a re-step of an interrupted step are waits outside the table,
// and an awaiting stop that is no review escalation is a wait by design.
// A gate failure only the run's parent settles is the parent's run question.
// A review escalation that awaits the operator alone is an operator step, whatever its cause.
func classOf(stop Stop, decision driveDecision, facts driveFacts) stopclass.Class {
	state := stop.Key().State
	switch {
	case decision.Action == driveActionHandOver:
		return stopclass.ClassStaleBuild
	case state == string(shedengine.StateBlocked) && facts.StuckCause == shedengine.StuckGateParent:
		return stopclass.ClassRunQuestion
	case lymClassOf(stop, facts.StuckCause) != "":
		return lymClassOf(stop, facts.StuckCause)
	case decision.Action == driveActionRestep, networkFailure(stop):
		return ""
	case stop.Kind == shedverbs.KindOwnership:
		return stopclass.ClassOwnerHalt
	case state == string(shedengine.StatePaused):
		return stopclass.ClassPause
	case stop.HandBack && state == string(shedengine.StateBlocked):
		return stopclass.ClassLanding
	case budgetExhausted(stop):
		return stopclass.ClassBounceBudget
	case state == string(shedengine.StateAwaiting) && facts.AwaitsOperator:
		return stopclass.ClassOperatorStep
	// The cause decides before eligibility does, so an admitted budget escalation keeps its own class.
	case state == string(shedengine.StateAwaiting) && facts.BudgetEscalation:
		return stopclass.ClassBudgetEscalation
	case state == string(shedengine.StateAwaiting) && facts.EscalationPending:
		return stopclass.ClassReviewEscalation
	case state == string(shedengine.StateAwaiting):
		return ""
	}
	return stopclass.ClassUnnamed
}

// haltEntryIndex returns the index of the history entry a blocked or awaiting stop's halt left, nil for any other stop.
// preconditionLeavesNone says that the run's precondition-unmet halts append no entry,
// so the newest entry of such a stop belongs to an earlier verdict.
func haltEntryIndex(stop Stop, preconditionLeavesNone bool) *int {
	state := stop.Key().State
	if stop.HistoryLength == 0 || (state != string(shedengine.StateBlocked) && state != string(shedengine.StateAwaiting)) {
		return nil
	}
	if preconditionLeavesNone && preconditionUnmet(stop) {
		return nil
	}
	index := stop.HistoryLength - 1
	return &index
}

// loadStops reads the stop record once per driver; an absent record reads as no stop yet.
// An unreadable record is logged and read as empty, so a broken record never stops the driver.
func (d *goDriver) loadStops() {
	if d.stopsRead {
		return
	}
	d.stopsRead = true
	paths := d.deps.StopRecord
	if paths.Path == "" {
		return
	}
	record, _, err := state.ReadJSON[shedrun.StopRecord](paths.Path, paths.LockPath)
	if err != nil {
		logger.Warn("sheddriver: drive: the stop record is unreadable; reading it as empty", "run", d.deps.RunID, "error", err)
		d.stopsUnreadable = true
		return
	}
	d.stops = record
}

// saveStops writes the stop record; a failed write is logged and never stops the driver.
func (d *goDriver) saveStops() {
	paths := d.deps.StopRecord
	if paths.Path == "" {
		return
	}
	if err := state.WriteJSON(paths.Path, paths.LockPath, d.stops); err != nil {
		logger.Warn("sheddriver: drive: writing the stop record failed", "run", d.deps.RunID, "error", err)
	}
}

// trackStop gives stop its identity, with class as its class.
// A stop the record holds open at the same stop key keeps its identity, so a restarted driver takes it over;
// any other stop opens a new identity.
func (d *goDriver) trackStop(stop Stop, class stopclass.Class) {
	d.loadStops()
	key := stop.Key()
	d.tracked, d.trackedKey = true, key
	if d.stops.Open && d.stops.Stop.StopKey == key {
		if d.stops.Stop.Class != string(class) {
			d.stops.Stop.Class = string(class)
			d.saveStops()
		}
		return
	}
	d.stops.Opened++
	d.stops.Stop = shedrun.RecordedStop{
		ID:           fmt.Sprintf("%s-%d", d.deps.Now().UTC().Format(stopIDTimeLayout), d.stops.Opened),
		StopKey:      key,
		HistoryIndex: haltEntryIndex(stop, d.deps.PreconditionHaltsLeaveNoEntry),
		Class:        string(class),
	}
	d.stops.Open = true
	d.saveStops()
}

// ensureTracked gives stop an identity when the driver reached it without deciding it, as a hand-back of a failure does.
// A stop this driver already tracks keeps its identity and class, and a stop with no state gets none.
// A stop it takes over from the record keeps a recorded escalation or operator-step class.
// Those classes rest on facts not read here.
// Any other recorded class is classified afresh, so a class this binary does not know is never read.
func (d *goDriver) ensureTracked(stop Stop) {
	key := stop.Key()
	if key.State == "" || (d.tracked && d.trackedKey == key) {
		return
	}
	d.loadStops()
	if d.stops.Open && d.stops.Stop.StopKey == key {
		switch stopclass.Class(d.stops.Stop.Class) {
		case stopclass.ClassReviewEscalation, stopclass.ClassBudgetEscalation, stopclass.ClassOperatorStep:
			d.tracked, d.trackedKey = true, key
			return
		}
	}
	d.trackStop(stop, classOf(stop, driveDecision{}, driveFacts{}))
}

// openFoundStop opens an identity, before the first step, at a halted run whose record holds no open stop at its key.
// Such a stop is one an earlier driver persisted and died before recording,
// so the settle record of the opening counts it all the same.
// A stop the record holds open keeps its identity, and a running, done or cancelled run opens none.
// A driver with no stop record path opens none either.
// When the record is unreadable, the stop takes the identity the newest settle record at its key carries,
// so a stop an earlier driver already counted is not counted again under a second identity;
// it opens one only when no settle record names the stop.
// With the settle records unreadable too it opens none before the first step,
// and the stop then takes a new identity when the driver tracks it or hands it back.
func (d *goDriver) openFoundStop(status shedengine.Status, found bool) {
	if !found || d.deps.StopRecord.Path == "" {
		return
	}
	switch status.State {
	case shedengine.StateRunning, shedengine.StateDone, shedengine.StateCancelled:
		return
	}
	d.loadStops()
	key := StopKeyOf(status)
	if d.stops.Open && d.stops.Stop.StopKey == key {
		return
	}
	if d.stopsUnreadable {
		recorded, named, err := d.settledStopAt(key)
		if err != nil {
			logger.Warn("sheddriver: drive: the stop record and the settle records are unreadable; opening no identity at the stop found", "run", d.deps.RunID, "error", err)
			return
		}
		if named {
			d.stops.Stop, d.stops.Open = recorded, true
			d.saveStops()
			return
		}
	}
	stop := stopFromStatus(status, d.deps.HandsBack)
	d.trackStop(stop, classOf(stop, driveDecision{}, driveFacts{}))
	d.settle(stop, shedrun.SettlerGoRule, shedrun.SettleOpened, "a stop an earlier driver left unrecorded", "")
}

// settledStopAt returns the stop the newest settle record at key names by its identity, and whether one names a stop.
// The stop carries that record's identity, class and halt entry.
func (d *goDriver) settledStopAt(key StopKey) (shedrun.RecordedStop, bool, error) {
	records, err := ReadSettleRecords(d.deps.SettlePath)
	if err != nil {
		return shedrun.RecordedStop{}, false, err
	}
	for _, record := range slices.Backward(records) {
		if record.StopKey == key && record.StopID != "" {
			return shedrun.RecordedStop{ID: record.StopID, StopKey: key, HistoryIndex: record.HistoryIndex, Class: record.Class}, true, nil
		}
	}
	return shedrun.RecordedStop{}, false, nil
}

// trackUnreadableFacts gives stop, whose facts could not be read, its identity before it is handed back.
// The class a stop reads without its facts holds, as does an escalation class a restarted driver takes over.
// A stop that reads no class without them, such as an awaiting stop, takes the unnamed class,
// so its hand-back is stamped and counts as a halt at its row.
func (d *goDriver) trackUnreadableFacts(stop Stop) {
	d.ensureTracked(stop)
	if d.stops.Open && d.stops.Stop.StopKey == stop.Key() && d.stops.Stop.Class == "" {
		d.trackStop(stop, stopclass.ClassUnnamed)
	}
}

// closeStop closes the record's open stop, so the next stop the driver tracks opens a new identity.
func (d *goDriver) closeStop() {
	d.loadStops()
	d.tracked = false
	if !d.stops.Open {
		return
	}
	d.stops.Open = false
	d.saveStops()
}

// stamped returns record carrying the identity, class and halt entry of the open stop when the record names that stop.
func (d *goDriver) stamped(record SettleRecord) SettleRecord {
	if d.stops.Open && d.stops.Stop.StopKey == record.StopKey {
		record.StopID, record.Class, record.HistoryIndex = d.stops.Stop.ID, d.stops.Stop.Class, d.stops.Stop.HistoryIndex
	}
	return record
}

// autonomy returns the run's autonomy level and whether it read; an unwired Autonomy reads the level off, read.
func (d *goDriver) autonomy() (level stopclass.Level, read bool) {
	if d.deps.Autonomy == nil {
		return stopclass.LevelOff, true
	}
	return d.deps.Autonomy()
}

// level returns the run's autonomy level, off when it did not read.
func (d *goDriver) level() stopclass.Level {
	if level, read := d.autonomy(); read {
		return level
	}
	return stopclass.LevelOff
}

// acceptHeld reports whether the settlement table holds an accept over an escalated round at the run's level.
// An unread level answers the row's unread column, which holds it.
func (d *goDriver) acceptHeld() bool {
	level, read := d.autonomy()
	return stopclass.Decide(stopclass.ActionAcceptHeld, level, read) == stopclass.VerdictHeld
}

// recordHalt works out the halt facts of the hand-back at stop and records them.
// The facts go on the stop record and, for a stop that left a halt entry, on that entry through RecordHalt.
// The verdict is the settlement table's for the stop's class, the run's level and the counts at its row;
// a stop the table gives lym is handed back to the orch, since lym did not settle it.
// It returns the facts, the zero value for a stop outside the table, which records nothing.
func (d *goDriver) recordHalt(stop Stop) shedengine.HaltFacts {
	key := stop.Key()
	if !d.stops.Open || d.stops.Stop.StopKey != key || d.stops.Stop.Class == "" {
		return shedengine.HaltFacts{}
	}
	current := &d.stops.Stop
	var history []shedengine.HistoryEntry
	if status, found, err := d.deps.ReadStatus(); err != nil {
		logger.Warn("sheddriver: drive: the status is unreadable; counting the halt without its history", "run", d.deps.RunID, "error", err)
	} else if found {
		history = status.History
	}
	records, err := ReadSettleRecords(d.deps.SettlePath)
	if err != nil {
		logger.Warn("sheddriver: drive: the settle records are unreadable; counting the halt without them", "run", d.deps.RunID, "error", err)
	}
	records = append(records, SettleRecord{StopKey: key, StopID: current.ID, Class: current.Class, HistoryIndex: current.HistoryIndex})
	class := stopclass.Class(current.Class)
	halts, lymSettles := CountAtRow(history, records, key.CurrentProducer, class)
	verdict := stopclass.Settle(class, d.level(), halts, lymSettles).Verdict
	if verdict == stopclass.VerdictLym {
		verdict = stopclass.VerdictOrch
	}
	current.Facts = shedengine.HaltFacts{Class: current.Class, Settle: string(verdict), HaltsAtRow: halts, Halt: shedrun.HaltKey(key, current.ID)}
	d.saveStops()
	if current.HistoryIndex != nil && d.deps.RecordHalt != nil {
		if err := d.deps.RecordHalt(*current.HistoryIndex, key.CurrentProducer, current.Facts); err != nil {
			logger.Warn("sheddriver: drive: recording the halt facts on the history entry failed", "run", d.deps.RunID, "error", err)
		}
	}
	return current.Facts
}

// withinLymBound reports whether the settlement table gives lym stop, of class, at its row.
// It reads the table for the run's level and the counts at the row over history and records.
// The counts include the stop itself, under the identity the stop record holds open at its key, or a pending one.
func (d *goDriver) withinLymBound(stop Stop, class stopclass.Class, history []shedengine.HistoryEntry, records []SettleRecord) bool {
	d.loadStops()
	key := stop.Key()
	id := pendingStopID
	if d.stops.Open && d.stops.Stop.StopKey == key {
		id = d.stops.Stop.ID
	}
	current := SettleRecord{StopKey: key, StopID: id, Class: string(class), HistoryIndex: haltEntryIndex(stop, d.deps.PreconditionHaltsLeaveNoEntry)}
	halts, lymSettles := CountAtRow(history, append(slices.Clone(records), current), key.CurrentProducer, class)
	return stopclass.Settle(class, d.level(), halts, lymSettles).Verdict == stopclass.VerdictLym
}

// haltStamp renders facts as the stamps a hand-back's notice carries, each opening with "; ".
func haltStamp(facts shedengine.HaltFacts) string {
	return fmt.Sprintf("; class: %s; settle: %s; halts_at_row: %d; halt: %s", facts.Class, facts.Settle, facts.HaltsAtRow, facts.Halt)
}
