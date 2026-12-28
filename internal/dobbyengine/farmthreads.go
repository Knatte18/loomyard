// farmthreads.go implements the prime dobby's watch of how many threads each farm lets gate runs use.
// It tells the operator once per change of a farm's count, a fall and a rise alike, and calls no count wrong.

package dobbyengine

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
)

const (
	// farmThreadInterval is the shortest time the dobby lets pass between two reads of the farms' gate runs.
	farmThreadInterval = time.Minute
	// farmRunSlack is how far before the last read a read begins,
	// so a run whose record was being written at that read is read by the next.
	farmRunSlack = time.Minute
)

// FarmThreadDeps are the seams of the watch of the farms' threads.
type FarmThreadDeps struct {
	// RunLogDir is the directory of the gate run records the counts are read from; empty watches nothing.
	RunLogDir string
}

// FarmThreadsState is the memory of the farms' threads, which a restarted dobby reads.
type FarmThreadsState struct {
	// ReadTo is when the runs were last read with no message left unsent.
	ReadTo time.Time `json:"read_to,omitzero"`
	// Farms maps each farm's name to the threads the operator knows it by: those first read, or last told.
	Farms map[string]FarmThreads `json:"farms,omitempty"`
}

// FarmThreads is a farm's thread count as one of its runs named it.
type FarmThreads struct {
	Threads int `json:"threads"`
	// Start is when the newest run that named the count started.
	Start time.Time `json:"start"`
}

// watchFarmThreads tells the operator of each farm whose newest gate run names another thread count than those before.
// It reads at most once a minute, and only on a dobby told Deps.FarmThreads.RunLogDir.
// The first count read of a farm is told to no one.
// A message that could not be sent is tried again at the next read.
func (d *daemon) watchFarmThreads(ctx context.Context, now time.Time) error {
	watch := d.deps.FarmThreads
	if watch.RunLogDir == "" || (!d.lastFarmThreadRead.IsZero() && now.Sub(d.lastFarmThreadRead) < farmThreadInterval) {
		return nil
	}
	d.lastFarmThreadRead = now
	current, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		return err
	}
	next := FarmThreadsState{ReadTo: now, Farms: map[string]FarmThreads{}}
	maps.Copy(next.Farms, current.FarmThreads.Farms)
	since := current.FarmThreads.ReadTo
	if !since.IsZero() {
		since = since.Add(-farmRunSlack)
	}
	records, err := gateslot.ReadRunRecordsSince(watch.RunLogDir, since)
	if err != nil {
		return err
	}
	newest := newestFarmRuns(records)
	for _, farm := range slices.Sorted(maps.Keys(newest)) {
		run := newest[farm]
		before, known := next.Farms[farm]
		if known && !run.Start.After(before.Start) {
			continue
		}
		if known && run.FarmCPUs.Allowed != before.Threads && !d.tellFarmThreads(ctx, now, run, before.Threads) {
			next.ReadTo = current.FarmThreads.ReadTo
			continue
		}
		next.Farms[farm] = FarmThreads{Threads: run.FarmCPUs.Allowed, Start: run.Start}
	}
	return UpdateState(d.geom.StatePath, func(s *State) error {
		s.FarmThreads = next
		return nil
	})
}

// newestFarmRuns returns, by the farm's name, the run of each farm in records that started last.
// A record that names no farm or no thread count is left out.
func newestFarmRuns(records []gateslot.RunRecord) map[string]gateslot.RunRecord {
	newest := map[string]gateslot.RunRecord{}
	for _, run := range records {
		if run.Host == "" || run.FarmCPUs.Allowed <= 0 {
			continue
		}
		if kept, ok := newest[run.Host]; !ok || run.Start.After(kept.Start) {
			newest[run.Host] = run
		}
	}
	return newest
}

// tellFarmThreads tells the operator that the farm of run went from before threads to the run's.
// The line goes to Slack while the operator is away and Slack reaches them, else to the orch, which says it in its pane.
// It reports whether the line went out.
func (d *daemon) tellFarmThreads(ctx context.Context, now time.Time, run gateslot.RunRecord, before int) bool {
	line := fmt.Sprintf("[farm threads] the farm %s now lets gate runs use %d threads; the runs before had %d", run.Host, run.FarmCPUs.Allowed, before)
	told := "the orch"
	if d.operatorOnSlack() {
		told = "Slack"
		if err := d.deps.WaitReminders.Post(ctx, line); err != nil {
			logger.Warn("dobbyengine: a farm's changed threads were not posted to Slack; the next read tries again", "farm", run.Host, "error", err)
			return false
		}
	} else if !d.post(ctx, line+"; way forward: tell the operator so in your pane, with both numbers, and do nothing else about it") {
		return false
	}
	d.logLine(now, line+"; told "+told)
	return true
}

// operatorOnSlack reports whether the operator is away and a post to Slack reaches them.
// What does not read counts as no.
func (d *daemon) operatorOnSlack() bool {
	away, err := d.deps.WaitReminders.Away()
	if err != nil {
		logger.Warn("dobbyengine: whether the operator is away is unreadable; the orch is told instead of Slack", "error", err)
		return false
	}
	if !away {
		return false
	}
	reach, err := d.deps.KnockOff.Reach()
	if err != nil {
		logger.Warn("dobbyengine: the Slack reach is unreadable; the orch is told instead of Slack", "error", err)
		return false
	}
	return reach.ButtonOn && reach.Operator
}
