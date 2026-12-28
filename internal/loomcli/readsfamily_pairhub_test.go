// readsfamily_pairhub_test.go holds the reads family's test over the pair hub.
// It also holds the raddle board context step and the board helper its steps share.

package loomcli

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pattern"
	"github.com/Knatte18/loomyard/internal/raddleparser"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestReadsFamily_OverAPairHub drives the reads that need a hub of several pairs.
// The pair peer is a peer for the peers verb and the dependency for the Ahead-Check closures,
// and the runs reader reads it first as its pair with no status file and then as a paused run.
// That reader reads no-origin as its pair with no origin record.
// The steps that read the board seed it with one commit, since they assert nothing of the board's own writes.
// The re-align recording follows the runs reader, since its seed makes the template pair a run of another recipe.
// The landing deps' in-flight runs reader and the raddle board context replace the board's entries.
// A hub with no readable prime ends the steps, with a fixture of its own.
// The steps read and write one copy of the hub in order, so none runs in parallel.
func TestReadsFamily_OverAPairHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := copyHubTemplate(t, pairHubRegistration)
	for _, slug := range []string{"peer", "no-origin"} {
		hubforge.AddPair(t, h, slug)
	}

	t.Run("LandingDepsSeams", func(t *testing.T) { readsLandingSeamsStep(t, h) })
	t.Run("PeersVerb", func(t *testing.T) { readsPeersStep(t, h) })
	t.Run("AheadCheckDeps", func(t *testing.T) { readsAheadCheckStep(t, h) })
	t.Run("GatherRuns", func(t *testing.T) { readsGatherRunsStep(t, h) })
	t.Run("RecordAheadAlignEntries", func(t *testing.T) { readsAheadAlignStep(t, h) })
	t.Run("RaddleBoardContext", func(t *testing.T) { readsRaddleContextStep(t, h) })
	t.Run("RemoveFollowUpIsEmptyWhenThePrimeIsUnreadable", func(t *testing.T) {
		l := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "task", AnchorRel: "."}
		deps := seamDeps(l, shedrun.RecipeTapestry, "task", "main")

		if got := deps.RemoveFollowUp(); got != "" {
			t.Errorf("RemoveFollowUp() = %q over a hub with no readable prime; want empty", got)
		}
	})
}

// readsSeedBoard replaces the board file of h's hub with the entries and commits it in one commit.
func readsSeedBoard(t *testing.T, h *hubforge.Hub, entries ...string) {
	t.Helper()
	gitkit.CommitFile(t, h.BoardDir(), boardengine.BoardFileRel(), boardkit.BoardFile(entries...), "test: seed the board")
}

// readsBoard returns the board of h's hub.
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
// Over the built context it checks proposals that a filing would refuse or misplace.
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
		`{"id":4,"slug":"old-part","title":"Old part","kind":"task","labels":["bug"],"status":"draft"},` +
		`{"id":5,"slug":"alone","title":"Alone","kind":"task","labels":["bug"],"isolated":true}]}`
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

	check := raddleCheckFor(location)
	got, err := check.Board(true)
	if err != nil {
		t.Fatalf("Board() error = %v; want nil", err)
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
	withoutPattern, err := check.Board(true)
	if err != nil {
		t.Fatalf("Board() without PATTERN.md error = %v; want nil", err)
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
	if want := map[string]bool{sketch: true, "open-other": true, "done-one": false, "old-part": true, "alone": true}; !equalOpenness(open, want) {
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
		{"docs", true},
	} {
		if err := got.ValidateSlug(tt.slug); (err != nil) != tt.wantRefused {
			t.Errorf("ValidateSlug(%q) = %v; want refused %v", tt.slug, err, tt.wantRefused)
		}
	}

	for _, tt := range []struct {
		name   string
		mutate func(p *raddleparser.Proposal)
		want   []string
	}{
		{"valid proposal", func(*raddleparser.Proposal) {}, nil},
		{"misspelled sketch", func(p *raddleparser.Proposal) { p.Sketch = "misspelled" }, []string{"sketch-mismatch"}},
		{"sketch outside the store", func(p *raddleparser.Proposal) { p.Sketch = "../" + sketch }, []string{"sketch-mismatch"}},
		{"user part", func(p *raddleparser.Proposal) { p.Parts[0].Type = boardengine.UserType }, []string{"type-invalid"}},
		{"dossier part", func(p *raddleparser.Proposal) { p.Parts[0].Type = boardengine.DossierType }, []string{"type-invalid"}},
		{"chore part", func(p *raddleparser.Proposal) { p.Parts[0].Type = boardengine.ChoreType }, []string{"type-invalid"}},
		{"part waiting on an isolated entry", func(p *raddleparser.Proposal) { p.Parts[0].DependsOn = []string{"alone"} }, []string{"depends-isolated"}},
	} {
		proposal, err := raddleparser.Parse(raddleTestProposal(t, "one arras part"))
		if err != nil {
			t.Fatalf("Parse() error = %v; want nil", err)
		}
		proposal.Sketch = sketch
		tt.mutate(&proposal)

		var checks []string
		for _, finding := range raddleparser.Check(proposal, []byte(raddleTestRecord), got) {
			checks = append(checks, finding.Check)
		}
		if !slices.Equal(checks, tt.want) {
			t.Errorf("Check() of a %s = %v; want %v", tt.name, checks, tt.want)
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
