// view_test.go pins the view projection Render writes as board-data.js: its placement, fields, revisions and escaping.
// It also pins the files RenderToDisk writes with it.
// It pins the projection Board.View gives over a board.json the load migrations change.

package boardengine_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// viewOutputs is the configuration the view tests render with: two type labels, an area label and a default recipe.
var viewOutputs = boardengine.Outputs{Readme: "README.md", DesignPrefix: "design-", Types: []string{"bug", "enhancement"}, Labels: []string{"ui"}, DefaultRecipe: "darn"}

// viewSectionNames is the README order of the sections the entries of viewFixture sit in.
var viewSectionNames = []string{"Running", "Ready", "Layer A", "Layer B", "Independent", "Draft", "Bugs", "Enhancements", "Other", "Done"}

// viewSectionOf names the section each entry of viewFixture sits in, by slug.
var viewSectionOf = map[string]string{
	"held": "Running", "ready1": "Ready", "layered": "Layer A", "chained": "Layer B", "alone": "Independent",
	"draftone": "Draft", "finished": "Done", "inside": "Ready", "deep": "Ready", "legacy": "Ready",
	"sketched": "Ready", "tricky": "Ready", "idea": "Enhancements", "bugnote": "Bugs", "stray": "Other",
}

// unplacedSlug is the one entry no README table shows: a task under a done project, which a done project never renders.
const unplacedSlug = "legacy"

// readmeHeading matches a counted README heading and captures its name.
var readmeHeading = regexp.MustCompile(`^#{1,6} (.+) \(\d+\)$`)

// viewFixture returns the board TestRenderBoardData renders.
// It holds a project with a sub-project, and a done project with an open sub-project and a task of its own.
// It also holds tasks in several layers, a draft, notes of two types and a done entry.
// Its entries include a type and an area label, an entry with a body and a discussed entry.
func viewFixture() []boardengine.Task {
	task, note, project := boardengine.KindTask, boardengine.KindNote, boardengine.KindProject
	return []boardengine.Task{
		{ID: 1, Handle: "P1", Slug: "ship", Title: "Ship it", Kind: project, Labels: []string{"ui"}, Brief: "Ships it.", Body: "Ship design."},
		{ID: 2, Handle: "P2", Slug: "inner", Title: "Inner", Kind: project, Project: "ship"},
		{ID: 3, Handle: "P3", Slug: "old", Title: "Old", Kind: project, Status: stringPtr("done")},
		{ID: 4, Handle: "P4", Slug: "orphan", Title: "Orphan", Kind: project, Project: "old", Brief: "Outlived its parent."},
		{ID: 5, Handle: "T1", Slug: "held", Title: "Held", Kind: task, Labels: []string{"enhancement"}, Status: stringPtr(boardengine.RunStatus("running", "Webster"))},
		{ID: 6, Handle: "T2", Slug: "ready1", Title: "Ready one", Kind: task, Labels: []string{"enhancement"}},
		{ID: 7, Handle: "T3", Slug: "layered", Title: "Layered", Kind: task, Labels: []string{"enhancement"}, DependsOn: []string{"held", "ready1"}},
		{ID: 8, Handle: "T4", Slug: "chained", Title: "Chained", Kind: task, Labels: []string{"enhancement"}, DependsOn: []string{"layered"}},
		{ID: 9, Handle: "T5", Slug: "finished", Title: "Finished", Kind: task, Labels: []string{"enhancement"}, Status: stringPtr("done")},
		{ID: 10, Handle: "T6", Slug: "alone", Title: "Alone", Kind: task, Labels: []string{"enhancement"}, Isolated: true},
		{ID: 11, Handle: "T7", Slug: "draftone", Title: "Draft one", Kind: task, Labels: []string{"enhancement"}, Status: stringPtr(boardengine.StatusDraft)},
		{ID: 12, Handle: "T8", Slug: "inside", Title: "Inside", Kind: task, Labels: []string{"enhancement"}, Project: "ship", Recipe: "tapestry"},
		{ID: 13, Handle: "T9", Slug: "deep", Title: "Deep", Kind: task, Labels: []string{"enhancement"}, Project: "inner"},
		{ID: 14, Handle: "T10", Slug: "legacy", Title: "Legacy", Kind: task, Labels: []string{"enhancement"}, Project: "old"},
		{ID: 15, Handle: "T11", Slug: "sketched", Title: "Sketched", Kind: task, Labels: []string{"bug", "ui"}, Body: "Design text.", Discussed: true},
		{ID: 16, Handle: "T12", Slug: "tricky", Title: "Tricky", Kind: task, Labels: []string{"enhancement"}, Body: "x</script><b>y</b>",
			Created: time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC), Revised: time.Date(2026, 10, 10, 8, 0, 0, 0, time.UTC)},
		{ID: 17, Handle: "E1", Slug: "idea", Title: "Idea", Kind: note, Labels: []string{"enhancement"}},
		{ID: 18, Handle: "E2", Slug: "bugnote", Title: "Bug note", Kind: note, Labels: []string{"bug"}},
		{ID: 19, Handle: "E3", Slug: "stray", Title: "Stray", Kind: note, Labels: []string{"ui"}},
	}
}

// TestRenderBoardData pins board-data.js, the view projection Render writes beside the README,
// and the projection's revisions, the files RenderToDisk writes with it and Board.View.
func TestRenderBoardData(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	stored := viewFixture()
	result, err := boardengine.Render(stored, "neve", viewOutputs, renderTime)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	readme := result["README.md"]
	view := decodeBoardData(t, result[boardengine.BoardDataFile])
	fixture := make(map[string]boardengine.Task, len(stored))
	handles := make(map[string]string, len(stored))
	for _, task := range stored {
		fixture[task.Slug] = task
		handles[task.Slug] = task.Handle
	}

	t.Run("Header", func(t *testing.T) {
		if want := renderTime.UTC().Format(time.RFC3339); view.Rendered != want {
			t.Errorf("rendered = %q; want %q", view.Rendered, want)
		}
		if view.PrimeOwner != "neve" {
			t.Errorf("prime_owner = %q; want %q", view.PrimeOwner, "neve")
		}
		if !slices.Equal(view.Types, viewOutputs.Types) {
			t.Errorf("types = %v; want %v", view.Types, viewOutputs.Types)
		}
		if !slices.Equal(view.Areas, viewOutputs.Labels) {
			t.Errorf("areas = %v; want %v", view.Areas, viewOutputs.Labels)
		}
		if !slices.Equal(view.Sections, viewSectionNames) {
			t.Errorf("sections = %v; want %v", view.Sections, viewSectionNames)
		}
		headings := readmeHeadingNames(readme)
		for _, name := range viewSectionNames {
			if !slices.Contains(headings, name) {
				t.Errorf("README has no %q heading", name)
			}
		}
	})

	t.Run("Projects", func(t *testing.T) {
		type placed struct{ handle, parent string }
		var got []placed
		for _, project := range view.Projects {
			got = append(got, placed{project.Handle, project.Parent})
		}
		want := []placed{{"P0", ""}, {"P1", "P0"}, {"P2", "P1"}, {"P4", "P0"}}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("projects (handle, parent) = %v; want %v", got, want)
		}
		if view.Projects[0].Slug != boardengine.RootSubject {
			t.Errorf("root slug = %q; want %q", view.Projects[0].Slug, boardengine.RootSubject)
		}
		for _, project := range view.Projects[1:] {
			f := fixture[project.Slug]
			wantDesign := ""
			if f.Body != "" {
				wantDesign = "design-" + project.Slug + ".md"
			}
			if project.Title != f.Title || project.Brief != f.Brief || project.DesignFile != wantDesign {
				t.Errorf("project %s = %q %q design %q; want %q %q design %q",
					project.Slug, project.Title, project.Brief, project.DesignFile, f.Title, f.Brief, wantDesign)
			}
			if !slices.Equal(project.Labels, f.Labels) {
				t.Errorf("project %s labels = %v; want %v", project.Slug, project.Labels, f.Labels)
			}
		}
	})

	t.Run("Entries", func(t *testing.T) {
		sectionOf := readmeSectionOf(readme)
		var wantCount int
		for _, f := range stored {
			if f.Kind != boardengine.KindProject {
				wantCount++
			}
		}
		if len(view.Entries) != wantCount {
			t.Fatalf("entries = %d; want %d tasks and notes", len(view.Entries), wantCount)
		}
		for _, entry := range view.Entries {
			f := fixture[entry.Slug]
			if entry.Handle != f.Handle || entry.Title != f.Title || entry.Kind != f.Kind {
				t.Errorf("%s: handle %q title %q kind %q; want %q %q %q", entry.Slug, entry.Handle, entry.Title, entry.Kind, f.Handle, f.Title, f.Kind)
			}
			if entry.Section != viewSectionOf[entry.Slug] {
				t.Errorf("%s: section %q; want %q", entry.Slug, entry.Section, viewSectionOf[entry.Slug])
			}
			if entry.Slug == unplacedSlug {
				if shown, found := sectionOf[entry.Handle]; found {
					t.Errorf("%s: the README shows it under %q; a done project's tasks have no README placement", entry.Slug, shown)
				}
			} else if sectionOf[entry.Handle] != entry.Section {
				t.Errorf("%s: the README places it under %q; the projection says %q", entry.Slug, sectionOf[entry.Handle], entry.Section)
			}
			wantProject := "P0"
			if f.Project != "" {
				wantProject = handles[f.Project]
			}
			if entry.Project != wantProject {
				t.Errorf("%s: project %q; want %q", entry.Slug, entry.Project, wantProject)
			}
			if !slices.Equal(entry.DependsOn, f.DependsOn) {
				t.Errorf("%s: depends_on %v; want %v", entry.Slug, entry.DependsOn, f.DependsOn)
			}
			if want := waitingHandles(f, fixture, handles); !slices.Equal(entry.WaitsOn, want) {
				t.Errorf("%s: waits_on %v; want %v", entry.Slug, entry.WaitsOn, want)
			}
			if len(entry.Types)+len(entry.Areas) != len(f.Labels) {
				t.Errorf("%s: types %v and areas %v do not split labels %v", entry.Slug, entry.Types, entry.Areas, f.Labels)
			}
			for _, area := range entry.Areas {
				if slices.Contains(view.Types, area) {
					t.Errorf("%s: type label %q sits among its areas", entry.Slug, area)
				}
			}
			if entry.Slug == "sketched" && (!slices.Equal(entry.Types, []string{"bug"}) || !slices.Equal(entry.Areas, []string{"ui"})) {
				t.Errorf("sketched: types %v areas %v; want [bug] [ui]", entry.Types, entry.Areas)
			}

			wantRecipe := ""
			if f.Kind == boardengine.KindTask {
				wantRecipe = f.Recipe
				if wantRecipe == "" {
					wantRecipe = viewOutputs.DefaultRecipe
				}
			}
			if entry.Recipe != wantRecipe {
				t.Errorf("%s: recipe %q; want %q", entry.Slug, entry.Recipe, wantRecipe)
			}
			wantStatus := ""
			if f.Status != nil {
				wantStatus = *f.Status
			}
			if entry.Status != wantStatus {
				t.Errorf("%s: status %q; want %q", entry.Slug, entry.Status, wantStatus)
			}
			if entry.Owner != "neve" {
				t.Errorf("%s: owner %q; want the prime owner", entry.Slug, entry.Owner)
			}
			if !entry.Created.Equal(f.Created) || !entry.Revised.Equal(f.Revised) {
				t.Errorf("%s: created %v revised %v; want %v %v", entry.Slug, entry.Created, entry.Revised, f.Created, f.Revised)
			}
			wantDesign := ""
			if f.Body != "" {
				wantDesign = "design-" + entry.Slug + ".md"
			}
			if entry.DesignFile != wantDesign || entry.Body != f.Body || entry.Brief != f.Brief {
				t.Errorf("%s: design %q body %q brief %q; want %q %q %q", entry.Slug, entry.DesignFile, entry.Body, entry.Brief, wantDesign, f.Body, f.Brief)
			}
			wantDecision := ""
			if f.Discussed {
				wantDecision = boardengine.DecisionFileName(entry.Slug)
			}
			if entry.DecisionFile != wantDecision {
				t.Errorf("%s: decision_file %q; want %q", entry.Slug, entry.DecisionFile, wantDecision)
			}
			want, err := boardengine.EntryRevision(f)
			if err != nil {
				t.Fatalf("EntryRevision: %v", err)
			}
			if entry.Revision != want {
				t.Errorf("%s: revision %s; want EntryRevision %s", entry.Slug, entry.Revision, want)
			}
		}
	})

	t.Run("SlugForADependencyWithNoHandleAndABeamsOwner", func(t *testing.T) {
		rendered, err := boardengine.Render([]boardengine.Task{
			{ID: 1, Handle: "P1", Slug: "lane", Title: "Lane", Kind: boardengine.KindProject, Beam: true, OwnerMachine: "tern"},
			{ID: 2, Handle: "T1", Slug: "member", Title: "Member", Kind: boardengine.KindTask, Project: "lane", DependsOn: []string{"ghost"}},
		}, "neve", viewOutputs, renderTime)
		if err != nil {
			t.Fatalf("Render: %v", err)
		}
		member := entryBySlug(t, decodeBoardData(t, rendered[boardengine.BoardDataFile]), "member")
		if !slices.Equal(member.WaitsOn, []string{"ghost"}) {
			t.Errorf("waits_on = %v; want [ghost]", member.WaitsOn)
		}
		if member.Owner != "tern" {
			t.Errorf("owner = %q; want its beam's %q", member.Owner, "tern")
		}
	})

	t.Run("ScriptEscapesHTML", func(t *testing.T) {
		script := result[boardengine.BoardDataFile]
		for _, tag := range []string{"</script>", "<b>"} {
			if strings.Contains(script, tag) {
				t.Errorf("board-data.js holds %q literally", tag)
			}
		}
		if got := entryBySlug(t, view, "tricky").Body; got != fixture["tricky"].Body {
			t.Errorf("tricky body = %q after decoding; want %q", got, fixture["tricky"].Body)
		}
	})

	t.Run("RenderToDiskOmitsMissingDecisionFile", func(t *testing.T) {
		dir := t.TempDir()
		if err := boardengine.RenderToDisk(dir, viewFixture(), "neve", viewOutputs, renderTime); err != nil {
			t.Fatalf("RenderToDisk: %v", err)
		}
		data, err := os.ReadFile(filepath.Join(dir, boardengine.BoardDataFile))
		if err != nil {
			t.Fatalf("read %s: %v", boardengine.BoardDataFile, err)
		}
		entry := entryBySlug(t, decodeBoardData(t, string(data)), "sketched")
		if entry.DecisionFile != "" {
			t.Errorf("decision_file = %q; want none, since no record file is stored", entry.DecisionFile)
		}
		want, err := boardengine.EntryRevision(fixture["sketched"])
		if err != nil {
			t.Fatalf("EntryRevision: %v", err)
		}
		if entry.Revision != want {
			t.Errorf("revision %s; want the stored entry's %s, which is still discussed", entry.Revision, want)
		}
	})

	t.Run("BoardRevision", func(t *testing.T) {
		absent, err := boardengine.BoardRevision(t.TempDir())
		if err != nil || absent != "" {
			t.Errorf("BoardRevision of a board with no board.json = %q, %v; want \"\" and no error", absent, err)
		}
		dir := t.TempDir()
		raw := []byte(`{"version":1,"entries":[]}` + "\n")
		if err := os.WriteFile(filepath.Join(dir, "board.json"), raw, 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := boardengine.BoardRevision(dir)
		sum := sha256.Sum256(raw)
		if err != nil || got != hex.EncodeToString(sum[:]) {
			t.Errorf("BoardRevision = %q, %v; want the SHA-256 of board.json's bytes", got, err)
		}
	})

	t.Run("BoardViewMigratesWithoutSaving", func(t *testing.T) {
		dir := t.TempDir()
		raw := []byte(`{"version":1,"entries":[{"id":1,"slug":"stale","title":"Stale","kind":"task","labels":["enhancement"],"status":""}]}` + "\n")
		if err := os.WriteFile(filepath.Join(dir, "board.json"), raw, 0o644); err != nil {
			t.Fatal(err)
		}
		b := boardengine.New(boardengine.Config{Path: dir, Readme: "README.md", DesignPrefix: "design-", DefaultRecipe: "darn",
			Types: []boardengine.Label{{Name: "bug"}, {Name: "enhancement"}}, SkipGit: true,
			Clock: func() time.Time { return renderTime }})
		boardView, err := b.View()
		if err != nil {
			t.Fatalf("View: %v", err)
		}
		after, err := os.ReadFile(filepath.Join(dir, "board.json"))
		if err != nil || !bytes.Equal(after, raw) {
			t.Errorf("board.json after View = %q, %v; want it unchanged", after, err)
		}
		if len(boardView.Entries) != 1 || boardView.Entries[0].Status != boardengine.StatusDraft {
			t.Fatalf("View entries = %+v; want one entry migrated to draft", boardView.Entries)
		}
		// A write migrates and saves the store, so the revision the view gave must match the stored entry's.
		if err := b.Rerender(); err != nil {
			t.Fatalf("Rerender: %v", err)
		}
		stored, found, err := b.GetTask("stale")
		if err != nil || !found {
			t.Fatalf("GetTask after Rerender: found %v, err %v; want the entry", found, err)
		}
		want, err := boardengine.EntryRevision(stored)
		if err != nil {
			t.Fatalf("EntryRevision: %v", err)
		}
		if boardView.Entries[0].Revision != want {
			t.Errorf("View revision %s; want the migrated stored entry's %s", boardView.Entries[0].Revision, want)
		}
	})
}

// decodeBoardData strips the script wrapping from a board-data.js content and decodes the projection it assigns.
func decodeBoardData(t *testing.T, script string) boardengine.BoardView {
	t.Helper()
	body, found := strings.CutPrefix(script, "window.BOARD = ")
	if !found {
		t.Fatalf("board-data.js does not assign window.BOARD: %.40q", script)
	}
	body, found = strings.CutSuffix(body, ";\n")
	if !found {
		t.Fatalf("board-data.js does not end in a semicolon and a newline")
	}
	var view boardengine.BoardView
	if err := json.Unmarshal([]byte(body), &view); err != nil {
		t.Fatalf("decode board-data.js: %v", err)
	}
	return view
}

// entryBySlug returns the entry of view with slug, failing t when view holds none.
func entryBySlug(t *testing.T, view boardengine.BoardView, slug string) boardengine.ViewEntry {
	t.Helper()
	for _, entry := range view.Entries {
		if entry.Slug == slug {
			return entry
		}
	}
	t.Fatalf("board-data.js holds no entry %q", slug)
	return boardengine.ViewEntry{}
}

// waitingHandles returns the handle each unmet dependency of f shows, in depends_on order.
// A dependency is met once its entry is done, so one with a done status is left out.
func waitingHandles(f boardengine.Task, fixture map[string]boardengine.Task, handles map[string]string) []string {
	waits := []string{}
	for _, dep := range f.DependsOn {
		if d := fixture[dep]; d.Status != nil && *d.Status == "done" {
			continue
		}
		waits = append(waits, handles[dep])
	}
	return waits
}

// readmeHeadingNames returns the name of each counted heading of readme, in order.
func readmeHeadingNames(readme string) []string {
	var names []string
	for _, line := range strings.Split(readme, "\n") {
		if match := readmeHeading.FindStringSubmatch(line); match != nil {
			names = append(names, match[1])
		}
	}
	return names
}

// readmeSectionOf returns the name of the counted heading each table row of readme sits under, keyed by the row's handle.
func readmeSectionOf(readme string) map[string]string {
	sectionOf := map[string]string{}
	section := ""
	for _, line := range strings.Split(readme, "\n") {
		if match := readmeHeading.FindStringSubmatch(line); match != nil {
			section = match[1]
			continue
		}
		if row, isRow := strings.CutPrefix(line, "| "); isRow {
			handle, _, _ := strings.Cut(row, " |")
			sectionOf[handle] = section
		}
	}
	return sectionOf
}
