// render_test.go unit-tests what RenderToDisk does on disk, the age format the board files share,
// and the start places they number.
// For the disk it covers rewriting a file in place, the output paths accepted and refused,
// and the manifest-based cleanup of outputs a render no longer produces.

package boardengine_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// renderTime is the time every render in these tests reads its ages as of.
var renderTime = time.Date(2026, 10, 12, 9, 30, 0, 0, time.UTC)

// seedManifest writes a .board-rendered.json manifest into dir listing names,
// simulating the sidecar that a prior render would have left behind.
func seedManifest(t *testing.T, dir string, names []string) {
	t.Helper()
	data, err := json.Marshal(names)
	if err != nil {
		t.Fatalf("seedManifest: marshal: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".board-rendered.json"), data, 0o644); err != nil {
		t.Fatalf("seedManifest: write: %v", err)
	}
}

// TestRenderToDiskRewritesAnExistingFileInPlace pins that a re-render keeps each output file's inode,
// so a file watcher reports the rewrite as a change rather than a creation.
func TestRenderToDiskRewritesAnExistingFileInPlace(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := t.TempDir()
	out := boardengine.Outputs{Readme: "Home.md", DesignPrefix: "proposal-"}
	task := boardengine.Task{ID: 0, Slug: "a", Title: "A", Kind: boardengine.KindTask, Labels: []string{"enhancement"}, Body: "first body"}
	if err := boardengine.RenderToDisk(dir, []boardengine.Task{task}, "", nil, out, renderTime); err != nil {
		t.Fatalf("first RenderToDisk: %v", err)
	}
	designPath := filepath.Join(dir, "proposal-a.md")
	before, err := os.Stat(designPath)
	if err != nil {
		t.Fatalf("stat after first render: %v", err)
	}

	task.Body = "second body"
	if err := boardengine.RenderToDisk(dir, []boardengine.Task{task}, "", nil, out, renderTime); err != nil {
		t.Fatalf("second RenderToDisk: %v", err)
	}
	after, err := os.Stat(designPath)
	if err != nil {
		t.Fatalf("stat after second render: %v", err)
	}
	if !os.SameFile(before, after) {
		t.Errorf("proposal-a.md was replaced by a new file; want the same file rewritten in place")
	}
	if b, err := os.ReadFile(designPath); err != nil || !strings.HasSuffix(string(b), "second body") {
		t.Errorf("proposal-a.md after second render: got %q, err %v; want it to end with %q", b, err, "second body")
	}
}

// TestRenderToDiskOutputPaths pins that an output path under a subdirectory of the board is created and written,
// and that a path escaping the board directory is refused with no file written.
func TestRenderToDiskOutputPaths(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	task := boardengine.Task{ID: 0, Slug: "a", Title: "A", Kind: boardengine.KindTask, Labels: []string{"enhancement"}}
	t.Run("NestedReadmeIsCreatedUnderItsDirectory", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		out := boardengine.Outputs{Readme: "views/Home.md", DesignPrefix: "proposal-"}
		if err := boardengine.RenderToDisk(dir, []boardengine.Task{task}, "", nil, out, renderTime); err != nil {
			t.Fatalf("RenderToDisk: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, "views", "Home.md")); err != nil {
			t.Errorf("views/Home.md not written: %v", err)
		}
	})
	t.Run("ParentEscapingReadmeIsRefused", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		out := boardengine.Outputs{Readme: "../outside.md", DesignPrefix: "proposal-"}
		if err := boardengine.RenderToDisk(dir, []boardengine.Task{task}, "", nil, out, renderTime); err == nil {
			t.Errorf("RenderToDisk with readme %q succeeded; want an error", out.Readme)
		}
		if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "outside.md")); !os.IsNotExist(err) {
			t.Errorf("outside.md was written outside the board directory: stat err %v", err)
		}
	})
}

// TestRenderToDiskManifestCleanup covers RenderToDisk's outputs and the manifest-based cleanup:
// a seeded orphan removed under a custom design prefix; renamed outputs removed across consecutive renders;
// body loss removing a design doc; a removed project dropping its board file; unrelated files left untouched;
// and graceful degradation for missing or corrupt manifests.
func TestRenderToDiskManifestCleanup(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("SeededManifestRemovesOrphanAndWritesOutputs", func(t *testing.T) {
		dir := t.TempDir()
		tasks := []boardengine.Task{
			{ID: 0, Slug: "a", Title: "A", Kind: boardengine.KindTask, Labels: []string{"enhancement"}, Body: "proposal A"},
			// No body, so no design-doc file.
			{ID: 1, Slug: "b", Title: "B", Kind: boardengine.KindTask, Labels: []string{"enhancement"}},
		}

		// A stale design doc from a previous render, pre-seeded into the manifest, so the one RenderToDisk call removes it.
		// A first render with no prior manifest removes nothing.
		ghost := filepath.Join(dir, "prop-ghost.md")
		if err := os.WriteFile(ghost, []byte("old"), 0o644); err != nil {
			t.Fatal(err)
		}
		seedManifest(t, dir, []string{"prop-ghost.md"})

		if err := boardengine.RenderToDisk(dir, tasks, "", nil, boardengine.Outputs{Readme: "Home.md", DesignPrefix: "prop-"}, renderTime); err != nil {
			t.Fatalf("RenderToDisk: %v", err)
		}

		if _, err := os.Stat(filepath.Join(dir, "Home.md")); err != nil {
			t.Errorf("Home.md not written: %v", err)
		}
		manifest, err := os.ReadFile(filepath.Join(dir, ".board-rendered.json"))
		if err != nil {
			t.Fatalf("read the manifest: %v", err)
		}
		for _, name := range []string{boardengine.BoardDataFile, boardengine.BoardPageFile} {
			if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
				t.Errorf("%s not written: %v", name, err)
			}
			if !strings.Contains(string(manifest), `"`+name+`"`) {
				t.Errorf("manifest = %s; want it to list %s", manifest, name)
			}
		}
		if b, err := os.ReadFile(filepath.Join(dir, "prop-a.md")); err != nil || !strings.HasSuffix(string(b), "proposal A") {
			t.Errorf("prop-a.md: got %q, err %v", b, err)
		}
		if _, err := os.Stat(filepath.Join(dir, "prop-b.md")); !os.IsNotExist(err) {
			t.Errorf("prop-b.md should not exist (task has no body)")
		}
		if _, err := os.Stat(ghost); !os.IsNotExist(err) {
			t.Errorf("orphan prop-ghost.md should have been removed")
		}
	})

	t.Run("ReadmeRename", func(t *testing.T) {
		dir := t.TempDir()
		tasks := []boardengine.Task{{ID: 0, Slug: "a", Title: "A", Kind: boardengine.KindTask, Labels: []string{"enhancement"}}}

		// First render produces Home.md and seeds the manifest with it.
		out1 := boardengine.Outputs{Readme: "Home.md", DesignPrefix: "proposal-"}
		if err := boardengine.RenderToDisk(dir, tasks, "", nil, out1, renderTime); err != nil {
			t.Fatalf("first RenderToDisk: %v", err)
		}

		// Second render uses Index.md; the manifest from the first render lists Home.md,
		// so it is removed because the new output set does not contain it.
		out2 := boardengine.Outputs{Readme: "Index.md", DesignPrefix: "proposal-"}
		if err := boardengine.RenderToDisk(dir, tasks, "", nil, out2, renderTime); err != nil {
			t.Fatalf("second RenderToDisk: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, "Index.md")); err != nil {
			t.Errorf("Index.md should exist after second render: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, "Home.md")); !os.IsNotExist(err) {
			t.Errorf("Home.md should have been removed after rename to Index.md")
		}
	})

	t.Run("ProposalPrefixChange", func(t *testing.T) {
		dir := t.TempDir()
		tasks := []boardengine.Task{{ID: 0, Slug: "a", Title: "A", Kind: boardengine.KindTask, Labels: []string{"enhancement"}, Body: "body"}}

		// First render with prefix "proposal-" produces proposal-a.md.
		out1 := boardengine.Outputs{Readme: "Home.md", DesignPrefix: "proposal-"}
		if err := boardengine.RenderToDisk(dir, tasks, "", nil, out1, renderTime); err != nil {
			t.Fatalf("first RenderToDisk: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, "proposal-a.md")); err != nil {
			t.Fatalf("proposal-a.md should exist after first render: %v", err)
		}

		// Second render with prefix "task-" produces task-a.md; manifest cleanup
		// removes proposal-a.md because it is no longer in the output set.
		out2 := boardengine.Outputs{Readme: "Home.md", DesignPrefix: "task-"}
		if err := boardengine.RenderToDisk(dir, tasks, "", nil, out2, renderTime); err != nil {
			t.Fatalf("second RenderToDisk: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, "task-a.md")); err != nil {
			t.Errorf("task-a.md should exist after second render: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, "proposal-a.md")); !os.IsNotExist(err) {
			t.Errorf("proposal-a.md should have been removed after prefix change to task-")
		}
	})

	t.Run("BodyLoss", func(t *testing.T) {
		dir := t.TempDir()
		task := boardengine.Task{ID: 0, Slug: "a", Title: "A", Kind: boardengine.KindTask, Labels: []string{"enhancement"}, Body: "original body"}
		out := boardengine.Outputs{Readme: "Home.md", DesignPrefix: "proposal-"}

		// First render: task has a body → proposal-a.md is produced and recorded in the manifest.
		if err := boardengine.RenderToDisk(dir, []boardengine.Task{task}, "", nil, out, renderTime); err != nil {
			t.Fatalf("first RenderToDisk: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, "proposal-a.md")); err != nil {
			t.Fatalf("proposal-a.md should exist after first render: %v", err)
		}

		// Second render: task loses its body → proposal-a.md is absent from the new
		// output set but present in the manifest, so the manifest cleanup removes it.
		task.Body = ""
		if err := boardengine.RenderToDisk(dir, []boardengine.Task{task}, "", nil, out, renderTime); err != nil {
			t.Fatalf("second RenderToDisk: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, "proposal-a.md")); !os.IsNotExist(err) {
			t.Errorf("proposal-a.md should have been removed after the task lost its body")
		}
	})

	t.Run("ProjectRemoved", func(t *testing.T) {
		dir := t.TempDir()
		project := boardengine.Task{ID: 0, Handle: "P1", Slug: "group", Title: "Group", Kind: boardengine.KindProject}
		out := boardengine.Outputs{Readme: "Home.md", DesignPrefix: "proposal-"}

		// First render: the project gets its own board file, recorded in the manifest.
		if err := boardengine.RenderToDisk(dir, []boardengine.Task{project}, "", nil, out, renderTime); err != nil {
			t.Fatalf("first RenderToDisk: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, "project-group.md")); err != nil {
			t.Fatalf("project-group.md should exist after first render: %v", err)
		}

		// Second render: the project is gone, so the manifest cleanup removes its file.
		if err := boardengine.RenderToDisk(dir, nil, "", nil, out, renderTime); err != nil {
			t.Fatalf("second RenderToDisk: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, "project-group.md")); !os.IsNotExist(err) {
			t.Errorf("project-group.md should have been removed after the project left the board")
		}
	})

	t.Run("UnrelatedFileNotRemoved", func(t *testing.T) {
		dir := t.TempDir()
		tasks := []boardengine.Task{{ID: 0, Slug: "a", Title: "A", Kind: boardengine.KindTask, Labels: []string{"enhancement"}}}

		// A hand-added file in the board dir that was never produced by a render.
		readme := filepath.Join(dir, "NOTES.md")
		if err := os.WriteFile(readme, []byte("# Notes"), 0o644); err != nil {
			t.Fatal(err)
		}

		out := boardengine.Outputs{Readme: "Home.md", DesignPrefix: "proposal-"}
		// First render seeds the manifest with the rendered files (not NOTES.md).
		if err := boardengine.RenderToDisk(dir, tasks, "", nil, out, renderTime); err != nil {
			t.Fatalf("first RenderToDisk: %v", err)
		}
		// Second render triggers cleanup; NOTES.md was never in the manifest so it is untouched.
		if err := boardengine.RenderToDisk(dir, tasks, "", nil, out, renderTime); err != nil {
			t.Fatalf("second RenderToDisk: %v", err)
		}
		if _, err := os.Stat(readme); err != nil {
			t.Errorf("NOTES.md should not have been removed (never in manifest): %v", err)
		}
	})

	t.Run("NoManifestSeedsAndRemovesNothing", func(t *testing.T) {
		dir := t.TempDir()
		tasks := []boardengine.Task{{ID: 0, Slug: "a", Title: "A", Kind: boardengine.KindTask, Labels: []string{"enhancement"}}}

		// A proposal file that no manifest records, as on a board rendered before any manifest existed.
		stale := filepath.Join(dir, "proposal-stale.md")
		if err := os.WriteFile(stale, []byte("old"), 0o644); err != nil {
			t.Fatal(err)
		}

		out := boardengine.Outputs{Readme: "Home.md", DesignPrefix: "proposal-"}

		// First render with no prior manifest: nothing is removed (graceful degradation),
		// and the manifest is seeded with the current output set.
		if err := boardengine.RenderToDisk(dir, tasks, "", nil, out, renderTime); err != nil {
			t.Fatalf("RenderToDisk should not fail when no manifest exists: %v", err)
		}
		if _, err := os.Stat(stale); err != nil {
			t.Errorf("stale file should NOT be removed on first render (no prior manifest): %v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, ".board-rendered.json")); err != nil {
			t.Errorf("manifest should have been created after first render: %v", err)
		}
	})

	t.Run("CorruptManifestDoesNotFailWrite", func(t *testing.T) {
		dir := t.TempDir()
		tasks := []boardengine.Task{{ID: 0, Slug: "a", Title: "A", Kind: boardengine.KindTask, Labels: []string{"enhancement"}}}

		// Write a corrupt manifest; RenderToDisk must treat it as absent (no cleanup)
		// and overwrite it with the current render set.
		if err := os.WriteFile(filepath.Join(dir, ".board-rendered.json"), []byte("not valid json {{{"), 0o644); err != nil {
			t.Fatal(err)
		}

		out := boardengine.Outputs{Readme: "Home.md", DesignPrefix: "proposal-"}
		if err := boardengine.RenderToDisk(dir, tasks, "", nil, out, renderTime); err != nil {
			t.Errorf("RenderToDisk should not fail with a corrupt manifest: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, "Home.md")); err != nil {
			t.Errorf("Home.md should be written even with corrupt manifest: %v", err)
		}
	})
}

// TestRender_AheadOfMark pins the plan-ahead text beside a run's status:
// the Running table's At cell and the design doc's metadata line state it, "parked" at the two park rows.
func TestRender_AheadOfMark(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		status   string
		aheadOf  []string
		wantAt   string
		wantMeta string
	}{
		{"PlansAheadWhileRunning", boardengine.RunStatus("running", "Plan-Write"), []string{"a"},
			"Plan-Write · plans ahead of a", "`run` · Task · enhancement · running · Plan-Write · plans ahead of a"},
		{"ParkedAtAheadAwait", boardengine.RunStatus("paused", boardengine.AheadAwaitRow), []string{"a", "b"},
			"paused · Ahead-Await · parked ahead of a, b", "`run` · Task · enhancement · paused · Ahead-Await · parked ahead of a, b"},
		{"ParkedAtDependencyAwait", boardengine.RunStatus("running", boardengine.DependencyAwaitRow), []string{"a"},
			"Dependency-Await · parked ahead of a", "`run` · Task · enhancement · running · Dependency-Await · parked ahead of a"},
		{"NoAheadOfStatesNothing", boardengine.RunStatus("running", "Plan-Write"), nil,
			"Plan-Write", "`run` · Task · enhancement · running · Plan-Write"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			task := boardengine.Task{Handle: "T1", Slug: "run", Title: "Run", Kind: boardengine.KindTask, Labels: []string{"enhancement"},
				Body: "body", Status: &tt.status, AheadOf: tt.aheadOf}
			files, err := boardengine.Render([]boardengine.Task{task}, "", nil, boardengine.Outputs{Readme: "Home.md", DesignPrefix: "d-"}, renderTime)
			if err != nil {
				t.Fatalf("Render: %v", err)
			}
			var row, meta string
			for _, line := range strings.Split(files["Home.md"], "\n") {
				if strings.Contains(line, "**Run**") {
					row = line
				}
			}
			for _, line := range strings.Split(files["d-run.md"], "\n") {
				if strings.HasPrefix(line, "`run` · ") {
					meta = line
				}
			}
			if !strings.Contains(row, "| "+tt.wantAt+" |") {
				t.Errorf("README row = %q; want an At cell %q", row, tt.wantAt)
			}
			if meta != tt.wantMeta {
				t.Errorf("design doc metadata line = %q; want %q", meta, tt.wantMeta)
			}
		})
	}
}

// TestRender_ParkMark pins that the README shows the park each open entry stands under.
// An entry's cell leads its title with a `parked` code span, after a draft's `draft` one.
// It shows its own park with the reason, and a member's cell links the parked project.
// A project's facts line shows its own park.
func TestRender_ParkMark(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tasks := []boardengine.Task{
		{ID: 0, Handle: "P1", Slug: "group", Title: "Group", Kind: boardengine.KindProject, Parked: "waits for a budget"},
		{ID: 1, Handle: "T1", Slug: "member", Title: "Member", Kind: boardengine.KindTask, Labels: []string{"enhancement"}, Project: "group"},
		{ID: 2, Handle: "T2", Slug: "own", Title: "Own", Kind: boardengine.KindTask, Labels: []string{"enhancement"}, Parked: "waits for a kernel"},
		{ID: 3, Handle: "T3", Slug: "free", Title: "Free", Kind: boardengine.KindTask, Labels: []string{"enhancement"}},
		{ID: 4, Handle: "T4", Slug: "drafty", Title: "Drafty", Kind: boardengine.KindTask, Labels: []string{"enhancement"},
			Status: stringPtr(boardengine.StatusDraft), Parked: "waits for a design"},
	}
	files, err := boardengine.Render(tasks, "", nil, boardengine.Outputs{Readme: "Home.md", DesignPrefix: "d-"}, renderTime)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	lines := strings.Split(files["Home.md"], "\n")
	lineStarting := func(prefix string) string {
		for _, line := range lines {
			if strings.HasPrefix(line, prefix) {
				return line
			}
		}
		return ""
	}
	tests := []struct {
		name      string
		prefix    string
		wantTitle string
		wantPark  string
	}{
		{"OwnParkShowsItsReason", "| T2 |", "`parked` **Own**", "**Parked**: waits for a kernel"},
		{"ProjectParkLinksTheProject", "| T1 |", "`parked` **Member**", "**Parked** by [P1 Group](project-group.md)"},
		{"ParkedDraftShowsBothTags", "| T4 |", "`draft` `parked` **Drafty**", "**Parked**: waits for a design"},
		{"ProjectFactsShowItsOwnPark", "`group` · ", "", "**Parked**: waits for a budget"},
		{"UnparkedShowsNone", "| T3 |", "**Free**", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			line := lineStarting(tt.prefix)
			if line == "" {
				t.Fatalf("README has no line starting %q:\n%s", tt.prefix, files["Home.md"])
			}
			if tt.wantTitle != "" && !strings.Contains(line, "| "+tt.wantTitle) {
				t.Errorf("README line = %q; want its entry cell to open %q", line, tt.wantTitle)
			}
			if tt.wantPark == "" {
				if strings.Contains(line, "Parked") || strings.Contains(line, "`parked`") {
					t.Errorf("README line = %q; want no park", line)
				}
				return
			}
			if !strings.Contains(line, tt.wantPark) {
				t.Errorf("README line = %q; want it to show %q", line, tt.wantPark)
			}
		})
	}
}

// TestStartPlaces pins which released tasks get a start number, that a task behind a held one moves up,
// and that the adopt holds given to a render reach the files it writes.
func TestStartPlaces(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	released := func(slug string, hoursAgo int, dependsOn ...string) boardengine.Task {
		stamp := renderTime.Add(-time.Duration(hoursAgo) * time.Hour)
		return boardengine.Task{Slug: slug, Title: slug, Kind: boardengine.KindTask, Released: stamp, DependsOn: dependsOn}
	}
	three := []boardengine.Task{released("a", 3), released("b", 2), released("c", 1)}
	tests := []struct {
		name  string
		tasks []boardengine.Task
		holds []boardengine.Hold
		want  map[string]int
	}{
		{"NoHolds", three, nil, map[string]int{"a": 1, "b": 2, "c": 3}},
		{"AdoptHold", three, []boardengine.Hold{{Kind: boardengine.HoldKindAdopt}}, map[string]int{}},
		{
			"AdoptFixHold_SparesItsFixTask",
			three,
			[]boardengine.Hold{{Kind: boardengine.HoldKindAdoptFix, FixTask: "b"}},
			map[string]int{"b": 1},
		},
		{
			"PendingDependency",
			[]boardengine.Task{released("a", 2, "b"), released("b", 1)},
			nil,
			map[string]int{"b": 1},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := boardengine.StartPlaces(tt.tasks, tt.holds); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("StartPlaces() = %v; want %v", got, tt.want)
			}
		})
	}
	t.Run("RenderToDiskHandsTheHoldsOn", func(t *testing.T) {
		t.Parallel()
		out := boardengine.Outputs{Readme: "Home.md", DesignPrefix: "proposal-"}
		readme := func(holds []boardengine.Hold) string {
			dir := t.TempDir()
			if err := boardengine.RenderToDisk(dir, three, "", holds, out, renderTime); err != nil {
				t.Fatalf("RenderToDisk: %v", err)
			}
			content, err := os.ReadFile(filepath.Join(dir, out.Readme))
			if err != nil {
				t.Fatalf("read the README: %v", err)
			}
			return string(content)
		}
		// Only the difference is asserted, so the README's layout stays free to change.
		if readme(nil) == readme([]boardengine.Hold{{Kind: boardengine.HoldKindAdopt}}) {
			t.Errorf("RenderToDisk wrote the same README with and without an adopt hold; want them to differ")
		}
	})
}

// TestFormatAge pins the unit boundaries, the unknown-date blank and the clamp of a future date.
func TestFormatAge(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const day = 24 * time.Hour
	tests := []struct {
		name  string
		since time.Time
		want  string
	}{
		{"zero age", renderTime, "0m"},
		{"last minute unit", renderTime.Add(-45 * time.Minute), "45m"},
		{"first hour unit", renderTime.Add(-time.Hour), "1h"},
		{"hours", renderTime.Add(-5 * time.Hour), "5h"},
		{"first day unit", renderTime.Add(-day), "1d"},
		{"last day unit", renderTime.Add(-14*day + time.Second), "13d"},
		{"first week unit", renderTime.Add(-14 * day), "2w"},
		{"last week unit", renderTime.Add(-91*day + time.Second), "12w"},
		{"first month unit", renderTime.Add(-91 * day), "3mo"},
		{"last month unit", renderTime.Add(-365*day + time.Second), "12mo"},
		{"first year unit", renderTime.Add(-365 * day), "1y"},
		{"years", renderTime.Add(-2 * 365 * day), "2y"},
		{"unknown date", time.Time{}, ""},
		{"future date", renderTime.Add(time.Hour), "0m"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := boardengine.FormatAge(tt.since, renderTime); got != tt.want {
				t.Errorf("FormatAge(%v) = %q, want %q", tt.since, got, tt.want)
			}
		})
	}
}
