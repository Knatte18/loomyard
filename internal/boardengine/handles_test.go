// handles_test.go — tests of entry handles: their assignment on write and load, and the Handle selector.
// It also covers the titles that carry handles.

package boardengine_test

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// handlesOf returns each entry's slug mapped to its handle, as the board reads.
func handlesOf(t *testing.T, b *boardengine.Board) map[string]string {
	t.Helper()
	tasks, err := b.ListTasksFull()
	if err != nil {
		t.Fatalf("ListTasksFull: %v", err)
	}
	handles := map[string]string{}
	for _, task := range tasks {
		handles[task.Slug] = task.Handle
	}
	return handles
}

// sameHandles reports whether got and want map the same slugs to the same handles.
func sameHandles(got, want map[string]string) bool {
	if len(got) != len(want) {
		return false
	}
	for slug, handle := range want {
		if got[slug] != handle {
			return false
		}
	}
	return true
}

func TestHandles_AreStableAndGivenOutAgainAfterADay(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	now := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	b := boardengine.New(boardengine.Config{Path: t.TempDir(), Readme: "Home.md", DesignPrefix: "proposal-", Types: testTypes, Labels: testLabels, SkipGit: true,
		Clock: func() time.Time { return now }})
	upsert := func(fields map[string]any) func() error {
		return func() error { _, err := b.UpsertTask(fields); return err }
	}

	steps := []struct {
		name  string
		write func() error
		want  map[string]string
	}{
		{"adds", func() error {
			for _, fields := range []map[string]any{
				{"slug": "t-one", "kind": "task", "labels": bugLabels},
				{"slug": "n-bug", "kind": "note", "labels": bugLabels, "priority": "high"},
				{"slug": "t-two", "kind": "task", "labels": bugLabels},
				{"slug": "n-idea", "kind": "note", "labels": []string{"enhancement"}},
				{"slug": "n-bug2", "kind": "note", "labels": bugLabels},
			} {
				if err := upsert(fields)(); err != nil {
					return err
				}
			}
			return nil
		}, map[string]string{"t-one": "T1", "n-bug": "B1", "t-two": "T2", "n-idea": "E1", "n-bug2": "B2"}},
		{"remove by handle changes no other handle", func() error { return b.RemoveTask(boardengine.Handle("T2")) },
			map[string]string{"t-one": "T1", "n-bug": "B1", "n-idea": "E1", "n-bug2": "B2"}},
		{"a new task takes no number removed within the day, the highest included", upsert(map[string]any{"slug": "t-three", "kind": "task", "labels": bugLabels}),
			map[string]string{"t-one": "T1", "t-three": "T3", "n-bug": "B1", "n-idea": "E1", "n-bug2": "B2"}},
		{"promote by handle takes the next T", func() error { _, err := b.Promote(boardengine.Handle("b2")); return err },
			map[string]string{"t-one": "T1", "t-three": "T3", "n-bug": "B1", "n-idea": "E1", "n-bug2": "T4"}},
		{"a new note takes no number a promote left within the day", upsert(map[string]any{"slug": "n-bug3", "kind": "note", "labels": bugLabels}),
			map[string]string{"t-one": "T1", "t-three": "T3", "n-bug": "B1", "n-idea": "E1", "n-bug2": "T4", "n-bug3": "B3"}},
		{"a type change takes the new letter", upsert(map[string]any{"slug": "n-idea", "labels": bugLabels}),
			map[string]string{"t-one": "T1", "t-three": "T3", "n-bug": "B1", "n-idea": "B4", "n-bug2": "T4", "n-bug3": "B3"}},
		{"projects take P numbers", func() error {
			for _, slug := range []string{"p-one", "p-two"} {
				if err := upsert(map[string]any{"slug": slug, "kind": "project", "labels": bugLabels})(); err != nil {
					return err
				}
			}
			return nil
		}, map[string]string{"t-one": "T1", "t-three": "T3", "n-bug": "B1", "n-idea": "B4", "n-bug2": "T4", "n-bug3": "B3", "p-one": "P1", "p-two": "P2"}},
		{"set-status, set-deps and rename by handle keep every handle", func() error {
			if err := b.SetStatus(boardengine.Handle("T1"), strPtr("active")); err != nil {
				return err
			}
			if _, err := b.SetDeps(boardengine.Handle("t1"), []string{"t-three"}); err != nil {
				return err
			}
			_, err := b.Rename(boardengine.Handle("B1"), "n-renamed")
			return err
		}, map[string]string{"t-one": "T1", "t-three": "T3", "n-renamed": "B1", "n-idea": "B4", "n-bug2": "T4", "n-bug3": "B3", "p-one": "P1", "p-two": "P2"}},
		{"a merge keeps the handle of the entry it upserts, removed or not", func() error {
			_, _, err := b.MergeTasks([]string{"n-renamed", "n-idea"}, map[string]any{"slug": "n-renamed", "kind": "note", "labels": bugLabels}, nil)
			return err
		}, map[string]string{"t-one": "T1", "t-three": "T3", "n-renamed": "B1", "n-bug2": "T4", "n-bug3": "B3", "p-one": "P1", "p-two": "P2"}},
	}
	for _, step := range steps {
		if err := step.write(); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		if got := handlesOf(t, b); !sameHandles(got, step.want) {
			t.Fatalf("after %s: handles = %v; want %v", step.name, got, step.want)
		}
	}

	got, found, err := b.GetTask(boardengine.Handle("t1"))
	if err != nil || !found || got.Slug != "t-one" || got.Status == nil || *got.Status != "active" || strings.Join(got.DependsOn, ",") != "t-three" {
		t.Errorf("GetTask(Handle t1) = %+v, found %v, err %v; want t-one, active, depending on t-three", got, found, err)
	}
	// B2 was promoted, E1 changed type and was then merged away as B4, and T2 was removed.
	for handle, want := range map[boardengine.Handle]string{"b2": "n-bug2", "E1": "n-renamed", "B4": "n-renamed", "T2": "", "T9": ""} {
		if got, found, err := b.GetTask(handle); err != nil || got.Slug != want || found != (want != "") {
			t.Errorf("GetTask(Handle %s) = %q, found %v, err %v; want %q", handle, got.Slug, found, err, want)
		}
	}
	if err := b.RemoveTask(boardengine.Handle("B2")); err == nil || !strings.Contains(err.Error(), "T4") {
		t.Errorf("RemoveTask(Handle B2) = %v; want a refusal naming T4, the promoted entry's handle", err)
	}
	if _, err := b.UpsertTask(map[string]any{"slug": "t-one", "handle": "T7"}); err == nil || !strings.Contains(err.Error(), "assigns an entry's handle") {
		t.Errorf("UpsertTask(handle) err = %v; want a refusal naming that the board assigns handles", err)
	}

	// T2 was removed and B2 promoted away at the start, and B4 was merged away.
	for _, add := range []struct {
		after      time.Duration
		slug, kind string
		want       string
	}{
		{24*time.Hour - time.Second, "t-within-the-day", "task", "T5"},
		{0, "n-within-the-day", "note", "B5"},
		{time.Second, "t-after-the-day", "task", "T2"},
		{0, "n-after-the-day", "note", "B2"},
	} {
		now = now.Add(add.after)
		if err := upsert(map[string]any{"slug": add.slug, "kind": add.kind, "labels": bugLabels})(); err != nil {
			t.Fatalf("add %s: %v", add.slug, err)
		}
		if got := handlesOf(t, b)[add.slug]; got != add.want {
			t.Errorf("handle of %s = %s; want %s", add.slug, got, add.want)
		}
	}
	for handle, want := range map[boardengine.Handle]string{"B2": "n-after-the-day", "T4": "n-bug2", "E1": "n-renamed"} {
		if got, _, err := b.GetTask(handle); err != nil || got.Slug != want {
			t.Errorf("GetTask(Handle %s) = %q, err %v; want %q", handle, got.Slug, err, want)
		}
	}
	if got, _, err := b.GetTask("n-bug2"); err != nil || len(got.FormerHandles) != 0 {
		t.Errorf("former handles of n-bug2 = %v, err %v; want none once B2 is given out again", got.FormerHandles, err)
	}
}

func TestHandles_AssignedOnLoad(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	boardPath := t.TempDir()
	stored := `{"version":1,"entries":[
		{"id":5,"slug":"a","kind":"task","labels":["bug"]},
		{"id":2,"slug":"b","kind":"note","labels":["bug"]},
		{"id":9,"slug":"c","kind":"task","labels":["bug"],"handle":"T2"},
		{"id":1,"slug":"d","kind":"task","labels":["bug"]},
		{"id":10,"slug":"e","kind":"task","labels":["bug"],"handle":"T2"}],"handle_marks":{"T":7}}`
	if err := os.WriteFile(filepath.Join(boardPath, "board.json"), []byte(stored), 0o644); err != nil {
		t.Fatalf("write board.json: %v", err)
	}
	now := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	b := boardengine.New(boardengine.Config{Path: boardPath, Readme: "Home.md", DesignPrefix: "proposal-", Types: testTypes, Labels: testLabels, SkipGit: true,
		Clock: func() time.Time { return now }})
	want := map[string]string{"d": "T8", "b": "B1", "a": "T9", "c": "T2", "e": "T10"}

	if got := handlesOf(t, b); !sameHandles(got, want) {
		t.Errorf("handles before a write = %v; want %v", got, want)
	}
	brief, err := b.ListTasksBrief(nil)
	if err != nil || len(brief) != len(want) {
		t.Fatalf("ListTasksBrief = %+v, err %v; want %d entries", brief, err, len(want))
	}
	for _, entry := range brief {
		if entry.Handle != want[entry.Slug] {
			t.Errorf("ListTasksBrief entry %s has handle %q; want %q", entry.Slug, entry.Handle, want[entry.Slug])
		}
	}

	if err := b.Rerender(); err != nil {
		t.Fatalf("Rerender: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(boardPath, "board.json"))
	if err != nil {
		t.Fatalf("read board.json: %v", err)
	}
	if got := strings.Count(string(raw), `"handle"`); got != len(want) {
		t.Errorf("board.json names a handle %d times after a write; want %d:\n%s", got, len(want), raw)
	}
	if got := handlesOf(t, b); !sameHandles(got, want) {
		t.Errorf("handles after a write = %v; want %v", got, want)
	}

	// The stored board gives no time for its free numbers, so each waits a day from the first write.
	for _, add := range []struct {
		after      time.Duration
		slug, want string
	}{
		{23 * time.Hour, "f", "T11"},
		{time.Hour, "g", "T1"},
	} {
		now = now.Add(add.after)
		if _, err := b.UpsertTask(map[string]any{"slug": add.slug, "kind": "task", "labels": bugLabels}); err != nil {
			t.Fatalf("add %s: %v", add.slug, err)
		}
		want[add.slug] = add.want
		if got := handlesOf(t, b); !sameHandles(got, want) {
			t.Errorf("handles after adding %s = %v; want %v", add.slug, got, want)
		}
	}

	for _, slug := range []string{"e", "f"} {
		if err := b.RemoveTask(slug); err != nil {
			t.Fatalf("RemoveTask(%s): %v", slug, err)
		}
	}
	now = now.Add(24 * time.Hour)
	if err := b.Rerender(); err != nil {
		t.Fatalf("Rerender: %v", err)
	}
	raw, err = os.ReadFile(filepath.Join(boardPath, "board.json"))
	if err != nil {
		t.Fatalf("read board.json: %v", err)
	}
	var file struct {
		Marks map[string]int       `json:"handle_marks"`
		Freed map[string]time.Time `json:"handle_freed"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatalf("unmarshal board.json: %v", err)
	}
	// T10 and T11 have waited out their day above every handle in use, so the file keeps nothing of them.
	_, keepsTaken := file.Freed["T1"]
	_, keepsTop := file.Freed["T10"]
	if file.Marks["T"] != 9 || keepsTaken || keepsTop {
		t.Errorf("handle_marks T = %d, handle_freed = %v; want mark 9 and no time for T1, T10 or T11", file.Marks["T"], file.Freed)
	}
}

func TestHandles_UndecidedLetterKeepsNoDuplicate(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	boardPath := t.TempDir()
	stored := `{"version":1,"entries":[
		{"id":1,"slug":"decided","kind":"note","labels":["bug"],"handle":"B1"},
		{"id":2,"slug":"undecided-dup","kind":"note","labels":["removed-type"],"handle":"B1"},
		{"id":3,"slug":"undecided-free","kind":"note","labels":["removed-type"],"handle":"R7"}]}`
	if err := os.WriteFile(filepath.Join(boardPath, "board.json"), []byte(stored), 0o644); err != nil {
		t.Fatalf("write board.json: %v", err)
	}
	b := boardengine.New(boardengine.Config{Path: boardPath, Readme: "Home.md", DesignPrefix: "proposal-", Types: testTypes, Labels: testLabels, SkipGit: true})
	want := map[string]string{"decided": "B1", "undecided-dup": "", "undecided-free": "R7"}

	if got := handlesOf(t, b); !sameHandles(got, want) {
		t.Errorf("handles = %v; want %v", got, want)
	}
}

func TestTitleWithHandle(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// board is the board.json the board directory holds; empty means none.
		board string
		slug  string
		want  string
	}{
		{"AnEntryWithAHandleOpensTheName", `{"version":1,"entries":[{"id":1,"slug":"run","kind":"task","labels":["bug"],"handle":"T4"}]}`, "run", "T4: window"},
		{"ABoardWithoutTheEntryKeepsTheName", `{"version":1,"entries":[{"id":1,"slug":"other","kind":"task","labels":["bug"],"handle":"T4"}]}`, "run", "window"},
		{"AnEntryWithNoHandleKeepsTheName", `{"version":1,"entries":[{"id":1,"slug":"run","kind":"note","labels":["removed-type"]}]}`, "run", "window"},
		{"AnUnreadableBoardKeepsTheName", `{"version":1,"entries":[`, "run", "window"},
		{"NoBoardKeepsTheName", "", "run", "window"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			boardPath := t.TempDir()
			if tt.board != "" {
				if err := os.WriteFile(filepath.Join(boardPath, "board.json"), []byte(tt.board), 0o644); err != nil {
					t.Fatalf("write board.json: %v", err)
				}
			}
			if got := boardengine.TitleWithHandle(boardPath, tt.slug, "window"); got != tt.want {
				t.Errorf("TitleWithHandle(%q, %q) = %q; want %q", tt.slug, "window", got, tt.want)
			}
		})
	}
}

func TestWorkspaceFolderNames(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const board = `{"version":1,"entries":[` +
		`{"id":1,"slug":"bm","kind":"project","labels":["bug"],"beam":true,"handle":"P2"},` +
		`{"id":2,"slug":"proj","kind":"project","labels":["bug"],"handle":"P3"},` +
		`{"id":3,"slug":"inner","kind":"project","labels":["bug"],"project":"bm","handle":"P6"},` +
		`{"id":4,"slug":"gate-shard","kind":"task","labels":["bug"],"project":"proj","handle":"T7"},` +
		`{"id":5,"slug":"adopt","kind":"task","labels":["bug"],"handle":"T12"},` +
		`{"id":6,"slug":"wellbore","kind":"task","labels":["bug"],"project":"bm","handle":"T4"},` +
		`{"id":7,"slug":"deep","kind":"task","labels":["bug"],"project":"inner","handle":"T5"},` +
		`{"id":8,"slug":"orphan","kind":"task","labels":["bug"],"project":"gone","handle":"T10"},` +
		`{"id":9,"slug":"nohandle","kind":"note","labels":["removed-type"]},` +
		`{"id":10,"slug":"under-nohandle","kind":"task","labels":["bug"],"project":"nohandle","handle":"T11"}]}`
	tests := []struct {
		name string
		// board is the board.json the board directory holds; empty means none.
		board string
		want  map[string]string
	}{
		{"EntriesInAProjectTakeItsHandle", board, map[string]string{
			"inner":      "P2: inner",
			"gate-shard": "P3: gate-shard",
			"wellbore":   "P2: wellbore",
			"deep":       "P6: deep",
		}},
		{"AnUnreadableBoardNamesNoEntry", `{"version":1,"entries":[`, nil},
		{"NoBoardNamesNoEntry", "", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			hub := t.TempDir()
			boardDir := fabriclayout.BoardDir(hub)
			if err := os.MkdirAll(boardDir, 0o755); err != nil {
				t.Fatalf("make the board directory: %v", err)
			}
			if tt.board != "" {
				if err := os.WriteFile(filepath.Join(boardDir, "board.json"), []byte(tt.board), 0o644); err != nil {
					t.Fatalf("write board.json: %v", err)
				}
			}

			if got := boardengine.WorkspaceFolderNames(hub); !maps.Equal(got, tt.want) {
				t.Errorf("WorkspaceFolderNames() = %v; want %v", got, tt.want)
			}
		})
	}
}

func TestWindowTitles(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const prime = "main"
	const board = `{"version":1,"entries":[` +
		`{"id":1,"slug":"bm","kind":"project","labels":["bug"],"beam":true,"handle":"P2"},` +
		`{"id":2,"slug":"proj","kind":"project","labels":["bug"],"handle":"P3"},` +
		`{"id":3,"slug":"inner","kind":"project","labels":["bug"],"project":"bm","handle":"P6"},` +
		`{"id":4,"slug":"gate-shard","kind":"task","labels":["bug"],"project":"proj","handle":"T7"},` +
		`{"id":5,"slug":"adopt","kind":"task","labels":["bug"],"handle":"T12"},` +
		`{"id":6,"slug":"wellbore","kind":"task","labels":["bug"],"project":"bm","handle":"T4"},` +
		`{"id":7,"slug":"deep","kind":"task","labels":["bug"],"project":"inner","handle":"T5"},` +
		`{"id":8,"slug":"closed","kind":"project","labels":["bug"],"beam":true,"status":"done","handle":"P8"},` +
		`{"id":9,"slug":"after-closed","kind":"task","labels":["bug"],"project":"closed","handle":"T9"},` +
		`{"id":10,"slug":"orphan","kind":"task","labels":["bug"],"project":"gone","handle":"T10"}]}`
	tests := []struct {
		name string
		// shortname is the hub's recorded shortname; empty records none.
		shortname string
		// board is the board.json the board directory holds; empty means none.
		board string
		slug  string
		// noPrime passes an empty primeName.
		noPrime bool
		want    string
	}{
		{name: "ThePrimeIsTheOrchsOfTheRootProject", shortname: "ly", board: board, slug: prime, want: "ORCH [ly:P0] root"},
		{name: "ABeamIsTheOrchsOfItsProject", shortname: "ly", board: board, slug: "bm", want: "ORCH [ly:P2] bm"},
		{name: "ATaskInAProject", shortname: "ly", board: board, slug: "gate-shard", want: "T7 [ly:P3] gate-shard"},
		{name: "ATaskUnderRootNamesTheRootProject", shortname: "ly", board: board, slug: "adopt", want: "T12 [ly:P0] adopt"},
		{name: "ATaskUnderABeam", shortname: "ly", board: board, slug: "wellbore", want: "T4 [ly:P2] wellbore"},
		{name: "ATaskInAProjectUnderABeamTakesTheBeam", shortname: "ly", board: board, slug: "deep", want: "T5 [ly:P2] deep"},
		{name: "ATaskUnderADoneBeamTakesTheBeamsHandle", shortname: "ly", board: board, slug: "after-closed", want: "T9 [ly:P8] after-closed"},
		{name: "ATaskWhoseProjectIsMissingLeavesOutTheProject", shortname: "ly", board: board, slug: "orphan", want: "T10 [ly] orphan"},
		{name: "AWorktreeOffTheBoard", shortname: "ly", board: board, slug: "stray", want: "[ly] stray"},
		{name: "NoShortname", board: board, slug: "gate-shard", want: "T7 [P3] gate-shard"},
		{name: "NoPrimeNameTitlesThePrimesSlugOffTheBoard", shortname: "ly", board: board, slug: prime, noPrime: true, want: "[ly] main"},
		{name: "AnUnreadableBoardLeavesOutTheHandles", shortname: "ly", board: `{"version":1,"entries":[`, slug: "gate-shard", want: "[ly] gate-shard"},
		{name: "AnUnreadableBoardTitlesABeamBySlug", shortname: "ly", board: `{"version":1,"entries":[`, slug: "bm", want: "[ly] bm"},
		{name: "NoBoardStillTitlesThePrime", shortname: "ly", slug: prime, want: "ORCH [ly:P0] root"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			hub := t.TempDir()
			boardDir := fabriclayout.BoardDir(hub)
			if err := os.MkdirAll(boardDir, 0o755); err != nil {
				t.Fatalf("make the board directory: %v", err)
			}
			if tt.board != "" {
				if err := os.WriteFile(filepath.Join(boardDir, "board.json"), []byte(tt.board), 0o644); err != nil {
					t.Fatalf("write board.json: %v", err)
				}
			}
			if tt.shortname != "" {
				if err := fabricengine.WriteShortname(boardDir, tt.shortname); err != nil {
					t.Fatalf("record the shortname: %v", err)
				}
			}

			primeName := prime
			if tt.noPrime {
				primeName = ""
			}

			if got := boardengine.ConsoleWindowTitle(hub, primeName, tt.slug); got != tt.want {
				t.Errorf("ConsoleWindowTitle(%q) = %q; want %q", tt.slug, got, tt.want)
			}
		})
	}
}

func TestRecipeWindowTitle(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const board = `{"version":1,"entries":[` +
		`{"id":1,"slug":"bm","kind":"project","labels":["bug"],"beam":true,"handle":"P2"},` +
		`{"id":2,"slug":"proj","kind":"project","labels":["bug"],"handle":"P3"},` +
		`{"id":3,"slug":"gate-shard","kind":"task","labels":["bug"],"project":"proj","handle":"T7"}]}`
	tests := []struct {
		name string
		// board is the board.json the board directory holds; empty means none.
		board string
		slug  string
		want  string
	}{
		{"ATaskInAProject", board, "gate-shard", "T7 [ly:P3] pawl"},
		{"ABeamTakesNoLead", board, "bm", "[ly:P2] pawl"},
		{"AWorktreeOffTheBoard", board, "stray", "[ly] pawl"},
		{"AnUnreadableBoardLeavesOutTheHandles", `{"version":1,"entries":[`, "gate-shard", "[ly] pawl"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			hub := t.TempDir()
			boardDir := fabriclayout.BoardDir(hub)
			if err := os.MkdirAll(boardDir, 0o755); err != nil {
				t.Fatalf("make the board directory: %v", err)
			}
			if err := os.WriteFile(filepath.Join(boardDir, "board.json"), []byte(tt.board), 0o644); err != nil {
				t.Fatalf("write board.json: %v", err)
			}
			if err := fabricengine.WriteShortname(boardDir, "ly"); err != nil {
				t.Fatalf("record the shortname: %v", err)
			}

			if got := boardengine.RecipeWindowTitle(hub, tt.slug, "pawl"); got != tt.want {
				t.Errorf("RecipeWindowTitle(%q, pawl) = %q; want %q", tt.slug, got, tt.want)
			}
		})
	}
}
