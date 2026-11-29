// prune_dirty_integration_test.go pins Prune's dirty-weft and ownership gates.
// Prune removes a stale pair's weft worktree with `git worktree remove --force`.
// That discards uncommitted tracked changes without a trace, so the gate refuses the worktree unless --force is given.
// A hub directory fabric does not own is never removed, --force included.
//
// Package fabricengine_test; shares the single TestMain in testmain_test.go.

package fabricengine_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestPrune_ProtectsDirtyWeftWorktreeUntilForced builds a stale pair.
// Its weft worktree holds an uncommitted tracked change.
// It asserts the dry run and the apply run both protect it, the content survives --apply, and --force removes it.
// The hub also holds two directories fabric does not own: one named like a records worktree,
// and a plain one at another pair's task worktree path.
// Every run reports both Unowned, and neither is removed, --force included.
//
//testtiming:keep uncommitted tracked weft work surviving prune --apply until --force, and a user's directories surviving every mode; coverage of its blocks by other tests does not show an assertion of this
func TestPrune_ProtectsDirtyWeftWorktreeUntilForced(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const slug = "prune-dirty"
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	l := h.Location
	topology := h.Topology

	hubforge.AddPairWith(t, h, slug, fabricengine.AddOptions{SkipPush: true})

	weftPath := fabricengine.RecordsWorktreePath(l, slug)
	tracked := filepath.Join(weftPath, "tracked.md")
	gitkit.CommitFile(t, weftPath, "tracked.md", "committed\n", "seed tracked file")

	// The uncommitted work a forced removal would discard.
	const sentinel = "PRUNE-SENTINEL"
	if err := os.WriteFile(tracked, []byte("committed\n"+sentinel+"\n"), 0o644); err != nil {
		t.Fatalf("dirty %s: %v", tracked, err)
	}

	// Make the pair stale: the warp worktree directory disappears, the registration stays.
	if err := os.RemoveAll(fabricengine.WorktreePath(l, slug)); err != nil {
		t.Fatalf("hand-delete warp worktree: %v", err)
	}

	const straySlug = "prune-stray"
	// Each maps the records path of a prune entry to the user's file the directory it reports holds.
	unowned := map[string]string{
		filepath.Join(l.HubPath, "notes-weft"):         filepath.Join(l.HubPath, "notes-weft", "precious.md"),
		fabricengine.RecordsWorktreePath(l, straySlug): filepath.Join(fabricengine.WorktreePath(l, straySlug), "precious.md"),
	}
	for _, file := range unowned {
		writeFile(t, file, "user notes\n")
	}
	requireUnowned := func(mode string, entries []fabriclayout.PruneEntry) {
		t.Helper()
		for recordsPath, file := range unowned {
			if entry := findPruneEntryByWeftPath(t, entries, recordsPath); !entry.Unowned || entry.Removed {
				t.Errorf("%s: entry = %+v; want it Unowned and not removed", mode, *entry)
			}
			if _, statErr := os.Stat(file); statErr != nil {
				t.Errorf("%s: prune destroyed a file it does not own: %v", mode, statErr)
			}
		}
	}

	snapshot, err := fabricengine.PruneSnapshotForTest(topology, l, true, false)
	if err != nil {
		t.Fatalf("PruneSnapshotForTest() error = %v", err)
	}
	if want := []fabriccore.Phase{fabriccore.PhasePreLock}; !slices.Equal(snapshot.Phases, want) {
		t.Errorf("phases = %v; want %v", snapshot.Phases, want)
	}
	if got, want := snapshot.Prune.PairSlugs[straySlug], fabricengine.RecordsWorktreePath(l, straySlug); got != want {
		t.Errorf("PairSlugs[%s] = %q; want %q", straySlug, got, want)
	}
	warpPath := fabricengine.WorktreePath(l, slug)
	if !slices.Contains(snapshot.Prune.Worktrees, fabriccore.PruneWorktree{Path: warpPath, Missing: true}) {
		t.Errorf("read worktrees = %+v; want %s listed as missing", snapshot.Prune.Worktrees, warpPath)
	}
	recordsRoot, err := fabricengine.RecordsRepoRoot(l)
	if err != nil {
		t.Fatalf("RecordsRepoRoot() error = %v", err)
	}
	wantCandidate := fabriccore.PruneCandidate{RecordsPath: weftPath, Exists: true, RecordsRoot: recordsRoot, Registered: true, Dirty: true}
	if got := snapshot.Prune.Candidates[slug]; got != wantCandidate {
		t.Errorf("read candidate = %+v; want %+v", got, wantCandidate)
	}

	dry, err := topology.Prune(l, false, false)
	if err != nil {
		t.Fatalf("Prune(dry) error = %v", err)
	}
	dryEntry := findPruneEntryByWeftPath(t, dry.Entries, weftPath)
	if !dryEntry.Protected {
		t.Errorf("dry run Protected = false for a dirty weft worktree; want true")
	}
	requireUnowned("dry run", dry.Entries)

	applied, err := topology.Prune(l, true, false)
	if err != nil {
		t.Fatalf("Prune(apply) error = %v", err)
	}
	appliedEntry := findPruneEntryByWeftPath(t, applied.Entries, weftPath)
	if !appliedEntry.Protected {
		t.Errorf("apply Protected = false; want the dry-run verdict to match")
	}
	if appliedEntry.Removed {
		t.Errorf("apply Removed = true for a protected entry; want false")
	}
	if !strings.Contains(appliedEntry.Error, "--force") {
		t.Errorf("apply Error = %q; want it to name --force as the way through", appliedEntry.Error)
	}
	requireUnowned("apply", applied.Entries)
	notesEntry := findPruneEntryByWeftPath(t, applied.Entries, filepath.Join(l.HubPath, "notes-weft"))
	if !strings.Contains(notesEntry.Error, "not a linked worktree") {
		t.Errorf("unowned Error = %q; want it to say the path is not a linked worktree of the weft repo", notesEntry.Error)
	}

	content, readErr := os.ReadFile(tracked)
	if readErr != nil {
		t.Fatalf("uncommitted weft work destroyed by prune --apply: %v", readErr)
	}
	if !strings.Contains(string(content), sentinel) {
		t.Fatalf("uncommitted weft work lost: %q no longer contains %q", content, sentinel)
	}

	forced, err := topology.Prune(l, true, true)
	if err != nil {
		t.Fatalf("Prune(apply, force) error = %v", err)
	}
	forcedEntry := findPruneEntryByWeftPath(t, forced.Entries, weftPath)
	if !forcedEntry.Removed {
		t.Errorf("apply+force Removed = false; want the dirty weft worktree removed on an explicit --force")
	}
	requireUnowned("apply+force", forced.Entries)
	if _, statErr := os.Stat(weftPath); !os.IsNotExist(statErr) {
		t.Errorf("stat %s error = %v; want the weft worktree gone", weftPath, statErr)
	}
	wantMutations := []string{
		string(fabriclayout.KindWorktreeRemoved) + " " + slug + "-weft",
		string(fabriclayout.KindWorktreeRemoved) + " " + slug,
	}
	if got := mutationLines(forced.Mutations); !slices.Equal(got, wantMutations) {
		t.Errorf("mutations = %q; want %q", got, wantMutations)
	}
}
