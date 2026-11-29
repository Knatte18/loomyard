// board_test.go unit-tests the Board facade in board.go against a temp board with git skipped.

package boardengine_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	flock "github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// testTypes and testLabels are the vocabulary every facade test's Config carries.
// bugLabels is a valid label set for an entry.
var (
	testTypes  = []boardengine.Label{{Name: "bug"}, {Name: "enhancement"}}
	testLabels = []boardengine.Label{{Name: "undecided"}}
	bugLabels  = []string{"bug"}
)

// TestUpsertTask checks that creating a task through the facade writes both board.json and Home.md.
func TestUpsertTask(t *testing.T) {
	tiergate.Require(t, 0)
	boardPath := t.TempDir()
	cfg := boardengine.Config{Path: boardPath, Readme: "Home.md", DesignPrefix: "proposal-", Types: testTypes, Labels: testLabels, SkipGit: true}
	w := boardengine.New(cfg)

	task, err := w.UpsertTask(map[string]any{
		"slug":   "test-task",
		"title":  "Test Task",
		"labels": bugLabels,
	})
	if err != nil {
		t.Fatalf("UpsertTask failed: %v", err)
	}

	if task.Slug != "test-task" || task.Title != "Test Task" {
		t.Fatalf("Task not created correctly: %+v", task)
	}

	boardJSONPath := filepath.Join(boardPath, "board.json")
	if _, err := os.Stat(boardJSONPath); err != nil {
		t.Fatalf("board.json not created: %v", err)
	}

	homePath := filepath.Join(boardPath, "Home.md")
	if _, err := os.Stat(homePath); err != nil {
		t.Fatalf("Home.md not created: %v", err)
	}
}

// TestUpsertTaskUnconfiguredOutputsFailsBeforeWriting checks the fail-fast guard in boardCriticalSection:
// a Board built without output filenames, as with the --board-path flag, must reject a write before touching disk.
func TestUpsertTaskUnconfiguredOutputsFailsBeforeWriting(t *testing.T) {
	tiergate.Require(t, 0)
	boardPath := t.TempDir()
	cfg := boardengine.Config{Path: boardPath, SkipGit: true}
	w := boardengine.New(cfg)

	_, err := w.UpsertTask(map[string]any{"slug": "test-task", "title": "Test Task"})
	if err == nil {
		t.Fatalf("UpsertTask without configured outputs should error")
	}

	// Saving board.json first would leave a half-applied write;
	// the guard must fire before any disk mutation.
	if _, statErr := os.Stat(filepath.Join(boardPath, "board.json")); !os.IsNotExist(statErr) {
		t.Fatalf("board.json must not be created on a rejected write; stat err = %v", statErr)
	}
}

// TestPrimeOwnerReadAndRendered pins Board.PrimeOwner for an absent board directory and a recorded owner,
// and that the README a write renders states the recorded prime owner.
func TestPrimeOwnerReadAndRendered(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	missing := filepath.Join(t.TempDir(), "absent")
	absent := boardengine.New(boardengine.Config{Path: missing, Readme: "Home.md", DesignPrefix: "proposal-", Types: testTypes, Labels: testLabels, SkipGit: true})
	if got, err := absent.PrimeOwner(); err != nil || got != "" {
		t.Errorf("PrimeOwner() on an absent board directory = %q, %v; want empty and no error", got, err)
	}

	boardPath := t.TempDir()
	seed := `{"version":1,"prime_owner":"neve","entries":[{"id":0,"slug":"proj","title":"Proj","kind":"project","labels":["bug"]}]}`
	if err := os.WriteFile(filepath.Join(boardPath, "board.json"), []byte(seed), 0o644); err != nil {
		t.Fatalf("seed board.json: %v", err)
	}
	w := boardengine.New(boardengine.Config{Path: boardPath, Readme: "Home.md", DesignPrefix: "proposal-", Types: testTypes, Labels: testLabels, SkipGit: true})
	if got, err := w.PrimeOwner(); err != nil || got != "neve" {
		t.Errorf("PrimeOwner() = %q, %v; want neve and no error", got, err)
	}
	listed, err := w.ListTasksBrief(nil)
	if err != nil || len(listed) != 1 || listed[0].Slug != "proj" || listed[0].OwnerMachine != "neve" {
		t.Errorf("ListTasksBrief() = %+v, %v; want the unowned project listed with the prime owner neve", listed, err)
	}
	if _, err := w.UpsertTask(map[string]any{"slug": "test-task", "title": "Test Task", "labels": bugLabels}); err != nil {
		t.Fatalf("UpsertTask failed: %v", err)
	}
	readme, err := os.ReadFile(filepath.Join(boardPath, "Home.md"))
	if err != nil {
		t.Fatalf("read Home.md: %v", err)
	}
	if !strings.Contains(string(readme), "Prime owner: `neve`.\n") {
		t.Errorf("Home.md = %q; want it to state the prime owner neve", readme)
	}
}

func TestRerender(t *testing.T) {
	tiergate.Require(t, 0)
	boardPath := t.TempDir()
	cfg := boardengine.Config{Path: boardPath, Readme: "Home.md", DesignPrefix: "proposal-", Types: testTypes, Labels: testLabels, SkipGit: true}
	w := boardengine.New(cfg)

	// (d) Writes all output files without error on empty store
	err := w.Rerender()
	if err != nil {
		t.Fatalf("Rerender failed: %v", err)
	}

	// Check that Home.md exists
	homePath := filepath.Join(boardPath, "Home.md")

	if _, err := os.Stat(homePath); err != nil {
		t.Fatalf("Home.md not created: %v", err)
	}
}

// TestHealthCheck asserts HealthCheck passes while a store file is readable, whatever its content;
// it fails for an absent board dir or no store file.
func TestHealthCheck(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// boardDirAbsent points the board at a directory that does not exist.
		boardDirAbsent bool
		// upsert writes a task through the facade, which creates board.json.
		upsert  bool
		files   map[string]string
		wantErr bool
	}{
		{name: "healthy board", upsert: true},
		{name: "board dir absent", boardDirAbsent: true, wantErr: true},
		{name: "no store file", wantErr: true},
		{name: "legacy file alone", files: map[string]string{"notes.json": "[]"}},
		{name: "corrupt but readable board.json", files: map[string]string{"board.json": "{invalid json"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			boardPath := t.TempDir()
			if tt.boardDirAbsent {
				boardPath = filepath.Join(boardPath, "nonexistent")
			}
			w := boardengine.New(boardengine.Config{Path: boardPath, Readme: "Home.md", DesignPrefix: "proposal-", Types: testTypes, Labels: testLabels, SkipGit: true})
			if tt.upsert {
				if _, err := w.UpsertTask(map[string]any{"slug": "test-task", "title": "Test Task", "labels": bugLabels}); err != nil {
					t.Fatalf("UpsertTask failed: %v", err)
				}
			}
			for name, content := range tt.files {
				if err := os.WriteFile(filepath.Join(boardPath, name), []byte(content), 0o644); err != nil {
					t.Fatalf("write %s: %v", name, err)
				}
			}

			if err := w.HealthCheck(); (err != nil) != tt.wantErr {
				t.Fatalf("HealthCheck error = %v; wantErr %v", err, tt.wantErr)
			}
		})
	}
}

// legacyTasksJSON and legacyNotesJSON are pre-upgrade store files: one task and one note, both with id 0.
const (
	legacyTasksJSON = `[{"id":0,"slug":"alpha","title":"Alpha","depends_on":[],"isolated":false,"deferred":false,"brief":"","body":"","type":"tapestry"}]`
	legacyNotesJSON = `[{"id":0,"slug":"idea","title":"Idea","depends_on":[],"isolated":false,"deferred":false,"brief":"","body":""}]`
)

func newLegacyBoard(t *testing.T, files map[string]string) (*boardengine.Board, string) {
	t.Helper()
	boardPath := t.TempDir()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(boardPath, name), []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	cfg := boardengine.Config{Path: boardPath, Readme: "Home.md", DesignPrefix: "proposal-", Types: testTypes, Labels: testLabels, SkipGit: true}
	return boardengine.New(cfg), boardPath
}

// dataFiles returns every file in dir except the *.swaplock and *.lock scratch files a locked read or write creates.
func dataFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	files := map[string]string{}
	for _, e := range entries {
		if e.IsDir() || strings.HasSuffix(e.Name(), ".swaplock") || strings.HasSuffix(e.Name(), ".lock") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatalf("read %s: %v", e.Name(), err)
		}
		files[e.Name()] = string(data)
	}
	return files
}

func assertSameFiles(t *testing.T, before, after map[string]string) {
	t.Helper()
	if len(before) != len(after) {
		t.Errorf("file set changed: before %d files, after %d files", len(before), len(after))
	}
	for name, content := range before {
		if after[name] != content {
			t.Errorf("%s changed\nbefore: %s\nafter:  %s", name, content, after[name])
		}
	}
}

func TestLegacyBoardReadsMigratedWithoutWriting(t *testing.T) {
	tiergate.Require(t, 0)
	w, boardPath := newLegacyBoard(t, map[string]string{"tasks.json": legacyTasksJSON, "notes.json": legacyNotesJSON})
	before := dataFiles(t, boardPath)

	tasks, err := w.ListTasksFull()
	if err != nil {
		t.Fatalf("ListTasksFull: %v", err)
	}
	if len(tasks) != 2 {
		t.Fatalf("expected 2 migrated entries, got %d: %+v", len(tasks), tasks)
	}
	got := map[string]boardengine.Task{}
	for _, task := range tasks {
		got[task.Slug] = task
	}
	if got["alpha"].Kind != boardengine.KindTask || got["alpha"].Recipe != "tapestry" {
		t.Errorf("alpha: kind=%q recipe=%q; want task recipe tapestry", got["alpha"].Kind, got["alpha"].Recipe)
	}
	if got["idea"].Kind != boardengine.KindNote {
		t.Errorf("idea: kind=%q; want note", got["idea"].Kind)
	}
	if got["alpha"].ID == got["idea"].ID {
		t.Errorf("migrated entries share id %d", got["alpha"].ID)
	}
	if _, found, err := w.GetTask("idea"); err != nil || !found {
		t.Errorf("GetTask(idea) found=%v err=%v; want found", found, err)
	}
	if _, err := w.ListTasksBrief(nil); err != nil {
		t.Errorf("ListTasksBrief: %v", err)
	}
	found, err := w.Find("IDEA", nil)
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	if len(found) != 1 || found[0].Slug != "idea" {
		t.Errorf("Find(IDEA) = %+v; want only idea", found)
	}

	assertSameFiles(t, before, dataFiles(t, boardPath))
	if _, err := os.Stat(filepath.Join(boardPath, "board.json")); !os.IsNotExist(err) {
		t.Errorf("board.json must stay absent after a read; stat err = %v", err)
	}
}

// TestFirstWriteCreatesBoardJSONAndLeavesLegacyFilesAlone asserts a first write creates board.json;
// it keeps the legacy files byte-identical, and it creates none on a board that had none.
func TestFirstWriteCreatesBoardJSONAndLeavesLegacyFilesAlone(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name        string
		files       map[string]string
		wantEntries int
	}{
		{"legacy files present", map[string]string{"tasks.json": legacyTasksJSON, "notes.json": legacyNotesJSON}, 3},
		{"fresh board", nil, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			w, boardPath := newLegacyBoard(t, tt.files)

			if _, err := w.UpsertTask(map[string]any{"slug": "beta", "title": "Beta", "labels": bugLabels}); err != nil {
				t.Fatalf("UpsertTask: %v", err)
			}

			files := dataFiles(t, boardPath)
			if _, ok := files["board.json"]; !ok {
				t.Fatalf("board.json not created")
			}
			for _, legacy := range []string{"tasks.json", "notes.json"} {
				want, existed := tt.files[legacy]
				got, ok := files[legacy]
				if ok != existed || got != want {
					t.Errorf("%s = %q (present %v); want %q (present %v), left as it was", legacy, got, ok, want, existed)
				}
			}
			tasks, err := w.ListTasksFull()
			if err != nil || len(tasks) != tt.wantEntries {
				t.Errorf("ListTasksFull = %d entries, err %v; want %d", len(tasks), err, tt.wantEntries)
			}
		})
	}
}

func TestDuplicateLegacySlugRefusesReadsAndWrites(t *testing.T) {
	tiergate.Require(t, 0)
	dupNotes := `[{"id":5,"slug":"alpha","title":"Dup","depends_on":[]}]`
	w, boardPath := newLegacyBoard(t, map[string]string{"tasks.json": legacyTasksJSON, "notes.json": dupNotes})
	before := dataFiles(t, boardPath)

	if _, _, err := w.GetTask("alpha"); err == nil || !strings.Contains(err.Error(), "alpha") {
		t.Errorf("GetTask error = %v; want one naming alpha", err)
	}
	if _, err := w.ListTasksBrief(nil); err == nil || !strings.Contains(err.Error(), "alpha") {
		t.Errorf("ListTasksBrief error = %v; want one naming alpha", err)
	}
	if _, err := w.UpsertTask(map[string]any{"slug": "beta", "title": "Beta", "labels": bugLabels}); err == nil || !strings.Contains(err.Error(), "alpha") {
		t.Errorf("UpsertTask error = %v; want one naming alpha", err)
	}

	assertSameFiles(t, before, dataFiles(t, boardPath))
}

func TestReadFoldsLegacyDoneWithoutWriting(t *testing.T) {
	tiergate.Require(t, 0)
	w, boardPath := newLegacyBoard(t, nil)
	if _, err := w.UpsertTask(map[string]any{"slug": "alpha", "title": "Alpha", "labels": bugLabels}); err != nil {
		t.Fatalf("UpsertTask: %v", err)
	}
	doneTasks := `[{"id":0,"slug":"alpha","title":"Alpha","depends_on":[],"status":"done"}]`
	if err := os.WriteFile(filepath.Join(boardPath, "tasks.json"), []byte(doneTasks), 0o644); err != nil {
		t.Fatalf("write tasks.json: %v", err)
	}
	before := dataFiles(t, boardPath)

	task, found, err := w.GetTask("alpha")
	if err != nil || !found {
		t.Fatalf("GetTask found=%v err=%v", found, err)
	}
	if task.Status == nil || *task.Status != "done" {
		t.Errorf("alpha status = %v; want done", task.Status)
	}

	assertSameFiles(t, before, dataFiles(t, boardPath))
}

// TestPreUpgradeDoneMarkSurvivesNewWrite plays a pre-upgrade binary's SetStatus (rewrite tasks.json under board.lock)
// and checks the next new-binary write keeps the entry done in board.json.
func TestPreUpgradeDoneMarkSurvivesNewWrite(t *testing.T) {
	tiergate.Require(t, 0)
	w, boardPath := newLegacyBoard(t, map[string]string{"tasks.json": legacyTasksJSON})
	if _, err := w.UpsertTask(map[string]any{"slug": "beta", "title": "Beta", "labels": bugLabels}); err != nil {
		t.Fatalf("UpsertTask beta: %v", err)
	}

	type legacyRec struct {
		ID        int      `json:"id"`
		Slug      string   `json:"slug"`
		Title     string   `json:"title"`
		DependsOn []string `json:"depends_on"`
		Status    string   `json:"status,omitempty"`
	}
	boardLockPath, err := fabricengine.BoltLockPath(boardPath, fabricengine.BoardWriteLockFile)
	if err != nil {
		t.Fatalf("locate board.lock: %v", err)
	}
	l, err := flock.AcquireWriteLock(boardLockPath)
	if err != nil {
		t.Fatalf("acquire board.lock: %v", err)
	}
	tasksPath := filepath.Join(boardPath, "tasks.json")
	err = state.WriteJSON(tasksPath, tasksPath+".swaplock", []legacyRec{{ID: 0, Slug: "alpha", Title: "Alpha", DependsOn: []string{}, Status: "done"}})
	l.Release()
	if err != nil {
		t.Fatalf("pre-upgrade SetStatus: %v", err)
	}

	if _, err := w.UpsertTask(map[string]any{"slug": "gamma", "title": "Gamma", "labels": bugLabels}); err != nil {
		t.Fatalf("UpsertTask gamma: %v", err)
	}

	raw, err := os.ReadFile(filepath.Join(boardPath, "board.json"))
	if err != nil {
		t.Fatalf("read board.json: %v", err)
	}
	var file struct {
		Entries []struct {
			Slug   string  `json:"slug"`
			Status *string `json:"status"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatalf("unmarshal board.json: %v", err)
	}
	for _, e := range file.Entries {
		if e.Slug == "alpha" {
			if e.Status == nil || *e.Status != "done" {
				t.Errorf("alpha status in board.json = %v; want done", e.Status)
			}
			return
		}
	}
	t.Errorf("alpha missing from board.json: %s", raw)
}

func TestPromoteMakesNoteATaskAndIsIdempotent(t *testing.T) {
	tiergate.Require(t, 0)
	w, boardPath := newLegacyBoard(t, nil)
	if _, err := w.UpsertTask(map[string]any{"slug": "idea", "title": "Idea", "labels": bugLabels}); err != nil {
		t.Fatalf("UpsertTask: %v", err)
	}

	promoted, err := w.Promote("idea")
	if err != nil {
		t.Fatalf("Promote: %v", err)
	}
	if promoted.Kind != boardengine.KindTask {
		t.Errorf("promoted kind = %q; want task", promoted.Kind)
	}
	got, found, err := w.GetTask("idea")
	if err != nil || !found || got.Kind != boardengine.KindTask {
		t.Errorf("GetTask = %+v found=%v err=%v; want persisted kind task", got, found, err)
	}

	before := dataFiles(t, boardPath)
	boardJSON := filepath.Join(boardPath, "board.json")
	infoBefore, err := os.Stat(boardJSON)
	if err != nil {
		t.Fatalf("stat board.json: %v", err)
	}
	again, err := w.Promote("idea")
	if err != nil {
		t.Fatalf("second Promote: %v", err)
	}
	if again.Kind != boardengine.KindTask || again.Slug != "idea" {
		t.Errorf("second Promote = %+v; want idea unchanged as a task", again)
	}
	assertSameFiles(t, before, dataFiles(t, boardPath))
	infoAfter, err := os.Stat(boardJSON)
	if err != nil || !infoAfter.ModTime().Equal(infoBefore.ModTime()) {
		t.Errorf("board.json was rewritten by promoting a task: before %v, after %v, err %v", infoBefore.ModTime(), infoAfter.ModTime(), err)
	}

	if _, err := w.Promote("ghost"); err == nil {
		t.Errorf("Promote of a missing entry should fail")
	}
}

// TestPromotePreservesRecipeAndLabels checks that promoting an entry to a task keeps its recipe and labels;
// an id selects the entry the same way a slug does.
func TestPromotePreservesRecipeAndLabels(t *testing.T) {
	tiergate.Require(t, 0)
	w, _ := newLegacyBoard(t, nil)
	created, err := w.UpsertTask(map[string]any{"slug": "typed", "title": "Typed", "recipe": "batten", "labels": []string{"bug", "undecided"}})
	if err != nil {
		t.Fatalf("UpsertTask: %v", err)
	}

	promoted, err := w.Promote(created.ID)
	if err != nil {
		t.Fatalf("Promote: %v", err)
	}
	if promoted.Recipe != "batten" || promoted.Kind != boardengine.KindTask || len(promoted.Labels) != 2 || promoted.Labels[0] != "bug" || promoted.Labels[1] != "undecided" {
		t.Errorf("promoted = recipe %q kind %q labels %v; want batten task [bug undecided]", promoted.Recipe, promoted.Kind, promoted.Labels)
	}
}

// TestBoardRefusesUnconfiguredLabel checks that a config-built Board validates labels on every write;
// a status write is validated too.
func TestBoardRefusesUnconfiguredLabel(t *testing.T) {
	tiergate.Require(t, 0)
	w, boardPath := newLegacyBoard(t, nil)
	_, err := w.UpsertTask(map[string]any{"slug": "x", "title": "X", "labels": []string{"bug", "mystery"}})
	if err == nil || !strings.Contains(err.Error(), "mystery") || !strings.Contains(err.Error(), "board.yaml") {
		t.Errorf("expected refusal naming mystery and board.yaml, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(boardPath, "board.json")); !os.IsNotExist(statErr) {
		t.Errorf("a refused write must not create board.json; stat err = %v", statErr)
	}

	// An entry whose label left board.yaml cannot take a status write either.
	stale, staleDir := newLegacyBoard(t, nil)
	if _, err := stale.UpsertTask(map[string]any{"slug": "x", "title": "X", "labels": bugLabels}); err != nil {
		t.Fatal(err)
	}
	narrowed := boardengine.New(boardengine.Config{Path: staleDir, Readme: "Home.md", DesignPrefix: "proposal-", Types: []boardengine.Label{{Name: "enhancement"}}, SkipGit: true})
	done := "done"
	if err := narrowed.SetStatus("x", &done); err == nil || !strings.Contains(err.Error(), `"bug"`) {
		t.Errorf("expected status write refused naming bug, got %v", err)
	}
}

func TestPruneRemovesDoneEntryAndDesignDocKeepsAbandoned(t *testing.T) {
	tiergate.Require(t, 0)
	w, boardPath := newLegacyBoard(t, nil)
	for _, slug := range []string{"finished", "dropped"} {
		if _, err := w.UpsertTask(map[string]any{"slug": slug, "title": slug, "labels": bugLabels, "body": "design of " + slug}); err != nil {
			t.Fatalf("UpsertTask %s: %v", slug, err)
		}
	}
	done, abandoned := "done", "abandoned"
	if err := w.SetStatus("finished", &done); err != nil {
		t.Fatalf("SetStatus done: %v", err)
	}
	if err := w.SetStatus("dropped", &abandoned); err != nil {
		t.Fatalf("SetStatus abandoned: %v", err)
	}
	if _, err := os.Stat(filepath.Join(boardPath, "proposal-finished.md")); err != nil {
		t.Fatalf("design doc missing before prune: %v", err)
	}

	boardJSONBefore, err := os.ReadFile(filepath.Join(boardPath, "board.json"))
	if err != nil {
		t.Fatalf("read board.json: %v", err)
	}
	dry, err := w.Prune(false)
	if err != nil {
		t.Fatalf("Prune(false): %v", err)
	}
	if len(dry) != 1 || dry[0] != "finished" {
		t.Errorf("dry run reported %v; want [finished]", dry)
	}
	if _, found, _ := w.GetTask("finished"); !found {
		t.Errorf("dry run removed the done entry")
	}
	if _, err := os.Stat(filepath.Join(boardPath, "proposal-finished.md")); err != nil {
		t.Errorf("dry run removed the design doc: %v", err)
	}
	if boardJSONAfter, err := os.ReadFile(filepath.Join(boardPath, "board.json")); err != nil || string(boardJSONAfter) != string(boardJSONBefore) {
		t.Errorf("dry run changed board.json (read err %v)", err)
	}

	removed, err := w.Prune(true)
	if err != nil {
		t.Fatalf("Prune: %v", err)
	}
	if len(removed) != 1 || removed[0] != "finished" {
		t.Errorf("removed = %v; want [finished]", removed)
	}
	if _, err := os.Stat(filepath.Join(boardPath, "proposal-finished.md")); !os.IsNotExist(err) {
		t.Errorf("design doc of pruned entry must be gone; stat err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(boardPath, "proposal-dropped.md")); err != nil {
		t.Errorf("design doc of abandoned entry must stay: %v", err)
	}
	if _, found, _ := w.GetTask("dropped"); !found {
		t.Errorf("abandoned entry must survive prune")
	}
}

func TestRetireLegacyFoldsDoneMarkAndRemovesLegacyFiles(t *testing.T) {
	tiergate.Require(t, 0)
	doneTasks := `[{"id":0,"slug":"alpha","title":"Alpha","depends_on":[],"status":"done"}]`
	w, boardPath := newLegacyBoard(t, map[string]string{"tasks.json": doneTasks, "notes.json": legacyNotesJSON})
	// A locked read or write leaves swap locks beside the legacy files.
	for _, name := range []string{"tasks.json.swaplock", "notes.json.swaplock"} {
		if err := os.WriteFile(filepath.Join(boardPath, name), nil, 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	wantFiles := []string{"tasks.json", "notes.json"}
	dry, err := w.RetireLegacy(false)
	if err != nil {
		t.Fatalf("RetireLegacy(false): %v", err)
	}
	if !slices.Equal(dry, wantFiles) {
		t.Errorf("dry run reported %v; want %v", dry, wantFiles)
	}
	for _, name := range []string{"tasks.json", "notes.json", "tasks.json.swaplock", "notes.json.swaplock"} {
		if _, err := os.Stat(filepath.Join(boardPath, name)); err != nil {
			t.Errorf("dry run removed %s: %v", name, err)
		}
	}

	retired, err := w.RetireLegacy(true)
	if err != nil {
		t.Fatalf("RetireLegacy: %v", err)
	}
	if !slices.Equal(retired, wantFiles) {
		t.Errorf("retired = %v; want %v", retired, wantFiles)
	}

	for _, name := range []string{"tasks.json", "notes.json", "tasks.json.swaplock", "notes.json.swaplock"} {
		if _, err := os.Stat(filepath.Join(boardPath, name)); !os.IsNotExist(err) {
			t.Errorf("%s must be removed; stat err = %v", name, err)
		}
	}
	raw, err := os.ReadFile(filepath.Join(boardPath, "board.json"))
	if err != nil {
		t.Fatalf("read board.json: %v", err)
	}
	if strings.Contains(string(raw), "legacy_done") {
		t.Errorf("board.json must not carry legacy_done: %s", raw)
	}
	alpha, found, err := w.GetTask("alpha")
	if err != nil || !found || alpha.Status == nil || *alpha.Status != "done" {
		t.Errorf("alpha = %+v found=%v err=%v; want the folded done mark kept", alpha, found, err)
	}
}

func TestRetireLegacyWithoutLegacyFilesRefusesAndWritesNothing(t *testing.T) {
	tiergate.Require(t, 0)
	w, boardPath := newLegacyBoard(t, nil)
	if _, err := w.UpsertTask(map[string]any{"slug": "alpha", "title": "Alpha", "labels": bugLabels}); err != nil {
		t.Fatalf("UpsertTask: %v", err)
	}
	before := dataFiles(t, boardPath)

	for _, apply := range []bool{false, true} {
		_, err := w.RetireLegacy(apply)
		if err == nil || !strings.Contains(err.Error(), "nothing to retire") {
			t.Fatalf("RetireLegacy(%v) error = %v; want one saying nothing to retire", apply, err)
		}
		assertSameFiles(t, before, dataFiles(t, boardPath))
	}
}

// TestRetireLegacyFailedDeletionKeepsLegacyDone forces the deletion to fail after board.json is saved;
// it checks that the surviving legacy file folds nothing twice:
// an entry done at migration and reopened since must stay reopened.
func TestRetireLegacyFailedDeletionKeepsLegacyDone(t *testing.T) {
	tiergate.Require(t, 0)
	doneNotes := `[{"id":0,"slug":"beta","title":"Beta","depends_on":[],"status":"done"}]`
	w, boardPath := newLegacyBoard(t, map[string]string{"notes.json": doneNotes})
	active := "active"
	if err := w.SetStatus("beta", &active); err != nil {
		t.Fatalf("SetStatus: %v", err)
	}
	// tasks.json is absent, so no load locks its swap lock;
	// a non-empty directory there makes its removal fail before notes.json is reached.
	blocker := filepath.Join(boardPath, "tasks.json.swaplock")
	if err := os.MkdirAll(filepath.Join(blocker, "keep"), 0o755); err != nil {
		t.Fatalf("mkdir blocker: %v", err)
	}

	if _, err := w.RetireLegacy(true); err == nil {
		t.Fatal("RetireLegacy succeeded; want the blocked deletion to fail")
	}

	if _, err := os.Stat(filepath.Join(boardPath, "notes.json")); err != nil {
		t.Fatalf("notes.json must survive the failed deletion; stat err = %v", err)
	}
	beta, found, err := w.GetTask("beta")
	if err != nil || !found || beta.Status == nil || *beta.Status != active {
		t.Errorf("beta = %+v found=%v err=%v; want it to stay %q", beta, found, err, active)
	}
}

// TestFilterLabelValidation checks that a config-built Board refuses an unconfigured filter label carried by no entry;
// it accepts one removed from config that an entry still carries, and a path-only Board filters without validating.
func TestFilterLabelValidation(t *testing.T) {
	tiergate.Require(t, 0)
	boardPath := t.TempDir()
	cfg := boardengine.Config{Path: boardPath, Readme: "Home.md", DesignPrefix: "proposal-", Types: testTypes, Labels: testLabels, SkipGit: true}
	cfg.Labels = []boardengine.Label{{Name: "undecided"}, {Name: "retired"}}
	w := boardengine.New(cfg)
	for _, f := range []map[string]any{
		{"slug": "old", "kind": "note", "labels": []string{"bug", "retired"}},
		{"slug": "new", "kind": "note", "labels": []string{"bug"}},
	} {
		if _, err := w.UpsertTask(f); err != nil {
			t.Fatalf("UpsertTask %v: %v", f, err)
		}
	}

	// "retired" is configured only while the entry is written; the narrowed config does not list it.
	cfg.Labels = []boardengine.Label{{Name: "undecided"}}
	narrowed := boardengine.New(cfg)

	t.Run("unknown label refused", func(t *testing.T) {
		for name, call := range map[string]func() error{
			"list": func() error { _, err := narrowed.ListTasksBrief([]string{"mystery"}); return err },
			"find": func() error { _, err := narrowed.Find("o", []string{"mystery"}); return err },
		} {
			err := call()
			if err == nil || !strings.Contains(err.Error(), `"mystery"`) || !strings.Contains(err.Error(), "board.yaml") {
				t.Errorf("%s: error = %v; want one naming the label and board.yaml", name, err)
			}
		}
	})

	t.Run("label removed from config but carried is accepted", func(t *testing.T) {
		got, err := narrowed.ListTasksBrief([]string{"retired"})
		if err != nil {
			t.Fatalf("ListTasksBrief: %v", err)
		}
		if len(got) != 1 || got[0].Slug != "old" {
			t.Errorf("got %+v; want only old", got)
		}
	})

	t.Run("path-only board filters without refusal", func(t *testing.T) {
		pathOnly := boardengine.New(boardengine.Config{Path: boardPath})
		got, err := pathOnly.ListTasksBrief([]string{"mystery"})
		if err != nil || len(got) != 0 {
			t.Errorf("list = %+v, %v; want empty and no error", got, err)
		}
		got, err = pathOnly.Find("", []string{"bug"})
		if err != nil || len(got) != 2 {
			t.Errorf("find = %+v, %v; want both entries and no error", got, err)
		}
	})
}

// TestSetRunStatus pins the skip in SetRunStatus: an entry with no status is set.
// A done entry, an entry already carrying the status and an absent slug are left alone.
func TestSetRunStatus(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	rows := []struct {
		name   string
		seed   map[string]any
		slug   string
		want   *string
		absent bool
		// unchanged requires the call to write nothing, so the Home.md removed before the call stays absent.
		unchanged bool
	}{
		{name: "entry with no status is set", seed: map[string]any{"slug": "x", "labels": bugLabels}, slug: "x", want: strPtr("running · Webster")},
		{name: "done entry is left done", seed: map[string]any{"slug": "x", "labels": bugLabels, "status": "done"}, slug: "x", want: strPtr("done")},
		{name: "entry already carrying the status writes nothing", seed: map[string]any{"slug": "x", "labels": bugLabels, "status": "running · Webster"}, slug: "x", want: strPtr("running · Webster"), unchanged: true},
		{name: "absent slug creates nothing", seed: map[string]any{"slug": "x", "labels": bugLabels}, slug: "ghost", absent: true},
	}
	for _, tc := range rows {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			boardPath := t.TempDir()
			b := boardengine.New(boardengine.Config{Path: boardPath, Readme: "Home.md", DesignPrefix: "proposal-", Types: testTypes, Labels: testLabels, SkipGit: true})
			if _, err := b.UpsertTask(tc.seed); err != nil {
				t.Fatalf("seed: %v", err)
			}
			homePath := filepath.Join(boardPath, "Home.md")
			if err := os.Remove(homePath); err != nil {
				t.Fatalf("remove rendered Home.md: %v", err)
			}

			if err := b.SetRunStatus(tc.slug, "running · Webster"); err != nil {
				t.Fatalf("SetRunStatus = %v; want nil", err)
			}

			_, statErr := os.Stat(homePath)
			if tc.unchanged && statErr == nil {
				t.Errorf("Home.md was rendered again; want the call to write nothing")
			}

			task, found, err := b.GetTask(tc.slug)
			if err != nil {
				t.Fatalf("GetTask: %v", err)
			}
			if tc.absent {
				if found {
					t.Fatalf("entry %q was created", tc.slug)
				}
				return
			}
			if !found || task.Status == nil || *task.Status != *tc.want {
				t.Errorf("status = %v, want %q", task.Status, *tc.want)
			}
		})
	}
}

// TestNotifyOnLand pins the notify_on_land field: an upsert stores it only when true, and a note carrying it is refused.
// SetNotifyOnLand sets it, and leaves board.json byte-identical when the entry is absent or already carries it.
// ClearNotifyOnLand clears it, and leaves board.json byte-identical when the entry is absent or does not carry it.
func TestNotifyOnLand(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	rows := []struct {
		name string
		// seed is the entry written first; act runs on the board after it.
		seed       map[string]any
		act        func(b *boardengine.Board) error
		wantErr    string
		wantStored bool
		// unchanged requires board.json to read byte-identical after act.
		unchanged bool
		// wantGone requires the entry x to be off the board after act.
		wantGone bool
	}{
		{name: "upsert sets it on a task", seed: map[string]any{"slug": "x", "kind": "task", "labels": bugLabels},
			act: func(b *boardengine.Board) error {
				_, err := b.UpsertTask(map[string]any{"slug": "x", "notify_on_land": true})
				return err
			}, wantStored: true},
		{name: "upsert sets it on a project", seed: map[string]any{"slug": "x", "kind": "project", "labels": bugLabels},
			act: func(b *boardengine.Board) error {
				_, err := b.UpsertTask(map[string]any{"slug": "x", "notify_on_land": true})
				return err
			}, wantStored: true},
		{name: "upsert false clears it", seed: map[string]any{"slug": "x", "kind": "task", "labels": bugLabels, "notify_on_land": true},
			act: func(b *boardengine.Board) error {
				_, err := b.UpsertTask(map[string]any{"slug": "x", "notify_on_land": false})
				return err
			}},
		{name: "a note carrying it is refused", seed: map[string]any{"slug": "x", "kind": "note", "labels": bugLabels},
			act: func(b *boardengine.Board) error {
				_, err := b.UpsertTask(map[string]any{"slug": "x", "notify_on_land": true})
				return err
			}, wantErr: `note "x" has notify_on_land`, unchanged: true},
		{name: "set sets it", seed: map[string]any{"slug": "x", "kind": "task", "labels": bugLabels},
			act: func(b *boardengine.Board) error { return b.SetNotifyOnLand("x") }, wantStored: true},
		{name: "set of an entry carrying it writes nothing", seed: map[string]any{"slug": "x", "kind": "task", "labels": bugLabels, "notify_on_land": true},
			act: func(b *boardengine.Board) error { return b.SetNotifyOnLand("x") }, wantStored: true, unchanged: true},
		{name: "set of an absent slug writes nothing", seed: map[string]any{"slug": "x", "kind": "task", "labels": bugLabels},
			act: func(b *boardengine.Board) error { return b.SetNotifyOnLand("ghost") }, unchanged: true},
		{name: "clear clears it", seed: map[string]any{"slug": "x", "kind": "task", "labels": bugLabels, "notify_on_land": true},
			act: func(b *boardengine.Board) error { return b.ClearNotifyOnLand("x") }},
		{name: "clear of an entry without it writes nothing", seed: map[string]any{"slug": "x", "kind": "task", "labels": bugLabels},
			act: func(b *boardengine.Board) error { return b.ClearNotifyOnLand("x") }, unchanged: true},
		{name: "clear of an absent slug writes nothing", seed: map[string]any{"slug": "x", "kind": "task", "labels": bugLabels, "notify_on_land": true},
			act: func(b *boardengine.Board) error { return b.ClearNotifyOnLand("ghost") }, wantStored: true, unchanged: true},
		{name: "prune keeps a done entry carrying it", seed: map[string]any{"slug": "x", "kind": "task", "labels": bugLabels, "notify_on_land": true, "status": "done"},
			act: func(b *boardengine.Board) error {
				_, err := b.Prune(true)
				return err
			}, wantStored: true},
		{name: "prune drops the done entry once it is cleared", seed: map[string]any{"slug": "x", "kind": "task", "labels": bugLabels, "notify_on_land": true, "status": "done"},
			act: func(b *boardengine.Board) error {
				if err := b.ClearNotifyOnLand("x"); err != nil {
					return err
				}
				_, err := b.Prune(true)
				return err
			}, wantGone: true},
	}
	for _, tc := range rows {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			boardPath := t.TempDir()
			b := boardengine.New(boardengine.Config{Path: boardPath, Readme: "Home.md", DesignPrefix: "proposal-", Types: testTypes, Labels: testLabels, SkipGit: true})
			if _, err := b.UpsertTask(tc.seed); err != nil {
				t.Fatalf("seed: %v", err)
			}
			before, err := os.ReadFile(filepath.Join(boardPath, "board.json"))
			if err != nil {
				t.Fatalf("read board.json: %v", err)
			}

			err = tc.act(b)
			switch {
			case tc.wantErr == "" && err != nil:
				t.Fatalf("act = %v; want nil", err)
			case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
				t.Fatalf("act = %v; want an error containing %q", err, tc.wantErr)
			}

			after, err := os.ReadFile(filepath.Join(boardPath, "board.json"))
			if err != nil {
				t.Fatalf("read board.json: %v", err)
			}
			if tc.unchanged && string(after) != string(before) {
				t.Errorf("board.json changed:\n%s\nwant:\n%s", after, before)
			}
			if got := strings.Contains(string(after), `"notify_on_land": true`); got != tc.wantStored {
				t.Errorf("board.json stores notify_on_land = %v; want %v:\n%s", got, tc.wantStored, after)
			}
			if strings.Contains(string(after), `"notify_on_land": false`) {
				t.Errorf("board.json stores a false notify_on_land:\n%s", after)
			}
			if _, found, err := b.GetTask("x"); err != nil || found == tc.wantGone {
				t.Errorf("GetTask(x) found = %v, error = %v; want found %v", found, err, !tc.wantGone)
			}
		})
	}
}

// TestPriorityRoundTrip pins that every Board write path keeps a note's priority.
// It also pins that board.json names the priority only on a high or low note.
// It also pins that a write giving a task a priority is refused and that a promote clears the priority.
//
//testtiming:keep pins the priority field across every facade write path and its omitempty storage on disk, which no other test asserts
func TestPriorityRoundTrip(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	boardPath := t.TempDir()
	b := boardengine.New(boardengine.Config{Path: boardPath, Readme: "Home.md", DesignPrefix: "proposal-", Types: testTypes, Labels: testLabels, SkipGit: true})
	for _, fields := range []map[string]any{
		{"slug": "hi", "title": "Hi", "kind": "note", "labels": bugLabels, "priority": "high"},
		{"slug": "lo", "title": "Lo", "kind": "note", "labels": bugLabels, "priority": "low"},
		{"slug": "plain", "title": "Plain", "kind": "note", "labels": bugLabels, "priority": "normal"},
		{"slug": "work", "title": "Work", "kind": "task", "labels": bugLabels, "priority": "normal"},
		{"slug": "gone", "title": "Gone", "kind": "task", "labels": bugLabels, "status": "done"},
	} {
		if _, err := b.UpsertTask(fields); err != nil {
			t.Fatalf("UpsertTask(%v): %v", fields["slug"], err)
		}
	}

	writes := []struct {
		name  string
		write func() error
	}{
		{"set-status", func() error { return b.SetStatus("lo", strPtr("active")) }},
		{"run status", func() error { return b.SetRunStatus("work", boardengine.RunStatus("running", "Webster")) }},
		{"clear status", func() error { return b.SetStatus("work", nil) }},
		{"set-deps", func() error { _, err := b.SetDeps("work", []string{}); return err }},
		{"batch", func() error {
			_, err := b.UpsertTasksBatch([]map[string]any{{"slug": "hi", "brief": "batched"}, {"slug": "lo", "brief": "batched"}})
			return err
		}},
		{"merge", func() error {
			_, _, err := b.MergeTasks([]string{"gone"}, map[string]any{"slug": "hi", "body": "merged"}, &boardengine.MergeStatusUpdate{Selector: "lo", Status: strPtr("active")})
			return err
		}},
		{"prune", func() error { _, err := b.Prune(true); return err }},
	}
	for _, w := range writes {
		if err := w.write(); err != nil {
			t.Fatalf("%s: %v", w.name, err)
		}
		for slug, want := range map[string]string{"hi": "high", "lo": "low", "plain": "", "work": ""} {
			got, found, err := b.GetTask(slug)
			if err != nil || !found || got.Priority != want {
				t.Errorf("after %s: GetTask(%s) priority = %q, found %v, err %v; want %q", w.name, slug, got.Priority, found, err, want)
			}
		}
	}

	refusals := []struct {
		name  string
		write func() error
		want  string
	}{
		{"unknown value", func() error {
			_, _, err := b.MergeTasks(nil, map[string]any{"slug": "hi", "priority": "urgent"}, nil)
			return err
		}, `"urgent"`},
		{"priority on a task", func() error { _, err := b.UpsertTask(map[string]any{"slug": "work", "priority": "high"}); return err }, "only a note carries a priority"},
		{"a note with a priority made a task by upsert", func() error {
			_, err := b.UpsertTask(map[string]any{"slug": "lo", "kind": "task"})
			return err
		}, "lym board promote"},
	}
	for _, r := range refusals {
		if err := r.write(); err == nil || !strings.Contains(err.Error(), r.want) {
			t.Errorf("%s: err = %v; want a refusal naming %s", r.name, err, r.want)
		}
	}

	raw, err := os.ReadFile(filepath.Join(boardPath, "board.json"))
	if err != nil {
		t.Fatalf("read board.json: %v", err)
	}
	if got := strings.Count(string(raw), `"priority"`); got != 2 {
		t.Errorf("board.json names priority %d times; want 2, on hi and lo only:\n%s", got, raw)
	}

	promoted, err := b.Promote("hi")
	if err != nil || promoted.Priority != "" {
		t.Errorf("Promote(hi) priority = %q, err %v; want the priority cleared", promoted.Priority, err)
	}
}

// TestEntryDates pins how every write stamps an entry's dates from the configured clock:
// a new entry gets both; a status change, a promote or a notify_on_land change revises nothing;
// a scope change revises (an upsert flipping a note to a task included);
// an upsert's own dates are kept even on a run-held entry;
// and a merge keeps the oldest creation date of the entries it joins.
func TestEntryDates(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	start := time.Date(2026, 10, 12, 9, 30, 0, 0, time.UTC)
	now := start
	b := boardengine.New(boardengine.Config{Path: t.TempDir(), Readme: "Home.md", DesignPrefix: "proposal-", Types: testTypes, Labels: testLabels, SkipGit: true,
		Clock: func() time.Time { return now }})
	backfilled := time.Date(2025, 3, 4, 5, 6, 7, 0, time.UTC)

	steps := []struct {
		name                     string
		write                    func() error
		slug                     string
		wantCreated, wantRevised time.Time
	}{
		{"new entry", func() error {
			_, err := b.UpsertTask(map[string]any{"slug": "a", "title": "A", "labels": bugLabels})
			return err
		}, "a", start, start},
		{"status change", func() error { return b.SetStatus("a", strPtr("active")) }, "a", start, start},
		{"scope change", func() error {
			_, err := b.UpsertTask(map[string]any{"slug": "a", "title": "A revised"})
			return err
		}, "a", start, start.Add(2 * time.Hour)},
		{"promote", func() error { _, err := b.Promote("a"); return err }, "a", start, start.Add(2 * time.Hour)},
		{"backfill on a run-held entry", func() error {
			if err := b.SetRunStatus("a", boardengine.RunStatus("running", "Webster")); err != nil {
				return err
			}
			_, err := b.UpsertTask(map[string]any{"slug": "a", "created": backfilled.Format(time.RFC3339), "revised": backfilled.Add(time.Hour).Format(time.RFC3339)})
			return err
		}, "a", backfilled, backfilled.Add(time.Hour)},
		{"merge", func() error {
			if err := b.SetStatus("a", nil); err != nil {
				return err
			}
			_, _, err := b.MergeTasks([]string{"a"}, map[string]any{"slug": "c", "title": "C", "labels": bugLabels}, nil)
			return err
		}, "c", backfilled, start.Add(5 * time.Hour)},
		{"new note", func() error {
			_, err := b.UpsertTask(map[string]any{"slug": "n", "title": "N", "kind": boardengine.KindNote, "labels": bugLabels})
			return err
		}, "n", start.Add(6 * time.Hour), start.Add(6 * time.Hour)},
		{"upsert flips a note to a task", func() error {
			_, err := b.UpsertTask(map[string]any{"slug": "n", "kind": boardengine.KindTask})
			return err
		}, "n", start.Add(6 * time.Hour), start.Add(7 * time.Hour)},
		{"notify_on_land revises nothing", func() error {
			_, err := b.UpsertTask(map[string]any{"slug": "n", "notify_on_land": true})
			return err
		}, "n", start.Add(6 * time.Hour), start.Add(7 * time.Hour)},
	}
	for i, step := range steps {
		now = start.Add(time.Duration(i) * time.Hour)
		if err := step.write(); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		got, found, err := b.GetTask(step.slug)
		if err != nil || !found {
			t.Fatalf("%s: GetTask(%s) found %v, err %v", step.name, step.slug, found, err)
		}
		if !got.Created.Equal(step.wantCreated) || !got.Revised.Equal(step.wantRevised) {
			t.Errorf("%s: %s created %v, revised %v; want %v, %v", step.name, step.slug, got.Created, got.Revised, step.wantCreated, step.wantRevised)
		}
	}
}

// seedExpectingTask upserts the task slug with title through b, as the setup of a TestExpectingRevision row needs.
func seedExpectingTask(t *testing.T, b *boardengine.Board, slug, title string) {
	t.Helper()
	if _, err := b.UpsertTask(map[string]any{"slug": slug, "title": title, "labels": bugLabels}); err != nil {
		t.Fatalf("seed %s: %v", slug, err)
	}
}

// entryRevisionOf returns the revision Board.View gives the entry slug.
// It fails the test when the view lists no such entry.
func entryRevisionOf(t *testing.T, b *boardengine.Board, slug string) string {
	t.Helper()
	view, err := b.View()
	if err != nil {
		t.Fatalf("View: %v", err)
	}
	for _, entry := range view.Entries {
		if entry.Slug == slug {
			return entry.Revision
		}
	}
	t.Fatalf("View lists no entry %q", slug)
	return ""
}

// TestExpectingRevision pins the revision check of a Board.Expecting copy.
// A write at the revision the page read is saved.
// A write at a revision the board no longer holds is refused with a StaleEntryError, and no file of the board changes.
func TestExpectingRevision(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	rows := []struct {
		name string
		// setup builds the board in boardPath and returns the slug the write names and the revision it expects.
		setup func(t *testing.T, b *boardengine.Board, boardPath string) (slug, revision string)
		// wantStale requires the write to be refused, with an error whose text contains wantMessage.
		wantStale   bool
		wantMessage string
		// freshGone requires the refusal to carry no fresh entry, since its entry was removed.
		freshGone bool
	}{
		{
			name: "edit at the revision the page read is saved",
			setup: func(t *testing.T, b *boardengine.Board, _ string) (string, string) {
				seedExpectingTask(t, b, "x", "X")
				return "x", entryRevisionOf(t, b, "x")
			},
		},
		{
			name: "edit at a revision an earlier edit left behind is refused",
			setup: func(t *testing.T, b *boardengine.Board, _ string) (string, string) {
				seedExpectingTask(t, b, "x", "X")
				revision := entryRevisionOf(t, b, "x")
				seedExpectingTask(t, b, "x", "Changed")
				return "x", revision
			},
			wantStale:   true,
			wantMessage: "changed since the page read it",
		},
		{
			name: "edit at a revision a status change left behind is refused",
			setup: func(t *testing.T, b *boardengine.Board, _ string) (string, string) {
				seedExpectingTask(t, b, "x", "X")
				revision := entryRevisionOf(t, b, "x")
				if _, err := b.SetStatusReleasingProject("x", strPtr("active")); err != nil {
					t.Fatalf("SetStatusReleasingProject: %v", err)
				}
				return "x", revision
			},
			wantStale:   true,
			wantMessage: "changed since the page read it",
		},
		{
			name: "edit at the revision of a board.json without draft_status is saved",
			setup: func(t *testing.T, b *boardengine.Board, boardPath string) (string, string) {
				seed := `{"version":1,"entries":[{"id":0,"slug":"x","title":"X","kind":"task","labels":["bug"]}]}`
				if err := os.WriteFile(filepath.Join(boardPath, "board.json"), []byte(seed), 0o644); err != nil {
					t.Fatalf("seed board.json: %v", err)
				}
				return "x", entryRevisionOf(t, b, "x")
			},
		},
		{
			name: "edit of an entry removed since the page read it is refused with no fresh entry",
			setup: func(t *testing.T, b *boardengine.Board, _ string) (string, string) {
				seedExpectingTask(t, b, "x", "X")
				revision := entryRevisionOf(t, b, "x")
				if err := b.RemoveTask("x"); err != nil {
					t.Fatalf("RemoveTask: %v", err)
				}
				return "x", revision
			},
			wantStale:   true,
			wantMessage: "was removed since the page read it",
			freshGone:   true,
		},
		{
			name: "create of a slug that exists is refused with the existing entry",
			setup: func(t *testing.T, b *boardengine.Board, _ string) (string, string) {
				seedExpectingTask(t, b, "x", "X")
				return "x", ""
			},
			wantStale:   true,
			wantMessage: "already exists",
		},
		{
			name: "create of a new slug is saved",
			setup: func(*testing.T, *boardengine.Board, string) (string, string) {
				return "new", ""
			},
		},
	}
	for _, tc := range rows {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			boardPath := t.TempDir()
			b := boardengine.New(boardengine.Config{Path: boardPath, Readme: "Home.md", DesignPrefix: "proposal-", Types: testTypes, Labels: testLabels, SkipGit: true})
			slug, revision := tc.setup(t, b, boardPath)
			before := dataFiles(t, boardPath)

			_, err := b.Expecting(slug, revision).UpsertTaskReporting(map[string]any{"slug": slug, "title": "Edited", "labels": bugLabels})
			if !tc.wantStale {
				if err != nil {
					t.Fatalf("UpsertTaskReporting = %v; want the write saved", err)
				}
				task, found, err := b.GetTask(slug)
				if err != nil || !found || task.Title != "Edited" {
					t.Errorf("GetTask(%s) = %+v, found %v, err %v; want the edited title", slug, task, found, err)
				}
				return
			}
			var stale *boardengine.StaleEntryError
			if !errors.As(err, &stale) {
				t.Fatalf("UpsertTaskReporting error = %v; want a *StaleEntryError", err)
			}
			if !strings.Contains(stale.Error(), tc.wantMessage) {
				t.Errorf("error = %q; want it to contain %q", stale.Error(), tc.wantMessage)
			}
			switch {
			case tc.freshGone && stale.Fresh != nil:
				t.Errorf("Fresh = %+v; want none for a removed entry", *stale.Fresh)
			case !tc.freshGone && (stale.Fresh == nil || stale.Fresh.Revision != entryRevisionOf(t, b, slug)):
				t.Errorf("Fresh = %+v; want the entry's current revision", stale.Fresh)
			}
			assertSameFiles(t, before, dataFiles(t, boardPath))
		})
	}
}
