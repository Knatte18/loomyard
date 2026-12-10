// readsfamily_pairhub_test.go holds the decision, peer and project reads family's test over a hub of pairs.
// It also holds the raddle board context step, the registration of that hub and the board helper its steps share.

package loomcli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pattern"
	"github.com/Knatte18/loomyard/internal/raddleparser"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// readsPairHubRegistration is the template of a hub holding the template pair and six more pairs.
// The pairs are the peers, the dependency and the in-flight runs the steps of the family test read.
// No board entry, commit or record exists beyond the pairs' own.
var readsPairHubRegistration = &hubforge.Registration{
	Key:  "loomcli-reads-pair-hub",
	Base: pairHubShape,
	Build: func(tb testing.TB, h *hubforge.Hub) {
		for _, slug := range []string{"peer", "no-origin", "dependency", "paused", "nostatus", "noorigin"} {
			hubforge.AddPair(tb, h, slug)
		}
	},
}

// TestReadsFamily_OverAPairHub drives the reads that need a hub of several pairs, in order, over one copy of the hub.
// The landing seams of a pair, the peers verb's closures and the Ahead-Check closures run in turn.
// Each reads and writes the hub.
// The re-align recording runs over a hub of its own, since it commits through the decision verb.
// The in-flight runs reader and the raddle board context come last, since both replace the board's entries.
// A hub with no readable prime ends the steps, with a fixture of its own.
// The steps share the hub in order, so none runs in parallel.
func TestReadsFamily_OverAPairHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyRegistered(t, readsPairHubRegistration)

	t.Run("LandingDepsSeams", func(t *testing.T) { readsLandingSeamsStep(t, h) })
	t.Run("PeersDeps", func(t *testing.T) { readsPeersStep(t, h) })
	t.Run("AheadCheckDeps", func(t *testing.T) { readsAheadCheckStep(t, h) })
	t.Run("RecordAheadAlignEntries", readsAheadAlignStep)
	t.Run("GatherRuns", func(t *testing.T) { readsGatherRunsStep(t, h) })
	t.Run("RaddleBoardContext", func(t *testing.T) { readsRaddleContextStep(t, h) })
	t.Run("RemoveFollowUpIsEmptyWhenThePrimeIsUnreadable", func(t *testing.T) {
		l := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "task", AnchorRel: "."}
		deps := seamDeps(l, shedrun.RecipeTapestry, "task", "main")

		if got := deps.RemoveFollowUp(); got != "" {
			t.Errorf("RemoveFollowUp() = %q over a hub with no readable prime; want empty", got)
		}
	})
}

// readsBoard returns the board of h's hub, opened over its board directory.
func readsBoard(t *testing.T, h *hubforge.Hub) *boardengine.Board {
	t.Helper()
	boardConfig, err := boardengine.LoadConfig(configengine.Dirs{Board: h.BoardDir()}, "board")
	if err != nil {
		t.Fatalf("load board config: %v", err)
	}
	boardConfig.Path = h.BoardDir()
	return boardengine.New(boardConfig)
}

// readsRaddleContextStep builds the raddle board context of the template pair's run over h.
// It pins the run's own entry, the live patterns, the module labels, and each entry's openness and stored paths.
// It also pins the stored sketches, the label vocabulary, the recipe profiles and the slugs a part may take.
// It replaces the hub's board entries and its board config.
func readsRaddleContextStep(t *testing.T, hub *hubforge.Hub) {
	const sketch = hubforge.TemplatePairSlug
	// "docs" is no structural reservation, so only the hub's configured junction names refuse it.
	hubforge.SeedFabricConfig(t, hub, "pathspec: docs\n")

	// A board write cannot file an entry with a label the config lacks,
	// so the entries are written to the board file directly.
	board := `{"version":1,"entries":[` +
		`{"id":1,"slug":"` + sketch + `","title":"Sketch","kind":"task","recipe":"raddle","labels":["sketch","mod-a"],"revised":"2026-11-01T09:00:00Z"},` +
		`{"id":2,"slug":"open-other","title":"Open","kind":"task","labels":["bug"],"revised":"2026-11-01T10:00:00Z"},` +
		`{"id":3,"slug":"done-one","title":"Done","kind":"task","labels":["bug"],"status":"done"},` +
		`{"id":4,"slug":"old-part","title":"Old part","kind":"task","labels":["bug"],"status":"draft"}]}`
	if err := os.WriteFile(filepath.Join(hub.BoardDir(), "board.json"), []byte(board), 0o644); err != nil {
		t.Fatalf("write board.json: %v", err)
	}
	if err := os.WriteFile(configengine.ConfigFile(hub.BoardDir(), "board"), []byte("labels:\n  mod-a: Module A\n"), 0o644); err != nil {
		t.Fatalf("write the board config: %v", err)
	}
	storeDir := filepath.Join(hub.BoardDir(), "raddle", "old-sketch")
	if err := os.MkdirAll(storeDir, 0o755); err != nil {
		t.Fatalf("create the store directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(storeDir, "store.json"), []byte(`{"hash":"h","filed":["old-part"]}`), 0o644); err != nil {
		t.Fatalf("write store.json: %v", err)
	}
	storedProposal := `{"sketch":"old-sketch","parts":[{"slug":"old-part","packages":[{"path":"internal/x","size":5},{"path":"docs","size":2}]}]}`
	if err := os.WriteFile(filepath.Join(storeDir, "proposal.yaml"), []byte(storedProposal), 0o644); err != nil {
		t.Fatalf("write the stored proposal: %v", err)
	}
	location, err := lymcwd.ResolveWorktree(hub.PairCodeWorktree(sketch))
	if err != nil {
		t.Fatalf("ResolveWorktree() error = %v; want nil", err)
	}
	if err := os.WriteFile(pattern.File(location.WorktreePath()), []byte("# PATTERN\n\n- `PATTERN-live` — A rule.\n"), 0o644); err != nil {
		t.Fatalf("write PATTERN.md: %v", err)
	}

	got, err := raddleBoardContext(location, true)
	if err != nil {
		t.Fatalf("raddleBoardContext() error = %v; want nil", err)
	}

	if got.Sketch != sketch || got.Entry != sketch || !got.Filing {
		t.Errorf("context = sketch %q, entry %q, filing %v; want the run's own entry and filing", got.Sketch, got.Entry, got.Filing)
	}
	if !got.LivePattern("PATTERN-live") || got.LivePattern("PATTERN-gone") {
		t.Errorf("LivePattern(PATTERN-live), LivePattern(PATTERN-gone) = %v, %v; want true, false", got.LivePattern("PATTERN-live"), got.LivePattern("PATTERN-gone"))
	}
	if err := os.Remove(pattern.File(location.WorktreePath())); err != nil {
		t.Fatalf("remove PATTERN.md: %v", err)
	}
	withoutPattern, err := raddleBoardContext(location, true)
	if err != nil {
		t.Fatalf("raddleBoardContext() without PATTERN.md error = %v; want nil", err)
	}
	if withoutPattern.LivePattern("PATTERN-live") {
		t.Error("LivePattern(PATTERN-live) = true without a PATTERN.md; want false")
	}

	if want := []string{"mod-a"}; !slices.Equal(got.ModuleLabels, want) {
		t.Errorf("ModuleLabels = %v; want %v, the Sketch's labels that are not type labels", got.ModuleLabels, want)
	}
	open := map[string]bool{}
	for _, entry := range got.Entries {
		open[entry.Slug] = entry.Open
	}
	if want := map[string]bool{sketch: true, "open-other": true, "done-one": false, "old-part": true}; !equalOpenness(open, want) {
		t.Errorf("entries open = %v; want %v", open, want)
	}
	for _, entry := range got.Entries {
		if entry.Slug == "open-other" && entry.Revised != "2026-11-01T10:00:00Z" {
			t.Errorf("open-other revised = %q; want its RFC 3339 stamp", entry.Revised)
		}
		wantPaths := map[string][]string{"old-part": {"internal/x", "docs"}}[entry.Slug]
		if !slices.Equal(entry.Paths, wantPaths) {
			t.Errorf("%s paths = %v; want %v, the packages its stored part lists", entry.Slug, entry.Paths, wantPaths)
		}
	}
	if want := []string{"old-sketch", "old-part"}; !slices.Equal(got.Store, want) {
		t.Errorf("Store = %v; want %v", got.Store, want)
	}
	for _, label := range []string{"bug", "sketch"} {
		if !slices.Contains(got.TypeLabels, label) {
			t.Errorf("TypeLabels = %v; want it to hold %q", got.TypeLabels, label)
		}
	}
	if want := []string{"mod-a"}; !slices.Equal(got.LabelVocabulary, want) {
		t.Errorf("LabelVocabulary = %v; want %v, the board config's module labels", got.LabelVocabulary, want)
	}
	for _, recipe := range []string{raddleparser.RecipeArras, raddleparser.RecipeDarn} {
		if len(got.Profiles[recipe]) == 0 {
			t.Errorf("Profiles[%s] = none; want the profiles that hold a block for it", recipe)
		}
	}
	for _, tt := range []struct {
		slug        string
		wantRefused bool
	}{
		{"part-a", false},
		{strings.Repeat("a", boardengine.MaxSlugLength), false},
		{strings.Repeat("a", boardengine.MaxSlugLength+1), true},
		{boardengine.RootSubject, true},
		{"part/a", true},
		{"docs", true},
	} {
		if err := got.ValidateSlug(tt.slug); (err != nil) != tt.wantRefused {
			t.Errorf("ValidateSlug(%q) = %v; want refused %v", tt.slug, err, tt.wantRefused)
		}
	}
}

// equalOpenness reports whether two slug-to-open maps hold the same pairs.
func equalOpenness(got, want map[string]bool) bool {
	if len(got) != len(want) {
		return false
	}
	for slug, open := range want {
		if value, held := got[slug]; !held || value != open {
			return false
		}
	}
	return true
}
