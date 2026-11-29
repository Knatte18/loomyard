// view_test.go tests the view projection that Render returns as board-data.js, Board.View and the board revision.

package boardengine_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// readmePlace is where a README lists one entry: its section, the handle of its project and its After cell.
type readmePlace struct {
	section string
	project string
	waitsOn []string
}

// readmePlaces reads the place of every table row of readme, keyed by the row's handle.
func readmePlaces(readme string) map[string]readmePlace {
	places := map[string]readmePlace{}
	// projects holds the handle of the project each heading level is inside; a README section summary stands at level two.
	projects := map[int]string{}
	project, section := "", ""
	var columns []string
	for _, line := range strings.Split(readme, "\n") {
		hashes := len(line) - len(strings.TrimLeft(line, "#"))
		switch {
		case strings.HasPrefix(line, "<summary>"):
			_, after, _ := strings.Cut(line, `.md">`)
			project, _, _ = strings.Cut(after, " ")
			projects[2] = project
		case hashes > 0 && strings.HasPrefix(line[hashes:], " ["):
			project, _, _ = strings.Cut(line[hashes+2:], " ")
			projects[hashes] = project
		case hashes > 0 && line[hashes:] == " Own entries":
			project = projects[hashes-1]
		case hashes > 0:
			section, _, _ = strings.Cut(line[hashes+1:], " (")
		case strings.HasPrefix(line, "| # "):
			columns = strings.Split(strings.Trim(line, "| "), " | ")
		case strings.HasPrefix(line, "| ") && !strings.HasPrefix(line, "| ---"):
			cells := strings.Split(line, "|")
			place := readmePlace{section: section, project: project, waitsOn: []string{}}
			if at := slices.Index(columns, "After"); at >= 0 {
				if cell := strings.TrimSpace(cells[at+1]); cell != "" {
					place.waitsOn = strings.Split(strings.ReplaceAll(cell, "`", ""), "<br>")
				}
			}
			places[strings.TrimSpace(cells[1])] = place
		}
	}
	return places
}

// decodeBoardData returns the projection that the content of board-data.js assigns.
func decodeBoardData(t *testing.T, script string) boardengine.BoardView {
	t.Helper()
	body, opens := strings.CutPrefix(script, "window.BOARD = ")
	body, closes := strings.CutSuffix(body, ";\n")
	if !opens || !closes {
		t.Fatalf("board-data.js = %q; want a window.BOARD assignment", script)
	}
	var view boardengine.BoardView
	if err := json.Unmarshal([]byte(body), &view); err != nil {
		t.Fatalf("decode board-data.js: %v", err)
	}
	return view
}

// viewEntry returns the entry of view with the slug, failing t when there is none.
func viewEntry(t *testing.T, view boardengine.BoardView, slug string) boardengine.ViewEntry {
	t.Helper()
	for _, entry := range view.Entries {
		if entry.Slug == slug {
			return entry
		}
	}
	t.Fatalf("view holds no entry %q", slug)
	return boardengine.ViewEntry{}
}

// revisionOf returns the revision of task, failing t when it cannot be taken.
func revisionOf(t *testing.T, task boardengine.Task) string {
	t.Helper()
	revision, err := boardengine.EntryRevision(task)
	if err != nil {
		t.Fatalf("EntryRevision(%q): %v", task.Slug, err)
	}
	return revision
}

// viewFixture returns a board of projects, tasks in several layers, notes and done entries.
func viewFixture() []boardengine.Task {
	task, note, project := boardengine.KindTask, boardengine.KindNote, boardengine.KindProject
	return []boardengine.Task{
		{ID: 1, Handle: "P1", Slug: "alpha", Title: "Alpha", Kind: project, Body: "alpha body", Brief: "The first.", Labels: []string{"enhancement"}},
		{ID: 2, Handle: "P2", Slug: "beta", Title: "Beta", Kind: project, Project: "alpha"},
		{ID: 3, Handle: "P3", Slug: "gone", Title: "Gone", Kind: project, Status: stringPtr("done")},
		{ID: 4, Handle: "P4", Slug: "left", Title: "Left", Kind: project, Project: "gone"},
		{ID: 5, Handle: "T1", Slug: "base", Title: "Base", Kind: task, Project: "alpha", Labels: []string{"bug", "ui"}, Body: "</script><b>bold</b>", Brief: "The base.", Created: renderTime.AddDate(0, 0, -9), Revised: renderTime.AddDate(0, 0, -2)},
		{ID: 6, Handle: "T2", Slug: "next", Title: "Next", Kind: task, Project: "alpha", DependsOn: []string{"base"}},
		{ID: 7, Handle: "T3", Slug: "last", Title: "Last", Kind: task, Project: "beta", DependsOn: []string{"next", "ghost"}},
		{ID: 8, Handle: "T4", Slug: "unreleased", Title: "Unreleased", Kind: task, Status: stringPtr(boardengine.StatusDraft)},
		{ID: 9, Handle: "T5", Slug: "busy", Title: "Busy", Kind: task, Status: stringPtr("running · Webster")},
		{ID: 10, Handle: "T6", Slug: "sketched", Title: "Sketched", Kind: task, Discussed: true},
		{ID: 11, Handle: "T7", Slug: "landed", Title: "Landed", Kind: task, Status: stringPtr("done")},
		{ID: 12, Handle: "T8", Slug: "orphan", Title: "Orphan", Kind: task, Project: "gone"},
		{ID: 13, Handle: "T9", Slug: "apart", Title: "Apart", Kind: task, Isolated: true},
		{ID: 14, Handle: "E1", Slug: "wish", Title: "Wish", Kind: note, Labels: []string{"enhancement"}},
		{ID: 15, Handle: "R1", Slug: "study", Title: "Study", Kind: note, Labels: []string{"research", "ui"}, Project: "alpha"},
		{ID: 16, Handle: "N1", Slug: "loose", Title: "Loose", Kind: note},
	}
}

// TestRenderBoardData pins the view projection and the revisions taken of entries and of board.json.
// The projection places every entry as the README does and carries each project's and entry's fields.
func TestRenderBoardData(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	out := boardengine.Outputs{Readme: "README.md", DesignPrefix: "design-", Types: readmeTypes, Labels: []string{"ui", "board"}, DefaultRecipe: "darn"}

	t.Run("Projection", func(t *testing.T) {
		t.Parallel()
		tasks := viewFixture()
		result, err := boardengine.Render(tasks, "neve", out, renderTime)
		if err != nil {
			t.Fatalf("Render: %v", err)
		}
		script := result[boardengine.BoardDataFile]
		for _, literal := range []string{"</script>", "<b>"} {
			if strings.Contains(script, literal) {
				t.Errorf("board-data.js holds a literal %q", literal)
			}
		}
		view := decodeBoardData(t, script)

		places := readmePlaces(result["README.md"])
		if len(view.Entries) != 12 {
			t.Errorf("view holds %d entries; want the 12 tasks and notes", len(view.Entries))
		}
		for _, entry := range view.Entries {
			got := readmePlace{section: entry.Section, project: entry.Project, waitsOn: entry.WaitsOn}
			want := places[entry.Handle]
			// A done project has no README section: its entries are listed under no project's heading of their own.
			if entry.Slug == "orphan" {
				want = readmePlace{section: "Ready", project: "P3", waitsOn: []string{}}
			}
			if got.section != want.section || got.project != want.project || !slices.Equal(got.waitsOn, want.waitsOn) {
				t.Errorf("entry %q placed %+v; the README places it %+v", entry.Slug, got, want)
			}
		}
		if got := viewEntry(t, view, "last").WaitsOn; !slices.Equal(got, []string{"T2", "ghost"}) {
			t.Errorf("waits_on of last = %v; want [T2 ghost]", got)
		}

		var parents []string
		for _, project := range view.Projects {
			parents = append(parents, project.Handle+" "+project.Slug+" "+project.Parent+" "+project.DesignFile)
		}
		wantParents := []string{"P0 root  ", "P1 alpha P0 design-alpha.md", "P2 beta P1 ", "P4 left P0 "}
		if !slices.Equal(parents, wantParents) {
			t.Errorf("projects = %q; want %q", parents, wantParents)
		}

		wantSections := []string{"Running", "Ready", "Layer A", "Layer B", "Independent", "Draft", "Research", "Enhancements", "Other", "Done"}
		if !slices.Equal(view.Sections, wantSections) {
			t.Errorf("sections = %v; want %v", view.Sections, wantSections)
		}
		if !slices.Equal(view.Types, readmeTypes) || !slices.Equal(view.Areas, []string{"ui", "board"}) {
			t.Errorf("types, areas = %v, %v; want %v, [ui board]", view.Types, view.Areas, readmeTypes)
		}
		if view.PrimeOwner != "neve" || view.Rendered != "2026-10-12T09:30:00Z" {
			t.Errorf("prime_owner, rendered = %q, %q; want neve, 2026-10-12T09:30:00Z", view.PrimeOwner, view.Rendered)
		}

		alpha := view.Projects[1]
		if alpha.Title != "Alpha" || alpha.Brief != "The first." || !slices.Equal(alpha.Labels, []string{"enhancement"}) {
			t.Errorf("alpha title, brief, labels = %q, %q, %v; want Alpha, The first., [enhancement]", alpha.Title, alpha.Brief, alpha.Labels)
		}
		if got := viewEntry(t, view, "sketched").DecisionFile; got != "decision-sketched.md" {
			t.Errorf("decision_file of sketched = %q; want decision-sketched.md", got)
		}

		base := viewEntry(t, view, "base")
		if base.Brief != "The base." || base.Body != "</script><b>bold</b>" {
			t.Errorf("base brief, body = %q, %q; want the stored text", base.Brief, base.Body)
		}
		if base.DesignFile != "design-base.md" || base.Recipe != "darn" || base.Owner != "neve" {
			t.Errorf("base design_file, recipe, owner = %q, %q, %q; want design-base.md, darn, neve", base.DesignFile, base.Recipe, base.Owner)
		}
		if !base.Created.Equal(renderTime.AddDate(0, 0, -9)) || !base.Revised.Equal(renderTime.AddDate(0, 0, -2)) {
			t.Errorf("base created, revised = %v, %v; want the stored dates", base.Created, base.Revised)
		}
		if !slices.Equal(base.Types, []string{"bug"}) || !slices.Equal(base.Areas, []string{"ui"}) {
			t.Errorf("base types, areas = %v, %v; want [bug], [ui]", base.Types, base.Areas)
		}
		if got := viewEntry(t, view, "next").DesignFile; got != "" {
			t.Errorf("design_file of next = %q; want none", got)
		}
		if got := viewEntry(t, view, "wish").Recipe; got != "" {
			t.Errorf("recipe of a note = %q; want none", got)
		}
		for _, task := range tasks {
			if task.Kind == boardengine.KindProject {
				continue
			}
			if got, want := viewEntry(t, view, task.Slug).Revision, revisionOf(t, task); got != want {
				t.Errorf("revision of %q = %q; want %q", task.Slug, got, want)
			}
		}
	})

	t.Run("MissingDecisionRecord", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		task := boardengine.Task{ID: 1, Handle: "T1", Slug: "sketched", Title: "Sketched", Kind: boardengine.KindTask, Discussed: true}
		if err := boardengine.RenderToDisk(dir, []boardengine.Task{task}, "", out, renderTime); err != nil {
			t.Fatalf("RenderToDisk: %v", err)
		}
		script, err := os.ReadFile(filepath.Join(dir, boardengine.BoardDataFile))
		if err != nil {
			t.Fatalf("read board-data.js: %v", err)
		}
		entry := viewEntry(t, decodeBoardData(t, string(script)), "sketched")
		if entry.DecisionFile != "" {
			t.Errorf("decision_file = %q; want none for a missing record", entry.DecisionFile)
		}
		if want := revisionOf(t, task); entry.Revision != want {
			t.Errorf("revision = %q; want that of the stored, still discussed entry %q", entry.Revision, want)
		}
	})

	t.Run("BoardRevision", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		if got, err := boardengine.BoardRevision(dir); got != "" || err != nil {
			t.Errorf("BoardRevision(no board.json) = %q, %v; want empty, nil", got, err)
		}
		content := []byte("{\n  \"version\": 1\n}\n")
		if err := os.WriteFile(filepath.Join(dir, "board.json"), content, 0o600); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(content)
		if got, err := boardengine.BoardRevision(dir); got != hex.EncodeToString(sum[:]) || err != nil {
			t.Errorf("BoardRevision() = %q, %v; want the sha256 of the file's bytes", got, err)
		}
	})

	t.Run("ViewMigratesWithoutSaving", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		content := []byte(`{"version":1,"entries":[{"id":1,"handle":"T1","slug":"old","title":"Old","kind":"task","labels":["bug"],"issues":[],"depends_on":[],"isolated":false,"brief":"","body":""}]}`)
		path := filepath.Join(dir, "board.json")
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
		view, err := boardengine.New(boardengine.Config{Path: dir, Readme: "README.md", DesignPrefix: "design-", Types: []boardengine.Label{{Name: "bug"}}}).View()
		if err != nil {
			t.Fatalf("View: %v", err)
		}
		migrated := boardengine.Task{ID: 1, Handle: "T1", Slug: "old", Title: "Old", Kind: boardengine.KindTask, Labels: []string{"bug"}, Issues: []int{}, DependsOn: []string{}, Status: stringPtr(boardengine.StatusDraft)}
		if got, want := viewEntry(t, view, "old").Revision, revisionOf(t, migrated); got != want {
			t.Errorf("revision = %q; want that of the migrated entry %q", got, want)
		}
		after, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(after) != string(content) {
			t.Errorf("board.json = %s; want it unchanged by View", after)
		}
	})
}
