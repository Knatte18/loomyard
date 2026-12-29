// finalize_landingrecord_test.go covers the landing record and the index row Finalize keeps in the run's kept directory.
// It runs over scripted seams and a temp directory as the kept directory.

package landingshed

import (
	"context"
	"errors"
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

// landingAnswer is what one landing recorded about itself.
type landingAnswer struct {
	// Kept is the landing commit in the run's landing record.
	Kept   string
	Landed shedrun.LandedCommit
	// DiffFrom is the commit the landed diff was measured from, empty when it was not measured.
	DiffFrom string
	// GatedTip and GatedRuns are what the cost baselines were settled with.
	GatedTip  string
	GatedRuns []string
	// Pushed is the tip handed to the parent's pusher, and MarkedAtPush whether a move mark stood then.
	Pushed       string
	MarkedAtPush bool
}

// recordAnswer queues the runs "me" and "other" and wires the seams a landing records through.
// It returns the read of what the landing recorded.
func (r *landingRecordRun) recordAnswer() func() landingAnswer {
	r.t.Helper()
	var answer landingAnswer
	r.deps.Queue = &landingqueue.Store{Dir: r.t.TempDir(), Branch: "main", Alive: func(int, string) bool { return true }}
	for _, slug := range []string{"me", "other"} {
		if err := r.deps.Queue.Join(landingqueue.Entry{Slug: slug, TaskHead: "task-head"}); err != nil {
			r.t.Fatalf("Join(%s) error = %v", slug, err)
		}
	}
	marked := func() bool {
		_, found, err := r.deps.Queue.ReadMark()
		if err != nil {
			r.t.Errorf("ReadMark() error = %v", err)
		}
		return found
	}
	r.deps.RecordsHead = func() (string, error) { return "records-head", nil }
	r.deps.RecordsToHold = func(records string) (string, error) { return records, nil }
	r.deps.FirstParent = func(string) (string, error) { return "first-parent", nil }
	r.deps.WriteLedgerLanding = func(slug, _, _ string) error {
		if !marked() {
			r.t.Errorf("the batch wrote the ledger landing of %s with no move mark standing", slug)
		}
		return nil
	}
	r.deps.RecordLandedSize = func(from, _ string) error { answer.DiffFrom = from; return nil }
	r.deps.SettleBaselines = func(tip string, runs []string) error {
		answer.GatedTip, answer.GatedRuns = tip, runs
		return nil
	}
	r.deps.LandLocally = func(tip string) error {
		answer.Pushed, answer.MarkedAtPush = tip, marked()
		return nil
	}
	return func() landingAnswer {
		r.t.Helper()
		rec, _, err := shedrun.ReadLandingRecord(r.deps.KeptDir)
		if err != nil {
			r.t.Fatalf("ReadLandingRecord() error = %v", err)
		}
		answer.Kept = rec.LandingCommit
		if len(r.landed) != 1 {
			r.t.Fatalf("landings recorded for the dobby = %+v; want one", r.landed)
		}
		answer.Landed = r.landed[0]
		return answer
	}
}

// landLone lands the run alone on the gated parent commit "parent-head".
// A non-empty mergedOnto is the parent commit an earlier merge on GitHub landed on.
func (r *landingRecordRun) landLone(mergedOnto string) *ending {
	r.t.Helper()
	fz := r.finalize()
	fz.gated = gatedPair{parentHead: "parent-head", taskHead: "task-head"}
	fz.mergedOnto = mergedOnto
	moved, end := fz.landGated(context.Background(), r.merger, &prLanding{}, landingText{}, "")
	if moved != "" {
		r.t.Fatalf("landGated() says %q; want a landing", moved)
	}
	return end
}

// landBatch lands the run at "own1" as the leader of a batch whose other run lands at "other2".
func (r *landingRecordRun) landBatch() *ending {
	r.t.Helper()
	fz := r.finalize()
	// A zero guard re-checks no lock.
	fz.guard = parentGuard{}
	var members []batchMember
	for _, slug := range []string{"me", "other"} {
		members = append(members, batchMember{entry: landingqueue.Entry{Slug: slug, TaskHead: "task-head"}, deps: r.deps})
	}
	prefix := []fabricengine.ChainCommit{{Slug: "me", Commit: "own1"}, {Slug: "other", Commit: "other2"}}
	_, end := fz.landPrefix(context.Background(), r.merger, "parent-head", prefix, members, "")
	return end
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

	t.Run("EachWayToLandRecordsItsOwnCommitAndTheStartOfItsDiff", func(t *testing.T) {
		t.Parallel()
		lone := func(run *landingRecordRun) *ending { return run.landLone("") }
		loneAfterGitHubMerge := func(run *landingRecordRun) *ending { return run.landLone("onto") }
		held := func(run *landingRecordRun) *ending { return run.finalize().landHeld(context.Background(), "") }
		found := fabricengine.LandingSearch{Commit: "found222"}
		noNetChange := fabricengine.LandingSearch{None: fabricengine.LandingNoNetChange}
		notFound := fabricengine.LandingSearch{None: fabricengine.LandingNotFound}
		batch := []string{"me", "other"}
		for _, tt := range []struct {
			name string
			land func(*landingRecordRun) *ending
			// parentHolds makes the parent hold the run's work before the landing.
			parentHolds bool
			// search is what a search for the landing commit answers, and noSearch wires none.
			search   fabricengine.LandingSearch
			noSearch bool
			// recorded is a landing commit an earlier call kept, which the parent holds.
			recorded string
			// queued is the commit the run's queue entry names as its landing, which the parent holds.
			queued string
			// noFirstParent fails the read of a commit's first parent.
			noFirstParent bool
			want          landingAnswer
		}{
			{name: "Lone", land: lone,
				want: landingAnswer{Kept: "land111", Landed: shedrun.LandedCommit{Commit: "land111"}, DiffFrom: "parent-head", GatedTip: "land111", Pushed: "land111", MarkedAtPush: true}},
			{name: "LoneAfterAMergeOnGitHub", land: loneAfterGitHubMerge,
				want: landingAnswer{Kept: "land111", Landed: shedrun.LandedCommit{Commit: "land111"}, DiffFrom: "onto", GatedTip: "land111", Pushed: "land111", MarkedAtPush: true}},
			{name: "LoneHeldAndFound", land: lone, parentHolds: true, search: found,
				want: landingAnswer{Kept: "found222", Landed: shedrun.LandedCommit{Commit: "found222"}, DiffFrom: "found222^1", GatedTip: "parent-head", Pushed: "parent-head"}},
			{name: "LoneHeldAndFoundAfterAMergeOnGitHub", land: loneAfterGitHubMerge, parentHolds: true, search: found,
				want: landingAnswer{Kept: "found222", Landed: shedrun.LandedCommit{Commit: "found222"}, DiffFrom: "onto", GatedTip: "parent-head", Pushed: "parent-head"}},
			{name: "LoneHeldWithNoNetChange", land: lone, parentHolds: true, search: noNetChange,
				want: landingAnswer{Landed: shedrun.LandedCommit{Commit: "parent-head", EmptyDiff: true}, DiffFrom: "parent-head", GatedTip: "parent-head", Pushed: "parent-head"}},
			{name: "LoneHeldWithNoNetChangeAfterAMergeOnGitHub", land: loneAfterGitHubMerge, parentHolds: true, search: noNetChange,
				want: landingAnswer{Landed: shedrun.LandedCommit{Commit: "parent-head"}, DiffFrom: "onto", GatedTip: "parent-head", Pushed: "parent-head"}},
			{name: "LoneHeldAndNotFound", land: lone, parentHolds: true, search: notFound,
				want: landingAnswer{GatedTip: "parent-head", Pushed: "parent-head"}},
			{name: "LoneHeldAndNotFoundAfterAMergeOnGitHub", land: loneAfterGitHubMerge, parentHolds: true, search: notFound,
				want: landingAnswer{GatedTip: "parent-head", Pushed: "parent-head"}},
			{name: "LoneHeldWithNoSearch", land: lone, parentHolds: true, noSearch: true,
				want: landingAnswer{Landed: shedrun.LandedCommit{Commit: "parent-head", EmptyDiff: true}, DiffFrom: "parent-head", GatedTip: "parent-head", Pushed: "parent-head"}},
			{name: "HeldNamedByTheQueueEntry", land: held, queued: "own444",
				want: landingAnswer{Kept: "own444", Landed: shedrun.LandedCommit{Commit: "own444"}, DiffFrom: "own444^1", GatedTip: "own444", Pushed: "own444"}},
			{name: "HeldNamedByTheQueueEntryAndAnEarlierRecord", land: held, queued: "own444", recorded: "kept333",
				want: landingAnswer{Kept: "kept333", Landed: shedrun.LandedCommit{Commit: "kept333"}, DiffFrom: "kept333^1", GatedTip: "own444", Pushed: "own444"}},
			// A held run with no landing commit of its own never records the parent's head, which another run may have made.
			{name: "HeldAndFound", land: held, search: found,
				want: landingAnswer{Kept: "found222", Landed: shedrun.LandedCommit{Commit: "found222"}, DiffFrom: "found222^1", GatedTip: "parent-head", Pushed: "parent-head"}},
			{name: "HeldAndNotFound", land: held, search: notFound,
				want: landingAnswer{GatedTip: "parent-head", Pushed: "parent-head"}},
			{name: "HeldWithNoSearch", land: held, noSearch: true,
				want: landingAnswer{GatedTip: "parent-head", Pushed: "parent-head"}},
			{name: "HeldWithNoNetChange", land: held, search: noNetChange,
				want: landingAnswer{Landed: shedrun.LandedCommit{Commit: "parent-head", EmptyDiff: true}, DiffFrom: "parent-head", GatedTip: "parent-head", Pushed: "parent-head"}},
			{name: "BatchLeader", land: (*landingRecordRun).landBatch,
				want: landingAnswer{Kept: "own1", Landed: shedrun.LandedCommit{Commit: "own1"}, DiffFrom: "first-parent", GatedTip: "other2", GatedRuns: batch, Pushed: "own1"}},
			{name: "BatchLeaderWhoseFirstParentDoesNotRead", land: (*landingRecordRun).landBatch, noFirstParent: true,
				want: landingAnswer{Kept: "own1", Landed: shedrun.LandedCommit{Commit: "own1"}, GatedTip: "other2", GatedRuns: batch, Pushed: "own1"}},
		} {
			run := newLandingRecordRun(t)
			answer := run.recordAnswer()
			run.found = tt.search
			if tt.noSearch {
				run.deps.FindLanding = nil
			}
			if tt.parentHolds {
				run.upToDate()
			}
			if tt.noFirstParent {
				run.deps.FirstParent = func(string) (string, error) { return "", errors.New("no such commit") }
			}
			if tt.recorded != "" {
				run.held[tt.recorded] = true
				if err := shedrun.WriteLandingRecord(run.deps.KeptDir, shedrun.LandingRecord{LandingCommit: tt.recorded}); err != nil {
					t.Fatalf("%s: WriteLandingRecord() error = %v", tt.name, err)
				}
			}
			if tt.queued != "" {
				run.held[tt.queued] = true
				if err := run.deps.Queue.SetOutcome("me", landingqueue.OutcomeLanded, tt.queued); err != nil {
					t.Fatalf("%s: SetOutcome() error = %v", tt.name, err)
				}
			}

			end := tt.land(run)

			if end == nil || end.err != nil || end.outcome != shedengine.Done {
				t.Fatalf("%s: the landing ended with %+v; want Done", tt.name, end)
			}
			if diff := cmp.Diff(tt.want, answer()); diff != "" {
				t.Errorf("%s: what the landing recorded mismatch (-want +got):\n%s", tt.name, diff)
			}
			if _, marked, err := run.deps.Queue.ReadMark(); err != nil || marked {
				t.Errorf("%s: move mark standing = %v, %v; want none after the landing", tt.name, marked, err)
			}
		}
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
