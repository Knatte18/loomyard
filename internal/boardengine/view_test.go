// view_test.go unit-tests the view projection: board-data.js, the revisions and Board.View.

package boardengine_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// viewTasks is a board of nested and done projects, tasks in several layers, one waiting on a slug the board lacks,
// notes of two types and of none, and a done entry.
func viewTasks() []boardengine.Task {
	task, note, project := boardengine.KindTask, boardengine.KindNote, boardengine.KindProject
	done := boardengine.StatusDone
	draft := boardengine.StatusDraft
	running := "running · Webster"
	return []boardengine.Task{
		{ID: 1, Handle: "P1", Slug: "app", Title: "App", Kind: project, Body: "App body."},
		{ID: 2, Handle: "P2", Slug: "engine", Title: "Engine", Kind: project, Project: "app"},
		{ID: 3, Handle: "P3", Slug: "old", Title: "Old", Kind: project, Status: &done},
		{ID: 4, Handle: "P4", Slug: "revival", Title: "Revival", Kind: project, Project: "old"},
		{ID: 5, Handle: "T1", Slug: "base", Title: "Base", Kind: task, Labels: []string{"bug", "ui"}, Project: "app", Status: &running},
		{ID: 6, Handle: "T2", Slug: "hostile", Title: "Hostile", Kind: task, Labels: []string{"enhancement"}, Project: "engine", Body: "</script><b>bold</b>", Created: renderTime.AddDate(0, 0, -9), Revised: renderTime.AddDate(0, 0, -2)},
		{ID: 7, Handle: "T3", Slug: "next", Title: "Next", Kind: task, Labels: []string{"enhancement"}, Project: "app", DependsOn: []string{"base"}},
		{ID: 8, Handle: "T4", Slug: "later", Title: "Later", Kind: task, Labels: []string{"enhancement"}, DependsOn: []string{"next", "shipped", "hostile"}},
		{ID: 9, Handle: "T5", Slug: "drafty", Title: "Drafty", Kind: task, Labels: []string{"enhancement"}, Project: "revival", Status: &draft, DependsOn: []string{"later"}},
		{ID: 10, Handle: "T6", Slug: "left", Title: "Left behind", Kind: task, Labels: []string{"enhancement"}, Project: "old"},
		{ID: 11, Handle: "T7", Slug: "alone", Title: "Alone", Kind: task, Labels: []string{"enhancement"}, Isolated: true},
		{ID: 12, Handle: "T8", Slug: "shipped", Title: "Shipped", Kind: task, Labels: []string{"enhancement"}, Status: &done},
		{ID: 13, Handle: "B1", Slug: "flaw", Title: "Flaw", Kind: note, Labels: []string{"bug"}, Project: "app"},
		{ID: 14, Handle: "E1", Slug: "wish", Title: "Wish", Kind: note, Labels: []string{"enhancement"}, Discussed: true},
		{ID: 15, Handle: "T9", Slug: "orphan", Title: "Orphan", Kind: task, Labels: []string{"enhancement"}, DependsOn: []string{"gone"}},
		{ID: 16, Handle: "N1", Slug: "misc", Title: "Misc", Kind: note},
	}
}

// decodeBoardData strips the script wrapper off a board-data.js and decodes the view.
func decodeBoardData(t *testing.T, script string) boardengine.BoardView {
	t.Helper()
	body, hasPrefix := strings.CutPrefix(script, "window.BOARD = ")
	body, hasSuffix := strings.CutSuffix(body, ";\n")
	if !hasPrefix || !hasSuffix {
		t.Fatalf("board-data.js = %q; want `window.BOARD = <json>;` and a newline", script)
	}
	var view boardengine.BoardView
	if err := json.Unmarshal([]byte(body), &view); err != nil {
		t.Fatalf("decode board-data.js: %v", err)
	}
	return view
}

// readmeRow is where the README places one entry.
type readmeRow struct {
	project, section string
	// waitsOn is the After cell; hasAfter is false for a table with no After column.
	waitsOn  []string
	hasAfter bool
}

var (
	summaryLink = regexp.MustCompile(`^<summary><strong><a href="project-([^"]+)\.md">`)
	projectHead = regexp.MustCompile(`\]\(project-([^)]+)\.md\) \(\d+\)$`)
	countSuffix = regexp.MustCompile(` \(\d+\)$`)
)

// readmeRows reads each table row of a README, keyed by handle, with the project and section it stands under.
// It also returns the section headings of each project in README order.
func readmeRows(readme string) (map[string]readmeRow, map[string][]string) {
	rows := map[string]readmeRow{}
	headings := map[string][]string{}
	projectAtLevel := map[int]string{}
	project, section := "", ""
	var header []string
	for _, line := range strings.Split(readme, "\n") {
		if match := summaryLink.FindStringSubmatch(line); match != nil {
			project = match[1]
			projectAtLevel[2] = project
			continue
		}
		if hashes, text, found := strings.Cut(line, " "); found && strings.HasPrefix(hashes, "#") && strings.Trim(hashes, "#") == "" {
			level := len(hashes)
			if match := projectHead.FindStringSubmatch(text); match != nil {
				project = match[1]
				projectAtLevel[level] = project
				continue
			}
			name := countSuffix.ReplaceAllString(text, "")
			switch name {
			case "Own entries":
				project = projectAtLevel[level-1]
			case "Tasks", "Notes", "Board":
			default:
				section = name
				headings[project] = append(headings[project], name)
			}
			continue
		}
		cells, isRow := strings.CutPrefix(line, "| ")
		if !isRow {
			header = nil
			continue
		}
		columns := strings.Split(strings.TrimSuffix(cells, " |"), " | ")
		if header == nil {
			header = columns
			continue
		}
		row := readmeRow{project: project, section: section, waitsOn: []string{}}
		if after := slices.Index(header, "After"); after >= 0 {
			row.hasAfter = true
			if columns[after] != "" {
				row.waitsOn = strings.Split(columns[after], "<br>")
			}
		}
		rows[columns[0]] = row
	}
	return rows, headings
}

func TestRenderBoardData(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	cfg := boardengine.Config{
		Readme: "README.md", DesignPrefix: "design-", DefaultRecipe: "darn",
		Types: []boardengine.Label{{Name: "bug"}, {Name: "enhancement"}}, Labels: []boardengine.Label{{Name: "ui"}},
	}
	out := cfg.Outputs()
	tasks := viewTasks()
	stored := map[string]boardengine.Task{}
	for _, task := range tasks {
		stored[task.Slug] = task
	}
	files, err := boardengine.Render(tasks, "prime-box", out, renderTime)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	script := files[boardengine.BoardDataFile]
	view := decodeBoardData(t, script)

	t.Run("PlacementMatchesTheReadme", func(t *testing.T) {
		t.Parallel()
		rows, headings := readmeRows(files["README.md"])
		slugOfProject := map[string]string{}
		parents := map[string]string{}
		for _, project := range view.Projects {
			slugOfProject[project.Handle] = project.Slug
			parents[project.Slug] = project.Parent
		}
		wantParents := map[string]string{"root": "", "app": "P0", "engine": "P1", "revival": "P0"}
		if len(parents) != len(wantParents) {
			t.Errorf("projects = %v; want %v", parents, wantParents)
		}
		for slug, parent := range wantParents {
			if parents[slug] != parent {
				t.Errorf("parent of %s = %q; want %q", slug, parents[slug], parent)
			}
		}

		placed := 0
		for _, entry := range view.Entries {
			row, shown := rows[entry.Handle]
			if entry.Slug == "left" {
				if shown || entry.Project != "P3" {
					t.Errorf("entry left: in README %v, project %q; want absent and P3", shown, entry.Project)
				}
				continue
			}
			if !shown {
				t.Errorf("entry %s has no README row", entry.Slug)
				continue
			}
			placed++
			if entry.Section != row.section || slugOfProject[entry.Project] != row.project {
				t.Errorf("entry %s: section %q, project %q; README places it in %q of %q", entry.Slug, entry.Section, slugOfProject[entry.Project], row.section, row.project)
			}
			wantAfter := entry.WaitsOn
			if entry.Slug == "orphan" {
				// The README sets a slug the board does not hold as code.
				wantAfter = []string{"`gone`"}
			}
			if row.hasAfter && !slices.Equal(wantAfter, row.waitsOn) {
				t.Errorf("entry %s waits_on = %v; README After = %v", entry.Slug, entry.WaitsOn, row.waitsOn)
			}
		}
		if placed != len(view.Entries)-1 {
			t.Errorf("compared %d entries; want %d", placed, len(view.Entries)-1)
		}

		wantSections := []string{"Running", "Ready", "Layer A", "Layer B", "Independent", "Draft", "Bugs", "Enhancements", "Other", "Done"}
		if !slices.Equal(view.Sections, wantSections) {
			t.Errorf("sections = %v; want %v", view.Sections, wantSections)
		}
		for project, names := range headings {
			last := -1
			for _, name := range names {
				// Ready is written even when no entry sits in it.
				index := slices.Index(wantSections, name)
				if index <= last {
					t.Errorf("README headings of %q = %v; want them in the order of %v", project, names, wantSections)
					break
				}
				last = index
			}
		}
	})

	t.Run("Fields", func(t *testing.T) {
		t.Parallel()
		if !slices.Equal(view.Types, []string{"bug", "enhancement"}) || !slices.Equal(view.Areas, []string{"ui"}) {
			t.Errorf("types, areas = %v, %v; want the configured lists", view.Types, view.Areas)
		}
		if view.PrimeOwner != "prime-box" || view.Rendered != renderTime.Format(time.RFC3339) {
			t.Errorf("prime_owner, rendered = %q, %q; want prime-box and %s", view.PrimeOwner, view.Rendered, renderTime.Format(time.RFC3339))
		}
		designs := map[string]string{}
		for _, project := range view.Projects {
			designs[project.Slug] = project.DesignFile
		}
		if designs["app"] != "design-app.md" || designs["engine"] != "" || designs["root"] != "" {
			t.Errorf("project design files = %v; want app's alone", designs)
		}
		bySlug := map[string]boardengine.ViewEntry{}
		for _, entry := range view.Entries {
			bySlug[entry.Slug] = entry
			want, err := boardengine.EntryRevision(stored[entry.Slug])
			if err != nil {
				t.Fatalf("EntryRevision: %v", err)
			}
			if entry.Revision != want {
				t.Errorf("revision of %s = %q; want %q", entry.Slug, entry.Revision, want)
			}
		}
		if got := bySlug["misc"].Section; got != "Other" {
			t.Errorf("section of the untyped note = %q; want Other", got)
		}
		if got := bySlug["orphan"].WaitsOn; !slices.Equal(got, []string{"gone"}) {
			t.Errorf("waits_on of orphan = %v; want [gone]", got)
		}
		hostile := bySlug["hostile"]
		if hostile.DesignFile != "design-hostile.md" || bySlug["base"].DesignFile != "" {
			t.Errorf("design files of hostile, base = %q, %q; want design-hostile.md and none", hostile.DesignFile, bySlug["base"].DesignFile)
		}
		if hostile.Recipe != "darn" || bySlug["flaw"].Recipe != "" {
			t.Errorf("recipes of hostile, flaw = %q, %q; want darn and none", hostile.Recipe, bySlug["flaw"].Recipe)
		}
		if hostile.Owner != "prime-box" || !hostile.Created.Equal(renderTime.AddDate(0, 0, -9)) || !hostile.Revised.Equal(renderTime.AddDate(0, 0, -2)) {
			t.Errorf("owner, created, revised of hostile = %q, %v, %v", hostile.Owner, hostile.Created, hostile.Revised)
		}
		base := bySlug["base"]
		if !slices.Equal(base.Types, []string{"bug"}) || !slices.Equal(base.Areas, []string{"ui"}) {
			t.Errorf("types, areas of base = %v, %v; want [bug] and [ui]", base.Types, base.Areas)
		}
		for _, raw := range []string{"</script>", "<b>"} {
			if strings.Contains(script, raw) {
				t.Errorf("board-data.js holds a literal %s", raw)
			}
		}
	})

	t.Run("MissingDecisionRecord", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		if err := boardengine.RenderToDisk(dir, tasks, "", out, renderTime); err != nil {
			t.Fatalf("RenderToDisk: %v", err)
		}
		written, err := os.ReadFile(filepath.Join(dir, boardengine.BoardDataFile))
		if err != nil {
			t.Fatalf("read board-data.js: %v", err)
		}
		want, err := boardengine.EntryRevision(stored["wish"])
		if err != nil {
			t.Fatalf("EntryRevision: %v", err)
		}
		for _, entry := range decodeBoardData(t, string(written)).Entries {
			if entry.Slug == "wish" && (entry.DecisionFile != "" || entry.Revision != want) {
				t.Errorf("wish: decision_file %q, revision %q; want none and %q", entry.DecisionFile, entry.Revision, want)
			}
		}
	})

	t.Run("BoardRevision", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		if got, err := boardengine.BoardRevision(dir); got != "" || err != nil {
			t.Errorf("BoardRevision of an absent board.json = %q, %v; want empty and no error", got, err)
		}
		data := []byte(`{"version":1,"entries":[]}`)
		if err := os.WriteFile(filepath.Join(dir, "board.json"), data, 0o600); err != nil {
			t.Fatalf("write board.json: %v", err)
		}
		sum := sha256.Sum256(data)
		if got, err := boardengine.BoardRevision(dir); got != hex.EncodeToString(sum[:]) || err != nil {
			t.Errorf("BoardRevision = %q, %v; want the SHA-256 of the bytes", got, err)
		}
	})

	t.Run("ViewMigratesWithoutWriting", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		data := []byte(`{"version":1,"entries":[{"id":0,"handle":"T1","slug":"x","title":"X","kind":"task",` +
			`"labels":["bug"],"issues":[],"depends_on":[],"isolated":false,"brief":"","body":"","status":""}]}`)
		path := filepath.Join(dir, "board.json")
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatalf("write board.json: %v", err)
		}
		config := cfg
		config.Path, config.SkipGit = dir, true
		got, err := boardengine.New(config).View()
		if err != nil {
			t.Fatalf("View: %v", err)
		}
		migrated, err := boardengine.ParseBoardTasks(data)
		if err != nil {
			t.Fatalf("ParseBoardTasks: %v", err)
		}
		draft := boardengine.StatusDraft
		migrated[0].Status = &draft
		want, err := boardengine.EntryRevision(migrated[0])
		if err != nil {
			t.Fatalf("EntryRevision: %v", err)
		}
		if len(got.Entries) != 1 || got.Entries[0].Revision != want || got.Entries[0].Status != draft {
			t.Errorf("View entries = %+v; want x drafted with revision %q", got.Entries, want)
		}
		if after, err := os.ReadFile(path); err != nil || string(after) != string(data) {
			t.Errorf("board.json after View = %s, %v; want it unchanged", after, err)
		}
	})
}
