// view_test.go covers the board's view projection (view.go).
// It checks the rendered data script, the entry and board revisions and the view a read of the board gives.

package boardengine_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// readmePlacement is where a README puts one entry: its project's handle, its section and its After handles.
type readmePlacement struct {
	project, section string
	hasAfter         bool
	after            []string
}

// readmePlacements reads the placement of every table row of a README, keyed by the row's handle.
func readmePlacements(readme string) map[string]readmePlacement {
	type openProject struct {
		handle string
		level  int
	}
	var open []openProject
	closeFrom := func(level int) {
		for len(open) > 0 && open[len(open)-1].level >= level {
			open = open[:len(open)-1]
		}
	}
	placements := map[string]readmePlacement{}
	section, afterColumn := "", -1
	for _, line := range strings.Split(readme, "\n") {
		if _, rest, found := strings.Cut(line, `<summary><strong><a href="`); found {
			_, text, _ := strings.Cut(rest, `">`)
			handle, _, _ := strings.Cut(text, " ")
			closeFrom(2)
			open = append(open, openProject{handle, 2})
			continue
		}
		if name := strings.TrimLeft(line, "#"); name != line {
			level := len(line) - len(name)
			name = strings.TrimSpace(name)
			if link, isProject := strings.CutPrefix(name, "["); isProject {
				handle, _, _ := strings.Cut(link, " ")
				closeFrom(level)
				open = append(open, openProject{handle, level})
				continue
			}
			if name == "Own entries" {
				closeFrom(level)
				continue
			}
			section, _, _ = strings.Cut(name, " (")
			continue
		}
		if !strings.HasPrefix(line, "| ") {
			continue
		}
		cells := strings.Split(strings.Trim(line, "|"), "|")
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		switch cells[0] {
		case "#":
			afterColumn = slices.Index(cells, "After")
		case "---":
		default:
			placement := readmePlacement{project: open[len(open)-1].handle, section: section, after: []string{}}
			if afterColumn >= 0 {
				placement.hasAfter = true
				if cells[afterColumn] != "" {
					placement.after = strings.Split(cells[afterColumn], "<br>")
				}
			}
			placements[cells[0]] = placement
		}
	}
	return placements
}

// decodeBoardData reads the view out of a data script.
func decodeBoardData(t *testing.T, script string) boardengine.BoardView {
	t.Helper()
	encoded, hasPrefix := strings.CutPrefix(script, "window.BOARD = ")
	encoded, hasSuffix := strings.CutSuffix(encoded, ";\n")
	if !hasPrefix || !hasSuffix {
		t.Fatalf("board-data.js = %q; want `window.BOARD = <json>;` and a newline", script)
	}
	var view boardengine.BoardView
	if err := json.Unmarshal([]byte(encoded), &view); err != nil {
		t.Fatalf("decode board-data.js: %v", err)
	}
	return view
}

// viewEntry returns the entry of view with slug.
func viewEntry(t *testing.T, view boardengine.BoardView, slug string) boardengine.ViewEntry {
	t.Helper()
	index := slices.IndexFunc(view.Entries, func(e boardengine.ViewEntry) bool { return e.Slug == slug })
	if index < 0 {
		t.Fatalf("view holds no entry %q", slug)
	}
	return view.Entries[index]
}

// entryRevision returns the revision of task.
func entryRevision(t *testing.T, task boardengine.Task) string {
	t.Helper()
	revision, err := boardengine.EntryRevision(task)
	if err != nil {
		t.Fatalf("EntryRevision(%q) error = %v; want nil", task.Slug, err)
	}
	return revision
}

func TestRenderBoardData(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	task, note, project := boardengine.KindTask, boardengine.KindNote, boardengine.KindProject
	done := stringPtr(boardengine.StatusDone)
	created, revised := renderTime.AddDate(0, 0, -40), renderTime.AddDate(0, 0, -3)
	tasks := []boardengine.Task{
		{ID: 1, Handle: "P1", Slug: "outer", Title: "Outer", Kind: project, Brief: "Outer brief", Labels: []string{"enhancement"}, Body: "outer body"},
		{ID: 2, Handle: "P2", Slug: "inner", Title: "Inner", Kind: project, Project: "outer"},
		{ID: 3, Handle: "P3", Slug: "finished", Title: "Finished", Kind: project, Status: done},
		{ID: 4, Handle: "P4", Slug: "orphan", Title: "Orphan", Kind: project, Project: "finished"},
		{ID: 5, Handle: "T1", Slug: "ready", Title: "Ready work", Kind: task, Project: "outer", Labels: []string{"bug", "ui"}, Brief: "brief", Body: "</script> <b>bold</b>", Created: created, Revised: revised},
		{ID: 6, Handle: "T2", Slug: "second", Title: "Second", Kind: task, Project: "inner", DependsOn: []string{"ready"}},
		{ID: 7, Handle: "T3", Slug: "third", Title: "Third", Kind: task, DependsOn: []string{"second", "shipped"}},
		{ID: 8, Handle: "T4", Slug: "unreleased", Title: "Unreleased", Kind: task, Status: stringPtr(boardengine.StatusDraft)},
		{ID: 9, Handle: "T5", Slug: "shipped", Title: "Shipped", Kind: task, Project: "outer", Status: done},
		{ID: 10, Handle: "T6", Slug: "leftover", Title: "Leftover", Kind: task, Project: "finished"},
		{ID: 11, Handle: "T7", Slug: "decided", Title: "Decided", Kind: task, Project: "orphan", Discussed: true, Body: "decided body"},
		{ID: 12, Handle: "T8", Slug: "busy", Title: "Busy", Kind: task, Status: stringPtr("running · Preflight")},
		{ID: 13, Handle: "B1", Slug: "broken", Title: "Broken", Kind: note, Labels: []string{"bug"}},
		{ID: 14, Handle: "E1", Slug: "wish", Title: "Wish", Kind: note, Project: "inner", Labels: []string{"enhancement"}},
	}
	out := boardengine.Outputs{Readme: "README.md", DesignPrefix: "design-", DefaultRecipe: "darn", Types: []string{"bug", "enhancement"}, Labels: []string{"ui"}}
	files, err := boardengine.Render(tasks, "neve", out, renderTime)
	if err != nil {
		t.Fatalf("Render() error = %v; want nil", err)
	}
	script := files["board-data.js"]
	view := decodeBoardData(t, script)

	t.Run("EntriesSitWhereTheReadmePutsThem", func(t *testing.T) {
		t.Parallel()
		placements := readmePlacements(files["README.md"])
		for _, entry := range view.Entries {
			// A done project has no README section, so its own task is checked on its own below.
			if entry.Slug == "leftover" {
				continue
			}
			placement, found := placements[entry.Handle]
			if !found {
				t.Errorf("README holds no row for %s", entry.Handle)
				continue
			}
			if entry.Project != placement.project || entry.Section != placement.section {
				t.Errorf("%s project, section = %s, %q; want %s, %q", entry.Handle, entry.Project, entry.Section, placement.project, placement.section)
			}
			if placement.hasAfter && !slices.Equal(entry.WaitsOn, placement.after) {
				t.Errorf("%s waits_on = %v; want %v", entry.Handle, entry.WaitsOn, placement.after)
			}
		}
		if got := viewEntry(t, view, "third").WaitsOn; !slices.Equal(got, []string{"T2"}) {
			t.Errorf("third waits_on = %v; want [T2]", got)
		}
		if got := viewEntry(t, view, "leftover").Project; got != "P3" {
			t.Errorf("leftover project = %s; want P3, its done project", got)
		}
	})

	t.Run("ProjectsNestAsTheReadmeNestsThem", func(t *testing.T) {
		t.Parallel()
		want := []boardengine.ViewProject{
			{Handle: "P0", Slug: "root", Title: "Root: entries under no project", Labels: []string{}},
			{Handle: "P1", Slug: "outer", Title: "Outer", Brief: "Outer brief", Labels: []string{"enhancement"}, Parent: "P0", DesignFile: "design-outer.md"},
			{Handle: "P2", Slug: "inner", Title: "Inner", Labels: []string{}, Parent: "P1"},
			{Handle: "P4", Slug: "orphan", Title: "Orphan", Labels: []string{}, Parent: "P0"},
		}
		if !reflect.DeepEqual(view.Projects, want) {
			t.Errorf("projects = %+v; want %+v", view.Projects, want)
		}
	})

	t.Run("HeaderAndEntryFields", func(t *testing.T) {
		t.Parallel()
		wantSections := []string{"Running", "Ready", "Layer A", "Layer B", "Draft", "Bugs", "Enhancements", "Done"}
		if !slices.Equal(view.Sections, wantSections) {
			t.Errorf("sections = %v; want %v", view.Sections, wantSections)
		}
		if !slices.Equal(view.Types, out.Types) || !slices.Equal(view.Areas, []string{"ui"}) {
			t.Errorf("types, areas = %v, %v; want %v, [ui]", view.Types, view.Areas, out.Types)
		}
		if view.PrimeOwner != "neve" || view.Rendered != "2026-10-12T09:30:00Z" {
			t.Errorf("prime_owner, rendered = %q, %q; want neve, 2026-10-12T09:30:00Z", view.PrimeOwner, view.Rendered)
		}

		ready := viewEntry(t, view, "ready")
		if ready.DesignFile != "design-ready.md" || ready.Recipe != "darn" || ready.Owner != "neve" {
			t.Errorf("ready design_file, recipe, owner = %q, %q, %q; want design-ready.md, darn, neve", ready.DesignFile, ready.Recipe, ready.Owner)
		}
		if !ready.Created.Equal(created) || !ready.Revised.Equal(revised) {
			t.Errorf("ready created, revised = %v, %v; want %v, %v", ready.Created, ready.Revised, created, revised)
		}
		if !slices.Equal(ready.Types, []string{"bug"}) || !slices.Equal(ready.Areas, []string{"ui"}) {
			t.Errorf("ready types, areas = %v, %v; want [bug], [ui]", ready.Types, ready.Areas)
		}
		if got := viewEntry(t, view, "second").DesignFile; got != "" {
			t.Errorf("second design_file = %q; want none without a body", got)
		}
		if got := viewEntry(t, view, "broken").Recipe; got != "" {
			t.Errorf("note recipe = %q; want none", got)
		}
		if got := viewEntry(t, view, "decided").DecisionFile; got != "decision-decided.md" {
			t.Errorf("decided decision_file = %q; want decision-decided.md", got)
		}
		for _, stored := range tasks {
			if stored.Kind == project {
				continue
			}
			if got, want := viewEntry(t, view, stored.Slug).Revision, entryRevision(t, stored); got != want {
				t.Errorf("%s revision = %s; want %s", stored.Slug, got, want)
			}
		}
		if strings.Contains(script, "</script>") || strings.Contains(script, "<b>") {
			t.Errorf("board-data.js holds literal markup from a body:\n%s", script)
		}
	})

	t.Run("MissingDecisionRecordKeepsTheStoredRevision", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		if err := boardengine.RenderToDisk(dir, tasks, "neve", out, renderTime); err != nil {
			t.Fatalf("RenderToDisk() error = %v; want nil", err)
		}
		written, err := os.ReadFile(filepath.Join(dir, "board-data.js"))
		if err != nil {
			t.Fatalf("read board-data.js: %v", err)
		}
		decided := viewEntry(t, decodeBoardData(t, string(written)), "decided")
		stored := tasks[slices.IndexFunc(tasks, func(task boardengine.Task) bool { return task.Slug == "decided" })]
		if decided.DecisionFile != "" || decided.Revision != entryRevision(t, stored) {
			t.Errorf("decided decision_file, revision = %q, %s; want none and the stored entry's %s", decided.DecisionFile, decided.Revision, entryRevision(t, stored))
		}
	})

	t.Run("BoardRevision", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		if got, err := boardengine.BoardRevision(dir); err != nil || got != "" {
			t.Errorf("BoardRevision() without board.json = %q, %v; want \"\" and no error", got, err)
		}
		if err := os.WriteFile(filepath.Join(dir, "board.json"), []byte("abc"), 0o644); err != nil {
			t.Fatalf("write board.json: %v", err)
		}
		const want = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
		if got, err := boardengine.BoardRevision(dir); err != nil || got != want {
			t.Errorf("BoardRevision() = %q, %v; want %q", got, err, want)
		}
	})

	t.Run("ViewReadsMigratedEntriesWithoutSaving", func(t *testing.T) {
		t.Parallel()
		var boardPath string
		b := newProjectBoard(t, func(cfg *boardengine.Config) { boardPath = cfg.Path })
		seedBoardJSON(t, boardPath, `{"id":0,"slug":"a","title":"A","kind":"task","labels":["bug"]}`)
		before, err := os.ReadFile(filepath.Join(boardPath, "board.json"))
		if err != nil {
			t.Fatalf("read board.json: %v", err)
		}

		view, err := b.View()
		if err != nil {
			t.Fatalf("View() error = %v; want nil", err)
		}

		migrated := boardengine.Task{Handle: "T1", Slug: "a", Title: "A", Kind: task, Labels: []string{"bug"}, Issues: []int{}, DependsOn: []string{}, Status: stringPtr(boardengine.StatusDraft)}
		if got, want := viewEntry(t, view, "a").Revision, entryRevision(t, migrated); got != want {
			t.Errorf("View() revision = %s; want the migrated entry's %s", got, want)
		}
		after, err := os.ReadFile(filepath.Join(boardPath, "board.json"))
		if err != nil {
			t.Fatalf("read board.json: %v", err)
		}
		if !bytes.Equal(before, after) {
			t.Errorf("View() rewrote board.json: %s", after)
		}
	})
}
