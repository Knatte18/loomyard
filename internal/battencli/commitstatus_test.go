// commitstatus_test.go pins batten's status commits: the per-transition seam, and the run's commit paths and records.
// Every test here runs in tier0.
package battencli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// runStatusRel returns the status file's relative path for runID.
func runStatusRel(loc *lymcwd.Location, runID string) string {
	return shedrun.StatusRel(loc, runID)
}

func TestNewCommitStatusSeam(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	type transition struct{ producer, state string }

	tests := []struct {
		name string
		// markerRel is the marker path under the test's temp dir.
		markerRel string
		// seedMarker, when set, is written as the marker's raw bytes before the first call.
		seedMarker string
		// rebuildSeam makes every call after the first use a fresh seam instance over the same marker.
		rebuildSeam bool
		calls       []transition
		wantCommits int
		wantStarts  int
	}{
		{name: "RepeatedPairCommitsOnce", markerRel: "last-commit", calls: []transition{{"Run-Shed", "running"}, {"Run-Shed", "running"}}, wantCommits: 1, wantStarts: 1},
		// A fresh "lym batten step" process rebuilds the seam.
		// This row alone proves that a marker the seam wrote carries the skip on disk, not in an in-closure variable.
		{name: "SkipSurvivesARebuiltSeam", markerRel: "last-commit", rebuildSeam: true, calls: []transition{{"Run-Shed", "running"}, {"Run-Shed", "running"}}, wantCommits: 1, wantStarts: 1},
		{name: "ChangedPairCommitsAgain", markerRel: "last-commit", calls: []transition{{"Run-Shed", "running"}, {"Run-Shed", "paused"}}, wantCommits: 2, wantStarts: 2},
		// The marker is a cache: a missing or corrupt one costs one redundant commit, never correctness.
		{name: "MissingMarkerCommitsOnce", markerRel: filepath.Join("does-not-exist", "last-commit"), calls: []transition{{"Run-Shed", "running"}}, wantCommits: 1, wantStarts: 1},
		{name: "CorruptMarkerCommitsOnce", markerRel: "last-commit", seedMarker: "not valid json{{{", calls: []transition{{"Run-Shed", "running"}}, wantCommits: 1, wantStarts: 1},
		// An older binary wrote its marker with "push_pending" set.
		{name: "MarkerWithPushPendingSkipsTheRepeatedPair", markerRel: "last-commit", seedMarker: `{"producer":"Run-Shed","state":"running","push_pending":true}`, calls: []transition{{"Run-Shed", "running"}}},
		{name: "StartRowsEachCommitAndStartThePusher", markerRel: "last-commit", rebuildSeam: true, calls: []transition{
			{"Worktree-Create", "running"}, {"Seed-Child", "running"}, {"Open-Window", "running"}, {"Seed-IDE", "running"},
			{"Open-IDE", "running"}, {"Run-Shed", "running"}, {"Land", "running"}, {"Worktree-Teardown", "running"},
		}, wantCommits: 8, wantStarts: 8},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			markerPath := filepath.Join(t.TempDir(), tt.markerRel)
			markerLockPath := markerPath + ".lock"
			if tt.seedMarker != "" {
				if err := os.WriteFile(markerPath, []byte(tt.seedMarker), 0o644); err != nil {
					t.Fatalf("seed the marker: %v", err)
				}
			}

			var commits, starts, pushes int
			var msg string
			newSeam := func() func(producer, state string) error {
				return newCommitStatusSeam(commitStatusDeps{
					MergeActive: func() (bool, error) { return false, nil },
					Commit:      func(m string) (bool, error) { commits++; msg = m; return true, nil },
					StartPush:   func() bool { starts++; return true },
					Push:        func() error { pushes++; return nil },
				}, markerPath, markerLockPath)
			}

			seam := newSeam()
			for i, call := range tt.calls {
				if tt.rebuildSeam && i > 0 {
					seam = newSeam()
				}
				if err := seam(call.producer, call.state); err != nil {
					t.Fatalf("seam(%q, %q) call %d = %v; want nil", call.producer, call.state, i+1, err)
				}
			}

			if commits != tt.wantCommits {
				t.Errorf("commits = %d; want exactly %d", commits, tt.wantCommits)
			}
			if starts != tt.wantStarts {
				t.Errorf("pusher starts = %d; want exactly %d", starts, tt.wantStarts)
			}
			if pushes != 0 {
				t.Errorf("pushes = %d; want none, the seam never pushes", pushes)
			}
			if tt.wantCommits > 0 {
				last := tt.calls[len(tt.calls)-1]
				// The message is checked for batten's own prefix,
				// since the shared core renders whatever prefix its caller gives.
				if want := "batten: " + last.producer + " -> " + last.state; msg != want {
					t.Errorf("Commit msg = %q; want %q", msg, want)
				}
			}
		})
	}
}

//testtiming:keep pins the board status text each producer and state maps to, and that Run-Shed and later rows write none
func TestNewCommitStatusSeam_WritesBoardStatusBeforeRunShed(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	markerPath := filepath.Join(t.TempDir(), "last-commit")
	var written []string
	seam := newCommitStatusSeam(commitStatusDeps{
		MergeActive:    func() (bool, error) { return false, nil },
		Commit:         func(string) (bool, error) { return true, nil },
		StartPush:      func() bool { return true },
		SetBoardStatus: func(status string) error { written = append(written, status); return nil },
	}, markerPath, markerPath+".lock")

	for _, call := range []struct{ producer, state string }{
		{"Worktree-Create", "running"},
		{"Seed-Child", "blocked"},
		{"Open-IDE", "running"},
		{"Open-IDE", "paused"},
		{"Run-Shed", "running"},
		{"Land", "running"},
		{"Worktree-Teardown", "done"},
	} {
		if err := seam(call.producer, call.state); err != nil {
			t.Fatalf("seam(%q, %q) = %v; want nil", call.producer, call.state, err)
		}
	}

	// Run-Shed and later rows write nothing: the inner run writes the entry's status from its start on.
	want := []string{"starting · Worktree-Create", "halted · Seed-Child", "starting · Open-IDE", "paused · Open-IDE"}
	if !reflect.DeepEqual(written, want) {
		t.Errorf("board statuses written = %q; want %q", written, want)
	}
}

func TestNewCommitStatusSeam_BoardWriteFailureDoesNotStopTheCommit(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	markerPath := filepath.Join(t.TempDir(), "last-commit")
	var commits, starts int
	seam := newCommitStatusSeam(commitStatusDeps{
		MergeActive:    func() (bool, error) { return false, nil },
		Commit:         func(string) (bool, error) { commits++; return true, nil },
		StartPush:      func() bool { starts++; return true },
		SetBoardStatus: func(string) error { return errors.New("board unreadable") },
	}, markerPath, markerPath+".lock")

	if err := seam("Worktree-Create", "running"); err != nil {
		t.Fatalf("seam(Worktree-Create, running) = %v; want nil", err)
	}

	if commits != 1 || starts != 1 {
		t.Errorf("commits = %d, pusher starts = %d; want 1 and 1", commits, starts)
	}
}

func TestBattenCommitStatusDeps_SetBoardStatusWritesTheRunsEntry(t *testing.T) {
	// The test sets the board skip variables, which are process-global, so it does not call t.Parallel.
	tiergate.Require(t, 0)
	t.Setenv("BOARD_SKIP_GIT", "1")
	t.Setenv("BOARD_SKIP_PUSH", "1")

	const slug = "some-slug"
	hub := boardkit.HubWithBoardConfig(t)
	board, err := boardengine.OpenHub(hub)
	if err != nil {
		t.Fatalf("OpenHub: %v", err)
	}
	if _, err := board.UpsertTask(map[string]any{"slug": slug, "kind": "task", "labels": []string{"bug"}}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	// A new task is a draft, which a claim leaves alone.
	if err := board.SetStatus(slug, nil); err != nil {
		t.Fatalf("release the seeded task: %v", err)
	}
	location := &lymcwd.Location{HubPath: hub, WorktreeName: "code", AnchorRel: "."}

	status := boardengine.RunStatus("running", "Worktree-Create")
	if err := battenCommitStatusDeps(location, slug, context.Background()).SetBoardStatus(status); err != nil {
		t.Fatalf("SetBoardStatus(%q) = %v; want nil", status, err)
	}

	task, found, err := board.GetTask(slug)
	if err != nil || !found {
		t.Fatalf("GetTask(%q) = %v, %v; want the entry", slug, found, err)
	}
	if task.Status == nil || *task.Status != status {
		t.Errorf("board status = %v; want %q", task.Status, status)
	}

	draft := boardengine.StatusDraft
	if err := board.SetStatus(slug, &draft); err != nil {
		t.Fatalf("draft the entry: %v", err)
	}
	halted := boardengine.RunStatus("halted", "Worktree-Create")
	if err := battenCommitStatusDeps(location, slug, context.Background()).SetBoardStatus(halted); err != nil {
		t.Fatalf("SetBoardStatus(%q) = %v; want nil", halted, err)
	}
	task, found, err = board.GetTask(slug)
	if err != nil || !found {
		t.Fatalf("GetTask(%q) = %v, %v; want the entry", slug, found, err)
	}
	if task.Status == nil || *task.Status != boardengine.StatusDraft {
		t.Errorf("board status of a draft task = %v; want %q", task.Status, boardengine.StatusDraft)
	}
}

func TestStatusPushSpawns_TellTheirLocationAndGateSlug(t *testing.T) {
	// The test swaps the package's spawnStatusPush for a recorder, so it is serial:
	// no parallel test may run while the variable is swapped.
	tiergate.Require(t, 0)
	type spawnRequest struct {
		location *lymcwd.Location
		gateSlug string
	}
	var requests []spawnRequest
	original := spawnStatusPush
	spawnStatusPush = func(l *lymcwd.Location, gateSlug string) (fabriclayout.SpawnResult, error) {
		requests = append(requests, spawnRequest{l, gateSlug})
		return fabriclayout.SpawnResult{}, nil
	}
	t.Cleanup(func() { spawnStatusPush = original })

	location := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "code", AnchorRel: "."}

	if err := fabricCleanupDeps(location).Spawn(); err != nil {
		t.Fatalf("cleanup Spawn() = %v; want nil", err)
	}
	if want := []spawnRequest{{location, ""}}; !reflect.DeepEqual(requests, want) {
		t.Errorf("cleanup requests = %v; want %v", requests, want)
	}
}

//testtiming:keep pins the seed-alongside-status commit paths, which the end-to-end rows never assert
func TestBattenRunCommitPaths(t *testing.T) {
	tiergate.Require(t, 0)
	const runID = "some-slug"
	loc := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "code", AnchorRel: "."}

	got := battenRunCommitPaths(loc, runID)
	if len(got) != 1 || got[0] != runStatusRel(loc, runID) {
		t.Fatalf("battenRunCommitPaths with no seed on disk = %v; want just %q", got, runStatusRel(loc, runID))
	}

	// A run directory is durable, fabric-synced state:
	// a status committed without its seed leaves a resumed machine knowing how far the run came
	// but not what it is running.
	if err := shedrun.WriteSeed(loc, runID, shedrun.Seed{Recipe: shedrun.RecipeBatten, Driver: shedrun.DriverGo}); err != nil {
		t.Fatalf("write seed: %v", err)
	}
	got = battenRunCommitPaths(loc, runID)
	want := []string{runStatusRel(loc, runID), shedrun.SeedRel(loc, runID)}
	if len(got) != len(want) {
		t.Fatalf("battenRunCommitPaths with a seed on disk = %v; want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("battenRunCommitPaths(...)[%d] = %q; want %q", i, got[i], want[i])
		}
	}

	// This is dobby's run notice marker.
	if err := os.WriteFile(shedrun.NoticeEpisodeFile(loc, runID), []byte("driver-dead|running|1\n"), 0o644); err != nil {
		t.Fatalf("write notice marker: %v", err)
	}
	got = battenRunCommitPaths(loc, runID)
	if want = append(want, shedrun.NoticeEpisodeRel(loc, runID)); !reflect.DeepEqual(got, want) {
		t.Errorf("battenRunCommitPaths with a notice marker on disk = %v; want %v", got, want)
	}

	if err := os.WriteFile(shedrun.SettleRecords(loc, runID), []byte("{}\n"), 0o644); err != nil {
		t.Fatalf("write settle records: %v", err)
	}
	got = battenRunCommitPaths(loc, runID)
	if want = append(want, shedrun.SettleRecordsRel(loc, runID)); !reflect.DeepEqual(got, want) {
		t.Errorf("battenRunCommitPaths with settle records on disk = %v; want %v", got, want)
	}

	if err := os.WriteFile(shedrun.StopRecordFile(loc, runID), []byte("{}\n"), 0o644); err != nil {
		t.Fatalf("write the stop record: %v", err)
	}
	got = battenRunCommitPaths(loc, runID)
	if want = append(want, shedrun.StopRecordRel(loc, runID)); !reflect.DeepEqual(got, want) {
		t.Errorf("battenRunCommitPaths with the stop record on disk = %v; want %v", got, want)
	}

	if err := shedrun.WriteChildRecipe(loc, runID, shedrun.RecipeMotif); err != nil {
		t.Fatalf("write child recipe: %v", err)
	}
	got = battenRunCommitPaths(loc, runID)
	if want = append(want, shedrun.ChildRecipeRel(loc, runID)); !reflect.DeepEqual(got, want) {
		t.Errorf("battenRunCommitPaths with a child-recipe record on disk = %v; want %v", got, want)
	}

	if err := shedrun.WriteReviewRecord(loc, runID, "hanf/login"); err != nil {
		t.Fatalf("write review record: %v", err)
	}
	got = battenRunCommitPaths(loc, runID)
	if want = append(want, shedrun.ReviewRecordRel(loc, runID)); !reflect.DeepEqual(got, want) {
		t.Errorf("battenRunCommitPaths with a review record on disk = %v; want %v", got, want)
	}

	// A driver directory holding only an empty attempt directory is nothing to commit.
	if err := os.MkdirAll(shedrun.TacklerAttemptDir(loc, runID, 1), 0o755); err != nil {
		t.Fatalf("mkdir empty tackler attempt: %v", err)
	}
	got = battenRunCommitPaths(loc, runID)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("battenRunCommitPaths with an empty tackler attempt directory = %v; want %v", got, want)
	}

	driverFiles := []string{
		filepath.Join(shedrun.DriveReportsDir(loc, runID), "drive-envelope.json"),
		filepath.Join(shedrun.ArbiterAttemptDir(loc, runID, 1), "agent", "verdict.yaml"),
		filepath.Join(shedrun.TacklerAttemptDir(loc, runID, 1), "agent", "verdict.yaml"),
	}
	for _, path := range driverFiles {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	got = battenRunCommitPaths(loc, runID)
	want = append(want, shedrun.DriveReportsRel(loc, runID), shedrun.ArbiterRel(loc, runID), shedrun.TacklerRel(loc, runID))
	if !reflect.DeepEqual(got, want) {
		t.Errorf("battenRunCommitPaths with driver records on disk = %v; want %v", got, want)
	}
}

func TestCommitRunRecords(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	boom := errors.New("boom")
	tests := []struct {
		name        string
		mergeActive bool
		mergeErr    error
		committed   bool
		commitErr   error
		wantCommits int
		wantStarts  int
		wantErr     error
	}{
		{name: "CommitsAndStartsThePusher", committed: true, wantCommits: 1, wantStarts: 1},
		{name: "NothingCommittedStartsNone", wantCommits: 1},
		{name: "MidMergeCommitsNothing", mergeActive: true},
		{name: "FailedMergeStateReadIsReturned", mergeErr: boom, wantErr: boom},
		{name: "FailedCommitIsReturned", commitErr: boom, wantCommits: 1, wantErr: boom},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var commits, starts, pushes int
			var msg string
			err := commitRunRecords(commitStatusDeps{
				MergeActive: func() (bool, error) { return tt.mergeActive, tt.mergeErr },
				Commit:      func(m string) (bool, error) { commits++; msg = m; return tt.committed, tt.commitErr },
				StartPush:   func() bool { starts++; return true },
				Push:        func() error { pushes++; return nil },
			}, "a-slug")

			if !errors.Is(err, tt.wantErr) {
				t.Errorf("commitRunRecords() = %v; want %v", err, tt.wantErr)
			}
			if commits != tt.wantCommits {
				t.Errorf("commits = %d; want %d", commits, tt.wantCommits)
			}
			if starts != tt.wantStarts {
				t.Errorf("pusher starts = %d; want %d", starts, tt.wantStarts)
			}
			if pushes != 0 {
				t.Errorf("pushes = %d; want none", pushes)
			}
			if want := "batten: run records for a-slug"; commits > 0 && msg != want {
				t.Errorf("Commit msg = %q; want %q", msg, want)
			}
		})
	}
}
