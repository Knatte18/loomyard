// board_test.go unit-tests the Board facade against a temp board with git skipped.

package boardengine_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// testTypes and testLabels are the vocabulary every facade test's Config carries.
// bugLabels is a valid label set for an entry.
var (
	testTypes  = []boardengine.Label{{Name: "bug"}, {Name: "enhancement"}}
	testLabels = []boardengine.Label{{Name: "undecided"}}
	bugLabels  = []string{"bug"}
)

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

func TestRenderFailureAfterTheSaveKeepsTheWrite(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	var boardPath string
	b := newProjectBoard(t, func(cfg *boardengine.Config) { boardPath = cfg.Path })
	rendered, err := b.UpsertTaskReporting(map[string]any{"slug": "rendered", "title": "Rendered", "kind": "note", "labels": bugLabels})
	if err != nil || rendered.RenderWarning != "" {
		t.Fatalf("UpsertTaskReporting() on a renderable board = render warning %q, error %v; want no warning and no error", rendered.RenderWarning, err)
	}
	// A directory where the README goes fails the render's file write,
	// and no check before the save reads the disk.
	readme := filepath.Join(boardPath, "Home.md")
	if err := os.Remove(readme); err != nil {
		t.Fatalf("remove the rendered README: %v", err)
	}
	if err := os.Mkdir(readme, 0o755); err != nil {
		t.Fatalf("make the README path a directory: %v", err)
	}

	result, err := b.UpsertTaskReporting(map[string]any{"slug": "fresh", "title": "Fresh", "kind": "note", "labels": bugLabels})
	if err != nil {
		t.Fatalf("UpsertTaskReporting() error = %v; want nil, since board.json holds the write before the render", err)
	}
	if result.Task.Slug != "fresh" || result.Task.Title != "Fresh" {
		t.Errorf("UpsertTaskReporting() = slug %q, title %q; want fresh, Fresh", result.Task.Slug, result.Task.Title)
	}
	wantPrefix := "the write is saved, but writing the board files failed; `lym board rerender` writes them again (cause: "
	if !strings.HasPrefix(result.RenderWarning, wantPrefix) || !strings.Contains(result.RenderWarning, "Home.md") {
		t.Errorf("UpsertTaskReporting() render warning = %q; want it to open %q and name Home.md", result.RenderWarning, wantPrefix)
	}
	if got, found, err := b.GetTask("fresh"); err != nil || !found || got.Title != "Fresh" {
		t.Errorf("GetTask(fresh) = %+v, %t, %v; want the saved entry titled Fresh", got, found, err)
	}
	if err := b.Rerender(); err == nil {
		t.Error("Rerender() error = nil; want the render's error, since the README path is a directory")
	}
}

func TestStoredSlugNamingAPathOutsideTheBoard(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("AWriteItsRenderRefusesSavesNothing", func(t *testing.T) {
		t.Parallel()
		var boardPath string
		b := newProjectBoard(t, func(cfg *boardengine.Config) { boardPath = cfg.Path })
		seedBoardJSON(t, boardPath, `{"id":0,"slug":"x/../y","title":"Escaping","kind":"note","labels":["bug"],"body":"A body."}`)
		before, err := os.ReadFile(filepath.Join(boardPath, "board.json"))
		if err != nil {
			t.Fatalf("read board.json: %v", err)
		}

		if _, err := b.UpsertTask(map[string]any{"slug": "fresh", "kind": "note", "labels": bugLabels}); err == nil || !strings.Contains(err.Error(), "nothing was saved") {
			t.Fatalf("UpsertTask() error = %v; want a render refusal saying nothing was saved", err)
		}
		if after, err := os.ReadFile(filepath.Join(boardPath, "board.json")); err != nil || string(after) != string(before) {
			t.Errorf("board.json after the refused write = %q, %v; want it unchanged", after, err)
		}

		if _, err := b.Rename("x/../y", "fixed"); err != nil {
			t.Errorf("Rename() to an admitted slug error = %v; want nil, since the board renders once the slug is gone", err)
		}
	})

	t.Run("RemovalLeavesTheFileOutsideTheBoard", func(t *testing.T) {
		t.Parallel()
		var boardPath string
		b := newProjectBoard(t, func(cfg *boardengine.Config) { boardPath = cfg.Path })
		seedBoardJSON(t, boardPath, `{"id":0,"slug":"x/../../victim","title":"Escaping","kind":"note","labels":["bug"]}`)
		victim := filepath.Join(filepath.Dir(boardPath), "victim.md")
		if err := os.WriteFile(victim, []byte("outside the board\n"), 0o644); err != nil {
			t.Fatalf("write the file outside the board: %v", err)
		}

		if err := b.RemoveTask("x/../../victim"); err != nil {
			t.Fatalf("RemoveTask() error = %v; want nil", err)
		}
		if got, err := os.ReadFile(victim); err != nil || string(got) != "outside the board\n" {
			t.Errorf("file outside the board = %q, %v; want it untouched", got, err)
		}
	})
}

func TestHealthCheck(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name           string
		boardDirAbsent bool
		// upsert writes a task through the facade, which creates board.json.
		upsert  bool
		files   map[string]string
		wantErr bool
	}{
		{name: "healthy board", upsert: true},
		{name: "board dir absent", boardDirAbsent: true, wantErr: true},
		{name: "no store file", wantErr: true},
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

// assertSameFiles marks t failed when after differs from before in its files or their contents.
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

//testtiming:keep pins that a refused label write names the label and board.yaml and creates no board.json, and that a status write over a label that left board.yaml is refused
func TestBoardRefusesUnconfiguredLabel(t *testing.T) {
	tiergate.Require(t, 0)
	w, boardPath := newTestBoard(t)
	_, err := w.UpsertTask(map[string]any{"slug": "x", "title": "X", "labels": []string{"bug", "mystery"}})
	if err == nil || !strings.Contains(err.Error(), "mystery") || !strings.Contains(err.Error(), "board.yaml") {
		t.Errorf("expected refusal naming mystery and board.yaml, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(boardPath, "board.json")); !os.IsNotExist(statErr) {
		t.Errorf("a refused write must not create board.json; stat err = %v", statErr)
	}

	// An entry whose label left board.yaml cannot take a status write either.
	stale, staleDir := newTestBoard(t)
	if _, err := stale.UpsertTask(map[string]any{"slug": "x", "title": "X", "labels": bugLabels}); err != nil {
		t.Fatal(err)
	}
	narrowed := boardengine.New(boardengine.Config{Path: staleDir, Readme: "Home.md", DesignPrefix: "proposal-", Types: []boardengine.Label{{Name: "enhancement"}}, SkipGit: true})
	done := "done"
	if err := narrowed.SetStatus("x", &done); err == nil || !strings.Contains(err.Error(), `"bug"`) {
		t.Errorf("expected status write refused naming bug, got %v", err)
	}
}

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

	// "retired" is configured only while the entry is written.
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
		// claim makes the write a start's claim, and gaveWay requires it to report the entry unclaimed.
		claim, gaveWay bool
	}{
		{name: "start claim gives way to a draft task", claim: true, gaveWay: true, seed: map[string]any{"slug": "x", "kind": "task", "labels": bugLabels}, slug: "x", want: strPtr("draft"), unchanged: true},
		{name: "start claim takes a draft project", claim: true, seed: map[string]any{"slug": "x", "kind": "project", "labels": bugLabels, "status": "draft"}, slug: "x", want: strPtr("running · Weave")},
		{name: "start claim takes an entry with no status", claim: true, seed: map[string]any{"slug": "x", "labels": bugLabels}, slug: "x", want: strPtr("running · Weave")},
		{name: "run status replaces a draft", seed: map[string]any{"slug": "x", "kind": "task", "labels": bugLabels}, slug: "x", want: strPtr("running · Weave")},
		{name: "entry with no status is set", seed: map[string]any{"slug": "x", "labels": bugLabels}, slug: "x", want: strPtr("running · Weave")},
		{name: "done entry is left done", seed: map[string]any{"slug": "x", "labels": bugLabels, "status": "done"}, slug: "x", want: strPtr("done")},
		{name: "entry already carrying the status writes nothing", seed: map[string]any{"slug": "x", "labels": bugLabels, "status": "running · Weave"}, slug: "x", want: strPtr("running · Weave"), unchanged: true},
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

			if tc.claim {
				claimed, err := b.ClaimRunStart(tc.slug, "running · Weave")
				if err != nil || claimed == tc.gaveWay {
					t.Fatalf("ClaimRunStart = %v, %v; want %v, nil", claimed, err, !tc.gaveWay)
				}
			} else if err := b.SetRunStatus(tc.slug, "running · Weave"); err != nil {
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

// aheadSeed returns a board.json holding one task x with the given status and, when not empty, the ahead_of slugs.
// aheadOf is the inside of a JSON array of strings, such as `"a","b"`.
// Its keys stand in an order the board never writes, so any rewrite of the file changes its bytes.
func aheadSeed(status, aheadOf string) string {
	ahead := ""
	if aheadOf != "" {
		ahead = `,"ahead_of":[` + aheadOf + `]`
	}
	return `{"version":1,"entries":[{"slug":"x","id":0,"title":"X","kind":"task","labels":["bug"],"issues":[],"depends_on":[],"status":"` + status + `"` + ahead + `}]}`
}

// newAheadBoard returns a board over a temp directory that holds seed as its board.json, with git skipped,
// and that directory's path.
func newAheadBoard(t *testing.T, seed string) (*boardengine.Board, string) {
	t.Helper()
	w, boardPath := newTestBoard(t)
	if err := os.WriteFile(filepath.Join(boardPath, "board.json"), []byte(seed), 0o644); err != nil {
		t.Fatalf("seed board.json: %v", err)
	}
	return w, boardPath
}

func TestAheadOfFollowsRunStatus(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	done := "done"
	tests := []struct {
		name    string
		write   func(w *boardengine.Board) error
		wantErr string
		want    []string
	}{
		{"StatusClearedClearsIt", func(w *boardengine.Board) error { return w.SetStatus("x", nil) }, "", nil},
		{"DoneClearsIt", func(w *boardengine.Board) error { return w.SetStatus("x", &done) }, "", nil},
		{"UpsertOfNullStatusClearsIt", func(w *boardengine.Board) error {
			_, err := w.UpsertTask(map[string]any{"slug": "x", "status": nil})
			return err
		}, "", nil},
		{"AnotherRunStatusKeepsIt", func(w *boardengine.Board) error {
			return w.SetStatus("x", strPtr(boardengine.RunStatus("running", "Weave")))
		}, "", []string{"a"}},
		{"UpsertOfAnotherFieldKeepsIt", func(w *boardengine.Board) error {
			_, err := w.UpsertTask(map[string]any{"slug": "x", "profile": "fast"})
			return err
		}, "", []string{"a"}},
		{"UpsertNamingItIsRefused", func(w *boardengine.Board) error {
			_, err := w.UpsertTask(map[string]any{"slug": "x", "ahead_of": []string{"b"}})
			return err
		}, `unknown field: "ahead_of"`, []string{"a"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			w, _ := newAheadBoard(t, aheadSeed("running · Plan-Write", `"a"`))
			err := tt.write(w)
			if (tt.wantErr == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("write error = %v; want one containing %q", err, tt.wantErr)
			}
			got, found, err := w.GetTask("x")
			if err != nil || !found {
				t.Fatalf("GetTask(x) found %v, err %v", found, err)
			}
			if !slices.Equal(got.AheadOf, tt.want) {
				t.Errorf("ahead_of = %v; want %v", got.AheadOf, tt.want)
			}
		})
	}
}

func TestAheadOfFollowsItsSlugs(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	seed := func(dependencyStatus string) string {
		return `{"version":1,"entries":[` +
			`{"slug":"x","id":0,"title":"X","kind":"task","labels":["bug"],"status":"running · Plan-Write","ahead_of":["a"]},` +
			`{"slug":"a","id":1,"title":"A","kind":"task","labels":["bug"]` + dependencyStatus + `}]}`
	}
	tests := []struct {
		name   string
		status string
		write  func(w *boardengine.Board) error
		want   []string
	}{
		{name: "RenameRewritesTheSlug", write: func(w *boardengine.Board) error {
			_, err := w.Rename("a", "a2")
			return err
		}, want: []string{"a2"}},
		{name: "RemoveStripsTheSlug", write: func(w *boardengine.Board) error { return w.RemoveTask("a") }},
		{name: "PruneStripsTheSlug", status: `,"status":"done"`, write: func(w *boardengine.Board) error {
			_, err := w.Prune(true)
			return err
		}},
		{name: "SketchClearsIt", write: func(w *boardengine.Board) error { return w.MakeSketch("x") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, boardPath := newAheadBoard(t, seed(tt.status))
			// A Sketch carries the sketch type label, which a loaded config always lists.
			types := append(slices.Clone(testTypes), boardengine.Label{Name: boardengine.SketchType})
			w := boardengine.New(boardengine.Config{Path: boardPath, Readme: "Home.md", DesignPrefix: "proposal-", Types: types, Labels: testLabels, SkipGit: true})
			if err := tt.write(w); err != nil {
				t.Fatalf("write error = %v", err)
			}
			got, found, err := w.GetTask("x")
			if err != nil || !found {
				t.Fatalf("GetTask(x) found %v, err %v", found, err)
			}
			if !slices.Equal(got.AheadOf, tt.want) {
				t.Errorf("ahead_of = %v; want %v", got.AheadOf, tt.want)
			}
		})
	}
}

func TestSetAheadOf(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const running = "running · Plan-Write"
	tests := []struct {
		name    string
		seed    string
		slug    string
		list    []string
		wantErr string
		want    []string
		// unchanged requires board.json to keep the seed's bytes, since a rewrite would reorder its keys.
		unchanged bool
	}{
		{name: "SetsTheListSortedAndDeduplicated", seed: aheadSeed(running, ""), slug: "x", list: []string{"b", "a", "b"}, want: []string{"a", "b"}},
		{name: "ReplacesTheList", seed: aheadSeed(running, `"a"`), slug: "x", list: []string{"c"}, want: []string{"c"}},
		{name: "NilClearsIt", seed: aheadSeed(running, `"a"`), slug: "x", list: nil, want: nil},
		{name: "SameListInAnyOrderWritesNothing", seed: aheadSeed(running, `"a","b"`), slug: "x", list: []string{"b", "a"}, want: []string{"a", "b"}, unchanged: true},
		{name: "EmptyListOnAnEntryWithNoneWritesNothing", seed: aheadSeed(running, ""), slug: "x", list: []string{}, want: nil, unchanged: true},
		{name: "AbsentEntryIsRefused", seed: aheadSeed(running, ""), slug: "ghost", list: []string{"a"}, wantErr: "task not found", unchanged: true},
		{name: "NonRunStatusIsRefusedNamingTheWayForward", seed: aheadSeed("done", ""), slug: "x", list: []string{"a"},
			wantErr: "; way forward: set ahead_of while a run holds the entry", want: nil, unchanged: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			w, boardPath := newAheadBoard(t, tt.seed)
			err := w.SetAheadOf(tt.slug, tt.list)
			if (tt.wantErr == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("SetAheadOf(%q, %v) = %v; want an error containing %q", tt.slug, tt.list, err, tt.wantErr)
			}
			raw, readErr := os.ReadFile(filepath.Join(boardPath, "board.json"))
			if readErr != nil {
				t.Fatalf("read board.json: %v", readErr)
			}
			if tt.unchanged != (string(raw) == tt.seed) {
				t.Errorf("board.json = %s; want it unchanged: %v", raw, tt.unchanged)
			}
			if tt.slug != "x" {
				return
			}
			got, found, err := w.GetTask("x")
			if err != nil || !found {
				t.Fatalf("GetTask(x) found %v, err %v", found, err)
			}
			if !slices.Equal(got.AheadOf, tt.want) {
				t.Errorf("ahead_of = %v; want %v", got.AheadOf, tt.want)
			}
		})
	}
}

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
		{"run status", func() error { return b.SetRunStatus("work", boardengine.RunStatus("running", "Weave")) }},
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

//testtiming:keep pins the created and revised stamps of each write path, which the tests covering its blocks never read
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
			if err := b.SetRunStatus("a", boardengine.RunStatus("running", "Weave")); err != nil {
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
