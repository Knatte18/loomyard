// recordsfamily_serial_test.go drives the records seams that run with the board's git step skipped.
// One serial test holds the Discussion approve and Motif seed seams, the finished-run entry and the note filer.
// Each sets the process-global board skip variable and runs over a real hub pair and its board.

package loomcli

import (
	"os"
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
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestRecordsFamily_BoardSkipSeamsStoreSeedAndFinishTheRecords runs the approve, seed, finished-run and note filer steps.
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
	t.Run("BoardNoteFilerFilesNotes", func(t *testing.T) { recordsBoardNoteFilerStep(t, location.HubPath) })
}

// recordsBoardNoteFilerStep pins that a note is filed as a board entry of kind note on the board of the hub at hubPath,
// and that filing its slug again rewrites that entry.
// A note filed in the task's project lands in the project of the run's own entry.
// It asserts only the board's entries, so it runs with the board's git step skipped.
func recordsBoardNoteFilerStep(t *testing.T, hubPath string) {
	t.Helper()
	board, err := boardengine.OpenHub(hubPath)
	if err != nil {
		t.Fatalf("OpenHub() = %v; want nil", err)
	}
	for _, entry := range []map[string]any{
		{"slug": "owning-project", "title": "Owning project", "kind": boardengine.KindProject, "labels": []string{"enhancement"}},
		{"slug": "owner-task", "title": "Owner task", "kind": boardengine.KindTask, "labels": []string{"bug"}, "project": "owning-project"},
	} {
		if _, err := board.UpsertTask(entry); err != nil {
			t.Fatalf("UpsertTask(%v) = %v; want nil", entry["slug"], err)
		}
	}
	file := boardNoteFiler(hubPath, "owner-task")
	// The slug has the shape and the full length of a derived deferred-findings slug.
	note := sheddriver.ArbiterNote{Slug: "a-very-long-task-deferred-0a1b2c", Title: "Deferred findings", Body: "first body"}
	for _, body := range []string{"first body", "second body"} {
		note.Body = body
		if err := file(note); err != nil {
			t.Fatalf("file(%q) = %v; want nil", body, err)
		}
	}
	followUp := sheddriver.ArbiterNote{Slug: "owner-task-followup-0a1b2c", Title: "Set the hub key", Body: "work", Label: "enhancement", InTaskProject: true}
	if err := file(followUp); err != nil {
		t.Fatalf("file(follow-up) = %v; want nil", err)
	}

	reread, err := boardengine.OpenHub(hubPath)
	if err != nil {
		t.Fatalf("OpenHub() = %v; want nil", err)
	}
	entries, err := reread.ListTasksFull()
	if err != nil {
		t.Fatalf("ListTasksFull() = %v; want nil", err)
	}
	var filed []boardengine.Task
	for _, entry := range entries {
		if entry.Slug == note.Slug {
			filed = append(filed, entry)
		}
	}
	if len(filed) != 1 || filed[0].Kind != boardengine.KindNote || filed[0].Body != "second body" || filed[0].Project != "" {
		t.Errorf("entries of slug %q = %+v; want one note with the second body in no project", note.Slug, filed)
	}
	got, found, err := reread.GetTask(followUp.Slug)
	if err != nil || !found || got.Kind != boardengine.KindNote || got.Project != "owning-project" {
		t.Errorf("GetTask(%q) = %+v, %v, %v; want a note in project owning-project", followUp.Slug, got, found, err)
	}
}

// resetDiscussionState returns the pair at location to the state a fresh hub copy has for the entry slug.
// That state has no board entry, even one a run held, no decision record file stored beside the board,
// and no discussion directory or plain file planted in its place.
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
// For an entry it seeds nothing from, it asserts the goal a run writes from the entry itself.
// The rows run in order, and each starts from a reset of the state the rows before it left.
// The row that commits comes last, so a commit asserted at HEAD is the row's own.
func recordsSeedDiscussedRecordSteps(t *testing.T, location *lymcwd.Location, board *boardengine.Board) {
	t.Helper()
	const slug = hubforge.TemplatePairSlug
	const approvedGoal = "The approved goal."
	const existingLog = "# Support log\n\nWritten by the run.\n"
	tests := []struct {
		name      string
		withEntry bool
		discussed bool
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
		wantSeeded      bool
		// errContains, when set, is the fragment the returned error must contain; the seam must then report false.
		errContains string
		// wantNoSupportLog asserts no support log was written before the failure.
		wantNoSupportLog bool
		// wantEntryGoal, when set, is the text of the fenced goal the Record-Write producer writes from the entry.
		wantEntryGoal string
	}{
		{name: "UndiscussedEntrySeedsNothing", withEntry: true, wantEntryGoal: "Seed\n\nIt has no body"},
		{name: "AbsentEntrySeedsNothing"},
		{name: "FlaggedEntryWithMissingRecordFileSeedsNothing", withEntry: true, discussed: true, dropStoredFile: true},
		{name: "UnwritableDiscussionDirectoryFails", withEntry: true, discussed: true, blockDir: true, errContains: "create the discussion directory", wantNoSupportLog: true},
		{name: "UnwritableRecordFileFails", withEntry: true, discussed: true, blockRecordWrite: true, errContains: "write the stored decision record", wantNoSupportLog: true},
		{name: "UnreadableStoredRecordFails", withEntry: true, discussed: true, blockStoredFile: true, errContains: "read decision record", wantNoSupportLog: true},
		{name: "DiscussedEntrySeedsAndCommitsItsRecord", withEntry: true, discussed: true, existingRecord: "# Old record\n", existingLog: existingLog, wantSeeded: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetDiscussionState(t, location, board, slug)
			stored := loomshed.BoardRecord(approvedGoal)
			if tt.withEntry {
				if _, err := board.UpsertTask(map[string]any{"slug": slug, "title": "Seed", "brief": "It has no body", "kind": "task", "labels": []string{"bug"}}); err != nil {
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
				if tt.wantEntryGoal != "" {
					deps := recordWriteDeps(location, record)
					deps.Commit = func() error { return nil }
					if _, _, err := loomshed.NewRecordWrite(loomshed.NameRecordWrite, deps).Call(t.Context()); err != nil {
						t.Fatalf("Record-Write Call() error = %v; want nil", err)
					}
					want := "## Goal\n\n```markdown\n" + tt.wantEntryGoal + "\n```\n"
					if got, err := os.ReadFile(record.path); err != nil || !strings.HasPrefix(string(got), want) {
						t.Errorf("decision record = %q, %v; want it to open with %q", got, err, want)
					}
				}
				return
			}
			if readErr != nil || string(got) != string(stored) {
				t.Errorf("decision record = %q, %v; want the stored record %q", got, readErr, stored)
			}
			wantLog := []byte(tt.existingLog)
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

// recordsFinishedRunEntrySteps drives the commit-status seam of the full and the lightweight wiring
// over the pair at location.
// It asserts the board entry that a run's last transition leaves.
// A recipe with no Finalize row leaves the run-held task a Sketch with no status,
// whether or not another entry depends on it.
// A recipe with a Finalize row leaves the task with the status of the last running transition.
// The full wiring runs every row of the table, and the lightweight wiring runs only its first.
// The rows run in order, and each starts from a reset of the entries the rows before it left.
func recordsFinishedRunEntrySteps(t *testing.T, location *lymcwd.Location, board *boardengine.Board) {
	t.Helper()
	const slug = hubforge.TemplatePairSlug
	running := boardengine.RunStatus("running", "Discussion-Bouncer")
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
	wirings := []struct {
		name string
		wire func(c *loomCLI, location *lymcwd.Location) error
		// rows is how many of the leading table rows run under this wiring.
		rows int
	}{
		{"WireLightweight", func(c *loomCLI, location *lymcwd.Location) error {
			return c.wireLightweight(location, location.AnchorPath())
		}, 1},
		{"Wire", func(c *loomCLI, location *lymcwd.Location) error {
			return c.wire(location, location.AnchorPath())
		}, len(tests)},
	}
	for _, w := range wirings {
		for _, tt := range tests[:w.rows] {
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
