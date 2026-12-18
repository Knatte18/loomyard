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
		`{"id":3,"slug":"draft","title":"Draft","kind":"task","labels":["bug","dobby"],"depends_on":[],"status":"draft"}`,
		`{"id":4,"slug":"parked","title":"Parked","kind":"task","labels":["bug"],"depends_on":[],"status":"draft","parked":"the operator wants it later"}`,
		`{"id":5,"slug":"proj","title":"Project","kind":"project","labels":["feature"],"depends_on":[]}`,
		`{"id":6,"slug":"first","title":"First","kind":"task","labels":["bug"],"depends_on":[],"status":"draft","project":"proj"}`,
		`{"id":7,"slug":"second","title":"Second","kind":"task","labels":["bug"],"depends_on":[],"status":"draft","project":"proj"}`,
		// blocker runs and waits on blocked, so blocked is not told to wait on it.
		`{"id":8,"slug":"blocker","title":"Blocker","kind":"task","labels":["feature","tender"],"depends_on":["blocked"],"status":"running · Darn-Write"}`,
		`{"id":9,"slug":"blocked","title":"Blocked","kind":"task","labels":["bug","tender"],"depends_on":[],"status":"draft"}`,
		// fixes is the bundled-fixes project, so lone is offered while slow does not qualify.
		`{"id":10,"slug":"fixes","title":"Fixes","kind":"project","labels":["bug"],"depends_on":[]}`,
		`{"id":11,"slug":"lone","title":"Lone","kind":"task","labels":["bug"],"depends_on":[],"status":"draft","project":"fixes"}`,
		`{"id":12,"slug":"slow","title":"Slow","kind":"task","labels":["bug"],"depends_on":[],"status":"draft","project":"fixes"}`,
		// The raddle store lists split and piece as filed, so neither split nor pieces is offered.
		`{"id":13,"slug":"split","title":"Split","kind":"task","labels":["bug"],"depends_on":[],"status":"draft"}`,
		`{"id":14,"slug":"pieces","title":"Pieces","kind":"project","labels":["bug"],"depends_on":[]}`,
		`{"id":15,"slug":"piece","title":"Piece","kind":"task","labels":["bug"],"depends_on":[],"status":"draft","project":"pieces"}`,
		// A draft feature is the operator's to release, so it is not offered at full.
		`{"id":16,"slug":"novel","title":"Novel","kind":"task","labels":["feature"],"depends_on":[],"status":"draft"}`,
	)
	storeDir := boardengine.RaddleStoreDir(boardDir, "sketch")
	if err := os.MkdirAll(storeDir, 0o755); err != nil {
		t.Fatalf("os.MkdirAll(%s) = %v; want nil", storeDir, err)
	}
	if err := os.WriteFile(filepath.Join(storeDir, "store.json"), []byte(`{"hash":"h","filed":["split","piece"]}`), 0o644); err != nil {
		t.Fatalf("os.WriteFile(store.json) = %v; want nil", err)
	}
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
	level := func(slug string) stopclass.Reading {
		if level, set := levels[slug]; set {
			return stopclass.Reading{Level: level, Read: true}
		}
		return stopclass.Reading{Level: stopclass.LevelFull, Read: true}
	}
	module := autonomyengine.New(autonomyengine.Deps{
		Creel:       storeCreel{store: store, sender: creelengine.ProgramSender(moduleSender), refuseReplies: new(bool)},
		Sender:      moduleSender,
		Orch:        func() (string, bool) { return orchStrand, true },
		Level:       level,
		StencilsDir: stencilsDir,
		Paths:       autonomyengine.PathsAt(filepath.Join(root, "worktree")),
		ReleaseOffers: func() (autonomyengine.ReleasePlan, error) {
			return autonomyengine.PlanReleases(board, config, "", level)
		},
	})
	now := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	tickAt := func(at time.Time) {
		t.Helper()
		now = at
		if err := module.Tick(context.Background(), now); err != nil {
			t.Fatalf("Tick(%s) = %v; want nil", now, err)
		}
	}
	// Each write stamps its entry revised at the tick's time, so two writes a tick apart read as two revisions.
	setDeps := func(slug string, deps []string) {
		t.Helper()
		if _, err := board.UpsertTask(map[string]any{"slug": slug, "depends_on": deps, "revised": now.Format(time.RFC3339)}); err != nil {
			t.Fatalf("UpsertTask(%s, depends_on %v) = %v; want nil", slug, deps, err)
		}
	}
	writeDraft := func(slug string) {
		t.Helper()
		fields := map[string]any{
			"slug": slug, "title": slug, "kind": "task", "labels": []string{"bug"}, "status": boardengine.StatusDraft,
			"revised": now.Format(time.RFC3339),
		}
		if _, err := board.UpsertTask(fields); err != nil {
			t.Fatalf("UpsertTask(%s) = %v; want nil", slug, err)
		}
	}
	window := autonomyengine.OfferQuietWindow

	start := now
	tickAt(start)
	// A write on draft within the window starts its wait again, which holds blocked and lone back with it.
	setDeps("draft", []string{"typed"})
	tickAt(start.Add(4 * time.Minute))
	tickAt(start.Add(window))
	tickAt(start.Add(4*time.Minute + window))
	// The offers stand, so a later tick over an unchanged board offers nothing again.
	tickAt(now.Add(time.Minute))
	setDeps("draft", []string{})
	levels["second"] = stopclass.LevelFull
	levels["slow"] = stopclass.LevelFull
	// Every member of proj qualifies, yet proj waits until its own level reads full too.
	levels["proj"] = stopclass.LevelHalts
	changed := now.Add(time.Minute)
	tickAt(changed)
	delete(levels, "proj")
	tickAt(changed.Add(time.Minute))
	// proj's wait starts a minute after draft's and slow's, so all three go out together a window after it.
	tickAt(changed.Add(window))
	tickAt(changed.Add(time.Minute + window))
	// An unchanged draft that stops qualifying for a tick is not offered again when it returns.
	levels["lone"] = stopclass.LevelHalts
	tickAt(now.Add(time.Minute))
	delete(levels, "lone")
	tickAt(now.Add(time.Minute))
	tickAt(now.Add(window))
	// Drafts written minutes apart go out in one offer once the later has stood the window.
	staggered := now.Add(time.Minute)
	writeDraft("early")
	tickAt(staggered)
	writeDraft("late")
	tickAt(staggered.Add(4 * time.Minute))
	tickAt(staggered.Add(window))
	tickAt(staggered.Add(4*time.Minute + window))
	// keen, rewritten every few minutes, holds calm back only until calm has waited the cap; calm then goes out alone.
	capped := now.Add(time.Minute)
	writeDraft("calm")
	writeDraft("keen")
	tickAt(capped)
	keenDeps := [][]string{{"typed"}, {}}
	for edit, at := 0, 4*time.Minute; at < autonomyengine.OfferWaitCap; edit, at = edit+1, at+4*time.Minute {
		setDeps("keen", keenDeps[edit%2])
		tickAt(capped.Add(at))
	}
	tickAt(capped.Add(autonomyengine.OfferWaitCap))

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
	var lines []string
	var offers [][]string
	var forwards []string
	for _, message := range reading.Messages {
		rest, isOffer := strings.CutPrefix(message.Body, "[autonomy] draft-offer")
		if !isOffer {
			continue
		}
		lines = append(lines, message.Body)
		raw, err := os.ReadFile(rest[strings.Index(rest, ": ")+len(": "):])
		if err != nil {
			t.Fatalf("os.ReadFile(the forward of %q) = _, %v; want nil error", message.Body, err)
		}
		forwards = append(forwards, string(raw))
		offers = append(offers, offeredIn(string(raw)))
	}
	want := [][]string{{"draft", "blocked", "lone"}, {"draft", "proj", "slow"}, {"early", "late"}, {"calm"}}
	if !slices.EqualFunc(offers, want, slices.Equal) {
		t.Fatalf("draft offers to the orch name %v; want %v", offers, want)
	}
	if !strings.HasPrefix(lines[0], "[autonomy] draft-offer: ") || !strings.HasPrefix(lines[3], "[autonomy] draft-offer calm: ") {
		t.Errorf("the first and last offer lines read %q, %q; want an offer of several naming no slug and an offer of one naming it",
			lines[0], lines[3])
	}
	for i, forward := range forwards {
		if !strings.HasPrefix(forward, "kind: draft-offer; verdict: orch\n") {
			t.Errorf("offer %d reads:\n%s\nwant the orch verdict", i, forward)
		}
	}
	if blocked := forwards[0]; strings.Contains(blocked, "blocked shares a module label") {
		t.Errorf("the offer of blocked reads:\n%s\nwant it offered with no module-label wait, since blocker already waits on it", blocked)
	}
	if draft := forwards[0]; !strings.Contains(draft,
		"draft task draft can be released; draft depends on typed; draft shares a module label with running, which run or stand released") {
		t.Errorf("the first offer of draft reads:\n%s\nwant its depends_on and running named as a module-label wait", draft)
	}
	if proj := forwards[1]; !strings.Contains(proj, "project proj can be released with its draft member tasks first, second") {
		t.Errorf("the offer of proj reads:\n%s\nwant the project offered with both its draft members", proj)
	}
}

// offeredIn returns the slugs the quoted lines of the offer forward names as releasable, in line order.
func offeredIn(forward string) []string {
	_, quoted, _ := strings.Cut(forward, "quoted as data:")
	var slugs []string
	for _, line := range strings.Split(quoted, "\n") {
		for _, opening := range []string{"draft task ", "project "} {
			if rest, found := strings.CutPrefix(line, opening); found {
				if slug, _, released := strings.Cut(rest, " can be released"); released {
					slugs = append(slugs, slug)
				}
			}
		}
	}
	return slugs
}
