// finalize_landingrecord_test.go covers the landing record and the index row Finalize keeps in the run's kept directory.
// It runs over scripted seams and a temp directory as the kept directory.

package landingshed

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/landingqueue"
	"github.com/Knatte18/loomyard/internal/mergeresolve"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// landingRecordRun is a Finalize over scripted seams whose kept directory is a temp directory.
type landingRecordRun struct {
	t        *testing.T
	deps     Deps
	merger   *recordingParentMerger
	resolver *recordingResolver
	// held maps each commit the parent holds as an ancestor to true.
	held map[string]bool
	// searched holds the kept tips FindLanding was asked about, and found is what it answers.
	searched []string
	found    fabricengine.LandingSearch
	// landed holds each landing the run recorded for the dobby.
	landed []shedrun.LandedCommit
}

// newLandingRecordRun returns a run of slug "me" that lands at commit "land111" and whose parent holds no commit.
// Any two commits that differ change one path.
func newLandingRecordRun(t *testing.T) *landingRecordRun {
	t.Helper()
	run := &landingRecordRun{
		t:        t,
		deps:     newTestDeps(t),
		held:     map[string]bool{},
		resolver: &recordingResolver{result: mergeresolve.Result{Outcome: mergeresolve.OutcomeResolved}},
		merger:   &recordingParentMerger{headSHA: "parent-head"},
	}
	run.deps.BuildChain = chainLandingAt("land111")
	run.deps.Slug = "me"
	run.deps.KeptDir = t.TempDir()
	run.deps.IsAncestor = func(sha, _ string) (bool, error) { return run.held[sha], nil }
	run.deps.FindLanding = func(keptTip string) (fabricengine.LandingSearch, error) {
		run.searched = append(run.searched, keptTip)
		return run.found, nil
	}
	run.deps.RecordLanding = func(commit string, emptyDiff bool) error {
		run.landed = append(run.landed, shedrun.LandedCommit{Commit: commit, EmptyDiff: emptyDiff})
		return nil
	}
	run.deps.ChangedPaths = func(from, to string) ([]string, error) {
		if from == to {
			return nil, nil
		}
		return []string{"a.go"}, nil
	}
	run.deps.CommitTime = func(string) (time.Time, error) { return time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC), nil }
	run.deps.IndexRowBase = func() (shedrun.IndexRow, error) {
		return shedrun.IndexRow{Handle: "T1", Title: "A task", Recipe: "tapestry", KeptRecords: []string{"_lym/kept/index-row.json"}}, nil
	}
	return run
}

// finalize builds a Finalize over the run's deps as they stand.
func (r *landingRecordRun) finalize() *Finalize {
	return &Finalize{deps: r.deps, resolver: r.resolver, guard: newParentGuard(r.deps), parentOpener: func() (parentMerger, error) { return r.merger, nil }}
}

// requireDone runs one Finalize call and fails unless it is Done.
func (r *landingRecordRun) requireDone() {
	r.t.Helper()
	shedfake.RequireOutcome(r.t, r.finalize(), shedengine.Done)
}

// upToDate makes every later landing find the parent holding the run's work.
func (r *landingRecordRun) upToDate() { r.deps.BuildChain = heldChain }

// rowPath returns the path of the index row file.
func (r *landingRecordRun) rowPath() string { return filepath.Join(r.deps.KeptDir, "index-row.json") }

// rowBytes returns the bytes of the index row file.
func (r *landingRecordRun) rowBytes() []byte {
	r.t.Helper()
	data, err := os.ReadFile(r.rowPath())
	if err != nil {
		r.t.Fatalf("read the index row: %v", err)
	}
	return data
}

// row returns the index row the run wrote.
func (r *landingRecordRun) row() shedrun.IndexRow {
	r.t.Helper()
	row, err := shedrun.ParseIndexRow(r.rowBytes())
	if err != nil {
		r.t.Fatalf("ParseIndexRow() error = %v", err)
	}
	return row
}

// record returns the landing record the run wrote.
func (r *landingRecordRun) record() shedrun.LandingRecord {
	r.t.Helper()
	rec, found, err := shedrun.ReadLandingRecord(r.deps.KeptDir)
	if err != nil || !found {
		r.t.Fatalf("ReadLandingRecord() = %+v, %v, %v; want a record", rec, found, err)
	}
	return rec
}

func TestFinalize_LandingRecordAndIndexRow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// wantRow is the row of a run on parent branch main whose landing fields the row under test sets.
	wantRow := func(set func(*shedrun.IndexRow)) shedrun.IndexRow {
		row := shedrun.IndexRow{Slug: "me", Handle: "T1", Title: "A task", Recipe: "tapestry", ParentBranch: "main", KeptRecords: []string{"_lym/kept/index-row.json"}}
		set(&row)
		return row
	}
	requireRow := func(t *testing.T, run *landingRecordRun, want shedrun.IndexRow) {
		t.Helper()
		if diff := cmp.Diff(want, run.row()); diff != "" {
			t.Errorf("index row mismatch (-want +got):\n%s", diff)
		}
	}
	requireLanded := func(t *testing.T, run *landingRecordRun, want shedrun.LandedCommit) {
		t.Helper()
		if diff := cmp.Diff([]shedrun.LandedCommit{want}, run.landed); diff != "" {
			t.Errorf("landings recorded for the dobby mismatch (-want +got):\n%s", diff)
		}
	}

	t.Run("AnUpToDateSecondCallWithACommitTheParentHoldsLeavesTheRowAndNeverSearches", func(t *testing.T) {
		t.Parallel()
		run := newLandingRecordRun(t)
		run.requireDone()
		first := string(run.rowBytes())
		run.held["land111"] = true
		run.upToDate()

		run.requireDone()

		if got := string(run.rowBytes()); got != first {
			t.Errorf("index row = %q; want the first call's %q byte for byte", got, first)
		}
		if len(run.searched) != 0 {
			t.Errorf("FindLanding asked about %v; want no search", run.searched)
		}
	})

	t.Run("ARecordedCommitTheParentNoLongerHoldsIsReplacedByTheSearch", func(t *testing.T) {
		t.Parallel()
		run := newLandingRecordRun(t)
		if err := shedrun.WriteLandingRecord(run.deps.KeptDir, shedrun.LandingRecord{KeptTip: "kept1", LandingCommit: "gone"}); err != nil {
			t.Fatalf("WriteLandingRecord() error = %v", err)
		}
		run.held["task-head"] = true
		run.found = fabricengine.LandingSearch{Commit: "found222"}
		run.upToDate()

		run.requireDone()

		requireRow(t, run, wantRow(func(r *shedrun.IndexRow) { r.LandingCommit, r.LandingTime = "found222", "2026-03-04T05:06:07Z" }))
		requireLanded(t, run, shedrun.LandedCommit{Commit: "found222"})
		if diff := cmp.Diff([]string{"kept1"}, run.searched); diff != "" {
			t.Errorf("FindLanding kept tips mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("ASearchThatFindsNoNetChangeGivesARowWithNoCommitAndNoTimeCarryingTheReason", func(t *testing.T) {
		t.Parallel()
		run := newLandingRecordRun(t)
		run.found = fabricengine.LandingSearch{None: "no net change"}
		run.upToDate()

		run.requireDone()

		requireRow(t, run, wantRow(func(r *shedrun.IndexRow) { r.NoLanding = "no net change" }))
		requireLanded(t, run, shedrun.LandedCommit{Commit: "parent-head", EmptyDiff: true})
		if diff := cmp.Diff([]string{"task-head"}, run.searched); diff != "" {
			t.Errorf("FindLanding kept tips mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("ASearchThatFindsNoCommitRecordsTheLandingCommitAsUnknown", func(t *testing.T) {
		t.Parallel()
		run := newLandingRecordRun(t)
		run.found = fabricengine.LandingSearch{None: fabricengine.LandingNotFound}
		run.upToDate()

		run.requireDone()

		requireLanded(t, run, shedrun.LandedCommit{})
	})

	t.Run("ABeamLandingHoldsTheBeamsPullRequestURL", func(t *testing.T) {
		t.Parallel()
		run := newLandingRecordRun(t)
		if err := shedrun.WriteLandingRecord(run.deps.KeptDir, shedrun.LandingRecord{KeptTip: "kept1", LandingCommit: "land111"}); err != nil {
			t.Fatalf("WriteLandingRecord() error = %v", err)
		}
		run.deps.PullRequest.BeamRecord = func() (BeamPullRequest, bool, error) {
			return BeamPullRequest{Number: 9, URL: "https://github.com/acme/widgets/pull/9"}, true, nil
		}

		if err := run.finalize().writeIndexRow(); err != nil {
			t.Fatalf("writeIndexRow() error = %v", err)
		}

		requireRow(t, run, wantRow(func(r *shedrun.IndexRow) {
			r.LandingCommit, r.LandingTime, r.PullRequestURL = "land111", "2026-03-04T05:06:07Z", "https://github.com/acme/widgets/pull/9"
		}))
	})

	t.Run("AHeldLandingWhoseQueueEntryNamesItsOwnCommitRecordsThatCommit", func(t *testing.T) {
		t.Parallel()
		run := newLandingRecordRun(t)
		run.held["own444"] = true
		run.deps.Queue = &landingqueue.Store{Dir: t.TempDir(), Branch: "main"}
		entry := landingqueue.Entry{Slug: "me", Pair: "/p/me", RunID: "r1", PID: os.Getpid(), TaskHead: "task-head", JoinedAt: time.Now().UTC()}
		if err := run.deps.Queue.Join(entry); err != nil {
			t.Fatalf("Join() error = %v", err)
		}
		if err := run.deps.Queue.SetOutcome("me", landingqueue.OutcomeLanded, "own444"); err != nil {
			t.Fatalf("SetOutcome() error = %v", err)
		}

		end := run.finalize().landHeld(context.Background(), "")

		if end.err != nil || end.outcome != shedengine.Done {
			t.Fatalf("landHeld() = %+v; want Done", end)
		}
		requireRow(t, run, wantRow(func(r *shedrun.IndexRow) { r.LandingCommit, r.LandingTime = "own444", "2026-03-04T05:06:07Z" }))

		// Both tips hold an earlier run's landing of the same slug since the fork.
		// The run's own landing came in with the first merge-in, and a commit after it moved the kept tip past that landing.
		if err := shedrun.WriteLandingRecord(run.deps.KeptDir, shedrun.LandingRecord{}); err != nil {
			t.Fatalf("WriteLandingRecord() error = %v", err)
		}
		branch := "refs/heads/" + run.deps.TaskBranch
		run.deps.IsAncestor = func(sha, ref string) (bool, error) {
			return sha == "earlier555" && (ref == "tip1" || ref == "fixer2") || sha == "own666" && (ref == "fixer2" || ref == branch), nil
		}
		for _, mergeIn := range []struct {
			taskHead string
			earlier  MergeRecord
		}{{"tip1", MergeRecord{}}, {"fixer2", MergeRecord{MergeCommit: "merge1"}}} {
			run.deps.TaskHead = func() (string, error) { return mergeIn.taskHead, nil }
			if err := run.finalize().keepTaskTip(mergeIn.earlier); err != nil {
				t.Fatalf("keepTaskTip() at %s error = %v", mergeIn.taskHead, err)
			}
		}
		for _, tt := range []struct {
			newest, want string
			wantOwn      bool
		}{
			{"earlier555", "parent-head", false},
			{"own666", "own666", true},
		} {
			run.deps.NewestLanding = func() (string, bool, error) { return tt.newest, true, nil }
			if commit, own, err := run.finalize().ownLandingCommit(); commit != tt.want || own != tt.wantOwn || err != nil {
				t.Errorf("ownLandingCommit() with newest landing %s = %q, %v, %v; want %q and %v", tt.newest, commit, own, err, tt.want, tt.wantOwn)
			}
		}

		// A held run with no landing commit of its own never records the parent's head, which another run may have made.
		for _, tt := range []struct {
			found fabricengine.LandingSearch
			want  shedrun.LandedCommit
		}{
			{fabricengine.LandingSearch{Commit: "found222"}, shedrun.LandedCommit{Commit: "found222"}},
			{fabricengine.LandingSearch{None: "not found"}, shedrun.LandedCommit{}},
			{fabricengine.LandingSearch{None: fabricengine.LandingNoNetChange}, shedrun.LandedCommit{Commit: "parent-head", EmptyDiff: true}},
		} {
			unowned := newLandingRecordRun(t)
			unowned.found = tt.found
			if end := unowned.finalize().landHeld(context.Background(), ""); end.err != nil || end.outcome != shedengine.Done {
				t.Fatalf("landHeld() with search answer %+v = %+v; want Done", tt.found, end)
			}
			requireLanded(t, unowned, tt.want)
		}
	})

	t.Run("AHandOverToAnotherMachineWritesNoRow", func(t *testing.T) {
		t.Parallel()
		run := newLandingRecordRun(t)
		run.deps.OwnedElsewhere = func() (string, string, bool, error) { return "desk", "me", true, nil }
		run.deps.HandOver = func(string, string) error { return fmt.Errorf("handed over: %w", fabricengine.ErrHandedOver) }

		shedfake.RequireOutcome(t, run.finalize(), shedengine.Stuck)

		if _, err := os.Stat(run.rowPath()); !os.IsNotExist(err) {
			t.Errorf("index row stat error = %v; want the file absent", err)
		}
	})

	t.Run("TheKeptTipFollowsTheMergeInsAndNoOtherCommit", func(t *testing.T) {
		t.Parallel()
		for _, tt := range []struct {
			name string
			// earlier is the merge record the last merge-in wrote.
			earlier MergeRecord
			// taskHead is the task branch's tip at the merge-in.
			taskHead string
			// held lists the commits the parent holds.
			held []string
			want string
		}{
			{"ATipEqualToTheLastMergeCommitStays", MergeRecord{MergeCommit: "merge1"}, "merge1", nil, "kept0"},
			{"ATipEqualToTheTaskHeadOfAnUpToDateMergeStays", MergeRecord{UpToDate: true, TaskHead: "head1"}, "head1", nil, "kept0"},
			{"ATipTheParentHoldsStays", MergeRecord{MergeCommit: "merge1"}, "after-ff", []string{"after-ff"}, "kept0"},
			{"AFixerCommitAfterTheMergeInMovesIt", MergeRecord{MergeCommit: "merge1"}, "fixer1", nil, "fixer1"},
		} {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				run := newLandingRecordRun(t)
				for _, sha := range tt.held {
					run.held[sha] = true
				}
				run.deps.TaskHead = func() (string, error) { return tt.taskHead, nil }
				if err := shedrun.WriteLandingRecord(run.deps.KeptDir, shedrun.LandingRecord{KeptTip: "kept0"}); err != nil {
					t.Fatalf("WriteLandingRecord() error = %v", err)
				}

				if err := run.finalize().keepTaskTip(tt.earlier); err != nil {
					t.Fatalf("keepTaskTip() error = %v", err)
				}

				if got := run.record().KeptTip; got != tt.want {
					t.Errorf("kept tip = %q; want %q", got, tt.want)
				}
			})
		}
	})

	t.Run("AMergeRecordAnotherRowWroteDoesNotKeepTheTaskTipOutOfAnEmptyLandingRecord", func(t *testing.T) {
		t.Parallel()
		run := newLandingRecordRun(t)
		if err := WriteMergeRecord(run.deps.MergeRecordPath, MergeRecord{ParentBranch: "main", MergedTip: testParentTip, MergeCommit: "task-head"}); err != nil {
			t.Fatalf("WriteMergeRecord() error = %v", err)
		}

		if end := run.finalize().mergeParent(context.Background(), ""); end != nil {
			t.Fatalf("mergeParent() = %+v; want nil", end)
		}

		if got := run.record().KeptTip; got != "task-head" {
			t.Errorf("kept tip = %q; want the task tip, which equals the other row's merge commit", got)
		}
	})
}
