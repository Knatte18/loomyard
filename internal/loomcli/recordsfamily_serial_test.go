// recordsfamily_serial_test.go drives the records seams that run with the board's git step skipped.
// The Discussion approve seam, the Motif block's seed seam and the finished-run board entry share one serial test.
// Each sets the process-global board skip variable and runs over a real hub pair and its board.

package loomcli

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestRecordsFamily_BoardSkipSeamsStoreSeedAndFinishTheRecords runs the approve, seed and finished-run steps.
// They share one hub copy.
// It is serial because it sets the board skip variable, which is process-global.
// Every step starts from a reset of the board entry and the discussion files the steps before it left.
// The approve step commits nothing, and the seed step comes before the finished-run step.
// No step reads another's history.
func TestRecordsFamily_BoardSkipSeamsStoreSeedAndFinishTheRecords(t *testing.T) {
	tiergate.Require(t, 1)
	t.Setenv("BOARD_SKIP_GIT", "1")

	hub := copyHubTemplate(t, pairHubRegistration)
	location, err := lymcwd.ResolveWorktree(hub.PairCodeWorktree(hubforge.TemplatePairSlug))
	if err != nil {
		t.Fatalf("ResolveWorktree() error = %v; want nil", err)
	}
	board, err := boardengine.OpenHub(location.HubPath)
	if err != nil {
		t.Fatalf("OpenHub() error = %v; want nil", err)
	}

	t.Run("ApproveDiscussion", func(t *testing.T) { recordsApproveDiscussionSteps(t, location, board) })
	t.Run("SeedDiscussedRecord", func(t *testing.T) { recordsSeedDiscussedRecordSteps(t, location, board) })
	t.Run("FinishedRunEntry", func(t *testing.T) { recordsFinishedRunEntrySteps(t, location, board) })
}

// resetDiscussionState returns the pair at location to the state a fresh hub copy has for the entry slug.
// It clears the board entry's status, since the board refuses to remove an entry a run holds.
// It then removes the entry and the decision record file stored beside the board.
// It removes the discussion directory with everything in it, or the plain file planted in its place.
// It leaves every commit alone, so a commit a step made stays in the records history.
func resetDiscussionState(t *testing.T, location *lymcwd.Location, board *boardengine.Board, slug string) {
	t.Helper()
	if task, found, err := board.GetTask(slug); err != nil {
		t.Fatalf("GetTask() error = %v; want nil", err)
	} else if found {
		if task.Status != nil {
			if err := board.SetStatus(slug, nil); err != nil {
				t.Fatalf("SetStatus(nil) error = %v; want nil", err)
			}
		}
		if err := board.RemoveTask(slug); err != nil {
			t.Fatalf("RemoveTask() error = %v; want nil", err)
		}
	}
	record := runRecordOf(location, shedrun.RecipeTapestry)
	storedFile := filepath.Join(fabriclayout.BoardDir(location.HubPath), boardengine.DecisionFileName(slug))
	for _, path := range []string{storedFile, record.dir} {
		if err := os.RemoveAll(path); err != nil {
			t.Fatalf("RemoveAll(%s) error = %v; want nil", path, err)
		}
	}
}

// recordsApproveDiscussionSteps drives approveDiscussion over the pair at location, with one board entry per row.
// It asserts what the seam stores and when it fails.
// The rows run in order, and each starts from a reset of the state the rows before it left.
func recordsApproveDiscussionSteps(t *testing.T, location *lymcwd.Location, board *boardengine.Board) {
	t.Helper()
	const slug = hubforge.TemplatePairSlug
	const record = "# Decision record\n\nThe approved decisions.\n"
	tests := []struct {
		name         string
		withEntry    bool
		markDone     bool
		withRecord   bool
		wantErr      string
		wantStored   bool
		wantFileKept bool
	}{
		{"StoresTheWorkingCopyAndFlagsTheEntry", true, false, true, "", true, true},
		{"DoneEntryPassesWithoutStoring", true, true, true, "", false, false},
		{"AbsentEntryFailsTheSettle", false, false, true, "lym board upsert", false, false},
		{"MissingWorkingCopyFailsTheSettle", true, false, false, "read the decision record", false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetDiscussionState(t, location, board, slug)
			if tt.withEntry {
				if _, err := board.UpsertTask(map[string]any{"slug": slug, "title": "Approve", "kind": "task", "labels": []string{"bug"}}); err != nil {
					t.Fatalf("UpsertTask() error = %v; want nil", err)
				}
			}
			if tt.markDone {
				done := "done"
				if err := board.SetStatus(slug, &done); err != nil {
					t.Fatalf("SetStatus(done) error = %v; want nil", err)
				}
			}
			if tt.withRecord {
				path := loomengine.DiscussionDecisionRecord(location)
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatalf("MkdirAll() error = %v; want nil", err)
				}
				if err := os.WriteFile(path, []byte(record), 0o644); err != nil {
					t.Fatalf("WriteFile() error = %v; want nil", err)
				}
			}

			err := approveDiscussion(location, shedrun.SelfRunID)
			if tt.wantErr == "" && err != nil {
				t.Fatalf("approveDiscussion() error = %v; want nil", err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("approveDiscussion() error = %v; want it to contain %q", err, tt.wantErr)
			}

			got, found, err := board.DecisionRecord(slug)
			if err != nil {
				t.Fatalf("DecisionRecord() error = %v; want nil", err)
			}
			if found != tt.wantStored || (found && string(got) != record) {
				t.Errorf("DecisionRecord() = %q, %v; want stored = %v with the working copy's bytes", got, found, tt.wantStored)
			}
			_, statErr := os.Stat(filepath.Join(fabriclayout.BoardDir(location.HubPath), "decision-"+slug+".md"))
			if (statErr == nil) != tt.wantFileKept {
				t.Errorf("record file present = %v; want %v", statErr == nil, tt.wantFileKept)
			}
		})
	}
}

// recordsSeedDiscussedRecordSteps drives seedDiscussedRecord over the pair at location, with one board entry per row.
// It asserts what the seam seeds into the run and commits.
// The rows run in order, and each starts from a reset of the state the rows before it left.
// The rows that commit come last, and the later one stores a record of its own,
// so a commit asserted at HEAD is the row's own and never one an earlier row left.
// A row that must fail its commit runs before any row has committed, so the commit has something to fail on.
func recordsSeedDiscussedRecordSteps(t *testing.T, location *lymcwd.Location, board *boardengine.Board) {
	t.Helper()
	const slug = hubforge.TemplatePairSlug
	const defaultGoal = "The approved goal."
	const existingLog = "# Support log\n\nWritten by the run.\n"
	tests := []struct {
		name      string
		withEntry bool
		discussed bool
		// goal, when set, replaces the goal the stored record holds.
		goal string
		// dropStoredFile removes the flagged entry's record file from the board directory.
		dropStoredFile bool
		// existingRecord and existingLog, when set, are on disk in the run's discussion directory before the seam runs.
		existingRecord string
		existingLog    string
		// blockDir puts a regular file where the discussion directory belongs.
		blockDir bool
		// blockRecordWrite puts a directory where the decision record file belongs.
		blockRecordWrite bool
		// blockStoredFile puts a directory where the flagged entry's record file belongs in the board directory.
		blockStoredFile bool
		// lockIndex leaves the run-records worktree's index locked, so the commit fails.
		lockIndex  bool
		wantSeeded bool
		// errContains, when set, is the fragment the returned error must contain; the seam must then report false.
		errContains string
		// wantNoSupportLog asserts no support log was written before the failure.
		wantNoSupportLog bool
	}{
		{name: "UndiscussedEntrySeedsNothing", withEntry: true},
		{name: "AbsentEntrySeedsNothing"},
		{name: "FlaggedEntryWithMissingRecordFileSeedsNothing", withEntry: true, discussed: true, dropStoredFile: true},
		{name: "UnwritableDiscussionDirectoryFails", withEntry: true, discussed: true, blockDir: true, errContains: "create the discussion directory", wantNoSupportLog: true},
		{name: "UnwritableRecordFileFails", withEntry: true, discussed: true, blockRecordWrite: true, errContains: "write the stored decision record", wantNoSupportLog: true},
		{name: "UnreadableStoredRecordFails", withEntry: true, discussed: true, blockStoredFile: true, errContains: "read decision record", wantNoSupportLog: true},
		{name: "LockedIndexFailsTheCommit", withEntry: true, discussed: true, lockIndex: true, errContains: "commit the stored decision record"},
		{name: "DiscussedEntrySeedsAndCommitsItsRecord", withEntry: true, discussed: true, wantSeeded: true},
		{name: "ExistingRecordIsOverwrittenAndExistingSupportLogKept", withEntry: true, discussed: true, goal: "A later approved goal.", existingRecord: "# Old record\n", existingLog: existingLog, wantSeeded: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetDiscussionState(t, location, board, slug)
			goal := defaultGoal
			if tt.goal != "" {
				goal = tt.goal
			}
			stored := loomshed.BoardRecord(goal)
			if tt.withEntry {
				if _, err := board.UpsertTask(map[string]any{"slug": slug, "title": "Seed", "kind": "task", "labels": []string{"bug"}}); err != nil {
					t.Fatalf("UpsertTask() error = %v; want nil", err)
				}
			}
			if tt.discussed {
				if err := board.StoreDecisionRecord(slug, stored); err != nil {
					t.Fatalf("StoreDecisionRecord() error = %v; want nil", err)
				}
			}
			if tt.dropStoredFile || tt.blockStoredFile {
				if err := os.Remove(filepath.Join(fabriclayout.BoardDir(location.HubPath), "decision-"+slug+".md")); err != nil {
					t.Fatalf("Remove(stored record file) error = %v; want nil", err)
				}
			}
			if tt.blockStoredFile {
				if err := os.Mkdir(filepath.Join(fabriclayout.BoardDir(location.HubPath), "decision-"+slug+".md"), 0o755); err != nil {
					t.Fatalf("Mkdir(stored record path) error = %v; want nil", err)
				}
			}
			record := runRecordOf(location, shedrun.RecipeTapestry)
			if tt.existingRecord != "" || tt.existingLog != "" {
				if err := os.MkdirAll(record.dir, 0o755); err != nil {
					t.Fatalf("MkdirAll() error = %v; want nil", err)
				}
			}
			if tt.existingRecord != "" {
				if err := os.WriteFile(record.path, []byte(tt.existingRecord), 0o644); err != nil {
					t.Fatalf("WriteFile(record) error = %v; want nil", err)
				}
			}
			if tt.existingLog != "" {
				if err := os.WriteFile(record.supportLog, []byte(tt.existingLog), 0o644); err != nil {
					t.Fatalf("WriteFile(support log) error = %v; want nil", err)
				}
			}
			if tt.blockDir {
				if err := os.MkdirAll(filepath.Dir(record.dir), 0o755); err != nil {
					t.Fatalf("MkdirAll() error = %v; want nil", err)
				}
				if err := os.WriteFile(record.dir, []byte("not a directory"), 0o644); err != nil {
					t.Fatalf("WriteFile(blocking file) error = %v; want nil", err)
				}
			}

			if tt.blockRecordWrite {
				if err := os.MkdirAll(record.path, 0o755); err != nil {
					t.Fatalf("MkdirAll(record path) error = %v; want nil", err)
				}
			}
			if tt.lockIndex {
				out, err := exec.Command("git", "-C", fabricengine.RecordsWorktree(location), "rev-parse", "--absolute-git-dir").Output()
				if err != nil {
					t.Fatalf("git rev-parse --absolute-git-dir error = %v; want nil", err)
				}
				indexLock := filepath.Join(strings.TrimSpace(string(out)), "index.lock")
				if err := os.WriteFile(indexLock, nil, 0o644); err != nil {
					t.Fatalf("WriteFile(index.lock) error = %v; want nil", err)
				}
				t.Cleanup(func() { _ = os.Remove(indexLock) })
			}

			seeded, err := seedDiscussedRecord(location, shedrun.SelfRunID, record)
			if tt.errContains != "" {
				if seeded || err == nil || !strings.Contains(err.Error(), tt.errContains) {
					t.Fatalf("seedDiscussedRecord() = %v, %v; want false and an error containing %q", seeded, err, tt.errContains)
				}
				if _, statErr := os.Stat(record.supportLog); tt.wantNoSupportLog && statErr == nil {
					t.Errorf("support log %s present; want none written before the failure", record.supportLog)
				}
				return
			}
			if err != nil || seeded != tt.wantSeeded {
				t.Fatalf("seedDiscussedRecord() = %v, %v; want %v, nil", seeded, err, tt.wantSeeded)
			}

			got, readErr := os.ReadFile(record.path)
			if !tt.wantSeeded {
				if readErr == nil {
					t.Errorf("decision record = %q; want none written", got)
				}
				return
			}
			if readErr != nil || string(got) != string(stored) {
				t.Errorf("decision record = %q, %v; want the stored record %q", got, readErr, stored)
			}
			wantLog := loomshed.StoredRecordSupportLog()
			if tt.existingLog != "" {
				wantLog = []byte(tt.existingLog)
			}
			if log, err := os.ReadFile(record.supportLog); err != nil || string(log) != string(wantLog) {
				t.Errorf("support log = %q, %v; want %q", log, err, wantLog)
			}
			for rel, want := range map[string][]byte{
				record.rel: stored,
				filepath.Join(record.dirRel, filepath.Base(record.supportLog)): wantLog,
			} {
				if data, found, err := fabricengine.CommittedAnchoredFile(location, rel); err != nil || !found || string(data) != string(want) {
					t.Errorf("CommittedAnchoredFile(%s) = %q, %v, %v; want the seeded file committed", rel, data, found, err)
				}
			}
		})
	}
}

// recordsFinishedRunEntrySteps drives the commit-status seam that wireLightweight and wire each install.
// It runs over the pair at location.
// Each row takes a run through its last transition and asserts the board entry that transition leaves.
// A recipe with no Finalize row leaves the run-held task a Sketch with no status.
// It does so whether or not another entry depends on it.
// A recipe with a Finalize row leaves the task with the status of the last running transition.
// The rows run in order, and each starts from a reset of the entries the rows before it left.
func recordsFinishedRunEntrySteps(t *testing.T, location *lymcwd.Location, board *boardengine.Board) {
	t.Helper()
	const slug = hubforge.TemplatePairSlug
	running := boardengine.RunStatus("running", "Discussion-Bouncer")
	wirings := []struct {
		name string
		wire func(c *loomCLI, location *lymcwd.Location) error
	}{
		{"WireLightweight", func(c *loomCLI, location *lymcwd.Location) error {
			return c.wireLightweight(location, location.AnchorPath())
		}},
		{"Wire", func(c *loomCLI, location *lymcwd.Location) error {
			return c.wire(location, location.AnchorPath())
		}},
	}
	tests := []struct {
		name   string
		recipe string
		// wantKind and wantLabels are the entry's kind and labels after the finish, and wantStatus its status, "" for none.
		wantKind   string
		wantLabels []string
		wantStatus string
		// dependedOn makes another entry depend on the run's entry.
		dependedOn bool
	}{
		{"FinalizeLessRunMakesTheEntryASketch", shedrun.RecipeMotif, boardengine.KindNote, []string{boardengine.SketchType}, "", false},
		{"FinalizingRunLeavesTheLastRunningStatus", shedrun.RecipeTapestry, boardengine.KindTask, []string{"bug"}, running, false},
		{"DependedOnEntryStillBecomesASketch", shedrun.RecipeMotif, boardengine.KindNote, []string{boardengine.SketchType}, "", true},
	}
	for _, w := range wirings {
		for _, tt := range tests {
			t.Run(w.name+"_"+tt.name, func(t *testing.T) {
				resetDiscussionState(t, location, board, slug)
				if _, found, err := board.GetTask(slug + "-after"); err != nil {
					t.Fatalf("GetTask() error = %v; want nil", err)
				} else if found {
					if err := board.RemoveTask(slug + "-after"); err != nil {
						t.Fatalf("RemoveTask() error = %v; want nil", err)
					}
				}
				if _, err := board.UpsertTask(map[string]any{"slug": slug, "title": "Finish", "kind": "task", "labels": []string{"bug"}}); err != nil {
					t.Fatalf("UpsertTask() error = %v; want nil", err)
				}
				if tt.dependedOn {
					if _, err := board.UpsertTask(map[string]any{"slug": slug + "-after", "title": "After", "kind": "task", "labels": []string{"bug"}, "depends_on": []string{slug}}); err != nil {
						t.Fatalf("UpsertTask() error = %v; want nil", err)
					}
				}
				if err := board.SetRunStatus(slug, running); err != nil {
					t.Fatalf("SetRunStatus() error = %v; want nil", err)
				}

				c := &loomCLI{recipe: tt.recipe, runID: shedrun.SelfRunID}
				if err := w.wire(c, location); err != nil {
					t.Fatalf("%s() error = %v; want nil", w.name, err)
				}
				// The board write precedes the seam's commit, so the commit's own outcome does not bear on what this test asserts.
				_ = c.shedPaths.CommitStatus("Discussion-Bouncer", "done")

				task, found, err := board.GetTask(slug)
				if err != nil || !found {
					t.Fatalf("GetTask(%q) = %v, %v; want the entry", slug, found, err)
				}
				if task.Kind != tt.wantKind || !slices.Equal(task.Labels, tt.wantLabels) {
					t.Errorf("board entry kind, labels = %q, %v; want %q, %v", task.Kind, task.Labels, tt.wantKind, tt.wantLabels)
				}
				status := ""
				if task.Status != nil {
					status = *task.Status
				}
				if status != tt.wantStatus {
					t.Errorf("board status = %q; want %q", status, tt.wantStatus)
				}
			})
		}
	}
}
