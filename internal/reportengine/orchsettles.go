// orchsettles.go tallies, per stop class, the stops handed back to the orch and how long the orch took to settle them.

package reportengine

import (
	"maps"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// OrchSettle is the tally of one stop class over the stops handed back to the orch that a later history entry moved on.
// Settled counts those stops, and OverChase counts those that took longer than the chase threshold to settle.
// MedianSeconds is the median settle time in whole seconds.
type OrchSettle struct {
	Class         string `json:"class"`
	Settled       int    `json:"settled"`
	OverChase     int    `json:"over_chase"`
	MedianSeconds *int64 `json:"median_seconds"`
}

// computeOrchSettles tallies the hand-back records to the parent of rows by stop class, sorted by class.
// A record with no class, and a record whose stop no later history entry moved on, is left out.
// Of several records for one stop, the one with the latest time counts alone.
// A settle time over haltChaseMin minutes counts as over chase; a haltChaseMin of zero counts none.
// The result is never nil.
func computeOrchSettles(rows []RunRow, haltChaseMin int) []OrchSettle {
	threshold := time.Duration(haltChaseMin) * time.Minute
	secondsByClass := map[string][]int64{}
	overChase := map[string]int{}
	for _, row := range rows {
		for _, source := range []struct {
			records []shedrun.SettleRecord
			history []shedengine.HistoryEntry
		}{{row.childSettles, row.childHistory}, {row.battenSettles, latestBattenHistory(row)}} {
			lastHandBack := map[int]shedrun.SettleRecord{}
			for _, record := range source.records {
				if record.Settler != shedrun.SettlerParent || record.Action != shedrun.SettleHandBack || record.Class == "" {
					continue
				}
				index := stopIndexOf(record)
				if earlier, found := lastHandBack[index]; !found || record.At.After(earlier.At) {
					lastHandBack[index] = record
				}
			}
			for _, index := range slices.Sorted(maps.Keys(lastHandBack)) {
				record := lastHandBack[index]
				settleTime, settled := settleTimeOf(record, index, source.history)
				if !settled {
					continue
				}
				secondsByClass[record.Class] = append(secondsByClass[record.Class], int64(settleTime.Seconds()))
				if threshold > 0 && settleTime > threshold {
					overChase[record.Class]++
				}
			}
		}
	}

	settles := []OrchSettle{}
	for _, class := range slices.Sorted(maps.Keys(secondsByClass)) {
		seconds := secondsByClass[class]
		settles = append(settles, OrchSettle{Class: class, Settled: len(seconds), OverChase: overChase[class], MedianSeconds: medianSeconds(seconds)})
	}
	return settles
}

// stopIndexOf returns the history index of the entry the hand-back record stopped at:
// the record's history index, or the last entry its stop key counts.
func stopIndexOf(record shedrun.SettleRecord) int {
	if record.HistoryIndex != nil {
		return *record.HistoryIndex
	}
	return record.StopKey.HistoryLength - 1
}

// settleTimeOf returns the time from the hand-back record to the moment the run moved the stop at index on.
// The run moved on when the next history entry's call began, or at its recorded time for an entry no producer call wrote.
// A batten Run-Shed entry records a state change and never moves a stop on, so it is skipped.
// It reports false when index is not in history or no later entry has a readable time.
func settleTimeOf(record shedrun.SettleRecord, index int, history []shedengine.HistoryEntry) (time.Duration, bool) {
	if index < 0 || index >= len(history) {
		return 0, false
	}
	for _, later := range history[index+1:] {
		if later.Producer == battenrecipe.NameRunShed {
			continue
		}
		movedOn, stamped := movedOnAt(later)
		if !stamped {
			return 0, false
		}
		return movedOn.Sub(record.At), true
	}
	return 0, false
}

// movedOnAt returns the UTC time the step recorded by entry began, and whether it is readable.
// An entry no producer call wrote has no start, so its recorded time stands in.
func movedOnAt(entry shedengine.HistoryEntry) (time.Time, bool) {
	text := entry.At
	if entry.StartedAt != "" {
		text = entry.StartedAt
	}
	moved, err := time.Parse(time.RFC3339, text)
	if err != nil {
		return time.Time{}, false
	}
	return moved.UTC(), true
}
