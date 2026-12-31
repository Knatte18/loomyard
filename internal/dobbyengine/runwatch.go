// runwatch.go implements the run watch.
// It owes the nearest live orch one mail line for each change of a driven run that the run's beam.run_watch asks for.

package dobbyengine

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/runfsm"
)

// runWatchPrefix is the literal every watch line begins with, so the orch can tell it from operator input.
const runWatchPrefix = "[run watch]"

const (
	// watchLineMaxAge is the awake time a line stays owed before it is dropped.
	watchLineMaxAge = time.Hour
	// watchPostMaxAttempts is how many failed posts a line gets before it is dropped.
	watchPostMaxAttempts = 3
)

// RunWatchDeps is the seams of the run watch.
// A nil Level or a nil Post sends no watch line and keeps no memory.
type RunWatchDeps struct {
	// Level reads the beam.run_watch of the run slug: stops, rows or off.
	Level func(slug string) (string, error)
	// Post carries one line about the run slug for the nearest live orch, tagged with the run and with no topic.
	// posted is false with a nil error while no orch strand is recorded.
	Post func(ctx context.Context, slug, line string) (posted bool, err error)
	// ArbiterHolds reports whether the arbiter of the run slug holds its child's halted stop at now,
	// so the stop is the arbiter's to settle and the orch hears nothing of it yet.
	// A nil ArbiterHolds holds no stop.
	ArbiterHolds func(slug string, now time.Time) (bool, error)
}

// WatchReading is what the run watch reads of one run at one tick.
// It is comparable.
type WatchReading struct {
	// Run is the run's state derived from its tracked records.
	Run string `json:"run,omitempty"`
	// BattenState, BattenRow and BattenError are batten's status state, current producer and reason.
	BattenState string `json:"batten_state,omitempty"`
	BattenRow   string `json:"batten_row,omitempty"`
	BattenError string `json:"batten_error,omitempty"`
	// ChildRead reports whether the child's status was ever read, which the child fields below then describe.
	ChildRead  bool   `json:"child_read,omitempty"`
	ChildState string `json:"child_state,omitempty"`
	ChildRow   string `json:"child_row,omitempty"`
	ChildError string `json:"child_error,omitempty"`
	// ChildPause is who asked for the pause the child stands at.
	ChildPause PauseOrigin `json:"child_pause,omitempty"`
	// AskedPause reports that the run is held by nothing but pauses a trial or the receiving orch asked for.
	AskedPause bool `json:"asked_pause,omitempty"`
	// WaitDied reports that a driver died while it waited out a network failure.
	WaitDied bool `json:"wait_died,omitempty"`
	// ChildEpisode is the child's history length plus its newest entry's folded repeats.
	ChildEpisode int `json:"child_episode,omitempty"`
	// PairDir is the task worktree's directory, which a reason's paths are rendered relative to.
	PairDir string `json:"pair_dir,omitempty"`
	// Episode tells two stops at the same place apart:
	// the history length plus the newest entry's folded repeats, of batten while it is not running, else of the child.
	Episode int `json:"episode,omitempty"`
	// Since is when the newer of batten's and the child's status was written.
	Since time.Time `json:"since,omitzero"`
}

// compared returns the reading without the parts that make no change of their own:
// its time, its reason texts, who asked for the child's pause and the pair directory.
// The child's episode is left out too, since Episode carries it while it counts.
func (r WatchReading) compared() WatchReading {
	r.Since, r.BattenError, r.ChildError, r.PairDir, r.ChildEpisode = time.Time{}, "", "", "", 0
	r.ChildPause = PauseNone
	return r
}

// OwedWatchLine is one watch line still to post.
type OwedWatchLine struct {
	Line   string    `json:"line"`
	OwedAt time.Time `json:"owed_at"`
	// Attempts counts the failed posts, and NextTry is the earliest time of the next.
	Attempts int       `json:"attempts,omitempty"`
	NextTry  time.Time `json:"next_try,omitzero"`
	// Before is the reading the run's memory held before the one this line was owed for, nil when it held none.
	Before *WatchReading `json:"before,omitempty"`
}

// RunWatchState is dobby's memory of one run for the run watch.
type RunWatchState struct {
	// Level is the last beam.run_watch read for the run, empty while none was read.
	Level string `json:"level,omitempty"`
	// Last is the last reading the watch handled, nil while there is none.
	Last *WatchReading `json:"last,omitempty"`
	// Owed is the lines still to post, oldest first.
	Owed []OwedWatchLine `json:"owed,omitempty"`
	// GateHolds is the gate holds of the run already noticed.
	GateHolds []string `json:"gate_holds,omitempty"`
	// StatusSeen and ChildSeen are batten's and the child's listed status times at the last child read the watch took.
	// A child written after its listing is not taken.
	StatusSeen time.Time `json:"status_seen,omitzero"`
	ChildSeen  time.Time `json:"child_seen,omitzero"`
	// ArbiterHeld reports that the arbiter held the run's stop at the last reading.
	ArbiterHeld bool `json:"arbiter_held,omitempty"`
}

// runWatch reads every listed run, owes the watch lines its changes call for, and posts the owed ones.
// A run no longer listed keeps its memory while it owes a line or batten still has its status.
// A state record that cannot be read or written is one Warn and sets watchRecordFailed.
func (d *daemon) runWatch(ctx context.Context, now time.Time) {
	d.watchRecordFailed = false
	if d.deps.RunWatch.Level == nil || d.deps.RunWatch.Post == nil {
		return
	}
	record, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		d.failWatchRecord(err)
		return
	}
	watches := maps.Clone(record.Watches)
	if watches == nil {
		watches = map[string]RunWatchState{}
	}
	listed := make(map[string]bool, len(d.listedRuns))
	for _, run := range d.listedRuns {
		listed[run.Slug] = true
		watches[run.Slug] = d.watchRun(now, run, watches[run.Slug])
	}
	for slug, watch := range watches {
		if listed[slug] {
			continue
		}
		if len(watch.Owed) > 0 || d.deps.StatusExists == nil {
			continue
		}
		if exists, err := d.deps.StatusExists(slug); err == nil && !exists {
			delete(watches, slug)
		}
	}
	if !d.recordWatches(watches) {
		return
	}
	if d.postWatchLines(ctx, now, watches, record.Sleeps) {
		d.recordWatches(watches)
	}
}

// failWatchRecord logs a state record the watch could not use and marks the tick.
func (d *daemon) failWatchRecord(err error) {
	d.watchRecordFailed = true
	logger.Warn("dobbyengine: the run watch could not use the state record; the next tick tries again", "worktree", d.geom.WorktreeName, "error", err)
}

// recordWatches writes watches as the record's run watch memory and reports whether it did.
func (d *daemon) recordWatches(watches map[string]RunWatchState) bool {
	err := UpdateState(d.geom.StatePath, func(s *State) error {
		s.Watches = watches
		return nil
	})
	if err != nil {
		d.failWatchRecord(err)
		return false
	}
	return true
}

// watchLevel returns the watch level of run, which is last while no newer one reads.
func (d *daemon) watchLevel(run RunView, last string) string {
	// Past Land the task's worktree, where its own setting lives, is torn down, so a read would answer a parent's.
	if run.PastLand && last != "" {
		return last
	}
	level, err := d.deps.RunWatch.Level(run.Slug)
	if err != nil {
		d.watchLevelReads.Fail(run.Slug, "dobbyengine: the run's "+keyName(RunWatchKey)+" does not read; it keeps its last level", "slug", run.Slug, "error", err)
		return last
	}
	d.watchLevelReads.Recover(run.Slug, "dobbyengine: the run's "+keyName(RunWatchKey)+" reads again", "slug", run.Slug)
	return level
}

// watchRun returns run's memory after this tick's reading, with the line it owes, if any.
// A pause a trial or the receiving orch asked for owes none, and its line goes to the log alone.
func (d *daemon) watchRun(now time.Time, run RunView, watch RunWatchState) RunWatchState {
	watch.Level = d.watchLevel(run, watch.Level)
	// A waiting run has not stopped, and a stop its live driver holds is the driver's to settle:
	// its last reading stays, and it owes nothing.
	if watch.Level == "" || run.Waiting || driverSettles(run) {
		return watch
	}
	unread := watch
	reading, childCurrent, ok := d.readWatchedRun(now, run, &watch)
	if !ok {
		return watch
	}
	heldBefore := watch.ArbiterHeld
	watch.ArbiterHeld = false
	reading.WaitDied = run.WaitDied
	reading.AskedPause = pausedAsAsked(run, reading)
	last := watch.Last
	watch.Last = &reading
	if last != nil && reading.compared() == last.compared() {
		return watch
	}
	// beam.land_notice is the one setting for landing mail, so the watch tells no landing at any level.
	if reading.Run == string(runfsm.Landed) {
		return watch
	}
	if watch.Level == RunWatchOff {
		if reading.AskedPause {
			d.logUnsentPause(now, run.Slug, reading)
		}
		return watch
	}
	if watch.Level == RunWatchStops && (!watchStop(reading, childCurrent) || last != nil && sameWatchStop(reading, *last)) {
		return watch
	}
	if reading.AskedPause {
		d.logUnsentPause(now, run.Slug, reading)
		return watch
	}
	// A held stop keeps no reading, so the tick after the hold ends reads it again and tells it.
	// A resume of the run leaves no stop to tell.
	if d.arbiterHoldsStop(now, run.Slug, reading) {
		unread.ArbiterHeld = true
		return unread
	}
	// A run the arbiter has just let go can read as paused for a moment before it goes on.
	if heldBefore && runfsm.State(reading.Run) == runfsm.Paused && !reading.WaitDied {
		unread.ArbiterHeld = false
		return unread
	}
	told := reading
	if reading.WaitDied {
		// Only the line carries this reason: the remembered reading keeps the child's own.
		told.ChildError = fmt.Sprintf("the driver died waiting at %s on a %s failure", run.WaitProducer, run.WaitClass)
	}
	watch.Owed = append(slices.Clone(watch.Owed), OwedWatchLine{Line: watchLine(run.Slug, told), OwedAt: now, Before: last})
	return watch
}

// sameWatchStop reports whether the two readings show one stop.
func sameWatchStop(a, b WatchReading) bool {
	return a.Run == b.Run && a.BattenState == b.BattenState && a.ChildState == b.ChildState &&
		a.ChildRead == b.ChildRead && a.Episode == b.Episode && a.WaitDied == b.WaitDied && a.AskedPause == b.AskedPause
}

// logUnsentPause logs the watch line of a pause a trial or the receiving orch asked for, which is sent to no one.
func (d *daemon) logUnsentPause(now time.Time, slug string, reading WatchReading) {
	d.logLine(now, "run watch "+slug+": "+watchLine(slug, reading)+"; not sent, since a trial or the receiving orch asked for the pause")
}

// readWatchedRun returns the reading of run.
// The child part is read anew only when watch has no reading yet or a status file was written since the last child read;
// otherwise, and when the child yields no status, it is that of the last reading.
// ok is false for a child written after the run was listed, since the listed state is older than it.
// watch is then left as it was.
// Every other child read that succeeds records the status times in watch.
// childCurrent reports that the child part was read this tick,
// or that the listed child status is there and unchanged since the last read taken.
func (d *daemon) readWatchedRun(now time.Time, run RunView, watch *RunWatchState) (reading WatchReading, childCurrent, ok bool) {
	reading = WatchReading{Run: string(run.Run), BattenState: run.State, BattenRow: run.Producer, BattenError: run.Error}
	if last := watch.Last; last != nil {
		reading.ChildRead, reading.ChildState, reading.ChildRow, reading.ChildError = last.ChildRead, last.ChildState, last.ChildRow, last.ChildError
		reading.ChildPause, reading.ChildEpisode, reading.PairDir = last.ChildPause, last.ChildEpisode, last.PairDir
	}
	childModified := run.ChildStatusModified
	written := watch.Last == nil || !run.StatusModified.Equal(watch.StatusSeen) || !run.ChildStatusModified.Equal(watch.ChildSeen)
	// With no listed child status the state may derive from a record elsewhere, which the kept child part does not show.
	childCurrent = !written && !run.ChildStatusModified.IsZero()
	if read := d.deps.RunNotices.ReadChild; read != nil && written {
		key := run.Slug + "|watch-child"
		child, found, err := read(run.Slug)
		if err != nil {
			d.noticeFailures.Fail(key, "dobbyengine: the child is unreadable; the run watch keeps its last child reading", "slug", run.Slug, "error", err)
		} else {
			d.noticeFailures.Recover(key, "dobbyengine: the child reads again for the run watch", "slug", run.Slug)
			if child.PairDir != "" {
				reading.PairDir = child.PairDir
			}
			// Pairing a newer child with the older listed state would tell one stop twice.
			if found && !child.Modified.Equal(run.ChildStatusModified) {
				return WatchReading{}, false, false
			}
			watch.StatusSeen, watch.ChildSeen = run.StatusModified, run.ChildStatusModified
			if found {
				childCurrent = true
				reading.ChildRead, reading.ChildState, reading.ChildRow, reading.ChildError = true, child.State, child.CurrentProducer, child.Error
				reading.ChildPause, reading.ChildEpisode = child.Pause, child.HistoryLen+child.LastRepeats
			}
		}
	}
	switch {
	case run.State != runStateRunning:
		reading.Episode = run.HistoryLen + run.LastRepeats
	case reading.ChildRead:
		reading.Episode = reading.ChildEpisode
	}
	reading.Since = run.StatusModified
	if childModified.After(reading.Since) {
		reading.Since = childModified
	}
	if reading.Since.IsZero() {
		reading.Since = now
	}
	return reading, childCurrent, true
}

// arbiterHoldsStop reports whether the arbiter of the run slug holds the child's stop that reading shows at now.
// Only a stop the child's halt alone makes is asked about:
// batten still runs, the run is neither paused, cancelling nor cancelled, and no waiting driver died.
// The child halted when its own part says so or the derived state is halted, which may be newer than a kept part.
// A hold that does not read holds nothing, and the failure is only logged.
func (d *daemon) arbiterHoldsStop(now time.Time, slug string, reading WatchReading) bool {
	childHalted := runfsm.State(reading.Run) == runfsm.Halted ||
		reading.ChildRead && reading.ChildState != childStateRunning && reading.ChildState != childStateDone
	if d.deps.RunWatch.ArbiterHolds == nil || !childHalted || reading.WaitDied || reading.BattenState != runStateRunning {
		return false
	}
	switch runfsm.State(reading.Run) {
	case runfsm.Paused, runfsm.Cancelling, runfsm.Cancelled:
		return false
	}
	key := slug + "|watch-arbiter"
	held, err := d.deps.RunWatch.ArbiterHolds(slug, now)
	if err != nil {
		d.noticeFailures.Fail(key, "dobbyengine: the arbiter's hold of the stop does not read; the run watch tells the stop", "slug", slug, "error", err)
		return false
	}
	d.noticeFailures.Recover(key, "dobbyengine: the arbiter's hold of the stop reads again for the run watch", "slug", slug)
	return held
}

// driverSettles reports whether run's batten driver holds the run at a stop of batten's own.
// Such a stop needs the orch only once the driver lets go of the run.
// A stop under a pause or a cancel is never the driver's alone.
func driverSettles(run RunView) bool {
	return run.DriverLockHeld && run.State != runStateRunning && !run.Covered && !run.CancelMarker
}

// watchStop reports whether reading shows a run that stopped.
// A run has stopped when its derived state is paused, cancelling or cancelled.
// It has also stopped when batten's state is not running, or when its child's state is neither running nor done.
// A driver that died while it waited is a stop too.
// A finished child is no stop, since its run goes on to land.
// childCurrent says that the child part is current.
// A derived state of halted is then no stop of its own, since it derives from the child's state and that part tells it:
// a child that resumes while it is read shows running under the halted state.
// Over a child part that is not current, or none, halted is a stop.
func watchStop(reading WatchReading, childCurrent bool) bool {
	if reading.WaitDied {
		return true
	}
	switch runfsm.State(reading.Run) {
	case runfsm.Paused, runfsm.Cancelling, runfsm.Cancelled:
		return true
	case runfsm.Halted:
		if !childCurrent || !reading.ChildRead {
			return true
		}
	}
	childStopped := reading.ChildRead && reading.ChildState != childStateRunning && reading.ChildState != childStateDone
	return reading.BattenState != runStateRunning || childStopped
}

// watchLine renders the watch line of the run slug:
// its derived state, batten's and the child's state and row, the child's reason or else batten's, and since when.
// Every path under the pair directory is rendered relative to it, and the reason is cut to one line.
func watchLine(slug string, reading WatchReading) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s: %s; batten %s at %s", runWatchPrefix, slug, reading.Run, reading.BattenState, reading.BattenRow)
	if reading.ChildRead {
		fmt.Fprintf(&b, "; child %s at %s", reading.ChildState, reading.ChildRow)
	} else {
		b.WriteString("; child none")
	}
	reason := reading.ChildError
	if reason == "" {
		reason = reading.BattenError
	}
	if reason != "" {
		fmt.Fprintf(&b, "; %s", oneLineCut(pairRelative(reason, reading.PairDir), runNoticeErrorMax))
	}
	fmt.Fprintf(&b, "; since %s", reading.Since.UTC().Format(time.RFC3339))
	return b.String()
}

// RunWatchHalt reports whether line is a run-watch line telling a run in the halted state.
func RunWatchHalt(line string) bool {
	rest, found := strings.CutPrefix(line, runWatchPrefix+" ")
	if !found {
		return false
	}
	_, rest, found = strings.Cut(rest, ": ")
	if !found {
		return false
	}
	state, _, _ := strings.Cut(rest, ";")
	return runfsm.State(state) == runfsm.Halted
}

// postWatchLines posts the owed lines of watches, by sorted slug and oldest first.
// It reports whether any memory changed.
// A run's posting ends at the first line that does not go.
// A line owed for its maximum age in awake time, or whose post failed the maximum number of times,
// is dropped with a Warn.
// A run's newest line dropped either way restores the reading before it, so a later tick owes a standing stop again.
func (d *daemon) postWatchLines(ctx context.Context, now time.Time, watches map[string]RunWatchState, sleeps []pauserecord.Interval) bool {
	changed := false
	for _, slug := range slices.Sorted(maps.Keys(watches)) {
		watch := watches[slug]
		owed := slices.Clone(watch.Owed)
		dropOldest := func() {
			// Kept as the last reading, a dropped stop would compare equal to every later reading of it.
			// The cleared status times have the child read again, since the restored child part predates the stop.
			if len(owed) == 1 {
				watch.Last, watch.StatusSeen, watch.ChildSeen = owed[0].Before, time.Time{}, time.Time{}
			}
			owed, changed = owed[1:], true
		}
		for len(owed) > 0 && !owed[0].NextTry.After(now) {
			line := owed[0]
			if pauserecord.AwakeSince(line.OwedAt, now, sleeps) >= watchLineMaxAge {
				logger.Warn("dobbyengine: a watch line owed too long is dropped", "slug", slug, "line", line.Line)
				dropOldest()
				continue
			}
			posted, err := d.deps.RunWatch.Post(ctx, slug, line.Line)
			if err != nil {
				owed[0].Attempts++
				owed[0].NextTry = now.Add(d.probe)
				changed = true
				d.watchPosts.Fail(slug, "dobbyengine: a watch line did not go out", "slug", slug, "error", err)
				if owed[0].Attempts >= watchPostMaxAttempts {
					logger.Warn("dobbyengine: a watch line is dropped after its failed posts", "slug", slug, "line", line.Line, "attempts", owed[0].Attempts)
					dropOldest()
				}
				break
			}
			if !posted {
				break
			}
			d.watchPosts.Recover(slug, "dobbyengine: the watch lines go out again", "slug", slug)
			d.logLine(now, "run watch "+slug+": "+line.Line)
			owed, changed = owed[1:], true
		}
		watch.Owed = owed
		watches[slug] = watch
	}
	return changed
}
