// timingwaits.go times a run's waits on someone else and the arbiter and alignment attempts that served them.
// A wait is an interval of one kind, netted so overlapping waits and machine sleep count once;
// an attempt is one spawn with the time it ran.
// The file also reads, from the history of the implementer's state file, the stretches a batch waited on the parent.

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
	// WaitBatchWaiting is a batch of the run's implementer recorded waiting.
	// The batch waits on a step or an answer only the run's parent can give.
	WaitBatchWaiting = "batch_waiting"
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
var timingWaitKinds = append([]string{WaitParentReview, WaitEscalation, WaitHalt, WaitBatchWaiting}, landingWaitKinds...)

// waitInterval is a stretch of a run's time spent waiting, of one kind.
type waitInterval struct {
	kind string
	Interval
}

// batchWait is a stretch in which a batch of the run's implementer waited on the run's parent.
// open marks a wait that no later commit of the state file closed.
type batchWait struct {
	from, to time.Time
	open     bool
}

// implementerStateRels lists the tree-relative state files of the implementers.
// Their batches can wait on the run's parent.
func implementerStateRels() []string {
	return []string{websterengine.StateRel(), weaverengine.StateRel()}
}

// holdsWaitingBatch reports whether a batch of st waits on the run's parent.
func holdsWaitingBatch(st runplan.State) bool {
	for _, batch := range st.Batches {
		if batch.WaitsOnParent() {
			return true
		}
	}
	return false
}

// parseImplementerCopy decodes a committed copy of the implementer state file rel from data.
// It returns the run-plan state, and the attempts the copy records when rel is Weaver's file.
func parseImplementerCopy(rel string, data []byte) (runplan.State, []*weaverengine.AttemptState, error) {
	if rel == weaverengine.StateRel() {
		st, err := weaverengine.ParseState(data)
		return st.State, st.Attempts, err
	}
	st, err := runplan.ParseState(data)
	return st, nil, err
}

// waitEnd returns the end of a wait opened at from by the state waiting, whose file was next committed at next.
// That is next, or the earliest start between the two of an attempt in attempts that builds a batch waiting held waiting.
func waitEnd(waiting runplan.State, attempts []*weaverengine.AttemptState, from, next time.Time) time.Time {
	end := next
	for _, attempt := range attempts {
		began, err := time.Parse(time.RFC3339, attempt.BeganAt)
		if err == nil && began.After(from) && began.Before(end) && waiting.Batches[attempt.Batch].WaitsOnParent() {
			end = began.UTC()
		}
	}
	return end
}

// holdsImplementerState reports whether the tree at tip holds the state file of any implementer.
func holdsImplementerState(records Reader, tip gitrepo.TagRef) (bool, error) {
	for _, rel := range implementerStateRels() {
		_, err := records.FileAtRevision(tip.Commit, rel)
		if errors.Is(err, gitrepo.ErrPathNotAtRevision) {
			continue
		}
		if err != nil {
			return false, fmt.Errorf("reportengine: read %s at %s: %w", rel, tip.Name, err)
		}
		return true, nil
	}
	return false, nil
}

// readBatchWaits reads into row.batchWaits the stretches in which a batch of the run's implementer waited on its parent.
// A tip that holds no implementer's state file has none.
// Otherwise each implementer's state file is read at every commit that changed it, a file the tip lacks included.
// Those commits are taken from the tip's first-parent history, from the run's seed stamp on.
// A commit whose state holds a batch recorded waiting opens a wait that the file's next commit closes.
// The next copy may record an attempt of a waiting batch begun after the wait opened.
// The wait then ends earlier, at that attempt's start.
// With no next commit the wait stays open and runs to the span's close.
// An open wait therefore covers any resumed attempt that no commit of the file records yet.
// A state that does not decode is a finding and opens no wait.
func (row *RunRow) readBatchWaits(records Reader, tip gitrepo.TagRef) ([]Finding, error) {
	if held, err := holdsImplementerState(records, tip); err != nil || !held {
		return nil, err
	}
	var since time.Time
	if started, err := time.Parse(time.RFC3339, row.startedAt); err == nil {
		since = started.UTC()
	}
	var findings []Finding
	for _, rel := range implementerStateRels() {
		commits, err := records.Log(tip.Commit, gitrepo.LogQuery{FirstParent: true, PathPrefix: rel, Since: since})
		if err != nil {
			return nil, fmt.Errorf("reportengine: walk the history of %s at %s: %w", rel, tip.Name, err)
		}
		slices.Reverse(commits)
		// pending is the wait the previous copy opened, and waiting is that copy's state.
		var pending *batchWait
		var waiting runplan.State
		for _, commit := range commits {
			// A commit that removed the file, like a copy that does not decode, holds no batch and no attempt.
			var st runplan.State
			var attempts []*weaverengine.AttemptState
			data, err := records.FileAtRevision(commit.SHA, rel)
			switch {
			case errors.Is(err, gitrepo.ErrPathNotAtRevision):
			case err != nil:
				return nil, fmt.Errorf("reportengine: read %s at %s: %w", rel, commit.SHA, err)
			default:
				if st, attempts, err = parseImplementerCopy(rel, data); err != nil {
					findings = append(findings, Finding{Tag: tip.Name, File: rel, Error: fmt.Sprintf("the state file at %s does not decode: %v", commit.SHA, err)})
					st, attempts = runplan.State{}, nil
				}
			}
			at := commit.Committed.UTC().Truncate(time.Second)
			if pending != nil {
				pending.to, pending.open = waitEnd(waiting, attempts, pending.from, at), false
				row.batchWaits = append(row.batchWaits, *pending)
				pending = nil
			}
			if holdsWaitingBatch(st) {
				pending, waiting = &batchWait{from: at, open: true}, st
			}
		}
		if pending != nil {
			row.batchWaits = append(row.batchWaits, *pending)
		}
	}
	return findings, nil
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

// runWaits returns the run's waits, each under its own kind.
// They are its parent-review rounds, its child's changes into awaiting, blocked or failed, and its batten-row halts.
// They also include its implementer's waiting batches and the landing waits its landing wait record holds.
// A change's or halt's wait runs from its entry to the next row of either history stamped after it,
// and a wait with no such row runs to end.
// A parent-review round with no verdict, and an open waiting batch, run to end as well.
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
		to := wait.to
		if wait.open {
			to = end
		}
		waits = append(waits, waitInterval{kind: WaitBatchWaiting, Interval: Interval{From: wait.from, To: to}})
	}

	for _, wait := range row.landingWaits {
		waits = append(waits, waitInterval{kind: wait.Kind, Interval: Interval{From: wait.From.UTC().Truncate(time.Second), To: wait.To.UTC().Truncate(time.Second)}})
	}
	return waits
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
