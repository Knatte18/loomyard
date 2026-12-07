// release_test.go pins the module's offer of releasable draft tasks to the orch over a real board and a real creel store.

package autonomyengine_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/autonomyengine"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/creelengine"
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

// statusOf returns the status the board holds for slug, "" for an empty one, and its depends_on.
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

func TestModule_OffersTheReleasableDraftTasksToTheOrchAtFull(t *testing.T) {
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
		// blocker runs and waits on blocked, so blocked is not told to wait on it.
		`{"id":8,"slug":"blocker","title":"Blocker","kind":"task","labels":["feature","tender"],"depends_on":["blocked"],"status":"running · Darn-Write"}`,
		`{"id":9,"slug":"blocked","title":"Blocked","kind":"task","labels":["feature","tender"],"depends_on":[],"status":"draft"}`,
		// fixes is the bundled-fixes project, so lone is offered while slow does not qualify.
		`{"id":10,"slug":"fixes","title":"Fixes","kind":"project","labels":["bug"],"depends_on":[]}`,
		`{"id":11,"slug":"lone","title":"Lone","kind":"task","labels":["bug"],"depends_on":[],"status":"draft","project":"fixes"}`,
		`{"id":12,"slug":"slow","title":"Slow","kind":"task","labels":["bug"],"depends_on":[],"status":"draft","project":"fixes"}`,
	)
	config := boardengine.Config{
		Path: boardDir, Readme: "Home.md", DesignPrefix: "proposal-", BundledFixesProject: "fixes", SkipGit: true, StrandName: moduleSender,
		Types:  []boardengine.Label{{Name: "feature"}, {Name: "bug"}},
		Labels: []boardengine.Label{{Name: "dobby"}, {Name: "creel"}, {Name: "tender"}},
	}
	board := boardengine.New(config)

	store := openModuleStore(t, root)
	stencilsDir := filepath.Join(root, "stencils")
	stencilkit.SeedInto(t, stencilsDir)
	// second's and slow's own levels read halts, so each waits until its level reads full.
	levels := map[string]stopclass.Level{"second": stopclass.LevelHalts, "slow": stopclass.LevelHalts}
	module := autonomyengine.New(autonomyengine.Deps{
		Creel:  storeCreel{store: store, sender: creelengine.ProgramSender(moduleSender), refuseReplies: new(bool)},
		Sender: moduleSender,
		Orch:   func() (string, bool) { return orchStrand, true },
		Level: func(slug string) (stopclass.Level, bool) {
			if level, set := levels[slug]; set {
				return level, true
			}
			return stopclass.LevelFull, true
		},
		StencilsDir: stencilsDir,
		Paths:       autonomyengine.PathsAt(filepath.Join(root, "worktree")),
		Board:       func() (*boardengine.Board, boardengine.Config, error) { return board, config, nil },
	})
	tick := func() {
		t.Helper()
		if err := module.Tick(context.Background(), time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)); err != nil {
			t.Fatalf("Tick() = %v; want nil", err)
		}
	}

	tick()
	// The offers stand, so a second tick over an unchanged board offers nothing again.
	tick()
	if _, err := board.SetDeps("draft", []string{"typed"}); err != nil {
		t.Fatalf("SetDeps(draft) = %v; want nil", err)
	}
	levels["second"] = stopclass.LevelFull
	levels["slow"] = stopclass.LevelFull
	// Every member of proj qualifies, yet proj waits until its own level reads full too.
	levels["proj"] = stopclass.LevelHalts
	tick()
	delete(levels, "proj")
	tick()
	// An unchanged draft that stops qualifying for a tick is not offered again when it returns.
	levels["lone"] = stopclass.LevelHalts
	tick()
	delete(levels, "lone")
	tick()

	for _, slug := range []string{"draft", "parked", "first", "second", "blocked", "lone", "slow"} {
		if status, _ := statusOf(t, board, slug); status != boardengine.StatusDraft {
			t.Errorf("%s = status %q; want it still draft, since only the orch releases a draft", slug, status)
		}
	}
	if _, deps := statusOf(t, board, "blocked"); len(deps) != 0 {
		t.Errorf("blocked depends_on = %v; want it unchanged, since the module writes no depends_on", deps)
	}

	reading, err := store.Read(creelengine.StrandSender(orchStrand), "")
	if err != nil {
		t.Fatalf("Read(orch) = %v; want nil", err)
	}
	var offered []string
	forwards := map[string]string{}
	for _, message := range reading.Messages {
		path, isOffer := strings.CutPrefix(message.Body, "[autonomy] draft-offer "+message.Run+": ")
		if !isOffer {
			continue
		}
		offered = append(offered, message.Run)
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("os.ReadFile(%q) = _, %v; want nil error", path, err)
		}
		if _, seen := forwards[message.Run]; !seen {
			forwards[message.Run] = string(raw)
		}
	}
	if want := []string{"draft", "blocked", "lone", "draft", "slow", "proj"}; !slices.Equal(offered, want) {
		t.Errorf("draft offers to the orch name %v; want %v", offered, want)
	}
	if draft := forwards["draft"]; !strings.HasPrefix(draft, "kind: draft-offer; verdict: orch\n") ||
		!strings.Contains(draft, "draft task draft can be released; draft shares a module label with running, which run or stand released") {
		t.Errorf("the first offer of draft reads:\n%s\nwant the orch verdict and running named as a module-label wait", draft)
	}
	if proj := forwards["proj"]; !strings.Contains(proj, "project proj can be released with its draft member tasks first, second") {
		t.Errorf("the offer of proj reads:\n%s\nwant the project offered with both its draft members", proj)
	}
	if blocked := forwards["blocked"]; blocked == "" || strings.Contains(blocked, "blocked shares a module label") {
		t.Errorf("the offer of blocked reads:\n%s\nwant it offered with no module-label wait, since blocker already waits on it", blocked)
	}
}
