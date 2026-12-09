// timingwaits.go times a run's waits on someone else and the arbiter and alignment attempts that served them.
// A wait is an interval of one kind, netted so overlapping waits and machine sleep count once;
// an attempt is one spawn with the time it ran.

package reportengine

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/landingwait"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/weaverengine"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// The kinds of wait a run's time is counted under, listed in the order an overlap is credited to them.
const (
	// WaitParentReview is a parent-review round, from its request to its verdict.
	WaitParentReview = "parent_review"
	// WaitEscalation is a child or a batten row awaiting.
	WaitEscalation = "escalation"
	// WaitHalt is a child blocked or failed, or a batten row blocked.
	WaitHalt = "halt"
	// WaitBatchParent is a batch its implementer recorded waiting on a step or an answer only the run's parent can give.
	WaitBatchParent = "batch_waiting"
	// WaitLandingBatch is Finalize's wait, with no lock held, for other runs to join its landing batch.
	WaitLandingBatch = landingwait.KindBatch
	// WaitLockQueue is a stretch of Finalize's parent lock wait in which the lock was free but another run's turn came first.
	WaitLockQueue = landingwait.KindLockQueue
	// WaitParentLock is a stretch of Finalize's parent lock wait in which another run held the lock.
	WaitParentLock = landingwait.KindParentLock
)

// The kinds of attempt a run's spawns are counted under.
const (
	attemptKindArbiter               = "arbiter"
	attemptKindAlignment             = "alignment"
	attemptKindParentReviewAlignment = "parent_review_alignment"
)

// landingWaitKinds lists the wait kinds a run's landing wait record holds.
var landingWaitKinds = []string{WaitLandingBatch, WaitLockQueue, WaitParentLock}

// timingWaitKinds lists every wait kind in crediting order.
var timingWaitKinds = append([]string{WaitParentReview, WaitEscalation, WaitHalt, WaitBatchParent}, landingWaitKinds...)

// waitInterval is a stretch of a run's time spent waiting, of one kind.
type waitInterval struct {
	kind string
	Interval
}

// AttemptFigure is the count of one kind of attempt and the summed time of those whose time is known, nil when none is.
type AttemptFigure struct {
	Count   int    `json:"count"`
	Seconds *int64 `json:"seconds"`
}

// TimingAttempts holds one figure per kind of attempt:
// the arbiter's, the PR-Gate alignment agent's, and the parent-review rounds' alignment agent's.
// An attempt's time lies inside the wait it serves and is reported beside the waits, never added to them.
type TimingAttempts struct {
	Arbiter               AttemptFigure `json:"arbiter"`
	Alignment             AttemptFigure `json:"alignment"`
	ParentReviewAlignment AttemptFigure `json:"parent_review_alignment"`

	// parts are the attempts behind the figures, kept so buckets can clip each to their window.
	parts []attemptPart
}

// attemptPart is one attempt: its kind, spawn time and, when known, the interval it ran and that interval less machine sleep.
type attemptPart struct {
	kind      string
	spawnedAt time.Time
	known     bool
	gross     Interval
	net       []Interval
}

// latestBattenHistory returns the history of the run's batten record, nil without one.
func latestBattenHistory(row RunRow) []shedengine.HistoryEntry {
	if n := len(row.battenSnapshots); n > 0 {
		return row.battenSnapshots[n-1].History
	}
	return nil
}

// battenRowHalts returns the indexes of the history entries at which a batten row left batten awaiting or blocked.
// Such an entry is one of batten's own rows, never Run-Shed's, and is an awaiting outcome or a stuck outcome.
// A stuck outcome with no routed_to is a halt.
func battenRowHalts(history []shedengine.HistoryEntry) []int {
	var halts []int
	for i, entry := range history {
		if entry.Producer == battenrecipe.NameRunShed {
			continue
		}
		if entry.Outcome == shedengine.Awaiting || (entry.Outcome == shedengine.Stuck && entry.RoutedTo == "") {
			halts = append(halts, i)
		}
	}
	return halts
}

// stampAfter returns the stamp of the first row of either history stamped after from, and end when no row is.
func stampAfter(rows []timedRow, from, end time.Time) time.Time {
	for _, candidate := range rows {
		if candidate.stamped && candidate.stamp.After(from) {
			return candidate.stamp
		}
	}
	return end
}

// runWaits returns the run's waits:
// its parent-review rounds, its child's changes into awaiting, blocked or failed, and its batten-row halts.
// They also hold its batches recorded waiting on its parent and the landing waits its landing wait record holds.
// Each wait counts under its own kind.
// A change's or halt's wait runs from its entry to the next row of either history stamped after it,
// and a wait with no such row runs to end.
// A parent-review round with no verdict, and a batch still waiting, run to end as well.
func runWaits(row RunRow, rows []timedRow, end time.Time) []waitInterval {
	var waits []waitInterval
	for _, round := range row.parentRounds {
		if round.Request == nil || round.Request.OpenedAt.IsZero() {
			continue
		}
		to := end
		if round.Verdict != nil && !round.Verdict.RecordedAt.IsZero() {
			to = round.Verdict.RecordedAt.UTC().Truncate(time.Second)
		}
		waits = append(waits, waitInterval{kind: WaitParentReview, Interval: Interval{From: round.Request.OpenedAt.UTC().Truncate(time.Second), To: to}})
	}

	for _, change := range row.changes {
		var kind string
		switch change.To {
		case shedengine.StateAwaiting:
			kind = WaitEscalation
		case shedengine.StateBlocked, shedengine.StateFailed:
			kind = WaitHalt
		default:
			continue
		}
		if change.At.IsZero() {
			continue
		}
		at := change.At.Truncate(time.Second)
		waits = append(waits, waitInterval{kind: kind, Interval: Interval{From: at, To: stampAfter(rows, at, end)}})
	}

	history := latestBattenHistory(row)
	for _, index := range battenRowHalts(history) {
		from, ok := entryStamp(history[index])
		if !ok {
			continue
		}
		kind := WaitHalt
		if history[index].Outcome == shedengine.Awaiting {
			kind = WaitEscalation
		}
		waits = append(waits, waitInterval{kind: kind, Interval: Interval{From: from, To: stampAfter(rows, from, end)}})
	}

	for _, wait := range row.batchWaits {
		to := wait.To
		if to.IsZero() {
			to = end
		}
		waits = append(waits, waitInterval{kind: WaitBatchParent, Interval: Interval{From: wait.From, To: to}})
	}

	for _, wait := range row.landingWaits {
		waits = append(waits, waitInterval{kind: wait.Kind, Interval: Interval{From: wait.From.UTC().Truncate(time.Second), To: wait.To.UTC().Truncate(time.Second)}})
	}
	return waits
}

// readBatchWaits reads into row.batchWaits when the run's batches stood recorded waiting on its parent.
// It walks the first-parent history at tip of each implementer's state file, from the run's span opening.
// A batch waits from the first commit whose copy records it waiting to the first later commit whose copy does not;
// one still waiting at the last such commit gets a zero To.
// A copy that does not decode is a finding and is passed over, so a batch waiting before it goes on waiting.
// A run no stamp opens a span for reads none.
func (row *RunRow) readBatchWaits(records Reader, tip gitrepo.TagRef) ([]Finding, error) {
	rows, _ := mergeRows(*row)
	opening, found, _ := spanOpening(*row, rows)
	if !found {
		return nil, nil
	}

	var findings []Finding
	for _, rel := range []string{websterengine.StateRel(), weaverengine.StateRel()} {
		commits, err := records.Log(tip.Commit, gitrepo.LogQuery{FirstParent: true, Since: opening, PathPrefix: rel})
		if err != nil {
			return nil, fmt.Errorf("reportengine: walk the history of %s at %s: %w", rel, tip.Name, err)
		}
		waitingSince := map[int]time.Time{}
		for i := len(commits) - 1; i >= 0; i-- {
			commit := commits[i]
			waiting, decodeErr, err := waitingBatches(records, commit.SHA, rel)
			if err != nil {
				return nil, fmt.Errorf("reportengine: read %s at %s: %w", rel, commit.SHA, err)
			}
			if decodeErr != nil {
				findings = append(findings, Finding{Tag: tip.Name, File: rel, Error: fmt.Sprintf("the copy at %s is passed over: %v", commit.SHA, decodeErr)})
				continue
			}
			at := commit.Committed.UTC().Truncate(time.Second)
			for number, from := range waitingSince {
				if !waiting[number] {
					row.batchWaits = append(row.batchWaits, Interval{From: from, To: at})
					delete(waitingSince, number)
				}
			}
			for number := range waiting {
				if _, open := waitingSince[number]; !open {
					waitingSince[number] = at
				}
			}
		}
		for _, from := range waitingSince {
			row.batchWaits = append(row.batchWaits, Interval{From: from})
		}
	}
	return findings, nil
}

// waitingBatches returns the numbers of the batches the state copy at rel in rev records waiting on the run's parent.
// A revision without the file waits on nothing.
// decodeErr says why a copy that does not decode was read as none; err is a failed read of the repository itself.
func waitingBatches(records Reader, rev, rel string) (waiting map[int]bool, decodeErr, err error) {
	data, err := records.FileAtRevision(rev, rel)
	if errors.Is(err, gitrepo.ErrPathNotAtRevision) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	st, err := runplan.ParseStateCopy(data)
	if err != nil {
		return nil, err, nil
	}
	waiting = map[int]bool{}
	for number, batch := range st.Batches {
		if batch.WaitsOnParent() {
			waiting[number] = true
		}
	}
	return waiting, nil, nil
}

// readLandingWaits reads the run's landing wait record at tip into row.landingWaits.
// A tree without the record leaves the run with none.
// A record that does not decode is a finding, and so is each wait of a kind the report does not know; neither counts.
func (row *RunRow) readLandingWaits(records Reader, tip gitrepo.TagRef) ([]Finding, error) {
	file := path.Join(filepath.ToSlash(loomengine.LoomDurableDirRel()), landingwait.FileName)
	data, err := records.FileAtRevision(tip.Commit, file)
	if errors.Is(err, gitrepo.ErrPathNotAtRevision) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reportengine: read %s at %s: %w", file, tip.Name, err)
	}
	record, err := landingwait.Parse(data)
	if err != nil {
		return []Finding{{Tag: tip.Name, File: file, Error: err.Error()}}, nil
	}
	var findings []Finding
	for i, wait := range record.Waits {
		if !slices.Contains(landingWaitKinds, wait.Kind) {
			findings = append(findings, Finding{Tag: tip.Name, File: file, Error: fmt.Sprintf("landing wait %d has kind %q, which the report does not know: left out", i+1, wait.Kind)})
			continue
		}
		row.landingWaits = append(row.landingWaits, wait)
	}
	return findings, nil
}

// clipWaits returns the parts of waits inside span.
func clipWaits(waits []waitInterval, span Interval) []waitInterval {
	var clipped []waitInterval
	for _, wait := range waits {
		for _, piece := range clipIntervals([]Interval{wait.Interval}, span) {
			clipped = append(clipped, waitInterval{kind: wait.kind, Interval: piece})
		}
	}
	return clipped
}

// netWaits returns each wait kind's time as disjoint intervals, every kind present.
// Machine sleep comes out first, and each kind's union less every earlier kind's is then taken;
// so overlapping waits count once under the kind listed first, and a sleep inside a wait counts as sleep alone.
func netWaits(waits []waitInterval, sleeps []Interval) map[string][]Interval {
	net := make(map[string][]Interval, len(timingWaitKinds))
	var earlier []Interval
	for _, kind := range timingWaitKinds {
		var gross []Interval
		for _, wait := range waits {
			if wait.kind == kind {
				gross = append(gross, wait.Interval)
			}
		}
		kept := withoutIntervals(withoutIntervals(unionIntervals(gross), sleeps), earlier)
		net[kind] = kept
		earlier = append(earlier, kept...)
	}
	return net
}

// spawn is one attempt as the records name it: its kind, spawn time and the file its time is reported against.
type spawn struct {
	kind      string
	spawnedAt time.Time
	label     string
	file      string
}

// runAttempts returns the figures of the run's arbiter attempts and its parent-review rounds' alignment records.
// Each record is one spawn; no spawn of the alignment kind is collected, so that figure stays at zero.
// An attempt's time runs, net of sleep, from its spawn to the first row of either history stamped after it;
// in a run in flight with no such row, it runs to the span's close.
// In a landed run an attempt spawned outside span, or with no row after it, has its time absent;
// it adds a finding naming its file, and its spawn still counts.
func runAttempts(row RunRow, rows []timedRow, span Interval, sleeps []Interval) (TimingAttempts, []Finding) {
	arbiterDir := ""
	if rels, err := shedrun.TreeRunRels(row.Slug); err == nil {
		arbiterDir = rels.Arbiter
	}

	var spawns []spawn
	for _, record := range row.arbiterRecords {
		spawns = append(spawns, spawn{kind: attemptKindArbiter, spawnedAt: record.Attempt.SpawnedAt, label: fmt.Sprintf("arbiter attempt %d", record.Attempt.Number), file: arbiterDir})
	}
	parentDir := filepath.ToSlash(parentReviewDirRel())
	for _, round := range row.parentRounds {
		if round.Alignment == nil {
			continue
		}
		spawns = append(spawns, spawn{kind: attemptKindParentReviewAlignment, spawnedAt: round.Alignment.SpawnedAt, label: fmt.Sprintf("parent-review round %d alignment", round.Number), file: path.Join(parentDir, fmt.Sprintf("round-%d", round.Number))})
	}

	var findings []Finding
	var attempts TimingAttempts
	totals := map[string]time.Duration{}
	known := map[string]bool{}
	counts := map[string]int{}
	for _, one := range spawns {
		counts[one.kind]++
		one.spawnedAt = one.spawnedAt.Truncate(time.Second)
		part := attemptPart{kind: one.kind, spawnedAt: one.spawnedAt.UTC()}
		to := span.To
		absent := ""
		switch {
		case one.spawnedAt.Before(span.From) || one.spawnedAt.After(span.To):
			absent = "it was spawned outside the run's span"
		case !row.inFlight:
			if next := stampAfter(rows, one.spawnedAt, time.Time{}); next.IsZero() {
				absent = "no row of either history is stamped after it"
			} else {
				to = next
			}
		default:
			to = stampAfter(rows, one.spawnedAt, span.To)
		}
		if absent != "" {
			findings = append(findings, Finding{Tag: row.Tag, File: one.file, Error: fmt.Sprintf("%s spawned %s has no time: %s", one.label, one.spawnedAt.UTC().Format(time.RFC3339), absent)})
		} else {
			part.known = true
			part.gross = Interval{From: part.spawnedAt, To: to}
			part.net = withoutIntervals([]Interval{part.gross}, sleeps)
			totals[one.kind] += lengthOf(part.net)
			known[one.kind] = true
		}
		attempts.parts = append(attempts.parts, part)
	}

	figures := map[string]*AttemptFigure{attemptKindArbiter: &attempts.Arbiter, attemptKindAlignment: &attempts.Alignment, attemptKindParentReviewAlignment: &attempts.ParentReviewAlignment}
	for kind, figure := range figures {
		figure.Count = counts[kind]
		if known[kind] {
			seconds := int64(totals[kind] / time.Second)
			figure.Seconds = &seconds
		}
	}
	return attempts, findings
}

// attemptsInWindow returns the figures of parts for one bucket window.
// Each spawn counts when its spawn time falls in window, and each known time is clipped to window.
// A kind's Seconds stays nil when no attempt of that kind with a known time overlaps window.
func attemptsInWindow(parts []attemptPart, window Interval) TimingAttempts {
	var attempts TimingAttempts
	figures := map[string]*AttemptFigure{attemptKindArbiter: &attempts.Arbiter, attemptKindAlignment: &attempts.Alignment, attemptKindParentReviewAlignment: &attempts.ParentReviewAlignment}
	totals := map[string]time.Duration{}
	known := map[string]bool{}
	for _, part := range parts {
		if !part.spawnedAt.Before(window.From) && part.spawnedAt.Before(window.To) {
			figures[part.kind].Count++
		}
		if part.known && overlaps(part.gross, window) {
			known[part.kind] = true
			totals[part.kind] += lengthOf(clipIntervals(part.net, window))
		}
	}
	for kind, figure := range figures {
		if known[kind] {
			seconds := int64(totals[kind] / time.Second)
			figure.Seconds = &seconds
		}
	}
	return attempts
}
