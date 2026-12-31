// runwatch_test.go pins the run watch over a fake level, child reading and post:
// which changes owe a line, what the line says, what the memory keeps and how owed lines are delivered.

package dobbyengine

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// watchWritten is when batten's status of the watched run was written.
var watchWritten = time.Date(2026, 10, 25, 11, 0, 0, 0, time.UTC)

// landedView makes batten done, with its run landed.
func landedView(run *RunView) {
	run.State, run.Run, run.Producer, run.PastLand, run.Landed = runStateDone, runfsm.Landed, "Done", true, true
}

// landingView makes batten's run landing at the Land row.
func landingView(run *RunView) {
	run.Run, run.Producer, run.PastLand = runfsm.Landing, "Land", true
}

// teardownBlocked makes batten blocked at a refused Worktree-Teardown.
func teardownBlocked(run *RunView) {
	run.State, run.Producer, run.Error = "blocked", "Worktree-Teardown", "the teardown refused"
}

func TestRunWatch(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		head    = "[run watch] task: running; batten running at Run-Shed; child "
		blocked = head + "blocked at Plan-Write"
		// teardownRefused is the stop of a failed Worktree-Teardown past the Land row.
		teardownRefused = "[run watch] task: landing; batten blocked at Worktree-Teardown; child running at Plan-Write; the teardown refused"
	)

	tests := []struct {
		name string
		act  func(t *testing.T, w *watchFake)
		// want is every line posted, in order, each without its closing since clause unless exact is set.
		want  []string
		exact bool
	}{
		{
			name: "AChildBlockedAtARowPostsItsLineOnce",
			act: func(t *testing.T, w *watchFake) {
				logged := w.h.recordLog()
				w.tick()
				w.writeChild("blocked", "Plan-Write", func(c *ChildReading) { c.Error = "needs a decision" })
				w.tick()
				w.tick()
				want := "run watch task: " + blocked + "; needs a decision; since 2026-10-25T11:00:02Z"
				if !slices.Contains(*logged, want) {
					t.Errorf("log lines = %q; want %q among them", *logged, want)
				}
			},
			want:  []string{blocked + "; needs a decision; since 2026-10-25T11:00:02Z"},
			exact: true,
		},
		{
			name: "AStopTheArbiterHoldsIsToldOnlyOnceTheHoldEnds",
			act: func(t *testing.T, w *watchFake) {
				w.tick()
				w.arbiterHolds = true
				w.writeChild("awaiting", "Code-Bouncer")
				w.tick()
				w.tick()
				if len(w.lines) != 0 {
					t.Errorf("lines while the arbiter holds the stop = %q; want none", w.lines)
				}
				w.arbiterHolds = false
				w.tick()
			},
			want: []string{head + "awaiting at Code-Bouncer"},
		},
		{
			name: "AStopTheArbiterSettlesIsNeverTold",
			act: func(_ *testing.T, w *watchFake) {
				w.tick()
				w.arbiterHolds = true
				w.writeChild("awaiting", "Code-Bouncer")
				w.tick()
				w.writeChild("running", "Code-Fixer")
				w.tick()
			},
		},
		{
			name: "AHeldStopThatReadsPausedNextIsToldOnlyOnceItStillDoes",
			act: func(t *testing.T, w *watchFake) {
				paused := func(run *RunView) { run.Run = runfsm.Paused }
				w.tick()
				w.arbiterHolds = true
				w.writeChild("awaiting", "Code-Bouncer")
				w.tick()
				w.arbiterHolds = false
				w.writeChild("paused", "Code-Bouncer")
				w.tick(paused)
				if len(w.lines) != 0 {
					t.Errorf("lines at the first paused reading after the hold = %q; want none", w.lines)
				}
				w.tick(paused)
				w.tick(paused)
			},
			want: []string{"[run watch] task: paused; batten running at Run-Shed; child paused at Code-Bouncer"},
		},
		{
			name: "AHeldStopWhoseChildDoesNotReadIsNotTold",
			act: func(_ *testing.T, w *watchFake) {
				w.tick()
				w.arbiterHolds, w.childErr = true, errors.New("unreadable")
				w.writeChild("awaiting", "Code-Bouncer")
				w.tick(func(r *RunView) { r.Run = runfsm.Halted })
			},
		},
		{
			name: "AHeldChildStopOfAPausedRunIsToldAtOnce",
			act: func(_ *testing.T, w *watchFake) {
				w.arbiterHolds = true
				w.writeChild("awaiting", "Code-Bouncer")
				w.tick(func(run *RunView) { run.Run = runfsm.Paused })
			},
			want: []string{"[run watch] task: paused; batten running at Run-Shed; child awaiting at Code-Bouncer"},
		},
		{
			name: "AHeldChildStopOfAStoppedBattenIsToldAtOnce",
			act: func(_ *testing.T, w *watchFake) {
				w.arbiterHolds = true
				w.writeChild("awaiting", "Code-Bouncer")
				w.tick(func(run *RunView) { run.State = "failed" })
			},
			want: []string{"[run watch] task: running; batten failed at Run-Shed; child awaiting at Code-Bouncer"},
		},
		{
			name: "AnArbiterHoldThatDoesNotReadHoldsNothing",
			act: func(_ *testing.T, w *watchFake) {
				w.arbiterHolds, w.arbiterErr = true, errors.New("unreadable")
				w.writeChild("awaiting", "Code-Bouncer")
				w.tick()
			},
			want: []string{head + "awaiting at Code-Bouncer"},
		},
		{
			name: "AFoldedRepeatOfABlockAtTheSameRowPostsASecondLine",
			act: func(_ *testing.T, w *watchFake) {
				w.writeChild("blocked", "Plan-Write", func(c *ChildReading) { c.HistoryLen = 3 })
				w.tick()
				w.writeChild("blocked", "Plan-Write", func(c *ChildReading) { c.HistoryLen, c.LastRepeats = 3, 1 })
				w.tick()
			},
			want: []string{blocked, blocked},
		},
		{
			name: "AChildChangedWithNoStatusWriteIsNotRead",
			act: func(t *testing.T, w *watchFake) {
				w.tick()
				reads := w.childReads
				w.child.State = "blocked"
				w.tick()
				if w.childReads != reads {
					t.Errorf("ReadChild calls = %d; want %d, none without a status write", w.childReads, reads)
				}
				w.child.State = "running"
				w.tick(func(r *RunView) { r.StatusModified = watchWritten.Add(time.Minute) })
				if w.childReads != reads+1 {
					t.Errorf("ReadChild calls = %d; want %d after batten's status write", w.childReads, reads+1)
				}
			},
		},
		{
			name: "AChildBlockedAgainWithALongerHistoryPostsASecondLine",
			act: func(_ *testing.T, w *watchFake) {
				w.writeChild("blocked", "Plan-Write", func(c *ChildReading) { c.HistoryLen = 3 })
				w.tick()
				w.writeChild("blocked", "Plan-Write", func(c *ChildReading) { c.HistoryLen = 4 })
				w.tick()
			},
			want: []string{blocked, blocked},
		},
		{
			name: "BattenBlockedAgainAtTheSameRowPostsASecondLine",
			act: func(_ *testing.T, w *watchFake) {
				w.tick(func(r *RunView) { r.State, r.HistoryLen = "blocked", 1 })
				w.tick(func(r *RunView) { r.State, r.HistoryLen = "blocked", 2 })
				w.tick(func(r *RunView) { r.State, r.HistoryLen, r.LastRepeats = "blocked", 2, 1 })
			},
			want: []string{
				"[run watch] task: running; batten blocked at Run-Shed; child running at Plan-Write",
				"[run watch] task: running; batten blocked at Run-Shed; child running at Plan-Write",
				"[run watch] task: running; batten blocked at Run-Shed; child running at Plan-Write",
			},
		},
		{
			name: "ARewriteOfOnlyTheTimeAndReasonOwesNoLineUnderRows",
			act: func(_ *testing.T, w *watchFake) {
				w.level = RunWatchRows
				w.tick()
				w.writeChild("running", "Plan-Write", func(c *ChildReading) { c.Error = "a new reason" })
				w.tick()
			},
			want: []string{head + "running at Plan-Write"},
		},
		{
			name: "AChildWrittenAfterTheListingWaitsForTheNextTick",
			act: func(t *testing.T, w *watchFake) {
				w.tick()
				// The listing sees a write the watch has not read,
				// and the child is written again after it.
				w.writeChild("running", "Plan-Write")
				listed := w.childWritten
				w.writeChild("blocked", "Plan-Write")
				w.tick(func(r *RunView) { r.ChildStatusModified = listed })
				if len(w.lines) != 0 {
					t.Errorf("lines over the older listing = %q; want none", w.lines)
				}
				w.tick(func(r *RunView) { r.Run = runfsm.Halted })
			},
			want: []string{"[run watch] task: halted; batten running at Run-Shed; child blocked at Plan-Write"},
		},
		{
			name: "AFirstReadingOverAnOlderListingKeepsNone",
			act: func(t *testing.T, w *watchFake) {
				listed := w.childWritten
				w.writeChild("blocked", "Plan-Write")
				w.tick(func(r *RunView) { r.Run, r.ChildStatusModified = runfsm.Halted, listed })
				if watch, _ := w.memory(); watch.Last != nil {
					t.Errorf("memory = %+v; want no reading", watch.Last)
				}
				w.tick(func(r *RunView) { r.Run = runfsm.Halted })
			},
			want: []string{"[run watch] task: halted; batten running at Run-Shed; child blocked at Plan-Write"},
		},
		{
			name: "AHaltedStateOverAChildThatResumedIsNoStop",
			act: func(_ *testing.T, w *watchFake) {
				w.tick()
				// The state was derived from the child's awaiting status, which its resume overwrote before the watch read it.
				w.writeChild("running", "Code-Bouncer")
				w.tick(func(r *RunView) { r.Run = runfsm.Halted })
			},
		},
		{
			name: "AHaltedStateWithNoChildStatusIsAStop",
			act: func(_ *testing.T, w *watchFake) {
				w.childMissing = true
				w.tick(func(r *RunView) { r.Run = runfsm.Halted })
			},
			want: []string{"[run watch] task: halted; batten running at Run-Shed; child none"},
		},
		{
			name: "AHaltedStateOverAChildKeptFromAGoneStatusIsAStop",
			act: func(_ *testing.T, w *watchFake) {
				w.tick()
				w.childMissing = true
				gone := func(r *RunView) { r.ChildStatusModified = time.Time{} }
				w.tick(gone)
				// The state now derives from a record elsewhere, while no status file here is written.
				w.tick(gone, func(r *RunView) { r.Run = runfsm.Halted })
			},
			want: []string{"[run watch] task: halted; batten running at Run-Shed; child running at Plan-Write"},
		},
		{
			name: "AFailedChildReadKeepsTheLastChildAndReadsAgainNextTick",
			act: func(t *testing.T, w *watchFake) {
				w.tick()
				w.writeChild("blocked", "Plan-Write")
				w.childErr = errors.New("unreadable")
				w.tick()
				if len(w.lines) != 0 {
					t.Errorf("lines after the failed read = %q; want none", w.lines)
				}
				reads := w.childReads
				w.childErr = nil
				w.tick()
				if w.childReads != reads+1 {
					t.Errorf("ReadChild calls = %d; want %d after the recovery", w.childReads, reads+1)
				}
			},
			want: []string{blocked},
		},
		{
			name: "AReasonIsRelativeToThePairAndOnOneLine",
			act: func(_ *testing.T, w *watchFake) {
				w.childMissing = true
				w.tick(func(r *RunView) { r.State, r.Error = "blocked", "no seed in /wt/task/_lym/seed.yaml" })
				w.childMissing = false
				w.writeChild("blocked", "Plan-Write", func(c *ChildReading) { c.Error = "stuck on /wt/task/_lym/x.md\nagain" })
				w.tick()
			},
			want: []string{
				"[run watch] task: running; batten blocked at Run-Shed; child none; no seed in _lym/seed.yaml",
				blocked + "; stuck on _lym/x.md again",
			},
		},
		{
			name: "LearningThePairDirectoryAloneOwesNoLine",
			act: func(_ *testing.T, w *watchFake) {
				w.level, w.childMissing, w.child.PairDir = RunWatchRows, true, ""
				w.tick()
				w.writeChild("running", "Plan-Write")
				w.tick()
			},
			want: []string{"[run watch] task: running; batten running at Run-Shed; child none"},
		},
		{
			name: "AChildDoneIsNoStopAndACancellingRunIsOne",
			act: func(_ *testing.T, w *watchFake) {
				w.tick()
				w.writeChild("done", "Land")
				w.tick()
				w.tick(func(r *RunView) { r.Run = runfsm.Cancelling })
			},
			want: []string{"[run watch] task: cancelling; batten running at Run-Shed; child done at Land"},
		},
		{
			name: "ANormalLandingPostsNoLine",
			act: func(_ *testing.T, w *watchFake) {
				w.tick()
				w.writeChild("done", "Finalize")
				w.tick(landingView)
				w.tick(landingView, func(r *RunView) { r.Producer = "Worktree-Teardown" })
				w.tick(landedView)
			},
		},
		{
			name: "ALandingUnderRowsPostsItsRowsButNoLandedLine",
			act: func(_ *testing.T, w *watchFake) {
				w.level = RunWatchRows
				w.tick()
				w.tick(landingView)
				w.tick(landedView)
			},
			want: []string{
				"[run watch] task: running; batten running at Run-Shed; child running at Plan-Write",
				"[run watch] task: landing; batten running at Land; child running at Plan-Write",
			},
		},
		{
			name: "APausedLandingPostsItsLine",
			act: func(_ *testing.T, w *watchFake) {
				w.writeChild("done", "Finalize")
				w.tick(landingView)
				// A pause intent leaves batten's state running, so only the derived state shows the pause.
				w.tick(landingView, func(r *RunView) { r.Run = runfsm.Paused })
			},
			want: []string{"[run watch] task: paused; batten running at Land; child done at Finalize"},
		},
		{
			name: "APauseATrialAskedForIsLoggedOnceAndNotPosted",
			act:  askedPauseIsLogged(RunWatchStops),
		},
		{
			name: "APauseATrialAskedForIsLoggedWithTheWatchOff",
			act:  askedPauseIsLogged(RunWatchOff),
		},
		{
			name: "APauseTheOrchAskedForPostsNoLineAndAHaltUnderItDoes",
			act: func(_ *testing.T, w *watchFake) {
				paused := func(r *RunView) { r.Run, r.Pause = runfsm.Paused, PauseAsked }
				w.tick(paused)
				w.writeChild("blocked", "Plan-Write")
				w.tick(paused)
			},
			want: []string{"[run watch] task: paused; batten running at Run-Shed; child blocked at Plan-Write"},
		},
		{
			name: "AnotherPauseBesideTheOneATrialAskedForPostsItsLine",
			act: func(_ *testing.T, w *watchFake) {
				w.writeChild("paused", "Finalize", func(c *ChildReading) { c.Pause = PauseAsked })
				w.tick(func(r *RunView) { r.Run = runfsm.Paused })
				w.tick(func(r *RunView) { r.Run, r.Pause = runfsm.Paused, PauseOther })
			},
			want: []string{"[run watch] task: paused; batten running at Run-Shed; child paused at Finalize"},
		},
		{
			name: "BattenBlockedAtLandOverADoneChildPostsItsLine",
			act: func(_ *testing.T, w *watchFake) {
				refused := func(r *RunView) { r.State, r.Producer, r.Error = "blocked", "Land", "the land refused" }
				w.writeChild("done", "Land")
				w.tick(refused)
				w.writeChild("blocked", "Land", func(c *ChildReading) { c.Error = "the child's own reason" })
				w.tick(refused)
			},
			want: []string{
				"[run watch] task: running; batten blocked at Land; child done at Land; the land refused",
				"[run watch] task: running; batten blocked at Land; child blocked at Land; the child's own reason",
			},
		},
		{
			name: "ARunWithNoChildStatusPostsNothingWhileRunning",
			act: func(_ *testing.T, w *watchFake) {
				w.childMissing = true
				w.tick()
				w.tick()
			},
		},
		{
			name: "StopsTellsOnlyTheStops",
			act:  watchRowMoves,
			want: []string{head + "blocked at Weave"},
		},
		{
			name: "RowsTellsEveryChange",
			act: func(t *testing.T, w *watchFake) {
				w.level = RunWatchRows
				watchRowMoves(t, w)
			},
			want: []string{
				head + "running at Plan-Write",
				head + "running at Weave",
				head + "blocked at Weave",
				head + "running at Weave",
				head + "done at Land",
				"[run watch] task: running; batten running at Land; child done at Land",
			},
		},
		{
			name: "OffTellsNothing",
			act: func(t *testing.T, w *watchFake) {
				w.level = RunWatchOff
				watchRowMoves(t, w)
			},
		},
		{
			name: "AChildGoingFromBlockedToFailedAndAPauseLiftingOverItEachPost",
			act: func(_ *testing.T, w *watchFake) {
				w.writeChild("blocked", "Plan-Write")
				w.tick()
				w.writeChild("failed", "Plan-Write")
				w.tick()
				w.tick(func(r *RunView) { r.State, r.Run = runStatePaused, runfsm.Paused })
				w.tick()
			},
			want: []string{
				blocked,
				head + "failed at Plan-Write",
				"[run watch] task: paused; batten paused at Run-Shed; child failed at Plan-Write",
				head + "failed at Plan-Write",
			},
		},
		{
			name: "ALevelThatNeverReadKeepsNoReadingAndTellsTheStandingStopOnceItReads",
			act: func(t *testing.T, w *watchFake) {
				w.levelErr = errors.New("unreadable")
				w.writeChild("blocked", "Plan-Write")
				w.tick()
				if watch, _ := w.memory(); watch.Last != nil || len(w.lines) != 0 {
					t.Errorf("memory = %+v, lines = %q; want no reading and no line", watch.Last, w.lines)
				}
				w.levelErr = nil
				w.tick()
			},
			want: []string{blocked},
		},
		{
			name: "AFailedLevelReadKeepsTheLastLevel",
			act: func(_ *testing.T, w *watchFake) {
				w.level = RunWatchRows
				w.tick()
				w.level, w.levelErr = "", errors.New("unreadable")
				w.writeChild("running", "Weave")
				w.tick()
			},
			want: []string{head + "running at Plan-Write", head + "running at Weave"},
		},
		{
			name: "AStandingAnchorChangeHoldsTheLine",
			act: func(t *testing.T, w *watchFake) {
				record := filepath.Join(t.TempDir(), "move")
				if err := os.WriteFile(record, nil, 0o644); err != nil {
					t.Fatal(err)
				}
				w.h.d.geom.MoveRecords = []string{record}
				w.writeChild("blocked", "Plan-Write")
				w.tick()
				if len(w.lines) != 0 {
					t.Errorf("lines under the anchor change = %q; want none", w.lines)
				}
				if err := os.Remove(record); err != nil {
					t.Fatal(err)
				}
				w.tick()
			},
			want: []string{blocked},
		},
		{
			name: "AnUnlistedRunWithNoStatusAndNothingOwedIsForgotten",
			act: func(t *testing.T, w *watchFake) {
				w.tick()
				w.tickUnlisted()
				if _, found := w.memory(); found {
					t.Errorf("memory of the gone run is kept; want it dropped")
				}
			},
		},
		{
			name: "AnUnlistedRunThatStillHasItsStatusIsRemembered",
			act: func(t *testing.T, w *watchFake) {
				w.tick()
				w.h.fake.statuses["task"] = true
				w.tickUnlisted()
				if _, found := w.memory(); !found {
					t.Errorf("memory of the run with a status is dropped; want it kept")
				}
			},
		},
		{
			name: "AnUnlistedRunWhoseStatusCheckFailsIsRemembered",
			act: func(t *testing.T, w *watchFake) {
				w.tick()
				w.h.d.deps.StatusExists = func(string) (bool, error) { return false, errors.New("unreadable") }
				w.tickUnlisted()
				if _, found := w.memory(); !found {
					t.Errorf("memory of the run whose status check failed is dropped; want it kept")
				}
			},
		},
		{
			name: "AnUnlistedRunOwingALineIsRemembered",
			act: func(t *testing.T, w *watchFake) {
				w.noOrch = true
				w.writeChild("blocked", "Plan-Write")
				w.tick()
				w.tickUnlisted()
				if _, found := w.memory(); !found {
					t.Errorf("memory of the run owing a line is dropped; want it kept")
				}
			},
		},
		{
			name: "ARestartedDobbyTellsNoReadingTwice",
			act: func(_ *testing.T, w *watchFake) {
				w.writeChild("blocked", "Plan-Write")
				w.tick()
				w.h.restartDobby()
				w.tick()
			},
			want: []string{blocked},
		},
		{
			name: "AWaitingRunOwesNoLineAndItsDriversDeathOwesOne",
			act: func(_ *testing.T, w *watchFake) {
				wait := func(r *RunView) { r.WaitProducer, r.WaitClass = "Finalize", "git-transport" }
				waiting := func(r *RunView) { r.Waiting = true }
				died := func(r *RunView) { r.WaitDied = true }
				w.tick()
				w.writeChild("failed", "Finalize")
				w.tick(wait, waiting)
				w.tick(wait, waiting)
				w.tick(wait, died)
				w.tick(wait, died)
			},
			want: []string{head + "failed at Finalize; the driver died waiting at Finalize on a git-transport failure"},
		},
		{
			name: "ABattenStopItsLiveDriverSettlesIsNeverTold",
			act: func(_ *testing.T, w *watchFake) {
				w.childMissing = true
				held := func(r *RunView) { r.DriverLockHeld = true }
				w.tick()
				w.tick(held, func(r *RunView) { r.State, r.Producer, r.Error = "failed", "Worktree-Create", "origin is unreachable" })
				w.tick(held, func(r *RunView) { r.State, r.Run, r.Producer = runStatePaused, runfsm.Paused, "Worktree-Create" })
				w.tick(held, func(r *RunView) { r.Producer = "Seed-Child" })
			},
		},
		{
			name: "ABattenStopIsToldOnceItsDriverLetsGoOrAPauseCoversIt",
			act: func(_ *testing.T, w *watchFake) {
				w.childMissing = true
				failed := func(r *RunView) { r.State, r.Producer, r.Error = "failed", "Worktree-Create", "origin is unreachable" }
				held := func(r *RunView) { r.DriverLockHeld = true }
				w.tick()
				w.tick(failed, held)
				w.tick(failed)
				w.tick(held, func(r *RunView) { r.State, r.Run, r.Covered = runStatePaused, runfsm.Paused, true })
			},
			want: []string{
				"[run watch] task: running; batten failed at Worktree-Create; child none; origin is unreachable",
				"[run watch] task: paused; batten paused at Run-Shed; child none",
			},
		},
		{
			name: "ACancelledRunPostsItsLine",
			act: func(_ *testing.T, w *watchFake) {
				w.tick()
				w.tick(func(r *RunView) { r.State, r.Run, r.PastLand = "cancelled", runfsm.Cancelled, true })
			},
			want: []string{"[run watch] task: cancelled; batten cancelled at Run-Shed; child running at Plan-Write"},
		},
		{
			name: "ALevelOffAheadOfLandIsKeptPastIt",
			act: func(_ *testing.T, w *watchFake) {
				w.level = RunWatchOff
				w.tick()
				w.level = RunWatchStops
				w.tick(landingView)
				w.h.restartDobby()
				w.tick(landingView, teardownBlocked)
			},
		},
		{
			name: "ALevelStopsAheadOfLandIsKeptPastIt",
			act: func(_ *testing.T, w *watchFake) {
				w.tick()
				w.level = RunWatchOff
				w.tick(landingView)
				w.tick(landingView, teardownBlocked)
				w.tick(landingView, teardownBlocked)
			},
			want: []string{teardownRefused},
		},
		{
			name: "OwedLinesWaitForAnOrchAndPostOldestFirst",
			act: func(t *testing.T, w *watchFake) {
				w.noOrch = true
				w.writeChild("blocked", "Plan-Write")
				w.tick()
				w.writeChild("failed", "Plan-Write")
				w.tick()
				w.tick()
				w.tick()
				if watch, _ := w.memory(); len(watch.Owed) != 2 || watch.Owed[0].Attempts != 0 {
					t.Errorf("owed = %+v; want both lines owed with no attempt counted", watch.Owed)
				}
				w.noOrch = false
				w.tick()
			},
			want: []string{blocked, head + "failed at Plan-Write"},
		},
		{
			name: "AFailingPostWaitsAProbeIntervalAndAStopDroppedAfterThreeFailuresIsOwedAgain",
			act: func(t *testing.T, w *watchFake) {
				w.tick()
				w.postErr = errors.New("creel down")
				w.writeChild("blocked", "Plan-Write")
				w.tick()
				w.h.tickAfter(w.h.d.probe / 2)
				if w.postCalls != 1 {
					t.Errorf("posts within a probe interval = %d; want 1", w.postCalls)
				}
				for range 2 {
					w.h.tickAfter(w.h.d.probe)
				}
				if watch, _ := w.memory(); w.postCalls != 3 || len(watch.Owed) != 0 {
					t.Errorf("posts, owed = %d, %+v; want the line dropped after 3 posts", w.postCalls, watch.Owed)
				}
				w.postErr = nil
				w.h.tickAfter(w.h.d.probe)
			},
			want: []string{blocked},
		},
		{
			name: "ALineOwedAnHourAwakeIsDroppedAndItsStopOwedAgain",
			act: func(t *testing.T, w *watchFake) {
				w.noOrch = true
				w.writeChild("blocked", "Plan-Write")
				w.tick()
				w.h.advance(time.Hour)
				w.noOrch = false
				w.tick()
				if len(w.lines) != 0 {
					t.Errorf("lines posted at the drop = %q; want none", w.lines)
				}
				w.tick()
			},
			want: []string{blocked},
		},
		{
			name: "ALineOwedAcrossAnHourOfMachineSleepStillPosts",
			act: func(_ *testing.T, w *watchFake) {
				w.noOrch = true
				w.writeChild("blocked", "Plan-Write")
				w.tick()
				w.h.clock.suspend(time.Hour)
				w.noOrch = false
				w.tick()
			},
			want: []string{blocked},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			w := newWatchFake(t)

			tt.act(t, w)

			got := slices.Clone(w.lines)
			if !tt.exact {
				for i := range got {
					got[i], _, _ = strings.Cut(got[i], "; since ")
				}
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("lines posted = %q; want %q", got, tt.want)
			}
		})
	}
}

// askedPauseIsLogged pauses the run as a trial does, at the watch level level, and expects its one log line.
func askedPauseIsLogged(level string) func(*testing.T, *watchFake) {
	return func(t *testing.T, w *watchFake) {
		w.level = level
		logged := w.h.recordLog()
		paused := func(r *RunView) { r.Run = runfsm.Paused }
		w.writeChild("paused", "Finalize", func(c *ChildReading) { c.Pause = PauseAsked })
		w.tick(paused)
		w.tick(paused)
		told := slices.DeleteFunc(slices.Clone(*logged), func(line string) bool { return !strings.HasPrefix(line, "run watch task: ") })
		if len(told) != 1 || !strings.Contains(told[0], "child paused at Finalize") {
			t.Errorf("run watch log lines = %q; want one naming the paused child", told)
		}
	}
}

// watchRowMoves moves the child through a row, a block, a resume and its end, then moves batten's row.
func watchRowMoves(_ *testing.T, w *watchFake) {
	w.tick()
	w.writeChild("running", "Weave")
	w.tick()
	w.writeChild("blocked", "Weave")
	w.tick()
	w.writeChild("running", "Weave")
	w.tick()
	w.writeChild("done", "Land")
	w.tick()
	w.tick(func(r *RunView) { r.Producer = "Land" })
}
