// release_test.go pins the module's offer of releasable draft tasks to the orch over a real board.
// The test runs the board's verbs in process, not as children.

package autonomyengine_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/autonomyengine"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	moduleSender = "ly:AUTONOMY"
	orchStrand   = "ly:orch"
)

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

// boardVerbs answers `lym board release-offers` and `lym board get` over board, as the verbs print them.
// onPlan runs after each plan is read, nil for none, and plans counts the plans read.
type boardVerbs struct {
	t      *testing.T
	board  *boardengine.Board
	config boardengine.Config
	level  func(slug string) stopclass.Reading
	onPlan func()
	plans  int
}

// run decodes into envelope what the board verb args names prints.
// args must name `lym board release-offers`, or `lym board get` with one slug.
func (v *boardVerbs) run(_ context.Context, envelope any, args ...string) error {
	v.t.Helper()
	var printed map[string]any
	switch {
	case slices.Equal(args, []string{"board", "release-offers"}):
		v.plans++
		plan, err := boardengine.PlanReleases(v.board, v.config, "", v.level)
		if err != nil {
			v.t.Fatalf("PlanReleases() = %v; want nil", err)
		}
		printed = map[string]any{"ok": true, "offers": plan.Offers, "drafts": plan.Drafts, "parked": plan.Parked}
		if v.onPlan != nil {
			v.onPlan()
		}
	case len(args) == 3 && args[0] == "board" && args[1] == "get":
		task, found, err := v.board.GetTask(args[2])
		if err != nil {
			v.t.Fatalf("GetTask(%s) = %v; want nil", args[2], err)
		}
		printed = map[string]any{"ok": true, "task": nil}
		if found {
			printed["task"] = task
		}
	default:
		v.t.Fatalf("the module ran lym %v; want only the board's release-offers and get", args)
	}
	raw, err := json.Marshal(printed)
	if err != nil {
		v.t.Fatalf("json.Marshal(%v) = %v; want nil", printed, err)
	}
	return json.Unmarshal(raw, envelope)
}

func TestModule_OffersTheReleasableDraftTasksToTheOrchWithAutoOn(t *testing.T) {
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
		// A draft feature is the operator's to release, so it is not offered with auto on.
		`{"id":16,"slug":"novel","title":"Novel","kind":"task","labels":["feature"],"depends_on":[],"status":"draft"}`,
		// The approved goal of game is the operator's yes for its draft feature, so game is offered with it.
		`{"id":18,"slug":"game","title":"Game","kind":"project","labels":["feature"],"depends_on":[],"budget":{"hours":9,"runs":9,"evaluations":9},"goal_approved":"2026-12-06T09:00:00Z"}`,
		`{"id":19,"slug":"wish","title":"Wish","kind":"task","labels":["feature"],"depends_on":[],"status":"draft","project":"game"}`,
		// polish is a released enhancement that overlaps the bug draft, so it is to wait on draft.
		`{"id":20,"slug":"polish","title":"Polish","kind":"task","labels":["enhancement","dobby"],"depends_on":[]}`,
	)
	storeDir := boardengine.RaddleStoreDir(boardDir, "sketch")
	if err := os.MkdirAll(storeDir, 0o755); err != nil {
		t.Fatalf("os.MkdirAll(%s) = %v; want nil", storeDir, err)
	}
	if err := os.WriteFile(filepath.Join(storeDir, "store.json"), []byte(`{"hash":"h","filed":["split","piece"]}`), 0o644); err != nil {
		t.Fatalf("os.WriteFile(store.json) = %v; want nil", err)
	}
	config := boardengine.Config{
		Path: boardDir, Readme: "Home.md", DesignPrefix: "proposal-", BundledFixesProject: "fixes", SkipGit: true,
		Types:  []boardengine.Label{{Name: "feature"}, {Name: "bug"}, {Name: "enhancement"}},
		Labels: []boardengine.Label{{Name: "dobby"}, {Name: "creel"}, {Name: "tender"}},
	}
	board := boardengine.New(config)
	// The first write to a board file of this form drafts its released tasks, so the second releases polish again.
	for range 2 {
		if err := board.SetStatus("polish", nil); err != nil {
			t.Fatalf("SetStatus(polish, released) = %v; want nil", err)
		}
	}

	stencilsDir := filepath.Join(root, "stencils")
	stencilkit.SeedInto(t, stencilsDir)
	// second's and slow's own levels read off, so each waits until its level reads on.
	levels := map[string]stopclass.Level{"second": stopclass.LevelOff, "slow": stopclass.LevelOff}
	level := func(slug string) stopclass.Reading {
		if level, set := levels[slug]; set {
			return stopclass.Reading{Level: level, Read: true}
		}
		return stopclass.Reading{Level: stopclass.LevelOn, Read: true}
	}
	verbs := &boardVerbs{t: t, board: board, config: config, level: level}
	var mailed []string
	worktreeLevel := stopclass.LevelOff
	module := autonomyengine.New(autonomyengine.Deps{
		Sender: moduleSender,
		Mail: func(receiver, line string) error {
			if receiver != orchStrand {
				t.Errorf("the module mailed %s; want %s", receiver, orchStrand)
			}
			mailed = append(mailed, line)
			return nil
		},
		Orch:        func() (string, bool) { return orchStrand, true },
		Level:       func() stopclass.Reading { return stopclass.Reading{Level: worktreeLevel, Read: true} },
		Verb:        verbs.run,
		StencilsDir: stencilsDir,
		Paths:       autonomyengine.PathsAt(filepath.Join(root, "worktree")),
	})
	now := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	tickAt := func(at time.Time) {
		t.Helper()
		now = at
		if _, err := module.Tick(context.Background(), autonomyengine.TickInput{Now: now}); err != nil {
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
	writeDraft := func(slug string, touches ...string) {
		t.Helper()
		fields := map[string]any{
			"slug": slug, "title": slug, "kind": "task", "labels": []string{"bug"}, "status": boardengine.StatusDraft,
			"revised": now.Format(time.RFC3339), "touches": touches,
		}
		if _, err := board.UpsertTask(fields); err != nil {
			t.Fatalf("UpsertTask(%s) = %v; want nil", slug, err)
		}
	}
	window := autonomyengine.OfferQuietWindow

	// The module does not run while the dobby's worktree reads off, and reads no plan.
	start := now
	tickAt(start.Add(-window))
	if verbs.plans != 0 {
		t.Fatalf("the module read %d plans with auto off; want none", verbs.plans)
	}
	worktreeLevel = stopclass.LevelOn
	tickAt(start)
	// A second tick within the minute reads no plan.
	tickAt(start.Add(30 * time.Second))
	if verbs.plans != 1 {
		t.Errorf("the module read %d plans over two ticks within a minute; want 1", verbs.plans)
	}
	// A write on draft within the window starts its wait again, which holds blocked and lone back with it.
	setDeps("draft", []string{"typed"})
	tickAt(start.Add(4 * time.Minute))
	tickAt(start.Add(window))
	tickAt(start.Add(4*time.Minute + window))
	// The offers stand, so a later tick over an unchanged board offers nothing again.
	tickAt(now.Add(time.Minute))
	setDeps("draft", []string{})
	levels["second"] = stopclass.LevelOn
	levels["slow"] = stopclass.LevelOn
	// Every member of proj qualifies, yet proj waits until its own level reads on too.
	levels["proj"] = stopclass.LevelOff
	changed := now.Add(time.Minute)
	tickAt(changed)
	delete(levels, "proj")
	tickAt(changed.Add(time.Minute))
	// proj's wait starts a minute after draft's and slow's, so all three go out together a window after it.
	tickAt(changed.Add(window))
	tickAt(changed.Add(time.Minute + window))
	// An unchanged draft that stops qualifying for a tick is not offered again when it returns.
	levels["lone"] = stopclass.LevelOff
	tickAt(now.Add(time.Minute))
	delete(levels, "lone")
	tickAt(now.Add(time.Minute))
	tickAt(now.Add(window))
	// Drafts written minutes apart go out in one offer once the later has stood the window.
	staggered := now.Add(time.Minute)
	writeDraft("early", "internal/board", "docs/a.md")
	tickAt(staggered)
	// late shares a file with early, and last only the directory early lists.
	writeDraft("late", "docs/a.md")
	writeDraft("last", "internal/board/x.go")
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
	// The orch releases gone, which the plan still offered, between the plan's read and the module's read of the draft.
	released := now.Add(time.Minute)
	writeDraft("gone")
	tickAt(released)
	verbs.onPlan = func() {
		verbs.onPlan = nil
		if err := board.SetStatus("gone", nil); err != nil {
			t.Errorf("SetStatus(gone, released) = %v; want nil", err)
		}
	}
	tickAt(released.Add(window))
	// Triage's draft goes out on the tick after its settle, while handmade, written beside it, waits for the window.
	settled := now.Add(10 * time.Second)
	now = settled
	writeDraft("triaged")
	writeDraft("handmade")
	offeredAtSettle, err := module.TriageSettled(t.Context(), []string{"triaged"}, settled)
	if err != nil || !slices.Equal(offeredAtSettle, []string{"triaged"}) {
		t.Fatalf("TriageSettled(triaged) = %v, %v; want [triaged] offered and nil", offeredAtSettle, err)
	}
	tickAt(settled)
	// A change after the settle is another session's, so triaged then waits for the window too.
	now = settled.Add(time.Minute)
	setDeps("triaged", []string{"typed"})
	tickAt(now)
	tickAt(settled.Add(window))
	tickAt(settled.Add(time.Minute + window))

	for _, slug := range []string{"draft", "parked", "first", "second", "blocked", "lone", "slow"} {
		if status, _ := statusOf(t, board, slug); status != boardengine.StatusDraft {
			t.Errorf("%s = status %q; want it still draft, since only the orch releases a draft", slug, status)
		}
	}
	if _, deps := statusOf(t, board, "blocked"); len(deps) != 0 {
		t.Errorf("blocked depends_on = %v; want it unchanged, since the module writes no depends_on", deps)
	}

	var offers [][]string
	var forwards []string
	for _, line := range mailed {
		rest, isOffer := strings.CutPrefix(line, "[autonomy] draft-offer")
		if !isOffer {
			t.Errorf("the module mailed %q; want only draft offers", line)
			continue
		}
		raw, err := os.ReadFile(rest[strings.Index(rest, ": ")+len(": "):])
		if err != nil {
			t.Fatalf("os.ReadFile(the forward of %q) = _, %v; want nil error", line, err)
		}
		forwards = append(forwards, string(raw))
		offers = append(offers, offeredIn(string(raw)))
	}
	// keen has stood a window by gone's due tick, so it goes out then, alone.
	want := [][]string{
		{"draft", "blocked", "lone", "game"}, {"draft", "proj", "slow"}, {"early", "late", "last"}, {"calm"}, {"keen"},
		{"triaged"}, {"triaged", "handmade"},
	}
	if !slices.EqualFunc(offers, want, slices.Equal) {
		t.Fatalf("draft offers to the orch name %v; want %v", offers, want)
	}
	if !strings.HasPrefix(mailed[0], "[autonomy] draft-offer: ") || !strings.HasPrefix(mailed[3], "[autonomy] draft-offer calm: ") {
		t.Errorf("the first and last offer lines read %q, %q; want an offer of several naming no slug and an offer of one naming it",
			mailed[0], mailed[3])
	}
	for i, forward := range forwards {
		if !strings.HasPrefix(forward, "kind: draft-offer; verdict: orch\n") {
			t.Errorf("offer %d reads:\n%s\nwant the orch verdict", i, forward)
		}
	}
	if blocked := forwards[0]; strings.Contains(blocked, "blocked overlaps") {
		t.Errorf("the offer of blocked reads:\n%s\nwant it offered with no overlap wait, since blocker already waits on it", blocked)
	}
	if draft := forwards[0]; !strings.Contains(draft,
		"draft task draft can be released; draft depends on typed; draft overlaps running, which run or stand released; "+
			"draft is to be waited on by the overlapping enhancements polish") {
		t.Errorf("the first offer of draft reads:\n%s\nwant its depends_on, running named as an overlap wait and polish as waiting on it", draft)
	}
	for _, wait := range []string{
		"late is to wait on the drafts of this offer early\n",
		"last is to wait on the drafts of this offer early (by a directory alone)",
	} {
		if !strings.Contains(forwards[2], wait) {
			t.Errorf("the offer of early, late and last reads:\n%s\nwant it to hold %q", forwards[2], wait)
		}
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
