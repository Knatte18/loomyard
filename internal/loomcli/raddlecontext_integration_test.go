// raddlecontext_integration_test.go builds the raddle board context over a hub forged by hubforge.
// The package's testmain_test.go arms the hermetic git test environment for the whole binary,
// so this file adds no TestMain.

package loomcli

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pattern"
	"github.com/Knatte18/loomyard/internal/raddleparser"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRaddleBoardContext(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	hub := hubforge.CopyHub(t, pairHubShape)
	const sketch = hubforge.TemplatePairSlug
	// "docs" is no structural reservation, so only the hub's configured junction names refuse it.
	hubforge.SeedFabricConfig(t, hub, "pathspec: docs\n")

	// A board write cannot file an entry with a label the config lacks,
	// so the entries are written to the board file directly.
	board := `{"version":1,"entries":[` +
		`{"id":1,"slug":"` + sketch + `","title":"Sketch","kind":"task","recipe":"raddle","labels":["sketch","mod-a"],"revised":"2026-11-01T09:00:00Z"},` +
		`{"id":2,"slug":"open-other","title":"Open","kind":"task","labels":["bug"],"revised":"2026-11-01T10:00:00Z"},` +
		`{"id":3,"slug":"done-one","title":"Done","kind":"task","labels":["bug"],"status":"done"},` +
		`{"id":4,"slug":"old-part","title":"Old part","kind":"task","labels":["bug"]},` +
		`{"id":5,"slug":"peer","title":"Peer","kind":"task","labels":["bug"],"status":"running · Plan-Write"}]}`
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
	proposal := `{"parts":[{"slug":"old-part","packages":[{"path":"internal/x","size":1}]}]}`
	if err := os.WriteFile(filepath.Join(storeDir, "proposal.yaml"), []byte(proposal), 0o644); err != nil {
		t.Fatalf("write proposal.yaml: %v", err)
	}
	hubforge.AddPair(t, hub, "peer")
	gitkit.CommitFile(t, hub.PairCodeWorktree("peer"), "internal/p/x.go", "package p\n", "peer change")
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
	if want := map[string]bool{sketch: true, "open-other": true, "done-one": false, "old-part": true, "peer": true}; !equalOpenness(open, want) {
		t.Errorf("entries open = %v; want %v", open, want)
	}
	if len(got.InFlight) != 0 {
		t.Errorf("InFlight while filing = %v; want none", got.InFlight)
	}
	outsideFiling, err := raddleBoardContext(location, false)
	if err != nil {
		t.Fatalf("raddleBoardContext() outside filing error = %v; want nil", err)
	}
	if want := []raddleparser.InFlightRun{{Slug: "peer", Paths: []string{"internal/p/x.go"}}}; !reflect.DeepEqual(outsideFiling.InFlight, want) {
		t.Errorf("InFlight = %v; want %v", outsideFiling.InFlight, want)
	}
	for _, entry := range outsideFiling.Entries {
		if want := []string(nil); entry.Slug != "old-part" && !slices.Equal(entry.Packages, want) {
			t.Errorf("%s Packages = %v; want none", entry.Slug, entry.Packages)
		}
		if want := []string{"internal/x"}; entry.Slug == "old-part" && !slices.Equal(entry.Packages, want) {
			t.Errorf("old-part Packages = %v; want %v", entry.Packages, want)
		}
	}
	for _, entry := range got.Entries {
		if entry.Slug == "open-other" && entry.Revised != "2026-11-01T10:00:00Z" {
			t.Errorf("open-other revised = %q; want its RFC 3339 stamp", entry.Revised)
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

// forgeRaddleRun forges a hub with a pair worktree for the slug hubforge.TemplatePairSlug.
// It writes board as the hub's board.json.
// It returns the pair's location.
func forgeRaddleRun(t *testing.T, board string) *lymcwd.Location {
	t.Helper()
	const slug = hubforge.TemplatePairSlug
	hub := hubforge.CopyHub(t, pairHubShape)
	if err := os.WriteFile(filepath.Join(hub.BoardDir(), "board.json"), []byte(board), 0o644); err != nil {
		t.Fatalf("write board.json: %v", err)
	}
	location, err := lymcwd.ResolveWorktree(hub.PairCodeWorktree(slug))
	if err != nil {
		t.Fatalf("ResolveWorktree() error = %v; want nil", err)
	}
	return location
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
