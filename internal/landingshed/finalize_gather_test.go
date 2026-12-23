// finalize_gather_test.go covers Finalize's batch wait before the parent lock:
// the arrival estimate of a run and how long the wait lasts against a fake clock and a real landing queue.
// It lives in the package itself, because the wait and its estimate are unexported.

package landingshed

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/landingqueue"
	"github.com/Knatte18/loomyard/internal/landingwait"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// gatherEpoch is the fake clock's start in the batch wait tests.
var gatherEpoch = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

// gatherRows are the rows of the recipe the batch wait tests' runs follow.
var gatherRows = []string{"Code", "Review", "Describe", "Finalize", "Land"}

// visit returns the history entry of one call of row, started at from and ended at to.
// Both times are offsets from gatherEpoch.
func visit(row string, from, to time.Duration) shedengine.HistoryEntry {
	return shedengine.HistoryEntry{
		Producer:  row,
		Outcome:   shedengine.Done,
		StartedAt: gatherEpoch.Add(from).Format(time.RFC3339),
		At:        gatherEpoch.Add(to).Format(time.RFC3339),
	}
}

// TestTimeToFinalize verifies a run's estimate sums the medians of the rows it has left.
// The time it already spent in its current row comes off that sum.
// A run that has spent more than the window beyond that row's median has no estimate.
func TestTimeToFinalize(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	medians := map[string]time.Duration{"Code": 20 * time.Minute, "Review": 10 * time.Minute, "Describe": 5 * time.Minute, "Finalize": 3 * time.Minute}
	now := gatherEpoch.Add(time.Hour)
	foldedCode := visit("Code", 0, 20*time.Minute)
	foldedCode.LastAt = gatherEpoch.Add(56 * time.Minute).Format(time.RFC3339)
	tests := []struct {
		name      string
		run       GatherRun
		want      time.Duration
		wantKnown bool
	}{
		{"FirstRowWithNoHistory", GatherRun{Rows: gatherRows}, 35 * time.Minute, true},
		{"PartWayThroughCurrentRow", GatherRun{Rows: gatherRows, Current: "Review", History: []shedengine.HistoryEntry{visit("Code", 0, 56*time.Minute)}}, 11 * time.Minute, true},
		{"CurrentRowPastItsMedianByLessThanWindow", GatherRun{Rows: gatherRows, Current: "Review", History: []shedengine.HistoryEntry{visit("Code", 0, 45*time.Minute)}}, 5 * time.Minute, true},
		{"CurrentRowPastItsMedianByMoreThanWindow", GatherRun{Rows: gatherRows, Current: "Review", History: []shedengine.HistoryEntry{visit("Code", 0, 20*time.Minute)}}, 0, false},
		{"CurrentRowEnteredAtFoldedEntrysLastCall", GatherRun{Rows: gatherRows, Current: "Review", History: []shedengine.HistoryEntry{foldedCode}}, 11 * time.Minute, true},
		{"CurrentRowCalledAgain", GatherRun{Rows: gatherRows, Current: "Review", History: []shedengine.HistoryEntry{visit("Code", 0, 50*time.Minute), visit("Review", 52*time.Minute, 54*time.Minute)}}, 7 * time.Minute, true},
		{"RowWithNoMedianTakesNoTime", GatherRun{Rows: []string{"Code", "Plan", "Finalize"}, Current: "Plan"}, 0, true},
		{"AtFinalize", GatherRun{Rows: gatherRows, Current: "Finalize", History: []shedengine.HistoryEntry{visit("Describe", 0, 58*time.Minute)}}, 0, true},
		{"AtFinalizeOverdue", GatherRun{Rows: gatherRows, Current: "Finalize", History: []shedengine.HistoryEntry{visit("Describe", 0, 30*time.Minute)}}, 0, false},
		{"PastFinalize", GatherRun{Rows: gatherRows, Current: "Land"}, 0, false},
		{"RecipeWithoutFinalize", GatherRun{Rows: []string{"Code", "Review"}, Current: "Code"}, 0, false},
		{"NoRows", GatherRun{}, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, known := timeToFinalize(tt.run, medians, 10*time.Minute, now)
			if got != tt.want || known != tt.wantKnown {
				t.Errorf("timeToFinalize(%+v) = %v, %t; want %v, %t", tt.run, got, known, tt.want, tt.wantKnown)
			}
		})
	}
}

// TestRowMedians verifies each row's median is taken over the finished visits of every run.
// Consecutive calls of one row are one visit, timed by the calls' own spans and not the time between them.
// A folded entry is timed by its first call.
// A visit still under way, with no start stamp or with no length is not counted.
func TestRowMedians(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	unstamped := visit("Describe", 0, 10*time.Minute)
	unstamped.StartedAt = ""
	folded := visit("Plan", 0, 2*time.Minute)
	folded.LastAt = gatherEpoch.Add(8 * time.Minute).Format(time.RFC3339)
	runs := []GatherRun{
		{Slug: "a", Rows: gatherRows, Current: "Finalize", Running: true, History: []shedengine.HistoryEntry{
			visit("Code", 0, 4*time.Minute), visit("Code", 5*time.Minute, 10*time.Minute), visit("Review", 10*time.Minute, 16*time.Minute),
		}},
		{Slug: "b", Rows: gatherRows, Current: "Review", Running: true, History: []shedengine.HistoryEntry{
			visit("Code", 0, 20*time.Minute), visit("Review", 20*time.Minute, 50*time.Minute),
		}},
		{Slug: "c", Rows: gatherRows, Current: "Review", Running: false, History: []shedengine.HistoryEntry{
			visit("Code", 0, 30*time.Minute), visit("Review", 30*time.Minute, 38*time.Minute), unstamped,
		}},
		{Slug: "d", Rows: gatherRows, History: []shedengine.HistoryEntry{
			visit("Land", 0, 4*time.Minute), visit("Land", 64*time.Minute, 70*time.Minute), folded, visit("Finalize", 9*time.Minute, 9*time.Minute),
		}},
	}
	got := rowMedians(runs)
	want := map[string]time.Duration{"Code": 20 * time.Minute, "Review": 7 * time.Minute, "Land": 10 * time.Minute, "Plan": 2 * time.Minute}
	if len(got) != len(want) {
		t.Errorf("rowMedians() = %v; want %v", got, want)
	}
	for row, median := range want {
		if got[row] != median {
			t.Errorf("rowMedians()[%s] = %v; want %v", row, got[row], median)
		}
	}
}

// damageQueue writes content to the file name in the directory of the queue's records.
// An empty name stands for the record of the one run queued.
func damageQueue(t *testing.T, queue *landingqueue.Store, name, content string) {
	t.Helper()
	records, err := filepath.Glob(filepath.Join(queue.Dir, "*", "*.json"))
	if err != nil || len(records) != 1 {
		t.Fatalf("queue records = %q, %v; want one", records, err)
	}
	path := records[0]
	if name != "" {
		path = filepath.Join(filepath.Dir(path), name)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(%s) = %v; want nil", path, err)
	}
}

// TestGatherBatch verifies how long Finalize waits before the parent lock, against a fake clock.
// It waits for a running run on its parent with no queue entry that is due within landing.batch_wait_min.
// That run must be past its recipe's last review row, whatever its estimate.
// A wait that lasted is the one batch wait the run's landing wait record holds, and a wait that did not leaves no record.
// The wait lasts only until that run joins the queue or the caller's entry gets an outcome.
func TestGatherBatch(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// timing times the rows: Code 20 minutes, Review 10 and Describe 5.
	timing := GatherRun{Slug: "done", ParentBranch: "main", Rows: gatherRows, History: []shedengine.HistoryEntry{
		visit("Code", 0, 20*time.Minute), visit("Review", 20*time.Minute, 30*time.Minute), visit("Describe", 30*time.Minute, 35*time.Minute),
	}}
	// atDescribe is due five minutes after the wait begins, since it entered Describe as the wait began.
	atDescribe := func(slug, parent string, running bool) GatherRun {
		return GatherRun{Slug: slug, ParentBranch: parent, Rows: gatherRows, Current: "Describe", LastReviewRow: "Review", Running: running,
			History: []shedengine.HistoryEntry{visit("Review", -time.Minute, 0)}}
	}
	atCode := GatherRun{Slug: "far", ParentBranch: "main", Rows: gatherRows, Current: "Code", LastReviewRow: "Review", Running: true,
		History: []shedengine.HistoryEntry{visit("Code", -time.Minute, 0)}}
	// atReview is due fifteen minutes after the wait begins, inside a 20-minute window, but stands at the last review row.
	atReview := GatherRun{Slug: "sib", ParentBranch: "main", Rows: gatherRows, Current: "Review", LastReviewRow: "Review", Running: true,
		History: []shedengine.HistoryEntry{visit("Code", -time.Minute, 0)}}

	due := []GatherRun{timing, atDescribe("sib", "main", true)}
	// overdue entered Describe 20 minutes before the wait, 15 past that row's median.
	overdue := atDescribe("sib", "main", true)
	overdue.History = []shedengine.HistoryEntry{visit("Review", -21*time.Minute, -20*time.Minute)}
	// noReviewRow follows a recipe with no review row.
	noReviewRow := atDescribe("sib", "main", true)
	noReviewRow.LastReviewRow = ""
	// deadPID is the owner process of the queued runs whose owner no longer lives.
	const deadPID = 7

	tests := []struct {
		name     string
		batchMax int
		waitMin  int
		runs     []GatherRun
		runsErr  error
		// queued are other runs already in the queue with no outcome, and dead are such runs whose owner is dead.
		queued []string
		dead   []string
		// noOwnEntry leaves the caller out of the queue.
		noOwnEntry bool
		// arrange, when set, changes the queue or the seams before the wait.
		arrange func(t *testing.T, deps *Deps, queue *landingqueue.Store)
		// joinsAt is when the run "sib" joins the queue, measured from the wait's start; 0 never joins.
		joinsAt time.Duration
		// landedAtFirstSleep gives the caller's entry the landed outcome during the first sleep.
		landedAtFirstSleep bool
		// nowStep is how far each read of the fake clock moves it; a row that sets it asserts no waited length.
		nowStep    time.Duration
		wantWaited time.Duration
	}{
		{name: "WaitsUntilDueRunJoins", batchMax: 3, waitMin: 10, runs: due, joinsAt: 5 * time.Minute, wantWaited: 5*time.Minute + 5*time.Second},
		{name: "WaitsForRunOfRecipeWithNoReviewRow", batchMax: 3, waitMin: 10, runs: []GatherRun{timing, noReviewRow}, joinsAt: 5 * time.Minute, wantWaited: 5*time.Minute + 5*time.Second},
		{name: "NoRecordWhenNothingIsDueUnderAMovingClock", batchMax: 3, waitMin: 10, runs: []GatherRun{timing, atCode}, nowStep: time.Second},
		{name: "WaitsOutWindowForDueRunThatNeverJoins", batchMax: 3, waitMin: 10, runs: due, wantWaited: 10 * time.Minute},
		{name: "StopsOnceOwnEntryHasAnOutcome", batchMax: 3, waitMin: 10, runs: due, landedAtFirstSleep: true, wantWaited: 5 * time.Second},
		{name: "LandsAtOnceWhenEveryEstimateIsPastWindow", batchMax: 3, waitMin: 10, runs: []GatherRun{timing, atCode}},
		{name: "IgnoresOverdueRun", batchMax: 3, waitMin: 10, runs: []GatherRun{timing, overdue}},
		{name: "IgnoresRunAtLastReviewRowDueWithinWindow", batchMax: 3, waitMin: 20, runs: []GatherRun{timing, atReview}},
		{name: "IgnoresRunOnOtherParent", batchMax: 3, waitMin: 10, runs: []GatherRun{timing, atDescribe("sib", "release", true)}},
		{name: "IgnoresRunThatIsNotRunning", batchMax: 3, waitMin: 10, runs: []GatherRun{timing, atDescribe("sib", "main", false)}},
		{name: "IgnoresRunAlreadyQueued", batchMax: 3, waitMin: 10, runs: due, queued: []string{"sib"}},
		{name: "IgnoresQueuedRunHeldWhileItsProcessLives", batchMax: 3, waitMin: 10, runs: due, queued: []string{"sib"}, arrange: func(t *testing.T, _ *Deps, queue *landingqueue.Store) {
			if err := queue.Hold("sib"); err != nil {
				t.Fatalf("Hold(sib) = %v; want nil", err)
			}
		}},
		{name: "LandsAtOnceWhenQueueHoldsFullBatch", batchMax: 2, waitMin: 10, runs: due, queued: []string{"other"}},
		{name: "DeadEntryDoesNotFillTheBatch", batchMax: 2, waitMin: 10, runs: due, dead: []string{"other"}, wantWaited: 10 * time.Minute},
		{name: "WindowZeroWaitsForNone", batchMax: 3, runs: due},
		{name: "BatchOfOneWaitsForNone", batchMax: 1, waitMin: 10, runs: due},
		{name: "FailedRunsReadLandsAtOnce", batchMax: 3, waitMin: 10, runsErr: errors.New("board unreadable")},
		{name: "MissingOwnEntryLandsAtOnce", batchMax: 3, waitMin: 10, runs: due, noOwnEntry: true},
		{name: "OwnEntryWithOutcomeLandsAtOnce", batchMax: 3, waitMin: 10, runs: due, arrange: func(t *testing.T, _ *Deps, queue *landingqueue.Store) {
			if err := queue.SetOutcome("own", landingqueue.OutcomeFailed, ""); err != nil {
				t.Fatalf("SetOutcome(own) = %v; want nil", err)
			}
		}},
		{name: "FailedOwnEntryReadLandsAtOnce", batchMax: 3, waitMin: 10, runs: due, arrange: func(t *testing.T, _ *Deps, queue *landingqueue.Store) {
			damageQueue(t, queue, "", "{")
		}},
		{name: "FailedQueueReadLandsAtOnce", batchMax: 3, waitMin: 10, runs: due, arrange: func(t *testing.T, _ *Deps, queue *landingqueue.Store) {
			damageQueue(t, queue, "not-hex.json", "{}")
		}},
		{name: "PauseCoveringTheRunEndsTheWait", batchMax: 3, waitMin: 10, runs: due, arrange: func(_ *testing.T, deps *Deps, _ *landingqueue.Store) {
			deps.PullRequest.PauseCovered = func() (bool, error) { return true, nil }
		}},
		{name: "FailedPauseReadEndsTheWait", batchMax: 3, waitMin: 10, runs: due, arrange: func(_ *testing.T, deps *Deps, _ *landingqueue.Store) {
			deps.PullRequest.PauseCovered = func() (bool, error) { return false, errors.New("pause record unreadable") }
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			queue := &landingqueue.Store{Dir: t.TempDir(), Branch: "main", Alive: func(pid int, _ string) bool { return pid != deadPID }}
			var entries []landingqueue.Entry
			if !tt.noOwnEntry {
				entries = append(entries, landingqueue.Entry{Slug: "own"})
			}
			for _, slug := range tt.queued {
				entries = append(entries, landingqueue.Entry{Slug: slug})
			}
			for _, slug := range tt.dead {
				entries = append(entries, landingqueue.Entry{Slug: slug, PID: deadPID})
			}
			for _, entry := range entries {
				entry.JoinedAt = gatherEpoch
				if err := queue.Join(entry); err != nil {
					t.Fatalf("Join(%s) = %v; want nil", entry.Slug, err)
				}
			}
			now := gatherEpoch
			recordsDir := t.TempDir()
			fz := &Finalize{deps: Deps{
				Slug:         "own",
				ParentBranch: "main",
				RecordsDir:   recordsDir,
				Config:       Config{BatchMax: tt.batchMax, BatchWaitMin: tt.waitMin},
				Queue:        queue,
				MemberDeps:   func(string) (Deps, error) { return Deps{}, nil },
				Gather: GatherDeps{
					Runs: func() ([]GatherRun, error) { return tt.runs, tt.runsErr },
					Now: func() time.Time {
						now = now.Add(tt.nowStep)
						return now
					},
					Sleep: func(_ context.Context, d time.Duration) error {
						before := now.Sub(gatherEpoch)
						now = now.Add(d)
						if tt.landedAtFirstSleep && before == 0 {
							return queue.SetOutcome("own", landingqueue.OutcomeLanded, "c1")
						}
						if tt.joinsAt > 0 && before < tt.joinsAt && now.Sub(gatherEpoch) >= tt.joinsAt {
							return queue.Join(landingqueue.Entry{Slug: "sib", JoinedAt: now})
						}
						return nil
					},
				},
			}}
			if tt.arrange != nil {
				tt.arrange(t, &fz.deps, queue)
			}

			if end := fz.gatherBatch(context.Background()); end != nil {
				t.Fatalf("gatherBatch() = %+v; want nil", end)
			}
			if waited := now.Sub(gatherEpoch); tt.nowStep == 0 && waited != tt.wantWaited {
				t.Errorf("gatherBatch() waited %v; want %v", waited, tt.wantWaited)
			}
			recordPath := filepath.Join(recordsDir, landingwait.FileName)
			data, err := os.ReadFile(recordPath)
			if tt.wantWaited == 0 {
				if !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("landing wait record = %s, %v; want none, since the run did not wait", data, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("ReadFile(%s) = %v; want the landing wait record", recordPath, err)
			}
			rec, err := landingwait.Parse(data)
			if err != nil || len(rec.Waits) != 1 {
				t.Fatalf("landing wait record = %+v, %v; want one wait", rec, err)
			}
			if got := rec.Waits[0]; got.Kind != landingwait.KindBatch || !got.From.Equal(gatherEpoch) || !got.To.Equal(gatherEpoch.Add(tt.wantWaited)) {
				t.Errorf("landing wait = %+v; want a %s wait from %v to %v", got, landingwait.KindBatch, gatherEpoch, gatherEpoch.Add(tt.wantWaited))
			}
		})
	}
}

// TestGatherBatch_Cancelled verifies a wait whose context ends returns an ending carrying the cancellation.
func TestGatherBatch_Cancelled(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	queue := &landingqueue.Store{Dir: t.TempDir(), Branch: "main", Alive: func(int, string) bool { return true }}
	if err := queue.Join(landingqueue.Entry{Slug: "own", JoinedAt: gatherEpoch}); err != nil {
		t.Fatalf("Join(own) = %v; want nil", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	due := GatherRun{Slug: "sib", ParentBranch: "main", Rows: gatherRows, Current: "Describe", Running: true}
	fz := &Finalize{deps: Deps{
		Slug:         "own",
		ParentBranch: "main",
		Config:       Config{BatchMax: 3, BatchWaitMin: 10},
		Queue:        queue,
		MemberDeps:   func(string) (Deps, error) { return Deps{}, nil },
		Gather: GatherDeps{
			Runs: func() ([]GatherRun, error) { return []GatherRun{due}, nil },
			Now:  func() time.Time { return gatherEpoch },
			Sleep: func(ctx context.Context, _ time.Duration) error {
				cancel()
				return ctx.Err()
			},
		},
	}}

	end := fz.gatherBatch(ctx)
	if end == nil || !errors.Is(end.err, context.Canceled) {
		t.Errorf("gatherBatch() over a cancelled wait = %+v; want an ending whose error is context.Canceled", end)
	}
}
