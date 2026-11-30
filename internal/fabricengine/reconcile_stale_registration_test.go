// reconcile_stale_registration_test.go covers Reconcile repairing a weft worktree deleted by hand.
// The deletion is a plain rm rather than `git worktree remove`.
// That drift leaves a stale git worktree registration that still claims the weft branch,
// and `git worktree add` refuses with "missing but already registered worktree" while it stands.
// Reconcile prunes stale registrations before it adopts a worktree, so the drift is repaired.
//
// The file also holds standalone regression guards for Prune, the cleanup sweep and Healthy.
// Prune reports each stale registration once.
// Cleanup treats a pair whose warp is on a detached HEAD as checked out.
// Healthy reports a real directory in the junction's place with its own wording.
//
// Package fabricengine_test; shares the single TestMain in testmain_test.go.

package fabricengine_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestReconcile_RecreatesHandDeletedWeftWorktree deletes a pair's weft worktree directory with plain os.RemoveAll.
// The stale registration stays behind.
// It asserts one Reconcile run recreates the worktree from the surviving branch with no per-pair error.
// It also asserts what the sweep read of the pair, the order of its repairs and the mutations it recorded.
func TestReconcile_RecreatesHandDeletedWeftWorktree(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const slug = "stale-reg-recreate"
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})

	l := h.Location
	topology := h.Topology
	hubforge.AddPairWith(t, h, slug, fabricengine.AddOptions{SkipPush: true})

	// Delete the weft worktree directory out from under git, as a stray rm would;
	// the registration and branch survive.
	weftPath := fabricengine.RecordsWorktreePath(l, slug)
	if err := os.RemoveAll(weftPath); err != nil {
		t.Fatalf("hand-delete weft worktree: %v", err)
	}

	snapshot, result, err := fabricengine.ReconcileSnapshotForTest(topology, l)
	if err != nil {
		t.Fatalf("Reconcile: %v", err)
	}

	if want := []fabriccore.Phase{fabriccore.PhasePreLock}; !slices.Equal(snapshot.Phases, want) {
		t.Errorf("phases = %v; want %v", snapshot.Phases, want)
	}
	i := slices.IndexFunc(snapshot.Sweep.Pairs, func(p fabriccore.ReconcilePairFacts) bool { return p.Slug == slug })
	if i < 0 {
		t.Fatalf("sweep read no pair for slug %q: %+v", slug, snapshot.Sweep.Pairs)
	}
	facts := snapshot.Sweep.Pairs[i]
	if facts.RecordsExists || facts.Branch != slug || !facts.BranchExists || !facts.JunctionsRead || facts.Healthy {
		t.Errorf("pair facts = %+v; want no records worktree, branch %q found and an unhealthy junction set", facts, slug)
	}
	var repairs []fabriccore.ActionKind
	for _, outcome := range snapshot.Outcomes[facts.FirstOutcome:] {
		switch outcome.Action.Kind {
		case fabriccore.ActionWeftBranchResolve, fabriccore.ActionWorktreeAdd, fabriccore.ActionJunctionWire:
			repairs = append(repairs, outcome.Action.Kind)
		}
	}
	wantRepairs := []fabriccore.ActionKind{fabriccore.ActionWeftBranchResolve, fabriccore.ActionWorktreeAdd, fabriccore.ActionJunctionWire}
	if !slices.Equal(repairs, wantRepairs) {
		t.Errorf("repairs = %v; want %v", repairs, wantRepairs)
	}
	wantMutations := []string{"dir_created stale-reg-recreate-weft/.lym/scratch"}
	if got := mutationLines(result.Mutations); !slices.Equal(got, wantMutations) {
		t.Errorf("mutations = %q; want %q", got, wantMutations)
	}

	// Result paths are emitted forward-slashed, so normalize the expectation the same way.
	var found bool
	for _, pair := range result.Pairs {
		if pair.RecordsWorktree != filepath.ToSlash(weftPath) {
			continue
		}
		found = true
		if pair.Action != fabriclayout.ReconcileActionWeftRecreated {
			t.Errorf("Action = %q; want %q", pair.Action, fabriclayout.ReconcileActionWeftRecreated)
		}
		if pair.Error != "" {
			t.Errorf("Error = %q; want empty (stale registration must be pruned before adopt)", pair.Error)
		}
	}
	if !found {
		t.Fatalf("Reconcile result has no pair for slug %q: %+v", slug, result.Pairs)
	}

	if info, err := os.Stat(weftPath); err != nil || !info.IsDir() {
		t.Fatalf("weft worktree not recreated at %s: %v", weftPath, err)
	}
	if got, want := gitkit.CurrentBranch(t, weftPath), fabriclayout.RecordsBranchName(slug); got != want {
		t.Errorf("recreated weft worktree branch = %q; want %q", got, want)
	}
}

// TestReconcile_MissingWeftRepoIsDiagnosedByName destroys the weft prime:
// the checkout that holds the weft repo's gitdir.
// It asserts reconcile reports the missing weft repo by name with a remedy.
// Raw chdir errors from each corrective branch are not reported instead.
func TestReconcile_MissingWeftRepoIsDiagnosedByName(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	l := h.Location

	root, target := scratchPaths(l, l.WorktreeName)
	removeRootLink(t, root)
	if err := os.RemoveAll(h.PrimeRecords()); err != nil {
		t.Fatalf("remove weft prime: %v", err)
	}
	removeTarget(t, target)

	topology := h.Topology
	result, err := topology.Reconcile(l)
	if err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	if len(result.Pairs) == 0 {
		t.Fatal("Reconcile() returned no pairs; want the prime pair reported")
	}
	pr := result.Pairs[0]
	if !strings.Contains(pr.Error, "weft repo missing at") {
		t.Errorf("Reconcile() pair error = %q; want it to diagnose the missing weft repo by name", pr.Error)
	}
	if !strings.Contains(pr.Error, "re-clone") {
		t.Errorf("Reconcile() pair error = %q; want it to name a remedy", pr.Error)
	}
	if pr.Action != fabriclayout.ReconcileActionUnmanagedReported {
		t.Errorf("Reconcile() pair action = %q; want %q (report, never a corrective attempt against a missing repo)", pr.Action, fabriclayout.ReconcileActionUnmanagedReported)
	}
	if got := describeEntry(t, root); got != "absent" {
		t.Errorf("root .scratch = %q; want no link for a pair whose weft is missing", got)
	}
	if got := describeEntry(t, target); got != "absent" {
		t.Errorf("scratch target = %q; want none created for a pair whose weft is missing", got)
	}
}

// seedRepoWideFabricConfig materializes the repo-wide fabric.yaml at fabriclayout.BoltDir(hub).
// That is the Bolt checkout's _lym/config/fabric.yaml.
// A real hub built by hubforge.NewHub materializes the Bolt checkout via CloneAndWire but not this file,
// so this creates the file and its _lym/config/ first.
// The Bolt checkout is not a git repository, so the file is written directly, with no git add or commit.
// Shared by every fabricengine_test fixture that exercises the repo-wide config reads.
func seedRepoWideFabricConfig(t testing.TB, hub string) {
	t.Helper()

	boardDir := fabriclayout.BoardDir(hub)
	if err := os.MkdirAll(configengine.ConfigDir(boardDir), 0o755); err != nil {
		t.Fatalf("mkdir repo-wide config dir: %v", err)
	}
	configPath := configengine.ConfigFile(boardDir, "fabric")
	if err := os.WriteFile(configPath, []byte(fabricengine.ConfigTemplate()), 0o644); err != nil {
		t.Fatalf("write repo-wide fabric config: %v", err)
	}
}

// findPruneEntryByWeftPath returns the fabriclayout.PruneEntry matching
// weftPath, failing the test if none is found.
func findPruneEntryByWeftPath(t *testing.T, entries []fabriclayout.PruneEntry, weftPath string) *fabriclayout.PruneEntry {
	t.Helper()
	for i := range entries {
		if filepath.Clean(entries[i].RecordsWorktree) == filepath.Clean(weftPath) {
			return &entries[i]
		}
	}
	t.Fatalf("Prune: no entry for weft path %s", weftPath)
	return nil
}

// countPruneEntriesForWeft counts how many prune entries reference weftPath.
func countPruneEntriesForWeft(entries []fabriclayout.PruneEntry, weftPath string) int {
	n := 0
	for i := range entries {
		if filepath.Clean(entries[i].RecordsWorktree) == filepath.Clean(weftPath) {
			n++
		}
	}
	return n
}

// findCleanupEntry returns the fabriclayout.CleanupBranchEntry for branch,
// failing the test if none is found.
func findCleanupEntry(t *testing.T, entries []fabriclayout.CleanupBranchEntry, branch string) *fabriclayout.CleanupBranchEntry {
	t.Helper()
	for i := range entries {
		if entries[i].Branch == branch {
			return &entries[i]
		}
	}
	t.Fatalf("Cleanup: no entry for branch %q; entries=%+v", branch, entries)
	return nil
}

// TestPrune_StaleRegistrationReportedOnce covers a warp worktree deleted by a bare removal.
// That leaves its git worktree registration stale, unlike `git worktree remove`.
// Pass 1 (missing registered warp) and Pass 2 (weft with no warp sibling) both see the same orphaned weft.
// Prune must report it exactly once so dry-run and --apply agree;
// it must not claim Removed=true when there is no weft directory to delete.
func TestPrune_StaleRegistrationReportedOnce(t *testing.T) {
	tiergate.Require(t, 1)
	t.Run("DoubleCountAvoided", func(t *testing.T) {
		t.Parallel()

		const slug = "prune-stale-reg-f2"
		h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
		l := h.Location
		topology := h.Topology
		hubforge.AddPairWith(t, h, slug, fabricengine.AddOptions{SkipPush: true})
		warpPath := fabricengine.WorktreePath(l, slug)
		weftPath := fabricengine.RecordsWorktreePath(l, slug)

		// Bare removal of the warp directory leaves the git worktree
		// registration stale (unlike `git worktree remove`), so both prune
		// passes see the orphan.
		if err := os.RemoveAll(warpPath); err != nil {
			t.Fatalf("bare-remove warp worktree: %v", err)
		}

		dry, err := topology.Prune(l, false, false)
		if err != nil {
			t.Fatalf("Prune(dry-run): %v", err)
		}
		if got := countPruneEntriesForWeft(dry.Entries, weftPath); got != 1 {
			t.Errorf("dry-run reported weft %s %d times; want exactly 1", weftPath, got)
		}

		apply, err := topology.Prune(l, true, false)
		if err != nil {
			t.Fatalf("Prune(apply): %v", err)
		}
		if got := countPruneEntriesForWeft(apply.Entries, weftPath); got != 1 {
			t.Errorf("apply reported weft %s %d times; want exactly 1", weftPath, got)
		}
		if len(dry.Entries) != len(apply.Entries) {
			t.Errorf("dry-run entry count %d != apply entry count %d; want agreement", len(dry.Entries), len(apply.Entries))
		}
		if _, err := os.Stat(weftPath); !os.IsNotExist(err) {
			t.Errorf("weft dir %s still exists after apply Prune", weftPath)
		}
	})

	t.Run("RemovedFalseWhenNoWeftDir", func(t *testing.T) {
		t.Parallel()

		const slug = "prune-stale-reg-f3"
		h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
		l := h.Location
		topology := h.Topology
		hubforge.AddPairWith(t, h, slug, fabricengine.AddOptions{SkipPush: true})
		warpPath := fabricengine.WorktreePath(l, slug)
		weftPath := fabricengine.RecordsWorktreePath(l, slug)

		// Bare-remove BOTH sides, leaving both registrations stale.
		// With the weft directory gone, Pass 1's removeStalePair has nothing to delete.
		if err := os.RemoveAll(warpPath); err != nil {
			t.Fatalf("bare-remove warp worktree: %v", err)
		}
		if err := os.RemoveAll(weftPath); err != nil {
			t.Fatalf("bare-remove weft worktree: %v", err)
		}

		apply, err := topology.Prune(l, true, false)
		if err != nil {
			t.Fatalf("Prune(apply): %v", err)
		}
		entry := findPruneEntryByWeftPath(t, apply.Entries, weftPath)
		if entry.Removed {
			t.Errorf("Removed = true for a weft worktree that no longer existed; want false")
		}
		if entry.Error != "" {
			t.Errorf("unexpected error for missing weft dir: %q", entry.Error)
		}
	})
}

// TestCleanup_DetachedWarpHeadProtectsCheckedOutWeftBranch covers a live pair with a detached warp HEAD.
// Branch-space liveness cannot see such a pair.
// The checked-out protection must report the weft branch Protected in every mode.
func TestCleanup_DetachedWarpHeadProtectsCheckedOutWeftBranch(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const slug = "cleanup-detached-r5"
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	l := h.Location
	topology := h.Topology
	hubforge.AddPairWith(t, h, slug, fabricengine.AddOptions{SkipPush: true})

	// Detach the warp worktree's HEAD so branch-space liveness cannot see the pair is live.
	// Only the checked-out protection stands between Cleanup and the pair's weft branch.
	warpPath := fabricengine.WorktreePath(l, slug)
	gitkit.MustRun(t, warpPath, "git", "checkout", "--detach")

	weftBranch := fabriclayout.RecordsBranchName(slug)

	// Dry-run must already report the branch protected, so dry-run and apply
	// agree about its fate.
	dry, err := topology.Cleanup(l, false, false, false)
	if err != nil {
		t.Fatalf("Cleanup(dry-run): %v", err)
	}
	dryEntry := findCleanupEntry(t, dry.Entries, weftBranch)
	if !dryEntry.Protected {
		t.Errorf("dry-run Protected = false for checked-out weft branch %q; want true", weftBranch)
	}

	forced, err := topology.Cleanup(l, true, true, false)
	if err != nil {
		t.Fatalf("Cleanup(apply, force): %v", err)
	}
	forcedEntry := findCleanupEntry(t, forced.Entries, weftBranch)
	if !forcedEntry.Protected || forcedEntry.Deleted {
		t.Errorf("apply+force entry: Protected=%v Deleted=%v; want Protected=true Deleted=false", forcedEntry.Protected, forcedEntry.Deleted)
	}
	if forcedEntry.Error != "" {
		t.Errorf("apply+force entry Error = %q; want empty (no doomed delete attempt)", forcedEntry.Error)
	}
	if !gitkit.BranchExists(t, mustRecordsRepoRoot(t, l), weftBranch) {
		t.Errorf("checked-out weft branch %q deleted; want intact", weftBranch)
	}
}

// TestHealthy_RealDirNotAJunction checks the reason reported when a real directory sits where the _lym junction belongs.
// The reason is "warp _lym is not a junction", not "junction missing".
//
//testtiming:keep a real directory where the _lym junction belongs reporting "warp _lym is not a junction"; coverage of its blocks by other tests does not show an assertion of this
func TestHealthy_RealDirNotAJunction(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const slug = "pairinsync-realdir"
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	l := h.Location
	hubforge.AddPairWith(t, h, slug, fabricengine.AddOptions{SkipPush: true})
	if err := fabricengine.WireJunctions(l, slug, []string{"_lym", "_extra"}); err != nil {
		t.Fatalf("WireJunctions: %v", err)
	}

	warpLayout, err := lymcwd.Resolve(fabricengine.WorktreePath(l, slug))
	if err != nil {
		t.Fatalf("lymcwd.Resolve(warp): %v", err)
	}

	// Replace the junction with a real directory:
	// the drift a hand-created _lym or a migration from a repo that predates weft leaves behind.
	warpLink := fabricengine.WarpLymLinkHere(warpLayout)
	if err := os.Remove(warpLink); err != nil {
		t.Fatalf("remove warp junction: %v", err)
	}
	if err := os.Mkdir(warpLink, 0o755); err != nil {
		t.Fatalf("mkdir real dir in junction's place: %v", err)
	}

	ok, reason, err := fabricengine.Healthy(warpLayout)
	if err != nil {
		t.Fatalf("fabricengine.Healthy: %v", err)
	}
	if ok {
		t.Errorf("Healthy = true with a real _lym directory; want false")
	}
	if reason.Cause != fabriclayout.CauseNotAJunction || reason.Detail != "_lym is not a junction" {
		t.Errorf("Healthy reason = %+v; want {Cause: %q, Detail: %q}", reason, fabriclayout.CauseNotAJunction, "_lym is not a junction")
	}
}
