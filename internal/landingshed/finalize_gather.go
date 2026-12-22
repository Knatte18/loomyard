// finalize_gather.go implements Finalize's batch wait.
// Before it takes the parent lock, a run waits a bounded time for the other runs on its parent.
// It waits for those estimated to reach Finalize soon, so they land in one batch under one gate run.

package landingshed

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/landingcore"
	"github.com/Knatte18/loomyard/internal/landingqueue"
	"github.com/Knatte18/loomyard/internal/landingwait"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// gatherBatch waits, with no lock held, for the other runs a landing batch of the caller's could take.
// It waits for a run on the same parent branch that runs, has not passed Finalize and has no queue entry.
// That run must also be past its recipe's last review row.
// It does so only while that run's estimated arrival at Finalize falls before the deadline.
// A run already at Finalize counts as arriving now.
// The deadline lies landing.batch_wait_min after the wait begins.
// A run that entered its current row longer ago than that row's median plus the window is overdue and not waited for.
// The wait ends once no run is waited for or the queue holds a full batch.
// It also ends when a pause covers the caller or the deadline passes.
// It ends too once the caller's entry is gone or has an outcome, as when another run's batch takes the caller.
// It waits for none when the window is 0 or the batch size is 1.
// A wait that lasted goes to the run's landing wait record when it ends.
// A failed read ends the wait with a Warn, so the run lands without it.
// It returns nil when the call goes on to the parent lock, and the ending of a cancelled wait otherwise.
func (fz *Finalize) gatherBatch(ctx context.Context) *ending {
	window := fz.deps.Config.BatchWait()
	gather := fz.deps.Gather
	begin := landingcore.GatherFacts{
		Stage:       landingcore.GatherStart,
		Window:      window,
		RunsWired:   gather.Runs != nil,
		QueueWired:  fz.deps.Queue != nil,
		MemberSeams: fz.deps.MemberDeps != nil,
		BatchSize:   fz.deps.Config.BatchSize(),
	}
	if landingcore.GatherStep(begin).Action == landingcore.GatherEnd {
		return nil
	}
	stop := func(reason string, err error) *ending {
		logger.Warn("landingshed: the batch wait ends on a failed read, so the run goes to the parent lock", "producer", finalizeName, "read", reason, "cause", err)
		return nil
	}
	start := gather.Now()
	// waitedFor stays nil until the call first sleeps, so a call that never waited records none.
	var waitedFor []string
	defer func() {
		if waitedFor != nil {
			fz.recordWait(landingwait.KindBatch, start, gather.Now())
		}
	}()
	deadline := start.Add(window)
	var pause time.Duration
	ends := func(facts landingcore.GatherFacts) bool {
		return landingcore.GatherStep(facts).Action == landingcore.GatherEnd
	}
	for {
		now := gather.Now()
		if ends(landingcore.GatherFacts{Stage: landingcore.GatherClock, Now: now, Deadline: deadline}) {
			logger.Info("landingshed: the batch wait reached its end", "producer", finalizeName, "waited", now.Sub(start), "waitedFor", waitedFor)
			return nil
		}
		own, found, err := fz.deps.Queue.Read(fz.deps.Slug)
		if err != nil {
			return stop("the queue entry", err)
		}
		if ends(landingcore.GatherFacts{Stage: landingcore.GatherOwnEntry, Found: found, HasOutcome: own.Outcome != ""}) {
			return nil
		}
		full, err := fz.queueHoldsFullBatch()
		if err != nil {
			return stop("the landing queue", err)
		}
		if full {
			return nil
		}
		due, err := fz.runsDue(now, deadline, window)
		if err != nil {
			return stop("the in-flight runs", err)
		}
		if ends(landingcore.GatherFacts{Stage: landingcore.GatherDue, Due: due}) {
			if waitedFor != nil {
				logger.Info("landingshed: the batch wait ends with no run due", "producer", finalizeName, "waited", now.Sub(start))
			}
			return nil
		}
		facts := landingcore.GatherFacts{Stage: landingcore.GatherPause, Due: due, WaitedFor: waitedFor, PriorPause: pause, Now: now, Deadline: deadline}
		if covered := fz.deps.PullRequest.PauseCovered; covered != nil {
			paused, err := covered()
			if err != nil {
				return stop("the pause record", err)
			}
			facts.Paused = paused
		}
		next := landingcore.GatherStep(facts)
		if next.Action == landingcore.GatherEnd {
			return nil
		}
		if next.DueChanged {
			logger.Info("landingshed: the run waits for others to join its landing batch", "producer", finalizeName, "due", due, "until", deadline)
		}
		pause, waitedFor = next.Pause, due
		if err := gather.Sleep(ctx, next.Sleep); err != nil {
			if cerr := cancelErr(ctx, finalizeName); cerr != nil {
				return &ending{err: cerr}
			}
			return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: wait for the landing batch: %w", finalizeName, err))
		}
	}
}

// queueHoldsFullBatch reports whether the caller's entry and the live queued entries with no outcome fill a batch.
func (fz *Finalize) queueHoldsFullBatch() (bool, error) {
	entries, err := fz.deps.Queue.Entries()
	if err != nil {
		return false, err
	}
	queued := 1
	for _, entry := range entries {
		other := landingcore.GatherFacts{Stage: landingcore.GatherOtherEntry, Own: entry.Slug == fz.deps.Slug, HasOutcome: entry.Outcome != ""}
		if landingcore.GatherStep(other).Action == landingcore.GatherProceed && fz.deps.Queue.Live(entry) {
			queued++
		}
	}
	count := landingcore.GatherFacts{Stage: landingcore.GatherCount, Queued: queued, BatchSize: fz.deps.Config.BatchSize()}
	return landingcore.GatherStep(count).Action == landingcore.GatherEnd, nil
}

// runsDue returns, sorted, the slugs of the runs the batch wait waits for at now.
// Each of them runs on the caller's parent branch, has no queue entry and is past its recipe's last review row.
// Each is also estimated to reach Finalize no later than deadline, and is not overdue by more than window.
func (fz *Finalize) runsDue(now, deadline time.Time, window time.Duration) ([]string, error) {
	runs, err := fz.deps.Gather.Runs()
	if err != nil {
		return nil, err
	}
	entries, err := fz.deps.Queue.Entries()
	if err != nil {
		return nil, err
	}
	medians := rowMedians(runs)
	var due []string
	for _, run := range runs {
		left, known := timeToFinalize(run, medians, window, now)
		facts := landingcore.GatherFacts{
			Stage:      landingcore.GatherRunCheck,
			Own:        run.Slug == fz.deps.Slug,
			SameParent: run.ParentBranch == fz.deps.ParentBranch,
			Running:    run.Running,
			PastReview: pastLastReview(run),
			// A held entry is a halted run's, so a resumed run that has not joined again is still waited for.
			HasEntry: slices.ContainsFunc(entries, func(entry landingqueue.Entry) bool { return entry.Slug == run.Slug && !entry.Held }),
			Left:     left,
			Known:    known,
			Now:      now,
			Deadline: deadline,
		}
		if landingcore.GatherStep(facts).Action == landingcore.GatherProceed {
			due = append(due, run.Slug)
		}
	}
	slices.Sort(due)
	return due, nil
}

// pastLastReview reports whether run's current row lies after its recipe's last review row.
// A review row can end in seconds or after several fix rounds,
// so no estimate tells how far one run in it has come, and a run at one or before one is never waited for.
// A run whose recipe has no review row is past it at every row.
func pastLastReview(run GatherRun) bool {
	return slices.Index(run.Rows, currentRow(run)) > slices.Index(run.Rows, run.LastReviewRow)
}

// timeToFinalize estimates how long run needs before it reaches Finalize, from the median time of each row at now.
// The estimate sums the medians of the rows from the run's current one up to Finalize.
// The time the run has already spent in its current row comes off that row's median, down to nothing.
// A row no visit has timed counts as taking no time.
// It reports 0 for a run at Finalize that is not overdue.
// It reports false for a run whose recipe has no Finalize row, and for one past Finalize.
// It also reports false for an overdue run, whose time in its current row exceeds that row's median plus window.
// That time counts from when the run entered the row, so it includes any halt or pause since.
// The history stamps no start for a call under way.
// A resumed run can therefore read as overdue.
func timeToFinalize(run GatherRun, medians map[string]time.Duration, window time.Duration, now time.Time) (time.Duration, bool) {
	current := currentRow(run)
	at, finalize := slices.Index(run.Rows, current), slices.Index(run.Rows, finalizeName)
	if at < 0 || finalize < 0 || at > finalize {
		return 0, false
	}
	var left time.Duration
	for _, row := range run.Rows[at:finalize] {
		left += medians[row]
	}
	var spent time.Duration
	if since := rowEnteredAt(run, current); !since.IsZero() && now.After(since) {
		spent = now.Sub(since)
	}
	if spent > medians[current]+window {
		return 0, false
	}
	// No row is left to sum, so taking the spent time off would turn the estimate negative.
	if at == finalize {
		return 0, true
	}
	return left - min(spent, medians[current]), true
}

// currentRow returns the row run is at: its current row, or its recipe's first row when it names none.
// It is empty for a run that names none and has no rows.
func currentRow(run GatherRun) string {
	if run.Current == "" && len(run.Rows) > 0 {
		return run.Rows[0]
	}
	return run.Current
}

// rowEnteredAt returns when run entered its current row, zero when its history does not tell.
// A history whose last visit is of that row is still in it, so the visit's start is the time.
// Otherwise the run entered the row when its last visit ended.
func rowEnteredAt(run GatherRun, current string) time.Time {
	visits := rowVisits(run.History)
	if len(visits) == 0 {
		return time.Time{}
	}
	last := visits[len(visits)-1]
	if last.row == current {
		return last.start
	}
	return last.end
}

// rowMedians returns the median length of a visit to each row, over the visits of every run in runs.
// A visit still under way, the last one of a running run at that row, is not counted.
// A visit with no call stamped with a start and a later end is not counted either.
func rowMedians(runs []GatherRun) map[string]time.Duration {
	lengths := map[string][]time.Duration{}
	for _, run := range runs {
		visits := rowVisits(run.History)
		if n := len(visits); n > 0 && run.Running && visits[n-1].row == currentRow(run) {
			visits = visits[:n-1]
		}
		for _, visit := range visits {
			if visit.length == 0 {
				continue
			}
			lengths[visit.row] = append(lengths[visit.row], visit.length)
		}
	}
	medians := make(map[string]time.Duration, len(lengths))
	for row, values := range lengths {
		slices.Sort(values)
		middle := len(values) / 2
		if len(values)%2 == 1 {
			medians[row] = values[middle]
		} else {
			medians[row] = (values[middle-1] + values[middle]) / 2
		}
	}
	return medians
}

// rowVisit is one stay of a run at a row: a run of consecutive history entries of one producer.
// Its start is the first entry's call start and its end the last entry's latest verdict, each zero when not stamped.
// Its length sums the span of each entry's first call, so no time between two calls is part of it.
type rowVisit struct {
	row        string
	start, end time.Time
	length     time.Duration
}

// rowVisits groups history into the run's visits to its rows, oldest first.
func rowVisits(history []shedengine.HistoryEntry) []rowVisit {
	var visits []rowVisit
	for _, entry := range history {
		start, end := parseStamp(entry.StartedAt), parseStamp(entry.At)
		var span time.Duration
		if !start.IsZero() && end.After(start) {
			span = end.Sub(start)
		}
		// A folded entry stands for calls with idle time between them, so only its first call is timed above.
		if entry.LastAt != "" {
			end = parseStamp(entry.LastAt)
		}
		if n := len(visits); n > 0 && visits[n-1].row == entry.Producer {
			visits[n-1].end = end
			visits[n-1].length += span
			continue
		}
		visits = append(visits, rowVisit{row: entry.Producer, start: start, end: end, length: span})
	}
	return visits
}

// parseStamp returns the RFC 3339 time text holds, zero when it holds none.
func parseStamp(text string) time.Time {
	stamp, err := time.Parse(time.RFC3339, text)
	if err != nil {
		return time.Time{}
	}
	return stamp
}
