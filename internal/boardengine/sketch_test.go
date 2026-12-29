// sketch_test.go pins the runs that end as a note: the Sketch of a Discussion-only run and the dossier of a study.
// It covers the one write of MakeSketch and MakeDossier on a run-held task and the entries each leaves alone.
// It covers how a dossier closes once work names it, and how long its report is kept.
// It also covers the migration of a task an older binary left discussed.

package boardengine_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// mustGetEntry returns the entry stored under slug in b, and the test requires the entry to be present.
func mustGetEntry(t *testing.T, b *boardengine.Board, slug string) boardengine.Task {
	t.Helper()
	task, found, err := b.GetTask(slug)
	if err != nil || !found {
		t.Fatalf("GetTask(%q) = %v, %v; want the entry", slug, found, err)
	}
	return task
}

func TestMakeSketch(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("HeldTaskBecomesASketch", func(t *testing.T) {
		t.Parallel()
		b, _ := newTestBoard(t, withSketchVocabulary)
		mustUpsert(t, b, map[string]any{"slug": "base", "title": "Base", "kind": "task", "labels": bugLabels})
		mustUpsert(t, b, map[string]any{"slug": "grouping", "title": "Grouping", "kind": "project", "labels": bugLabels})
		mustUpsert(t, b, map[string]any{"slug": "motif", "title": "Motif", "kind": "task", "labels": []string{"bug", "board"}, "recipe": "motif", "motif_reason": "needs a Discussion", "depends_on": []string{"base"}, "run_settings": map[string]any{"loom": map[string]any{"code_max_bounces": 1}},
			"isolated": true, "profile": "light",
			"brief": "short", "body": "The body.", "issues": []int{3}})
		mustUpsert(t, b, map[string]any{"slug": "motif", "project": "grouping"})
		if err := b.SetRunStatus("motif", boardengine.RunStatus("running", "Discussion-Review")); err != nil {
			t.Fatalf("SetRunStatus() error = %v; want nil", err)
		}
		if err := b.StoreDecisionRecord("motif", []byte("record\n")); err != nil {
			t.Fatalf("StoreDecisionRecord() error = %v; want nil", err)
		}

		created := mustGetEntry(t, b, "motif").Created

		if err := b.MakeSketch("motif"); err != nil {
			t.Fatalf("MakeSketch() error = %v; want nil", err)
		}

		got := mustGetEntry(t, b, "motif")
		if !got.Created.Equal(created) || got.Revised.Before(created) {
			t.Errorf("entry created, revised = %v, %v; want created %v kept and revised not before it", got.Created, got.Revised, created)
		}
		if got.Kind != boardengine.KindNote || !slices.Equal(got.Labels, []string{boardengine.SketchType, "board"}) || got.Handle != "S1" {
			t.Errorf("entry kind, labels, handle = %q, %v, %q; want note, [sketch board], S1", got.Kind, got.Labels, got.Handle)
		}
		if got.Status != nil || got.Recipe != "" || len(got.DependsOn) != 0 || got.RunSettings != nil {
			t.Errorf("entry status, recipe, depends_on, run_settings = %v, %q, %v, %v; want none of them", got.Status, got.Recipe, got.DependsOn, got.RunSettings)
		}
		if !got.Discussed || got.Title != "Motif" {
			t.Errorf("entry discussed, title = %t, %q; want true, Motif", got.Discussed, got.Title)
		}
		if got.Isolated || got.Profile != "" {
			t.Errorf("entry isolated, profile = %t, %q; want both cleared", got.Isolated, got.Profile)
		}
		if got.Project != "grouping" || got.Brief != "short" || got.Body != "The body." || !slices.Equal(got.Issues, []int{3}) {
			t.Errorf("entry project, brief, body, issues = %q, %q, %q, %v; want grouping, short, The body., [3]", got.Project, got.Brief, got.Body, got.Issues)
		}

		const report = "# Report\n\nIt can be built.\n"
		mustUpsert(t, b, map[string]any{"slug": "study", "title": "Study", "kind": "task", "labels": []string{"bug", "board"}, "recipe": "darn", "profile": "groundwork",
			"depends_on": []string{"base"}, "brief": "short", "body": "The question."})
		// The run's later rows still set their status, and a re-run of the filing row writes the same report.
		for range 2 {
			if err := b.SetRunStatus("study", boardengine.RunStatus("running", "Dossier-File")); err != nil {
				t.Fatalf("SetRunStatus() error = %v; want nil", err)
			}
			if err := b.MakeDossier("study", report); err != nil {
				t.Fatalf("MakeDossier() error = %v; want nil", err)
			}
		}
		if err := b.SetRunStatus("study", boardengine.RunStatus("running", "Finalize")); err != nil {
			t.Fatalf("SetRunStatus() error = %v; want nil", err)
		}
		dossier := mustGetEntry(t, b, "study")
		if dossier.Kind != boardengine.KindNote || !slices.Equal(dossier.Labels, []string{boardengine.DossierType, "board"}) || dossier.Handle != "D1" {
			t.Errorf("dossier kind, labels, handle = %q, %v, %q; want note, [dossier board], D1", dossier.Kind, dossier.Labels, dossier.Handle)
		}
		if dossier.Status != nil || dossier.Recipe != "" || dossier.Profile != "" || len(dossier.DependsOn) != 0 {
			t.Errorf("dossier status, recipe, profile, depends_on = %v, %q, %q, %v; want none of them", dossier.Status, dossier.Recipe, dossier.Profile, dossier.DependsOn)
		}
		if dossier.Title != "Study" || dossier.Brief != "short" || dossier.Body != report {
			t.Errorf("dossier title, brief, body = %q, %q, %q; want Study, short, %q", dossier.Title, dossier.Brief, dossier.Body, report)
		}
	})

	t.Run("AbsentAndDoneEntriesStay", func(t *testing.T) {
		t.Parallel()
		b, _ := newTestBoard(t, withSketchVocabulary)
		mustUpsert(t, b, map[string]any{"slug": "landed", "title": "Landed", "kind": "task", "labels": bugLabels})
		done := "done"
		if err := b.SetStatus("landed", &done); err != nil {
			t.Fatalf("SetStatus() error = %v; want nil", err)
		}
		mustUpsert(t, b, map[string]any{"slug": "sketched", "title": "Sketched", "kind": "note", "labels": []string{boardengine.SketchType}})
		for _, slug := range []string{"absent", "landed", "sketched"} {
			if err := b.MakeSketch(slug); err != nil {
				t.Errorf("MakeSketch(%q) error = %v; want nil", slug, err)
			}
		}
		for _, slug := range []string{"absent", "landed"} {
			if err := b.MakeDossier(slug, "report"); !errors.Is(err, boardengine.ErrDossierRefused) {
				t.Errorf("MakeDossier(%q) error = %v; want ErrDossierRefused", slug, err)
			}
		}
		if got := mustGetEntry(t, b, "sketched"); !slices.Equal(got.Labels, []string{boardengine.SketchType}) || got.Kind != boardengine.KindNote {
			t.Errorf("sketched entry kind, labels = %q, %v; want note, [sketch]", got.Kind, got.Labels)
		}
		if got := mustGetEntry(t, b, "landed"); got.Kind != boardengine.KindTask {
			t.Errorf("done entry kind = %q; want task", got.Kind)
		}
	})

	t.Run("DependentKeepsWaitingOnASketchAndOnADossierUntilWorkNamesIt", func(t *testing.T) {
		t.Parallel()
		b, boardPath := newTestBoard(t, withSketchVocabulary)
		mustUpsert(t, b, map[string]any{"slug": "motif", "title": "Motif", "kind": "task", "labels": bugLabels})
		mustUpsert(t, b, map[string]any{"slug": "after", "title": "After", "kind": "task", "labels": bugLabels, "depends_on": []string{"motif"}})

		if err := b.MakeSketch("motif"); err != nil {
			t.Fatalf("MakeSketch() error = %v; want nil", err)
		}
		if got := mustGetEntry(t, b, "motif"); got.Kind != boardengine.KindNote {
			t.Errorf("entry kind = %q; want note", got.Kind)
		}
		if got := mustGetEntry(t, b, "after"); !slices.Equal(got.DependsOn, []string{"motif"}) {
			t.Errorf("dependent depends_on = %v; want [motif]", got.DependsOn)
		}

		dossiers := []string{"study", "survey"}
		for _, slug := range dossiers {
			mustUpsert(t, b, map[string]any{"slug": slug, "title": slug, "kind": "task", "labels": bugLabels})
			if err := b.MakeDossier(slug, "Report of "+slug+".\n"); err != nil {
				t.Fatalf("MakeDossier(%q) error = %v; want nil", slug, err)
			}
		}
		wantReports := func(want bool) {
			t.Helper()
			for _, slug := range dossiers {
				report, found, err := b.DossierReport(slug)
				if err != nil || found != want || (want && string(report) != "Report of "+slug+".\n") {
					t.Errorf("DossierReport(%q) = %q, %t, %v; want its whole report = %t", slug, report, found, err, want)
				}
			}
		}
		mustUpsert(t, b, map[string]any{"slug": "waiter", "title": "Waiter", "kind": "task", "labels": bugLabels, "depends_on": []string{"study"}})

		mustUpsert(t, b, map[string]any{"slug": "idea", "title": "Idea", "kind": "note", "labels": bugLabels, "dossiers": []string{"study"}})
		if got := mustGetEntry(t, b, "study"); got.Status != nil {
			t.Errorf("dossier status = %q; want it open while only a note names it", *got.Status)
		}

		alone := map[string]any{"slug": "alone", "title": "Alone", "kind": "task", "labels": bugLabels, "isolated": true, "dossiers": []string{"study"}}
		if _, err := b.UpsertTask(alone); err == nil || !strings.Contains(err.Error(), "isolated task") {
			t.Errorf("UpsertTask(%v) error = %v; want a refusal to move the wait onto an isolated task", alone, err)
		}

		if _, err := b.UpsertTasksBatch([]map[string]any{
			{"slug": "group", "title": "Group", "kind": "project", "labels": bugLabels, "body": "Conclusion.", "dossiers": []string{"study"}},
			{"slug": "part", "title": "Part", "kind": "task", "labels": bugLabels, "project": "group", "dossiers": []string{"study"}},
			{"slug": "sibling", "title": "Sibling", "kind": "task", "labels": bugLabels, "project": "group", "depends_on": []string{"study"}},
		}); err != nil {
			t.Fatalf("UpsertTasksBatch() error = %v; want nil", err)
		}
		if got := mustGetEntry(t, b, "study"); !boardengine.IsDoneStatus(got.Status) {
			t.Errorf("dossier status = %v; want done once a project names it", got.Status)
		}
		if got := mustGetEntry(t, b, "waiter").DependsOn; !slices.Equal(got, []string{"group"}) {
			t.Errorf("waiter depends_on = %v; want [group], the project the dossier led to", got)
		}
		if got := mustGetEntry(t, b, "sibling").DependsOn; !slices.Equal(got, []string{"part"}) {
			t.Errorf("sibling depends_on = %v; want [part], since it stands under the project itself", got)
		}
		part, _, err := b.MergeTasks([]string{"survey"}, map[string]any{"slug": "part"}, nil)
		if err != nil || !slices.Equal(part.Dossiers, dossiers) {
			t.Errorf("MergeTasks() dossiers, error = %v, %v; want %v, the merged dossier among them", part.Dossiers, err, dossiers)
		}
		for name, slug := range map[string]string{"Home.md": "study", "project-group.md": "survey", "proposal-group.md": "study"} {
			page, err := os.ReadFile(filepath.Join(boardPath, name))
			if link := "](" + boardengine.DossierReportRel(slug) + ")"; err != nil || !strings.Contains(string(page), link) {
				t.Errorf("%s = %q, %v; want a link holding %q", name, page, err, link)
			}
		}

		if _, err := b.Rename("study", "other"); err == nil || !strings.Contains(err.Error(), "way forward") {
			t.Errorf("Rename() of a dossier with a stored report error = %v; want a refusal with a way forward", err)
		}
		if pruned, err := b.Prune(true); err != nil || !slices.Equal(pruned.Removed, []string{"study"}) || len(pruned.DossierReports) != 0 {
			t.Errorf("Prune(true) = %+v, %v; want the closed dossier removed and no report", pruned, err)
		}
		wantReports(true)
		for _, refused := range []map[string]any{
			{"slug": "study", "title": "Again", "kind": "note", "labels": bugLabels},
			{"slug": "stray", "title": "Stray", "kind": "note", "labels": bugLabels, "dossiers": []string{"nothing"}},
		} {
			if _, err := b.UpsertTask(refused); err == nil || !strings.Contains(err.Error(), "way forward") {
				t.Errorf("UpsertTask(%v) error = %v; want a refusal with a way forward", refused, err)
			}
		}

		for _, slug := range []string{"sibling", "part", "group", "idea"} {
			if err := b.RemoveTask(slug); err != nil {
				t.Fatalf("RemoveTask(%q) error = %v; want nil", slug, err)
			}
		}
		for _, apply := range []bool{false, true} {
			wantReports(true)
			if pruned, err := b.Prune(apply); err != nil || !slices.Equal(pruned.DossierReports, dossiers) {
				t.Errorf("Prune(%t) dossier reports, error = %v, %v; want %v", apply, pruned.DossierReports, err, dossiers)
			}
		}
		wantReports(false)
	})
}

func TestRunLock_SketchExemptionIsTheWholeNetChange(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	running := boardengine.RunStatus("running", "Discussion-Review")
	vocab := boardengine.Vocabulary{Types: []string{boardengine.SketchType, boardengine.DossierType, "bug"}}
	before := boardengine.Task{Slug: "held", Title: "Held", Body: "Body", Kind: boardengine.KindTask, Labels: []string{"bug", "board"}, Recipe: "motif", Status: &running}
	sketch := func(edit func(*boardengine.Task)) boardengine.Task {
		now := boardengine.Task{Slug: "held", Title: "Held", Body: "Body", Kind: boardengine.KindNote, Labels: []string{boardengine.SketchType, "board"}}
		edit(&now)
		return now
	}
	dossier := func(edit func(*boardengine.Task)) boardengine.Task {
		return sketch(func(task *boardengine.Task) {
			task.Labels, task.Body = []string{boardengine.DossierType, "board"}, "Report"
			edit(task)
		})
	}
	tests := []struct {
		name    string
		after   boardengine.Task
		wantErr bool
	}{
		{"DossierWithItsReportAsTheBodyPasses", dossier(func(*boardengine.Task) {}), false},
		{"DossierWithATitleChangeIsRefused", dossier(func(task *boardengine.Task) { task.Title = "Renamed" }), true},
		{"DossierThatKeepsItsRunStatusIsRefused", dossier(func(task *boardengine.Task) { task.Status = &running }), true},
		{"PlainSketchPasses", sketch(func(*boardengine.Task) {}), false},
		{"SketchWithATitleChangeIsRefused", sketch(func(task *boardengine.Task) { task.Title = "Renamed" }), true},
		{"SketchWithABodyChangeIsRefused", sketch(func(task *boardengine.Task) { task.Body = "Rewritten" }), true},
		{"SketchThatKeepsItsRunStatusIsRefused", sketch(func(task *boardengine.Task) { task.Status = &running }), true},
		{"NoteWithoutTheSketchLabelIsRefused", sketch(func(task *boardengine.Task) { task.Labels = []string{"board"} }), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := boardengine.CheckRunLocks([]boardengine.Task{before}, []boardengine.Task{tt.after}, vocab, false, nil)
			if tt.wantErr != errors.Is(err, boardengine.ErrRunLocked) || (!tt.wantErr && err != nil) {
				t.Errorf("CheckRunLocks error = %v; want a refusal matching ErrRunLocked = %t", err, tt.wantErr)
			}
		})
	}
}

func TestPromoteToRecordWarning(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name       string
		clearStamp bool
		editBody   bool
		wantWarned bool
		notSketch  bool
	}{
		{"BodyEditedAfterTheStoreWarns", false, true, true, false},
		{"BodyUnchangedSinceTheStoreIsSilent", false, false, false, false},
		{"EditedBodyOfAnUnstampedEntryIsSilent", true, true, false, false},
		{"EditedBodyOfAStampedNonSketchIsSilent", false, true, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			b, boardPath := newTestBoard(t, withSketchVocabulary)
			labels := []string{boardengine.SketchType}
			if tt.notSketch {
				labels = bugLabels
			}
			mustUpsert(t, b, map[string]any{"slug": "idea", "title": "Idea", "kind": "note", "labels": labels, "body": "first body"})
			if err := b.StoreDecisionRecord("idea", []byte("record\n")); err != nil {
				t.Fatalf("StoreDecisionRecord() error = %v; want nil", err)
			}
			if tt.clearStamp {
				clearRecordStamps(t, filepath.Join(boardPath, "board.json"))
			}
			if tt.editBody {
				mustUpsert(t, b, map[string]any{"slug": "idea", "body": "second body"})
			}

			result, err := b.PromoteTo("idea", "", "", nil)

			if err != nil {
				t.Fatalf("PromoteTo() error = %v; want nil", err)
			}
			if result.Task.Kind != boardengine.KindTask {
				t.Errorf("PromoteTo() task kind = %q; want task", result.Task.Kind)
			}
			if !tt.wantWarned {
				if result.RecordWarning != "" {
					t.Errorf("PromoteTo() RecordWarning = %q; want empty", result.RecordWarning)
				}
				return
			}
			for _, want := range []string{"--record-file", "idea"} {
				if !strings.Contains(result.RecordWarning, want) {
					t.Errorf("PromoteTo() RecordWarning = %q; want it to contain %q", result.RecordWarning, want)
				}
			}
		})
	}
}

func TestUpsertTaskReportingRecordWarning(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name             string
		storeRecord      bool
		clearStamp       bool
		markDone         bool
		removeRecordFile bool
		// prior is upserted before the write under test when not nil.
		prior      map[string]any
		fields     map[string]any
		wantWarned bool
	}{
		{"BodyEditOfADiscussedTaskWarns", true, false, false, false, nil, map[string]any{"slug": "filed", "body": "second body"}, true},
		{"BodyEditOfAnUnstampedDiscussedTaskWarns", true, true, false, false, nil, map[string]any{"slug": "filed", "body": "second body"}, true},
		{"TitleEditOfADiscussedTaskIsSilent", true, false, false, false, nil, map[string]any{"slug": "filed", "title": "Renamed"}, false},
		{"BodyRestoredToTheStoredBodyIsSilent", true, false, false, false, map[string]any{"slug": "filed", "body": "second body"}, map[string]any{"slug": "filed", "body": "first body"}, false},
		{"BodyEditOfAnUndiscussedTaskIsSilent", false, false, false, false, nil, map[string]any{"slug": "filed", "body": "second body"}, false},
		{"BodyEditOfADoneDiscussedTaskIsSilent", true, false, true, false, nil, map[string]any{"slug": "filed", "body": "second body"}, false},
		{"BodyEditOfADiscussedTaskWithNoRecordFileIsSilent", true, false, false, true, nil, map[string]any{"slug": "filed", "body": "second body"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			b, boardPath := newTestBoard(t, withSketchVocabulary)
			mustUpsert(t, b, map[string]any{"slug": "filed", "title": "Filed", "kind": "task", "labels": bugLabels, "body": "first body"})
			if tt.storeRecord {
				if err := b.StoreDecisionRecord("filed", []byte("record\n")); err != nil {
					t.Fatalf("StoreDecisionRecord() error = %v; want nil", err)
				}
			}
			if tt.clearStamp {
				clearRecordStamps(t, filepath.Join(boardPath, "board.json"))
			}
			if tt.markDone {
				done := "done"
				if err := b.SetStatus("filed", &done); err != nil {
					t.Fatalf("SetStatus() error = %v; want nil", err)
				}
			}
			if tt.removeRecordFile {
				if err := os.Remove(filepath.Join(boardPath, boardengine.DecisionFileName("filed"))); err != nil {
					t.Fatalf("remove record file: %v", err)
				}
			}
			if tt.prior != nil {
				mustUpsert(t, b, tt.prior)
			}

			result, err := b.UpsertTaskReporting(tt.fields)

			if err != nil {
				t.Fatalf("UpsertTaskReporting(%v) error = %v; want nil", tt.fields, err)
			}
			if body, _ := tt.fields["body"].(string); body != "" && result.Task.Body != body {
				t.Errorf("UpsertTaskReporting(%v) task body = %q; want %q written", tt.fields, result.Task.Body, body)
			}
			if !tt.wantWarned {
				if result.RecordWarning != "" {
					t.Errorf("UpsertTaskReporting(%v) RecordWarning = %q; want empty", tt.fields, result.RecordWarning)
				}
				return
			}
			for _, want := range []string{`"filed"`, "--record-file", "lym loom decision add filed"} {
				if !strings.Contains(result.RecordWarning, want) {
					t.Errorf("UpsertTaskReporting(%v) RecordWarning = %q; want it to contain %q", tt.fields, result.RecordWarning, want)
				}
			}
		})
	}
}

// clearRecordStamps removes the `record_body_sha256` key from every entry of the `board.json` file at path.
func clearRecordStamps(t *testing.T, path string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(board.json) = %v; want nil", err)
	}
	var board map[string]any
	if err := json.Unmarshal(raw, &board); err != nil {
		t.Fatalf("Unmarshal(board.json) = %v; want nil", err)
	}
	entries, _ := board["entries"].([]any)
	for _, entry := range entries {
		delete(entry.(map[string]any), "record_body_sha256")
	}
	cleared, err := json.MarshalIndent(board, "", "  ")
	if err != nil {
		t.Fatalf("MarshalIndent(board) = %v; want nil", err)
	}
	if err := os.WriteFile(path, cleared, 0o644); err != nil {
		t.Fatalf("WriteFile(board.json) = %v; want nil", err)
	}
}

func TestDiscussedPromotion(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	sketch := func(t *testing.T, b *boardengine.Board, _ string) {
		t.Helper()
		mustUpsert(t, b, map[string]any{"slug": "idea", "title": "Idea", "kind": "note", "labels": []string{boardengine.SketchType}})
		if err := b.StoreDecisionRecord("idea", []byte("record\n")); err != nil {
			t.Fatalf("StoreDecisionRecord() error = %v; want nil", err)
		}
	}
	stripped := func(t *testing.T, b *boardengine.Board, boardPath string) {
		t.Helper()
		sketch(t, b, boardPath)
		mustUpsert(t, b, map[string]any{"slug": "idea", "labels": bugLabels})
	}
	recordMissing := func(t *testing.T, b *boardengine.Board, boardPath string) {
		t.Helper()
		stripped(t, b, boardPath)
		if err := os.Remove(filepath.Join(boardPath, boardengine.DecisionFileName("idea"))); err != nil {
			t.Fatalf("remove record file: %v", err)
		}
	}
	sketchRecordMissing := func(t *testing.T, b *boardengine.Board, boardPath string) {
		t.Helper()
		sketch(t, b, boardPath)
		if err := os.Remove(filepath.Join(boardPath, boardengine.DecisionFileName("idea"))); err != nil {
			t.Fatalf("remove record file: %v", err)
		}
	}
	sketchWithDependency := func(t *testing.T, b *boardengine.Board, boardPath string) {
		t.Helper()
		mustUpsert(t, b, map[string]any{"slug": "dep", "title": "Dep", "kind": "task", "labels": bugLabels})
		sketch(t, b, boardPath)
	}
	noteWithDependency := func(t *testing.T, b *boardengine.Board, _ string) {
		t.Helper()
		mustUpsert(t, b, map[string]any{"slug": "dep", "title": "Dep", "kind": "task", "labels": bugLabels})
		mustUpsert(t, b, map[string]any{"slug": "idea", "title": "Idea", "kind": "note", "labels": bugLabels})
	}
	promote := func(selector any, recipe string) func(b *boardengine.Board) error {
		return func(b *boardengine.Board) error {
			_, err := b.PromoteTo(selector, recipe, "", nil)
			return err
		}
	}
	promoteTo := func(recipe string) func(b *boardengine.Board) error {
		return promote("idea", recipe)
	}
	promoteWaitingOnDep := func(b *boardengine.Board) error {
		_, err := b.PromoteTo("idea", "", "", []string{"dep"})
		return err
	}
	promoteToDarnWaitingOnDep := func(b *boardengine.Board) error {
		_, err := b.PromoteTo("idea", "darn", "", []string{"dep"})
		return err
	}
	wayForward := `lym board promote '{"slug":"idea"}'`
	raddleWaitRefusal := []string{`"idea" is a raddle task`, `"dep" in its depends_on is refused`, `"depends_on":[]`}

	tests := []struct {
		name  string
		setup func(t *testing.T, b *boardengine.Board, boardPath string)
		act   func(b *boardengine.Board) error
		// wantErr lists substrings of the refusal; nil means the write is admitted.
		wantErr       []string
		wantKind      string
		wantRecipe    string
		wantDraft     bool
		wantSketch    bool
		wantDiscussed bool
		wantRecord    bool
		wantDependsOn []string
	}{
		{
			name: "PromoteOfASketchWithDependsOnIsRefused", setup: sketchWithDependency, act: promoteWaitingOnDep,
			wantErr:  raddleWaitRefusal,
			wantKind: boardengine.KindNote, wantSketch: true, wantDiscussed: true, wantRecord: true,
		},
		{
			name: "SetDepsOnARaddleTaskIsRefused", setup: sketchWithDependency,
			act: func(b *boardengine.Board) error {
				if err := promoteTo("")(b); err != nil {
					return err
				}
				_, err := b.SetDeps("idea", []string{"dep"})
				return err
			},
			wantErr:  raddleWaitRefusal,
			wantKind: boardengine.KindTask, wantRecipe: shedrun.RecipeRaddle, wantSketch: true, wantDiscussed: true, wantRecord: true,
		},
		{
			name: "DependsOnOfAnEntryAlreadyATaskIsRefused", setup: sketchWithDependency,
			act: func(b *boardengine.Board) error {
				if err := promoteTo("")(b); err != nil {
					return err
				}
				return promoteWaitingOnDep(b)
			},
			wantErr:  []string{`"idea" is a task already`, "lym board set-deps"},
			wantKind: boardengine.KindTask, wantRecipe: shedrun.RecipeRaddle, wantSketch: true, wantDiscussed: true, wantRecord: true,
		},
		{
			name: "DependsOnEqualToATasksOwnIsANoOp", setup: noteWithDependency,
			act: func(b *boardengine.Board) error {
				if err := promoteToDarnWaitingOnDep(b); err != nil {
					return err
				}
				return promoteToDarnWaitingOnDep(b)
			},
			wantKind: boardengine.KindTask, wantRecipe: "darn", wantDraft: true,
			wantDependsOn: []string{"dep"},
		},
		{
			name: "EmptyDependsOnOnATaskWithDependenciesIsRefused", setup: noteWithDependency,
			act: func(b *boardengine.Board) error {
				if err := promoteToDarnWaitingOnDep(b); err != nil {
					return err
				}
				_, err := b.PromoteTo("idea", "", "", []string{})
				return err
			},
			wantErr:  []string{`"idea" is a task already`, "lym board set-deps"},
			wantKind: boardengine.KindTask, wantRecipe: "darn", wantDraft: true,
			wantDependsOn: []string{"dep"},
		},
		{
			name: "RaddlePromoteOfASketch", setup: sketch, act: promoteTo(shedrun.RecipeRaddle),
			wantKind: boardengine.KindTask, wantRecipe: shedrun.RecipeRaddle, wantSketch: true, wantDiscussed: true, wantRecord: true,
		},
		{
			name: "RaddlePromoteOfAStrippedNote", setup: stripped, act: promoteTo(shedrun.RecipeRaddle),
			wantKind: boardengine.KindTask, wantRecipe: shedrun.RecipeRaddle, wantSketch: true, wantDiscussed: true, wantRecord: true,
		},
		{
			name: "PlainPromoteOfASketchTakesRaddle", setup: sketch, act: promoteTo(""),
			wantKind: boardengine.KindTask, wantRecipe: shedrun.RecipeRaddle, wantSketch: true, wantDiscussed: true, wantRecord: true,
		},
		{
			name: "PlainPromoteOfASketchByHandleTakesRaddle", setup: sketch, act: promote(boardengine.Handle("S1"), ""),
			wantKind: boardengine.KindTask, wantRecipe: shedrun.RecipeRaddle, wantSketch: true, wantDiscussed: true, wantRecord: true,
		},
		{
			name: "PlainPromoteOfAStrippedNoteTakesRaddle", setup: stripped, act: promoteTo(""),
			wantKind: boardengine.KindTask, wantRecipe: shedrun.RecipeRaddle, wantSketch: true, wantDiscussed: true, wantRecord: true,
		},
		{
			name: "DarnPromoteOfASketchIsRefusedByTheLabelRule", setup: sketch, act: promoteTo("darn"),
			wantErr:  []string{wayForward},
			wantKind: boardengine.KindNote, wantSketch: true, wantDiscussed: true, wantRecord: true,
		},
		{
			name: "DarnPromoteOfAStrippedNoteIsRefused", setup: stripped, act: promoteTo("darn"),
			wantErr:  []string{"discussed note with a stored decision record", wayForward},
			wantKind: boardengine.KindNote, wantDiscussed: true, wantRecord: true,
		},
		{
			name: "UpsertToADarnTaskOfASketchIsRefusedByTheLabelRule", setup: sketch,
			act: func(b *boardengine.Board) error {
				_, err := b.UpsertTask(map[string]any{"slug": "idea", "kind": "task", "recipe": "darn"})
				return err
			},
			wantErr:  []string{wayForward},
			wantKind: boardengine.KindNote, wantSketch: true, wantDiscussed: true, wantRecord: true,
		},
		{
			name: "NoteWithAMissingRecordFileIsNotJudged", setup: recordMissing, act: promoteTo("darn"),
			wantKind: boardengine.KindTask, wantRecipe: "darn", wantDraft: true, wantDiscussed: true,
		},
		{
			name: "PlainPromoteOfANoteWithAMissingRecordFileTakesNoRecipe", setup: recordMissing, act: promoteTo(""),
			wantKind: boardengine.KindTask, wantDraft: true, wantDiscussed: true,
		},
		{
			name: "PlainPromoteOfASketchWithAMissingRecordFileTakesRaddle", setup: sketchRecordMissing, act: promoteTo(""),
			wantKind: boardengine.KindTask, wantRecipe: shedrun.RecipeRaddle, wantSketch: true, wantDiscussed: true,
		},
		{
			name: "DarnPromoteOfAnUndiscussedNote",
			setup: func(t *testing.T, b *boardengine.Board, _ string) {
				t.Helper()
				mustUpsert(t, b, map[string]any{"slug": "idea", "title": "Idea", "kind": "note", "labels": bugLabels})
			},
			act:      promoteTo("darn"),
			wantKind: boardengine.KindTask, wantRecipe: "darn", wantDraft: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			b, boardPath := newTestBoard(t, withSketchVocabulary)
			tt.setup(t, b, boardPath)

			err := tt.act(b)
			if tt.wantErr == nil && err != nil {
				t.Fatalf("write error = %v; want nil", err)
			}
			if tt.wantErr != nil && err == nil {
				t.Fatalf("write error = nil; want a refusal containing %v", tt.wantErr)
			}
			for _, want := range tt.wantErr {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("write error = %q; want it to contain %q", err, want)
				}
			}

			got := mustGetEntry(t, b, "idea")
			if got.Kind != tt.wantKind || got.Recipe != tt.wantRecipe {
				t.Errorf("entry kind, recipe = %q, %q; want %q, %q", got.Kind, got.Recipe, tt.wantKind, tt.wantRecipe)
			}
			if draft := got.Status != nil && *got.Status == boardengine.StatusDraft; draft != tt.wantDraft || (!tt.wantDraft && got.Status != nil) {
				t.Errorf("entry status = %v; want draft = %t, otherwise none", got.Status, tt.wantDraft)
			}
			if sketched := slices.Contains(got.Labels, boardengine.SketchType); sketched != tt.wantSketch {
				t.Errorf("entry labels = %v; want the sketch label = %t", got.Labels, tt.wantSketch)
			}
			if !slices.Equal(got.DependsOn, tt.wantDependsOn) {
				t.Errorf("entry depends_on = %v; want %v", got.DependsOn, tt.wantDependsOn)
			}
			if got.Discussed != tt.wantDiscussed {
				t.Errorf("entry discussed = %t; want %t", got.Discussed, tt.wantDiscussed)
			}
			if _, held, err := b.DecisionRecord("idea"); err != nil || held != tt.wantRecord {
				t.Errorf("DecisionRecord() held, error = %t, %v; want held = %t", held, err, tt.wantRecord)
			}
			if boardengine.IsSketch(got.Kind, got.Labels) != (tt.wantKind == boardengine.KindNote && tt.wantSketch) {
				t.Errorf("IsSketch(%q, %v) = %t; want it true only for the Sketch note left as it was", got.Kind, got.Labels, !(tt.wantKind == boardengine.KindNote && tt.wantSketch))
			}
		})
	}
}
