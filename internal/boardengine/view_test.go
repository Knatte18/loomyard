// view_test.go holds the unit tests for the board view projection (view.go).
// They cover the board-data.js content Render writes, with the placements and revisions it carries.
// They also cover RenderToDisk's decision file names and the board-level revisions.

package boardengine_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// viewOutputs is the vocabulary the projection fixture renders under.
var viewOutputs = boardengine.Outputs{
	Readme:        "README.md",
	DesignPrefix:  "design-",
	DefaultRecipe: "darn",
	Types:         []string{"sketch", "enhancement", "research"},
	Labels:        []string{"board"},
}

// viewPrimeOwner is the prime owner the projection fixture records.
const viewPrimeOwner = "neve"

// viewStatus returns a pointer to status, for a fixture entry's status field.
func viewStatus(status string) *string {
	return &status
}

// viewTasks returns the board the projection fixture renders.
// It holds two open projects under the root.
// It holds a done project with an open sub-project and a task of its own.
// Its tasks sit in running, ready, dependency, isolated and draft placements.
// It also holds notes of two types and one of no type, a done entry, a body, and a discussed entry.
func viewTasks() []boardengine.Task {
	created := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	return []boardengine.Task{
		{ID: 1, Handle: "P1", Slug: "alpha", Title: "Alpha", Brief: "Alpha brief", Kind: boardengine.KindProject, Labels: []string{"enhancement", "board"}},
		{ID: 2, Handle: "P2", Slug: "alpha-sub", Title: "Alpha sub", Kind: boardengine.KindProject, Project: "alpha", Body: "Sub body.", Labels: []string{"board"}},
		{ID: 3, Handle: "P3", Slug: "old", Title: "Old", Kind: boardengine.KindProject, Status: viewStatus(boardengine.StatusDone)},
		{ID: 4, Handle: "P4", Slug: "old-sub", Title: "Old sub", Kind: boardengine.KindProject, Project: "old", Labels: []string{"board"}},
		{ID: 5, Handle: "T1", Slug: "t-ready", Title: "Ready task", Brief: "Ready brief", Kind: boardengine.KindTask, Project: "alpha", Labels: []string{"enhancement", "board"}, Created: created, Revised: created.AddDate(0, 0, 1)},
		{ID: 6, Handle: "T2", Slug: "t-running", Title: "Running task", Kind: boardengine.KindTask, Project: "alpha", Status: viewStatus(boardengine.RunStatus("running", "darn")), Labels: []string{"enhancement"}},
		{ID: 7, Handle: "T3", Slug: "t-layer-a", Title: "Layer A task", Kind: boardengine.KindTask, Project: "alpha", DependsOn: []string{"t-ready"}, Labels: []string{"enhancement"}},
		{ID: 8, Handle: "T4", Slug: "t-layer-b", Title: "Layer B task", Kind: boardengine.KindTask, Project: "alpha", DependsOn: []string{"t-layer-a"}, Labels: []string{"enhancement"}},
		{ID: 9, Handle: "T5", Slug: "t-isolated", Title: "Isolated task", Kind: boardengine.KindTask, Project: "alpha", Isolated: true, Labels: []string{"enhancement"}},
		{ID: 10, Handle: "T6", Slug: "t-draft", Title: "Draft task", Kind: boardengine.KindTask, Project: "alpha", Status: viewStatus(boardengine.StatusDraft), Labels: []string{"enhancement"}},
		{ID: 11, Handle: "T7", Slug: "t-body", Title: "Body task", Kind: boardengine.KindTask, Project: "alpha-sub", Body: "Body with </script> and <b>", Labels: []string{"enhancement"}},
		{ID: 12, Handle: "T8", Slug: "t-discussed", Title: "Discussed task", Kind: boardengine.KindTask, Project: "alpha", Discussed: true, Labels: []string{"enhancement"}},
		{ID: 13, Handle: "T9", Slug: "old-task", Title: "Task of a done project", Kind: boardengine.KindTask, Project: "old", Labels: []string{"enhancement"}},
		{ID: 14, Handle: "T10", Slug: "t-orphan", Title: "Waits on a slug the board lacks", Kind: boardengine.KindTask, Project: "alpha", DependsOn: []string{"ghost"}, Labels: []string{"enhancement"}},
		{ID: 15, Handle: "T11", Slug: "t-done", Title: "Finished task", Kind: boardengine.KindTask, Project: "alpha", Status: viewStatus(boardengine.StatusDone), Labels: []string{"enhancement"}},
		{ID: 16, Handle: "T12", Slug: "t-root", Title: "Root task", Kind: boardengine.KindTask, Labels: []string{"enhancement"}},
		{ID: 17, Handle: "S1", Slug: "n-sketch", Title: "Sketch note", Brief: "Sketch brief", Kind: boardengine.KindNote, Project: "alpha", Labels: []string{"sketch", "board"}},
		{ID: 18, Handle: "R1", Slug: "n-research", Title: "Research note", Kind: boardengine.KindNote, Project: "alpha", Labels: []string{"research"}},
		{ID: 19, Handle: "X1", Slug: "n-other", Title: "Untyped note", Kind: boardengine.KindNote, Project: "alpha", Labels: []string{"board"}},
	}
}

// viewExpectation is where the projection and the rendered board files must place one fixture entry.
type viewExpectation struct {
	slug, handle, project, section string
	waitsOn                        []string
}

// viewExpectations lists the placement of every entry viewTasks returns.
var viewExpectations = []viewExpectation{
	{slug: "t-ready", handle: "T1", project: "P1", section: "Ready"},
	{slug: "t-running", handle: "T2", project: "P1", section: "Running"},
	{slug: "t-layer-a", handle: "T3", project: "P1", section: "Layer A", waitsOn: []string{"T1"}},
	{slug: "t-layer-b", handle: "T4", project: "P1", section: "Layer B", waitsOn: []string{"T3"}},
	{slug: "t-isolated", handle: "T5", project: "P1", section: "Independent"},
	{slug: "t-draft", handle: "T6", project: "P1", section: "Draft"},
	{slug: "t-body", handle: "T7", project: "P2", section: "Ready"},
	{slug: "t-discussed", handle: "T8", project: "P1", section: "Ready"},
	{slug: "old-task", handle: "T9", project: "P3", section: "Ready"},
	{slug: "t-orphan", handle: "T10", project: "P1", section: "Ready", waitsOn: []string{"ghost"}},
	{slug: "t-done", handle: "T11", project: "P1", section: "Done"},
	{slug: "t-root", handle: "T12", project: "P0", section: "Ready"},
	{slug: "n-sketch", handle: "S1", project: "P1", section: "Sketches"},
	{slug: "n-research", handle: "R1", project: "P1", section: "Research"},
	{slug: "n-other", handle: "X1", project: "P1", section: "Other"},
}

// TestRenderBoardData pins the view projection Render writes as board-data.js, the placements and revisions it carries,
// and the board-level revisions.
func TestRenderBoardData(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("RenderWritesTheProjectionOfTheBoard", func(t *testing.T) {
		t.Parallel()
		tasks := viewTasks()
		files, err := boardengine.Render(tasks, viewPrimeOwner, viewOutputs, renderTime)
		if err != nil {
			t.Fatalf("Render: %v", err)
		}
		content := files[boardengine.BoardDataFile]
		view := viewDecodeBoardData(t, content)
		if strings.Contains(content, "</script>") || strings.Contains(content, "<b>") {
			t.Errorf("%s holds a literal </script> or <b>; want them escaped", boardengine.BoardDataFile)
		}
		if view.Rendered != "2026-10-12T09:30:00Z" {
			t.Errorf("Rendered = %q; want the render time 2026-10-12T09:30:00Z", view.Rendered)
		}
		if view.PrimeOwner != viewPrimeOwner {
			t.Errorf("PrimeOwner = %q; want %q", view.PrimeOwner, viewPrimeOwner)
		}
		if !slices.Equal(view.Types, viewOutputs.Types) {
			t.Errorf("Types = %v; want %v", view.Types, viewOutputs.Types)
		}
		if !slices.Equal(view.Areas, viewOutputs.Labels) {
			t.Errorf("Areas = %v; want %v", view.Areas, viewOutputs.Labels)
		}
		wantSections := []string{"Running", "Ready", "Layer A", "Layer B", "Independent", "Draft", "Sketches", "Research", "Other", "Done"}
		if !slices.Equal(view.Sections, wantSections) {
			t.Errorf("Sections = %v; want %v", view.Sections, wantSections)
		}

		wantProjects := []string{"P0:root:", "P1:alpha:P0", "P2:alpha-sub:P1", "P4:old-sub:P0"}
		var gotProjects []string
		for _, project := range view.Projects {
			gotProjects = append(gotProjects, fmt.Sprintf("%s:%s:%s", project.Handle, project.Slug, project.Parent))
			wantDesign := ""
			if project.Slug == "alpha-sub" {
				wantDesign = "design-alpha-sub.md"
			}
			if project.DesignFile != wantDesign {
				t.Errorf("project %s DesignFile = %q; want %q", project.Handle, project.DesignFile, wantDesign)
			}
		}
		if !slices.Equal(gotProjects, wantProjects) {
			t.Errorf("Projects = %v; want %v", gotProjects, wantProjects)
		}

		// Each entry's placement is read from the rendered board files, the README among them.
		rows := viewRows(files)
		stored := make(map[string]boardengine.Task, len(tasks))
		for _, task := range tasks {
			stored[task.Slug] = task
		}
		if len(view.Entries) != len(viewExpectations) {
			t.Fatalf("Entries holds %d rows; want %d", len(view.Entries), len(viewExpectations))
		}
		for _, want := range viewExpectations {
			entry := viewEntryBySlug(t, view, want.slug)
			row, placed := rows[want.handle]
			if !placed {
				t.Errorf("no board file row for %s (%s)", want.handle, want.slug)
				continue
			}
			if entry.Handle != want.handle {
				t.Errorf("%s Handle = %q; want %q", want.slug, entry.Handle, want.handle)
			}
			if entry.Project != want.project {
				t.Errorf("%s Project = %q; want %q", want.slug, entry.Project, want.project)
			}
			if entry.Section != want.section || row["section"] != want.section {
				t.Errorf("%s Section = %q, rendered under %q; want %q", want.slug, entry.Section, row["section"], want.section)
			}
			if !slices.Equal(entry.WaitsOn, want.waitsOn) {
				t.Errorf("%s WaitsOn = %v; want %v", want.slug, entry.WaitsOn, want.waitsOn)
			}
			after, hasAfter := row["After"]
			switch {
			case hasAfter && !slices.Equal(viewAfterHandles(after), want.waitsOn):
				t.Errorf("%s rendered After = %q; want %v", want.slug, after, want.waitsOn)
			case !hasAfter && len(want.waitsOn) > 0:
				t.Errorf("%s rendered under a table with no After column; want the wait %v", want.slug, want.waitsOn)
			}
			if entry.Owner != viewPrimeOwner {
				t.Errorf("%s Owner = %q; want the prime owner %q", want.slug, entry.Owner, viewPrimeOwner)
			}
			if entry.Revision != boardengine.EntryRevision(stored[want.slug]) {
				t.Errorf("%s Revision = %q; want EntryRevision of the stored entry", want.slug, entry.Revision)
			}
			wantRecipe := ""
			if entry.Kind == boardengine.KindTask {
				wantRecipe = "darn"
			}
			if entry.Recipe != wantRecipe {
				t.Errorf("%s Recipe = %q; want %q", want.slug, entry.Recipe, wantRecipe)
			}
			wantDecision := ""
			if want.slug == "t-discussed" {
				wantDecision = "decision-t-discussed.md"
			}
			if entry.DecisionFile != wantDecision {
				t.Errorf("%s DecisionFile = %q; want %q", want.slug, entry.DecisionFile, wantDecision)
			}
			wantDesign := ""
			if want.slug == "t-body" {
				wantDesign = "design-t-body.md"
			}
			if entry.DesignFile != wantDesign {
				t.Errorf("%s DesignFile = %q; want %q", want.slug, entry.DesignFile, wantDesign)
			}
			if entry.Body != stored[want.slug].Body {
				t.Errorf("%s Body = %q; want the stored body", want.slug, entry.Body)
			}
			for _, area := range entry.Areas {
				if slices.Contains(view.Types, area) {
					t.Errorf("%s lists type label %q among its areas", want.slug, area)
				}
			}
		}

		for _, want := range []struct{ slug, title, brief, kind string }{
			{"t-ready", "Ready task", "Ready brief", "task"},
			{"n-sketch", "Sketch note", "Sketch brief", "note"},
		} {
			entry := viewEntryBySlug(t, view, want.slug)
			if entry.Title != want.title || entry.Brief != want.brief || entry.Kind != want.kind {
				t.Errorf("%s title, brief, kind = %q, %q, %q; want %q, %q, %q",
					want.slug, entry.Title, entry.Brief, entry.Kind, want.title, want.brief, want.kind)
			}
		}
		// The root is the first project, so alpha is the second.
		alpha := view.Projects[1]
		if alpha.Title != "Alpha" || alpha.Brief != "Alpha brief" || !slices.Equal(alpha.Labels, []string{"enhancement", "board"}) {
			t.Errorf("project alpha title, brief, labels = %q, %q, %v; want Alpha, Alpha brief, [enhancement board]",
				alpha.Title, alpha.Brief, alpha.Labels)
		}

		ready := viewEntryBySlug(t, view, "t-ready")
		if !slices.Equal(ready.Types, []string{"enhancement"}) || !slices.Equal(ready.Areas, []string{"board"}) {
			t.Errorf("t-ready Types = %v, Areas = %v; want [enhancement] and [board]", ready.Types, ready.Areas)
		}
		created := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
		if !ready.Created.Equal(created) || !ready.Revised.Equal(created.AddDate(0, 0, 1)) {
			t.Errorf("t-ready Created = %v, Revised = %v; want the stored dates", ready.Created, ready.Revised)
		}
	})

	t.Run("RenderToDiskNamesNoMissingDecisionRecord", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		tasks := viewTasks()
		if err := boardengine.RenderToDisk(dir, tasks, viewPrimeOwner, viewOutputs, renderTime); err != nil {
			t.Fatalf("RenderToDisk: %v", err)
		}
		content, err := os.ReadFile(filepath.Join(dir, boardengine.BoardDataFile))
		if err != nil {
			t.Fatalf("read %s: %v", boardengine.BoardDataFile, err)
		}
		view := viewDecodeBoardData(t, string(content))
		entry := viewEntryBySlug(t, view, "t-discussed")
		if entry.DecisionFile != "" {
			t.Errorf("t-discussed DecisionFile = %q; want none, since its record file is missing", entry.DecisionFile)
		}
		var stored boardengine.Task
		for _, task := range tasks {
			if task.Slug == "t-discussed" {
				stored = task
			}
		}
		if entry.Revision != boardengine.EntryRevision(stored) {
			t.Errorf("t-discussed Revision = %q; want EntryRevision of the stored, still-discussed entry", entry.Revision)
		}
	})

	t.Run("BoardViewLeavesBoardJSONAndCarriesTheMigratedRevision", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		// board.json as an older binary left it: no draft_status key, and an open task with no status.
		legacy := `{"version":1,"entries":[{"id":1,"slug":"draft-me","title":"Draft me","kind":"task","labels":["enhancement"],"depends_on":[]}]}`
		if err := os.WriteFile(filepath.Join(dir, "board.json"), []byte(legacy), 0o600); err != nil {
			t.Fatalf("write board.json: %v", err)
		}
		board := boardengine.New(boardengine.Config{
			Path:         dir,
			Readme:       "README.md",
			DesignPrefix: "design-",
			Types:        []boardengine.Label{{Name: "enhancement"}},
			SkipGit:      true,
		})
		view, err := board.View()
		if err != nil {
			t.Fatalf("View: %v", err)
		}
		after, err := os.ReadFile(filepath.Join(dir, "board.json"))
		if err != nil {
			t.Fatalf("read board.json: %v", err)
		}
		if !bytes.Equal([]byte(legacy), after) {
			t.Errorf("View changed board.json; want its bytes unchanged")
		}
		entry := viewEntryBySlug(t, view, "draft-me")
		if entry.Status != boardengine.StatusDraft {
			t.Errorf("draft-me Status = %q; want the migrated %q", entry.Status, boardengine.StatusDraft)
		}
		// The next write migrates and saves the same entry, so its revision must match the view's.
		if err := board.Rerender(); err != nil {
			t.Fatalf("Rerender: %v", err)
		}
		task, found, err := board.GetTask("draft-me")
		if err != nil || !found {
			t.Fatalf("GetTask(draft-me) = found %v, err %v; want the saved entry", found, err)
		}
		if got := boardengine.EntryRevision(task); got != entry.Revision {
			t.Errorf("saved entry revision = %q; want the view's %q", got, entry.Revision)
		}
	})

	t.Run("BoardRevisionIsEmptyWithoutBoardJSON", func(t *testing.T) {
		t.Parallel()
		got, err := boardengine.BoardRevision(t.TempDir())
		if err != nil || got != "" {
			t.Errorf("BoardRevision of a directory without board.json = %q, %v; want \"\", nil", got, err)
		}
	})

	t.Run("BoardRevisionHashesBoardJSONBytes", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "board.json"), []byte("a"), 0o600); err != nil {
			t.Fatalf("write board.json: %v", err)
		}
		// The SHA-256 of the single byte "a".
		const sha256OfA = "ca978112ca1bbdcafac231b39a23dc4da786eff8147c4e72b9807785afee48bb"
		got, err := boardengine.BoardRevision(dir)
		if err != nil || got != sha256OfA {
			t.Errorf("BoardRevision = %q, %v; want %q, nil", got, err, sha256OfA)
		}
	})
}

// viewDecodeBoardData strips the window.BOARD assignment from the content of board-data.js.
// It decodes and returns the projection the content carries.
func viewDecodeBoardData(t *testing.T, content string) boardengine.BoardView {
	t.Helper()
	const prefix, suffix = "window.BOARD = ", ";\n"
	if !strings.HasPrefix(content, prefix) || !strings.HasSuffix(content, suffix) {
		t.Fatalf("board-data.js = %q; want the window.BOARD assignment", content)
	}
	var view boardengine.BoardView
	if err := json.Unmarshal([]byte(strings.TrimSuffix(strings.TrimPrefix(content, prefix), suffix)), &view); err != nil {
		t.Fatalf("decode board-data.js: %v", err)
	}
	return view
}

// viewEntryBySlug returns the projection row of the entry slug, and fails the test when the projection holds none.
func viewEntryBySlug(t *testing.T, view boardengine.BoardView, slug string) boardengine.ViewEntry {
	t.Helper()
	for _, entry := range view.Entries {
		if entry.Slug == slug {
			return entry
		}
	}
	t.Fatalf("the projection holds no entry %q", slug)
	return boardengine.ViewEntry{}
}

// viewRows returns the entry rows of every markdown board file in files, keyed by handle.
func viewRows(files map[string]string) map[string]map[string]string {
	rows := make(map[string]map[string]string)
	for name, content := range files {
		if !strings.HasSuffix(name, ".md") {
			continue
		}
		for handle, row := range viewEntryRows(content) {
			rows[handle] = row
		}
	}
	return rows
}

// viewEntryRows parses the entry rows of one markdown board file.
// A row's cells are keyed by their table's header names, and its "section" key holds the heading its table sits under.
func viewEntryRows(content string) map[string]map[string]string {
	rows := make(map[string]map[string]string)
	section := ""
	var header []string
	for _, line := range strings.Split(content, "\n") {
		if strings.HasPrefix(line, "#") {
			section, _, _ = strings.Cut(strings.TrimLeft(line, "# "), " (")
			header = nil
			continue
		}
		if !strings.HasPrefix(line, "| ") {
			header = nil
			continue
		}
		cells := strings.Split(strings.TrimSuffix(strings.TrimPrefix(line, "| "), " |"), " | ")
		switch {
		case header == nil:
			header = cells
		case strings.Trim(cells[0], "-") == "":
			// The separator row under a header holds only dashes.
		default:
			row := map[string]string{"section": section}
			for i, name := range header {
				if i < len(cells) {
					row[name] = cells[i]
				}
			}
			rows[cells[0]] = row
		}
	}
	return rows
}

// viewAfterHandles returns the handles and slugs of an After cell, one per line, with their code spans removed.
func viewAfterHandles(cell string) []string {
	var handles []string
	for _, piece := range strings.Split(cell, "<br>") {
		if handle := strings.Trim(strings.TrimSpace(piece), "`"); handle != "" {
			handles = append(handles, handle)
		}
	}
	return handles
}
