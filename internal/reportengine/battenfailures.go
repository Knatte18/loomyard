// battenfailures.go finds the stretches in which one of batten's own rows stood failed.
// A failed row leaves no halt in batten's history, so they are read from the status snapshots and the settle records.

package reportengine

import (
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// battenSnapshot is batten's status file as one records commit holds it, with that commit's time.
type battenSnapshot struct {
	shedengine.Status
	committed time.Time
}

// battenFailure is a stretch in which batten stood failed at the row its key names.
// resumed is when the records show batten moved on, zero when they do not.
// hold is how long the failure held the run.
// mirrored marks a failed Run-Shed that began while the run it watches already stood halted.
type battenFailure struct {
	key      shedrun.StopKey
	from     time.Time
	resumed  time.Time
	hold     Interval
	mirrored bool
}

// battenFailures returns the failed halts of the run's batten record, oldest first.
// A failure holds the run until batten moved on or the next row of either history is stamped, whichever is first.
// With neither known it holds the run to end.
func battenFailures(row RunRow, rows []timedRow, end time.Time) []battenFailure {
	failures := snapshotFailures(row.battenSnapshots)
	settled := settledFailures(row.battenSettles, failures)
	for i := range settled {
		endAtSnapshot(&settled[i], row.battenSnapshots)
	}
	failures = append(failures, settled...)
	slices.SortStableFunc(failures, func(a, b battenFailure) int { return a.from.Compare(b.from) })
	for i := range failures {
		failure := &failures[i]
		to := stampAfter(rows, failure.from, end)
		if !failure.resumed.IsZero() && failure.resumed.Before(to) {
			to = failure.resumed
		}
		failure.hold = Interval{From: failure.from, To: to}
		failure.mirrored = failure.key.CurrentProducer == battenrecipe.NameRunShed && childHaltedAt(row, rows, failure.from, end)
	}
	return failures
}

// snapshotFailures returns the failures that snapshots, oldest first, show.
// Consecutive snapshots failed at one row over one history are one failure.
func snapshotFailures(snapshots []battenSnapshot) []battenFailure {
	var failures []battenFailure
	for _, snapshot := range snapshots {
		at := snapshot.committedSecond()
		failed := snapshot.State == shedengine.StateFailed
		key := snapshot.stopKey()
		if n := len(failures); n > 0 && failures[n-1].resumed.IsZero() {
			if failures[n-1].key == key {
				continue
			}
			failures[n-1].resumed = at
		}
		if failed {
			failures = append(failures, battenFailure{key: key, from: at})
		}
	}
	return failures
}

// committedSecond returns when the snapshot was committed, in UTC and cut to the second.
func (snapshot battenSnapshot) committedSecond() time.Time {
	return snapshot.committed.UTC().Truncate(time.Second)
}

// stopKey returns the key of the stop the snapshot would be if batten stood stopped in it.
func (snapshot battenSnapshot) stopKey() shedrun.StopKey {
	return shedrun.StopKey{CurrentProducer: snapshot.CurrentProducer, HistoryLength: len(snapshot.History), State: string(snapshot.State)}
}

// settledFailures returns the failures only records name, for records and shown each oldest first.
// At a key none of shown has, the records of one stop are one failure, which starts at the first of them.
// It ends at its last re-step, or else where the next such failure starts.
// At a key one of shown has, only a re-step that no shown failure at that key covers names a failure.
// A shown failure covers the time from its start to its end, both included, and has no end when batten never moved on.
// Such a failure starts at the first of the stop's records.
// Where a shown failure ended before its re-step, only records made after that end count.
// A record that merely reports the run as moved on or as running does not count there.
// One stop's records can thus name a failure on each side of a shown one.
func settledFailures(records []shedrun.SettleRecord, shown []battenFailure) []battenFailure {
	var failures []battenFailure
	for _, stop := range failedStopRecords(records) {
		key := stop[0].StopKey
		var atKey []battenFailure
		for _, failure := range shown {
			if failure.key == key {
				atKey = append(atKey, failure)
			}
		}
		for _, failure := range unshownFailures(stop, atKey) {
			if n := len(failures); n > 0 && failures[n-1].resumed.IsZero() {
				failures[n-1].resumed = failure.from
			}
			failures = append(failures, failure)
		}
	}
	return failures
}

// unshownFailures returns the failures that the records of one stop name beside shown, the failures at the stop's key.
// Both are oldest first.
// With nothing shown the records are one failure, which has no end when none of them is a re-step.
func unshownFailures(stop []shedrun.SettleRecord, shown []battenFailure) []battenFailure {
	var failures []battenFailure
	// Only a re-step tells a stop apart from a shown one:
	// a hand-back or spawn record can precede the commit of its own stop, and a moved record can follow the resume.
	for _, record := range stop {
		at := recordSecond(record)
		if record.Action != shedrun.SettleRestep || slices.ContainsFunc(shown, func(failure battenFailure) bool { return failure.covers(at) }) {
			continue
		}
		var ended time.Time
		for _, failure := range shown {
			if !failure.resumed.IsZero() && failure.resumed.Before(at) {
				ended = failure.resumed
			}
		}
		first := slices.IndexFunc(stop, func(candidate shedrun.SettleRecord) bool {
			// A record of the ended stop can be made after its end, to report that the run moved on or is running.
			trails := candidate.Action == shedrun.SettleMoved || candidate.Action == shedrun.SettleRunningExit
			return recordSecond(candidate).After(ended) && (ended.IsZero() || !trails)
		})
		from := recordSecond(stop[first])
		if n := len(failures); n > 0 && failures[n-1].from.Equal(from) {
			failures[n-1].resumed = at
			continue
		}
		failures = append(failures, battenFailure{key: stop[0].StopKey, from: from, resumed: at})
	}
	if len(failures) == 0 && len(shown) == 0 {
		failures = append(failures, battenFailure{key: stop[0].StopKey, from: recordSecond(stop[0])})
	}
	return failures
}

// covers reports whether at lies in the failure, its start and its end included.
// A failure batten never moved on from has no end.
func (failure battenFailure) covers(at time.Time) bool {
	return !at.Before(failure.from) && (failure.resumed.IsZero() || !at.After(failure.resumed))
}

// recordSecond returns when the record was made, in UTC and cut to the second.
func recordSecond(record shedrun.SettleRecord) time.Time {
	return record.At.UTC().Truncate(time.Second)
}

// failedStopRecords returns the records of failed stops, one group for each stop, in the order of records.
func failedStopRecords(records []shedrun.SettleRecord) [][]shedrun.SettleRecord {
	var stops [][]shedrun.SettleRecord
	for _, record := range records {
		if record.StopKey.State != string(shedengine.StateFailed) {
			continue
		}
		if n := len(stops); n > 0 && stops[n-1][0].StopKey == record.StopKey && stops[n-1][0].StopID == record.StopID {
			stops[n-1] = append(stops[n-1], record)
			continue
		}
		stops = append(stops, []shedrun.SettleRecord{record})
	}
	return stops
}

// endAtSnapshot sets when batten moved on from failure by snapshots, oldest first.
// It does so at the first of them that was committed after the failure began and shows another stop key.
// A failure that already ends before that commit keeps its end.
func endAtSnapshot(failure *battenFailure, snapshots []battenSnapshot) {
	for _, snapshot := range snapshots {
		at := snapshot.committedSecond()
		if !at.After(failure.from) || snapshot.stopKey() == failure.key {
			continue
		}
		if failure.resumed.IsZero() || at.Before(failure.resumed) {
			failure.resumed = at
		}
		return
	}
}

// childHaltedAt reports whether the run batten watches stood awaiting, blocked or failed at at.
func childHaltedAt(row RunRow, rows []timedRow, at, end time.Time) bool {
	for _, change := range row.changes {
		if !isHalted(change.To) || change.At.IsZero() {
			continue
		}
		hold := changeHold(row, rows, change, end)
		if began, earlier := row.haltStarts[change]; earlier {
			hold.From = began
		}
		if !at.Before(hold.From) && at.Before(hold.To) {
			return true
		}
	}
	return false
}
