// release_test.go pins the module's release of draft tasks over a real board and a real creel store.

package autonomyengine_test

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/autonomyengine"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/creelfake"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// openModuleStore opens a creel store under root whose delivery knows the orch strand, with a fake clock.
func openModuleStore(t *testing.T, root string) *creelengine.Store {
	t.Helper()
	geom := creelengine.Geometry{
		HubPath: filepath.Join(root, "hub"), Shortname: "ly", StateDir: filepath.Join(root, "state"),
		JournalDir: filepath.Join(root, "state", "journal"),
	}
	del := creelfake.NewDelivery()
	del.SetStrands(creelfake.HookStrand(orchStrand))
	store, err := creelengine.OpenStore(geom, del, creelfake.NewClock(time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)))
	if err != nil {
		t.Fatalf("OpenStore() = %v; want nil", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

// statusOf returns the status the board holds for slug, "" for an empty one.
func statusOf(t *testing.T, board *boardengine.Board, slug string) (string, []string) {
	t.Helper()
	task, found, err := board.GetTask(slug)
	if err != nil || !found {
		t.Fatalf("GetTask(%s) = found %t, %v; want the entry", slug, found, err)
	}
	if task.Status == nil {
		return "", task.DependsOn
	}
	return *task.Status, task.DependsOn
}

func TestModule_ReleasesTheDraftTasksAtFull(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	root := t.TempDir()
	boardDir := filepath.Join(root, "board")
	boardkit.WriteBoard(t, boardDir,
		`{"id":1,"slug":"running","title":"Running","kind":"task","labels":["feature","dobby"],"depends_on":[],"status":"running · Darn-Write"}`,
		`{"id":2,"slug":"typed","title":"Typed","kind":"task","labels":["feature","creel"],"depends_on":[],"status":"running · Darn-Write"}`,
		`{"id":3,"slug":"draft","title":"Draft","kind":"task","labels":["feature","dobby"],"depends_on":[],"status":"draft"}`,
		`{"id":4,"slug":"parked","title":"Parked","kind":"task","labels":["bug"],"depends_on":[],"status":"draft","parked":"the operator wants it later"}`,
		`{"id":5,"slug":"proj","title":"Project","kind":"project","labels":["feature"],"depends_on":[]}`,
		`{"id":6,"slug":"first","title":"First","kind":"task","labels":["bug"],"depends_on":[],"status":"draft","project":"proj"}`,
		`{"id":7,"slug":"second","title":"Second","kind":"task","labels":["bug"],"depends_on":[],"status":"draft","project":"proj"}`,
		// waiter runs and waits on member's project, and blocker runs and waits on blocked itself.
		`{"id":8,"slug":"waiter","title":"Waiter","kind":"task","labels":["feature","loom"],"depends_on":["grp"],"status":"running · Darn-Write"}`,
		`{"id":9,"slug":"grp","title":"Group","kind":"project","labels":["feature"],"depends_on":[]}`,
		`{"id":10,"slug":"member","title":"Member","kind":"task","labels":["feature","loom"],"depends_on":[],"status":"draft","project":"grp"}`,
		`{"id":11,"slug":"blocker","title":"Blocker","kind":"task","labels":["feature","tender"],"depends_on":["blocked"],"status":"running · Darn-Write"}`,
		`{"id":12,"slug":"blocked","title":"Blocked","kind":"task","labels":["feature","tender"],"depends_on":[],"status":"draft"}`,
		// The board refuses dangling's release, and after shares its module label.
		`{"id":13,"slug":"dangling","title":"Dangling","kind":"task","labels":["feature","reed"],"depends_on":["nowhere"],"status":"draft"}`,
		`{"id":14,"slug":"after","title":"After","kind":"task","labels":["feature","reed"],"depends_on":[],"status":"draft"}`,
		// raced starts a run between the plan's reading and its release.
		// follower shares raced's module label, and gains an edge of its own in the same interval.
		`{"id":15,"slug":"raced","title":"Raced","kind":"task","labels":["bug","orch"],"depends_on":[],"status":"draft"}`,
		`{"id":16,"slug":"follower","title":"Follower","kind":"task","labels":["feature","orch"],"depends_on":[],"status":"draft"}`,
		// fixes is the bundled-fixes project, so lone goes while slow does not qualify.
		`{"id":17,"slug":"fixes","title":"Fixes","kind":"project","labels":["bug"],"depends_on":[]}`,
		`{"id":18,"slug":"lone","title":"Lone","kind":"task","labels":["bug"],"depends_on":[],"status":"draft","project":"fixes"}`,
		`{"id":19,"slug":"slow","title":"Slow","kind":"task","labels":["bug"],"depends_on":[],"status":"draft","project":"fixes"}`,
	)
	config := boardengine.Config{
		Path: boardDir, Readme: "Home.md", DesignPrefix: "proposal-", BundledFixesProject: "fixes", SkipGit: true, StrandName: moduleSender,
		Types:  []boardengine.Label{{Name: "feature"}, {Name: "bug"}},
		Labels: []boardengine.Label{{Name: "dobby"}, {Name: "creel"}, {Name: "loom"}, {Name: "tender"}, {Name: "reed"}, {Name: "orch"}},
	}
	board := boardengine.New(config)

	store := openModuleStore(t, root)
	stencilsDir := filepath.Join(root, "stencils")
	stencilkit.SeedInto(t, stencilsDir)
	// second's and slow's own levels read halts, so each waits until its level reads full.
	levels := map[string]stopclass.Level{"second": stopclass.LevelHalts, "slow": stopclass.LevelHalts}
	var events []hubevents.Draft
	module := autonomyengine.New(autonomyengine.Deps{
		Creel:  storeCreel{store: store, sender: creelengine.ProgramSender(moduleSender), refuseReplies: new(bool)},
		Sender: moduleSender,
		Orch:   func() (string, bool) { return orchStrand, true },
		Level: func(slug string) (stopclass.Level, bool) {
			if status, _ := statusOf(t, board, "raced"); slug == "raced" && status == boardengine.StatusDraft {
				running := "running · Darn-Write"
				if err := board.SetStatus("raced", &running); err != nil {
					t.Errorf("SetStatus(raced) = %v; want nil", err)
				}
				if _, err := board.SetDeps("follower", []string{"typed"}); err != nil {
					t.Errorf("SetDeps(follower) = %v; want nil", err)
				}
			}
			if level, set := levels[slug]; set {
				return level, true
			}
			return stopclass.LevelFull, true
		},
		StencilsDir: stencilsDir,
		Paths:       autonomyengine.PathsAt(filepath.Join(root, "worktree")),
		Record:      func(draft hubevents.Draft) { events = append(events, draft) },
		Board:       func() (*boardengine.Board, boardengine.Config, error) { return board, config, nil },
	})
	tick := func() {
		t.Helper()
		if err := module.Tick(context.Background(), time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)); err != nil {
			t.Fatalf("Tick() = %v; want nil", err)
		}
	}

	tick()

	if status, deps := statusOf(t, board, "draft"); status != "" || !slices.Equal(deps, []string{"running"}) {
		t.Errorf("draft = status %q, depends_on %v; want released waiting on running alone, since typed shares only a type label", status, deps)
	}
	if status, _ := statusOf(t, board, "parked"); status != boardengine.StatusDraft {
		t.Errorf("parked = status %q; want it still draft", status)
	}
	for _, slug := range []string{"first", "second"} {
		if status, _ := statusOf(t, board, slug); status != boardengine.StatusDraft {
			t.Errorf("%s = status %q while second does not qualify; want the whole project still draft", slug, status)
		}
	}
	if lone, _ := statusOf(t, board, "lone"); lone != "" {
		t.Errorf("lone = status %q while slow does not qualify; want it released on its own in the bundled-fixes project", lone)
	}
	if slow, _ := statusOf(t, board, "slow"); slow != boardengine.StatusDraft {
		t.Errorf("slow = status %q; want it still draft", slow)
	}

	// A running task that waits on the draft, directly or through its project, is left out.
	for _, slug := range []string{"member", "blocked", "after"} {
		if status, deps := statusOf(t, board, slug); status != "" || len(deps) != 0 {
			t.Errorf("%s = status %q, depends_on %v; want released waiting on nothing", slug, status, deps)
		}
	}
	if status, _ := statusOf(t, board, "raced"); status != "running · Darn-Write" {
		t.Errorf("raced = status %q; want its run status kept", status)
	}

	if status, deps := statusOf(t, board, "follower"); status != "" || !slices.Equal(deps, []string{"typed", "raced"}) {
		t.Errorf("follower = status %q, depends_on %v; want released keeping typed and waiting on the started raced", status, deps)
	}

	levels["second"] = stopclass.LevelFull
	levels["slow"] = stopclass.LevelFull
	tick()

	dropped := slices.DeleteFunc(slices.Clone(events), func(event hubevents.Draft) bool { return event.What != "dropped the release of dangling" })
	if status, _ := statusOf(t, board, "dangling"); status != boardengine.StatusDraft || len(dropped) != 1 {
		t.Errorf("dangling = status %q, drop events %+v; want it still draft and one event over two ticks", status, dropped)
	}

	for _, slug := range []string{"first", "second"} {
		if status, _ := statusOf(t, board, slug); status != "" {
			t.Errorf("%s = status %q once every member qualifies; want it released with its project", slug, status)
		}
	}
	reading, err := store.Read(creelengine.StrandSender(orchStrand), "")
	if err != nil {
		t.Fatalf("Read(orch) = %v; want nil", err)
	}
	var released []string
	for _, message := range reading.Messages {
		if strings.HasPrefix(message.Body, "[autonomy] notice ") {
			released = append(released, message.Run)
		}
	}
	if want := []string{"draft", "grp", "blocked", "after", "follower", "lone", "proj", "slow"}; !slices.Equal(released, want) {
		t.Errorf("release lines to the orch name %v; want %v", released, want)
	}
	if !slices.ContainsFunc(events, func(event hubevents.Draft) bool { return strings.HasPrefix(event.What, "released draft:") }) {
		t.Errorf("hub events %+v; want one recording the release of draft", events)
	}
}
