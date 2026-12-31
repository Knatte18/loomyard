// `timingstops.go` lists a run's stops for the timing report and names who settled each.

package reportengine

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// The kinds of stop a run is counted under.
const (
	// StopKindStop is a halt or awaiting stop.
	StopKindStop = "stop"
	// StopKindBounce is a loom stuck entry that was routed onward.
	StopKindBounce = "bounce"
	// StopKindBattenHalt is a halt of one of batten's own rows.
	StopKindBattenHalt = "batten-halt"
)

// The settlers a stop is credited to.
// A stop moved on by a caller the history labels takes that label instead.
const (
	SettledByJudge     = "judge"
	SettledByShed      = "shed"
	SettledByTackler   = "tackler"
	SettledByArbiter   = "arbiter"
	SettledByAlignment = "alignment"
	SettledByUnknown   = "unknown"
	SettledByOpen      = "open"
)

// TimingStop is one stop of a run and who settled it.
// At is nil for a stop with no time of its own: a halt note that no state change recorded.
// Class is the stop class of a stop of kind StopKindStop, empty for the other kinds.
// HoldSeconds is how long the stop held the run, machine sleep included.
// It is nil for a stop with no time and for a bounce, which holds nothing.
type TimingStop struct {
	Kind        string     `json:"kind"`
	Class       string     `json:"class,omitempty"`
	Producer    string     `json:"producer"`
	State       string     `json:"state"`
	At          *time.Time `json:"at"`
	HoldSeconds *int64     `json:"hold_seconds"`
	Settler     string     `json:"settler"`

	// changed marks a stop recorded as a child state change.
	changed bool

	// began is when a changed stop's halt started: At, or earlier where the run's own records show it.
	began time.Time

	// position is the index of the history entry the stop is read from:
	// batten's for a batten-row halt, the loom's for a bounce and for a halt note no change recorded;
	// -1 when none was found.
	// A failed batten row has no entry of its own, so its position is that of the last entry before it, -1 for none.
	position int

	// resumed is when the records show batten moved on from a failed row, zero for any other stop.
	resumed time.Time

	// mirrored marks a failed batten row that only mirrors a stop of the child; it is matched but never listed.
	mirrored bool
}

// readSettles sets `childSettles` on row to the settle records at the commit of tag,
// and sets `battenSettles` to those at `battenCommit` when it is set.
// An absent file holds no records.
// It returns a finding, naming the file and the line, for each line that does not decode,
// and leaves out records that only open a stop.
func (row *RunRow) readSettles(records Reader, tag gitrepo.TagRef) ([]Finding, error) {
	rels, err := shedrun.TreeRunRels(row.Slug)
	if err != nil {
		return nil, err
	}

	var findings []Finding
	read := func(rev, label string) ([]shedrun.SettleRecord, error) {
		data, err := records.FileAtRevision(rev, rels.SettleRecords)
		if errors.Is(err, gitrepo.ErrPathNotAtRevision) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("reportengine: read %s at %s: %w", rels.SettleRecords, rev, err)
		}
		parsed, skipped := shedrun.ParseSettleRecords(data)
		for _, skip := range skipped {
			findings = append(findings, Finding{Tag: tag.Name, File: rels.SettleRecords, Error: label + skip.Error()})
		}
		return slices.DeleteFunc(parsed, func(record shedrun.SettleRecord) bool {
			return record.Action == shedrun.SettleOpened
		}), nil
	}

	if row.childSettles, err = read(tag.Commit, ""); err != nil {
		return nil, err
	}
	if row.battenCommit != "" {
		if row.battenSettles, err = read(row.battenCommit, "in batten's copy: "); err != nil {
			return nil, err
		}
	}
	return findings, nil
}

// stampPointer returns the pointer to the stamp of entry, nil when it has none.
func stampPointer(entry shedengine.HistoryEntry) *time.Time {
	stamp, ok := entryStamp(entry)
	if !ok {
		return nil
	}
	return &stamp
}

// holdSeconds returns the whole seconds of hold.
func holdSeconds(hold Interval) *int64 {
	seconds := int64(hold.length() / time.Second)
	return &seconds
}

// runStops lists the run's stops, each with the settler that settled it.
// A stop nothing moved on holds the run to end.
// Stops of kind `stop` are absent when row.Stops is nil.
// A failed batten row that only mirrors a stop of the child is left out, and its settle records are no finding.
// The findings name each settle record that matches no stop, except the loom file's when row.Stops is nil.
func runStops(row RunRow, rows []timedRow, end time.Time) ([]TimingStop, []Finding) {
	var stops []TimingStop
	if row.Stops != nil {
		var changes []battenshed.StateChange
		for _, change := range row.changes {
			switch change.To {
			case shedengine.StateAwaiting, shedengine.StateBlocked, shedengine.StateFailed:
				changes = append(changes, change)
			}
		}
		claimed := map[int]bool{}
		next := 0
		for _, held := range row.Stops {
			stop := TimingStop{Kind: StopKindStop, Class: held.Class, Producer: held.Producer, State: held.State, changed: held.Change, position: -1}
			if held.Change {
				if next < len(changes) && !changes[next].At.IsZero() {
					at := changes[next].At
					stop.At, stop.began = &at, at
					stop.HoldSeconds = holdSeconds(changeHold(row, rows, changes[next], end))
					if began, held := row.haltStarts[changes[next]]; held {
						stop.began = began
					}
				}
				next++
			} else {
				stop.position = unclaimedHaltEntry(row.childHistory, held.Producer, claimed)
			}
			stops = append(stops, stop)
		}
	}
	for i, entry := range row.childHistory {
		if entry.Outcome == shedengine.Stuck && entry.RoutedTo != "" {
			stops = append(stops, TimingStop{Kind: StopKindBounce, Producer: entry.Producer, State: string(entry.Outcome), At: stampPointer(entry), position: i})
		}
	}
	battenHistory := latestBattenHistory(row)
	for _, index := range battenRowHalts(battenHistory) {
		entry := battenHistory[index]
		state := string(shedengine.StateBlocked)
		if entry.Outcome == shedengine.Awaiting {
			state = string(shedengine.StateAwaiting)
		}
		stop := TimingStop{Kind: StopKindBattenHalt, Producer: entry.Producer, State: state, At: stampPointer(entry), position: index}
		if stop.At != nil {
			stop.HoldSeconds = holdSeconds(Interval{From: *stop.At, To: stampAfter(rows, *stop.At, end)})
		}
		stops = append(stops, stop)
	}
	for _, failure := range battenFailures(row, rows, end) {
		at := failure.from
		stops = append(stops, TimingStop{
			Kind:        StopKindBattenHalt,
			Producer:    failure.key.CurrentProducer,
			State:       failure.key.State,
			At:          &at,
			HoldSeconds: holdSeconds(failure.hold),
			position:    failure.key.HistoryLength - 1,
			resumed:     failure.resumed,
			mirrored:    failure.mirrored,
		})
	}

	childMatched, childFindings := matchChildRecords(stops, row)
	battenMatched, battenFindings := matchBattenRecords(stops, row)
	findings := append(childFindings, battenFindings...)
	for i := range stops {
		record, held := childMatched[i]
		if !held {
			record, held = battenMatched[i]
		}
		var matched *shedrun.SettleRecord
		if held {
			matched = &record
		}
		stops[i].Settler = settlerOf(stops[i], matched, row, rows)
	}
	return slices.DeleteFunc(stops, func(stop TimingStop) bool { return stop.mirrored }), findings
}

// unclaimedHaltEntry returns the index of the first entry of history that halted producer and is not yet in claimed.
// It marks that entry in claimed, and returns -1 when none is left.
func unclaimedHaltEntry(history []shedengine.HistoryEntry, producer string, claimed map[int]bool) int {
	for i, entry := range history {
		if claimed[i] || entry.Producer != producer || (entry.Outcome != shedengine.Stuck && entry.Outcome != shedengine.Awaiting) {
			continue
		}
		claimed[i] = true
		return i
	}
	return -1
}

// namesStop reports whether the record's stop key holds stop's producer and state.
func namesStop(record shedrun.SettleRecord, stop TimingStop) bool {
	return record.StopKey.CurrentProducer == stop.Producer && record.StopKey.State == stop.State
}

// countedBefore reports whether the last history entry the record counts is stamped at or before at.
// An entry that stands for repeated halts counts from the first of them.
func countedBefore(history []shedengine.HistoryEntry, record shedrun.SettleRecord, at time.Time) bool {
	length := record.StopKey.HistoryLength
	if length < 1 || length > len(history) {
		return false
	}
	stamp, err := time.Parse(time.RFC3339, history[length-1].At)
	return err == nil && !stamp.After(at)
}

// nextChangeAt returns when the first stop after stops[index] that has a change and a time began.
// It returns false when there is none.
func nextChangeAt(stops []TimingStop, index int) (time.Time, bool) {
	for _, stop := range stops[index+1:] {
		if stop.Kind == StopKindStop && stop.changed && stop.At != nil {
			return stop.began, true
		}
	}
	return time.Time{}, false
}

// matchChildRecords matches the loom file's records to the stops of kind StopKindStop by index.
// A stop with a change and a producer takes the record naming its producer and state with the greatest history length.
// It is chosen among the records whose last counted entry is stamped at or before the change.
// A record that an earlier stop took, or that was made at or after the next stop with a change began, is left out.
// Every earlier such record folds into it.
// A note-only stop takes the earliest record naming its producer and state that no stop took.
// Any other record of a run that is not paused is a finding, which is left out when the run lists no StopKindStop.
func matchChildRecords(stops []TimingStop, row RunRow) (map[int]shedrun.SettleRecord, []Finding) {
	matched := map[int]shedrun.SettleRecord{}
	taken := make([]bool, len(row.childSettles))
	for i, stop := range stops {
		if stop.Kind != StopKindStop || !stop.changed || stop.At == nil || stop.Producer == "" {
			continue
		}
		next, followed := nextChangeAt(stops, i)
		best := -1
		var candidates []int
		for j, record := range row.childSettles {
			if taken[j] || !namesStop(record, stop) || !countedBefore(row.childHistory, record, *stop.At) {
				continue
			}
			if followed && !record.At.Before(next) {
				continue
			}
			candidates = append(candidates, j)
			if best < 0 || record.StopKey.HistoryLength > row.childSettles[best].StopKey.HistoryLength {
				best = j
			}
		}
		if best < 0 {
			continue
		}
		matched[i] = row.childSettles[best]
		for _, j := range candidates {
			taken[j] = true
		}
	}
	for i, stop := range stops {
		if stop.Kind != StopKindStop || stop.changed || stop.Producer == "" {
			continue
		}
		for j, record := range row.childSettles {
			if !taken[j] && namesStop(record, stop) {
				matched[i] = record
				taken[j] = true
				break
			}
		}
	}

	var findings []Finding
	if row.Stops != nil {
		findings = unmatchedRecords(row, row.childSettles, taken, "")
	}
	return matched, findings
}

// matchBattenRecords matches batten's file records to the batten-row halts by index.
// A halt takes the last of the records that name it, and every earlier one folds into it.
// A record naming no halt is a finding, unless it is a paused run's.
func matchBattenRecords(stops []TimingStop, row RunRow) (map[int]shedrun.SettleRecord, []Finding) {
	matched := map[int]shedrun.SettleRecord{}
	taken := make([]bool, len(row.battenSettles))
	for j, record := range row.battenSettles {
		if i := battenHaltNamedBy(stops, record); i >= 0 {
			matched[i] = record
			taken[j] = true
		}
	}
	return matched, unmatchedRecords(row, row.battenSettles, taken, "in batten's copy: ")
}

// battenHaltNamedBy returns the index of the batten-row halt that record names, -1 when it names none.
// A record names a halt when its producer and state equal the halt's,
// and its history length is the length of batten's history at the halt.
// Of several such halts, oldest first, it names the first that is still current when the record is made, else the last.
// A halt stops being current when batten moved on from it before then, or its successor had begun by then.
func battenHaltNamedBy(stops []TimingStop, record shedrun.SettleRecord) int {
	at := record.At.Truncate(time.Second)
	named := -1
	for i, stop := range stops {
		if stop.Kind != StopKindBattenHalt || !namesStop(record, stop) || record.StopKey.HistoryLength != stop.position+1 {
			continue
		}
		if named >= 0 {
			movedOn := !stops[named].resumed.IsZero() && at.After(stops[named].resumed)
			succeeded := stop.At != nil && !stop.At.After(at)
			if !movedOn && !succeeded {
				break
			}
		}
		named = i
	}
	return named
}

// unmatchedRecords returns a finding for each record that `taken` does not mark.
// A paused run's record is no finding, since a pause is no stop.
// The finding names the settle-record file and the record's key, and its message starts with `label`.
func unmatchedRecords(row RunRow, records []shedrun.SettleRecord, taken []bool, label string) []Finding {
	file := ""
	if rels, err := shedrun.TreeRunRels(row.Slug); err == nil {
		file = rels.SettleRecords
	}
	var findings []Finding
	for j, record := range records {
		if !taken[j] && record.StopKey.State != string(shedengine.StatePaused) {
			key := record.StopKey
			findings = append(findings, Finding{Tag: row.Tag, File: file, Error: fmt.Sprintf("%ssettle record at %s %s, history length %d, matches no stop", label, key.CurrentProducer, key.State, key.HistoryLength)})
		}
	}
	return findings
}

// settlerOf returns who settled the stop.
// Where more than one case applies, the case named first decides.
// A bounce is settled by the judge.
// A batten automatic step accounting for the stop, a go-rule restep or landing-rerun record,
// or a go-rule verify-retry record from a past run gives the stop to the shed.
// A tackler restep record gives the stop to the tackler.
// An applied arbiter attempt spawned after the stop gives it to the arbiter,
// and an applied parent-review alignment verdict spawned after the stop gives it to alignment.
// Otherwise the stop takes the label of the first history entry that moved it on,
// or `unknown` when that entry has none.
// When no entry moved it on, the settler is `open` for a run in flight that still stands there and `unknown` otherwise.
// A record of any other settler or action settles nothing by itself.
func settlerOf(stop TimingStop, record *shedrun.SettleRecord, row RunRow, rows []timedRow) string {
	if stop.Kind == StopKindBounce {
		return SettledByJudge
	}
	if stop.Kind == StopKindStop && stop.At != nil {
		for _, step := range row.automaticSteps {
			if step.Producer == stop.Producer && step.At.Equal(*stop.At) {
				return SettledByShed
			}
		}
	}
	if record != nil {
		if record.Settler == shedrun.SettlerGoRule && (record.Action == shedrun.SettleRestep || record.Action == shedrun.SettleVerifyRetry || record.Action == shedrun.SettleLandingRerun) {
			return SettledByShed
		}
		if record.Settler == shedrun.SettlerTackler && record.Action == shedrun.SettleRestep {
			return SettledByTackler
		}
	}
	if stop.At != nil {
		for _, attempt := range row.arbiterRecords {
			if attempt.Applied && attempt.Attempt.StopKey.CurrentProducer == stop.Producer && attempt.Attempt.StopKey.State == stop.State && attempt.Attempt.SpawnedAt.After(*stop.At) {
				return SettledByArbiter
			}
		}
		for _, round := range row.parentRounds {
			if round.Alignment != nil && round.Alignment.State == parentReviewAlignmentApplied && round.Alignment.SpawnedAt.After(*stop.At) {
				return SettledByAlignment
			}
		}
	}
	return movedOnBy(stop, row, rows)
}

// movedOnBy returns the caller label of the history entry that moved the stop on,
// or the SettledBy value that applies when no label does.
// A batten-row halt reads batten's history,
// and any other stop reads the run's child history.
// Batten's entries from the run-shed producer record state changes and move on no halt but that row's own,
// so they are skipped for a halt of any other row.
func movedOnBy(stop TimingStop, row RunRow, rows []timedRow) string {
	var mover *shedengine.HistoryEntry
	switch {
	case stop.Kind == StopKindBattenHalt:
		history := latestBattenHistory(row)
		for i := stop.position + 1; i < len(history); i++ {
			if history[i].Producer != battenrecipe.NameRunShed || stop.Producer == battenrecipe.NameRunShed {
				mover = &history[i]
				break
			}
		}
	case stop.At != nil:
		for _, candidate := range rows {
			if !candidate.batten && candidate.stamped && candidate.stamp.After(*stop.At) {
				mover = &row.childHistory[candidate.position]
				break
			}
		}
	case stop.position >= 0 && stop.position+1 < len(row.childHistory):
		mover = &row.childHistory[stop.position+1]
	}

	switch {
	case mover == nil && row.inFlight && stop.resumed.IsZero():
		return SettledByOpen
	case mover == nil || mover.By == "":
		return SettledByUnknown
	case mover.By == shedengine.CallerShed:
		return SettledByShed
	}
	return mover.By
}

// settlersInWindow counts the stops of runs by kind and settler for one bucket window.
// A stop counts in the bucket its time falls in,
// and a stop with no time is placed at its run's end.
// last reports whether window is the report's final bucket, which also holds a time equal to its close.
func settlersInWindow(runs []TimingRun, window Interval, last bool) map[string]map[string]int {
	settlers := map[string]map[string]int{}
	for _, run := range runs {
		for _, stop := range run.Stops {
			at := run.End
			if stop.At != nil {
				at = *stop.At
			}
			if at.Before(window.From) || at.After(window.To) || (at.Equal(window.To) && !last) {
				continue
			}
			if settlers[stop.Kind] == nil {
				settlers[stop.Kind] = map[string]int{}
			}
			settlers[stop.Kind][stop.Settler]++
		}
	}
	return settlers
}
