// merge_target_integration_test.go covers Merge's target-pair scenario matrix against a real hubforge pair.
// It adds a second "target"/"target-weft" pair alongside the fixture's source pair.
// The target's *fabricengine.Fabric handle opens on its own worktree.
// The working directory stays on the source pair throughout, so the scenarios run on the path-anchored API.
// Reuses newMergePairFixture and its sibling helpers from mergein_integration_test.go.
// Both files share package fabricengine_test.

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
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// newMergeTargetFixture builds a hubforge pair at anchor, the source pair.
// It adds a second pair, "target"/"target-weft", and opens a *fabricengine.Fabric handle on its worktree.
// It returns h for path lookups on both pairs and target as the handle Merge runs on.
// It also returns the two closures that commit onto the source branches in the prime worktrees.
func newMergeTargetFixture(t *testing.T, anchor string) (h *hubforge.Hub, target *fabricengine.Fabric, commitOnSourceWarp, commitOnSourceWeft func(branch, filename, content, msg string)) {
	t.Helper()

	h, _, commitOnSourceWarp, commitOnSourceWeft, _, _ = newMergePairFixture(t, anchor)
	hubforge.AddPair(t, h, "target")

	l, err := lymcwd.ResolveWorktree(h.PairCodeWorktree("target"))
	if err != nil {
		t.Fatalf("lymcwd.ResolveWorktree(%s): %v", h.PairCodeWorktree("target"), err)
	}
	target, err = fabricengine.Open(l)
	if err != nil {
		t.Fatalf("fabricengine.Open: %v", err)
	}
	return h, target, commitOnSourceWarp, commitOnSourceWeft
}

// advanceRemoteBranch commits filename and content on branch in a throwaway clone and pushes it to bareRemote.
// It moves origin's copy of branch without touching the local ref any worktree has checked out.
// That is the state Merge's pre-merge sync fetch must observe.
func advanceRemoteBranch(t *testing.T, bareRemote, branch, filename, content, msg string) {
	t.Helper()

	dir := t.TempDir()
	gitkit.MustRun(t, dir, "git", "clone", "-q", "-b", branch, bareRemote, ".")
	gitkit.Git(t, dir, "config", "user.email", "test@test.com")
	gitkit.Git(t, dir, "config", "user.name", "Test")
	gitkit.CommitFile(t, dir, filename, content, msg)
	gitkit.MustRun(t, dir, "git", "push", "-q", "origin", branch)
}

// seedSourceAndTarget seeds the source pair's "feature"/"feature-weft" branches with one clean commit
// each — the plain, no-conflict divergence most of this file's scenarios need.
func seedSourceAndTarget(t *testing.T, commitOnSourceWarp, commitOnSourceWeft func(branch, filename, content, msg string)) {
	t.Helper()
	commitOnSourceWarp("feature", "warp-feature.txt", "warp feature\n", "warp: add feature")
	commitOnSourceWeft("feature-weft", "weft-feature.txt", "weft feature\n", "weft: add feature")
}

// TestMerge_DirtyWeftDoesNotHalt covers a target whose weft is dirty, which does not halt the merge:
// the weft is not a merge participant, so its dirtiness cannot affect a warp-only merge's correctness;
// Merge lands the warp-side merge as it would against a clean weft,
// and the dirty weft file stays as the test left it (uncommitted, untouched, HEAD unmoved).
//
//testtiming:keep the operator's uncommitted weft edit left untouched by a warp-only Merge; coverage of its blocks by other tests does not show an assertion of this
func TestMerge_DirtyWeftDoesNotHalt(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h, target, commitOnSourceWarp, commitOnSourceWeft := newMergeTargetFixture(t, ".")
	targetWarpPath := h.PairCodeWorktree("target")
	// A target-side warp commit makes merging "feature" a genuine (non-fast-forward) merge that fabricates a commit.
	// That shape is needed to assert Committed true below.
	gitkit.CommitFile(t, targetWarpPath, "warp-progress.txt", "target progress\n", "target: progress")
	seedSourceAndTarget(t, commitOnSourceWarp, commitOnSourceWeft)
	targetWeftPath := h.PairRecordsSibling("target")
	gitkit.CommitFile(t, targetWeftPath, "_lym/tracked.txt", "v1\n", "target: seed tracked weft")
	warpBefore := fabricengine.CurrentSHAForTest(t, targetWarpPath)
	weftBefore := fabricengine.CurrentSHAForTest(t, targetWeftPath)
	if err := os.WriteFile(filepath.Join(targetWeftPath, "_lym", "tracked.txt"), []byte("v2 (uncommitted)\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(_lym/tracked.txt): %v", err)
	}
	res, err := target.Merge("feature", fabriclayout.MergeOptions{})
	if err != nil {
		t.Fatalf("Merge(feature) error = %v; want nil — a dirty weft must no longer halt a merge the warp alone completes", err)
	}
	if !res.Committed {
		t.Errorf("Merge(feature).Committed = false; want true")
	}
	if got := fabricengine.CurrentSHAForTest(t, targetWarpPath); got == warpBefore {
		t.Errorf("target warp HEAD = %q; want it to have moved off %q", got, warpBefore)
	}
	if got := fabricengine.CurrentSHAForTest(t, targetWeftPath); got != weftBefore {
		t.Errorf("target weft HEAD changed to %q; want unchanged %q — Merge never touches the weft", got, weftBefore)
	}
	if got := gitkit.GitStatusPorcelain(t, targetWeftPath); !strings.Contains(got, "_lym/tracked.txt") {
		t.Errorf("weft git status --porcelain = %q; want it to still mention the uncommitted _lym/tracked.txt", got)
	}
}

// TestMerge_Snapshot pins what a merge does on a real hub.
// It checks what each phase reads, what the merge leaves behind and the mutations it prints.
func TestMerge_Snapshot(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	phases := []fabriccore.Phase{fabriccore.PhasePreLock, fabriccore.PhaseUnderLock}
	checkRun := func(t *testing.T, snapshot fabriccore.Snapshot, res fabriclayout.MergeResult, wantMutations []fabriclayout.Mutation) {
		t.Helper()
		if !slices.Equal(snapshot.Phases, phases) {
			t.Errorf("phases read = %v; want %v", snapshot.Phases, phases)
		}
		if got := res.Mutated().Entries(); !slices.Equal(got, wantMutations) {
			t.Errorf("Mutations = %+v; want %+v", got, wantMutations)
		}
		facts := snapshot.Merge
		for _, pair := range []fabriccore.MergePairFacts{facts.Early, facts.Locked} {
			if !pair.RecordRead || pair.Record != nil || !pair.ForeignRead || pair.Foreign.Present() || !pair.DirtyRead || len(pair.DirtyPaths) > 0 {
				t.Errorf("pair facts = %+v; want no record, no merge state and no dirt, each read", pair)
			}
		}
		if !facts.GuardsRead || !facts.SourceFound || facts.Detached || facts.NotSynced {
			t.Errorf("guard facts = %+v; want the source found and no guard failed", facts)
		}
	}

	t.Run("MergeInOfADivergedSourceConcludes", func(t *testing.T) {
		t.Parallel()
		h, f, _, _, _, _ := newMergeLayerFixture(t, &nonFastForwardLayer)
		prime := h.PrimeWorktree()
		source := gitkit.RevParse(t, prime, "feature")
		codeStart := gitkit.RevParse(t, prime, "HEAD")
		recordsStart := gitkit.RevParse(t, h.PrimeRecords(), "HEAD")
		recordsSource := gitkit.RevParse(t, h.PrimeRecords(), "feature-weft")

		snapshot, res, err := fabricengine.MergeSnapshotForTest(f, fabriclayout.MergeVerbMergeIn, "feature", fabriclayout.MergeOptions{})
		if err != nil {
			t.Fatalf("MergeIn(feature) error = %v", err)
		}

		head := gitkit.RevParse(t, prime, "HEAD")
		target := hubRelForTest(t, f, prime)
		checkRun(t, snapshot, res, []fabriclayout.Mutation{
			{Kind: fabriclayout.KindMergeStaged, Target: target, Detail: source},
			{Kind: fabriclayout.KindMergeCommitted, Target: target, Detail: head},
		})
		facts := snapshot.Merge
		got := []string{facts.CodeSource, facts.RecordsSource, facts.CodeStart, facts.RecordsStart, facts.Attempt, facts.Conclude.Head, facts.Concluded, facts.CodeHead, facts.RecordsHead}
		want := []string{source, recordsSource, codeStart, recordsStart, fabriccore.MergeOutcomeStaged, codeStart, head, head, recordsStart}
		if !slices.Equal(got, want) {
			t.Errorf("facts = %v; want %v", got, want)
		}
		if !res.Committed || res.AlreadyUpToDate || len(res.Conflicts) != 0 {
			t.Errorf("result = %+v; want committed with no conflicts", res)
		}
		if exists, err := fabricengine.MergeRecordExistsForTest(f); err != nil || exists {
			t.Errorf("MergeRecordExistsForTest() = (%v, %v); want (false, nil)", exists, err)
		}
		if paired, err := f.WeftSHAForWarpSHA(head); err != nil || paired != recordsStart {
			t.Errorf("WeftSHAForWarpSHA(%s) = (%q, %v); want %q", head, paired, err, recordsStart)
		}
	})

	t.Run("MergeInOfAConflictingSourceStaysMidMerge", func(t *testing.T) {
		t.Parallel()
		h, f, _, _, _, _ := newMergeLayerFixture(t, &conflictLayer)
		prime := h.PrimeWorktree()
		source := gitkit.RevParse(t, prime, "feature")

		snapshot, res, err := fabricengine.MergeSnapshotForTest(f, fabriclayout.MergeVerbMergeIn, "feature", fabriclayout.MergeOptions{})
		if err != nil {
			t.Fatalf("MergeIn(feature) error = %v", err)
		}

		checkRun(t, snapshot, res, []fabriclayout.Mutation{
			{Kind: fabriclayout.KindMergeStaged, Target: hubRelForTest(t, f, prime), Detail: source},
		})
		facts := snapshot.Merge
		want := []string{"conflict.txt"}
		if facts.Attempt != fabriccore.MergeOutcomeConflicted || !facts.ConflictsRead || !slices.Equal(facts.CodeConflicts, want) || facts.HeadsRead {
			t.Errorf("facts = %+v; want a conflicted attempt, its code conflicts and no heads", facts)
		}
		if !slices.Equal(res.Conflicts, want) {
			t.Errorf("Conflicts = %v; want %v", res.Conflicts, want)
		}
		if inProgress, err := f.MergeInProgress(); err != nil || !inProgress {
			t.Errorf("MergeInProgress() = (%v, %v); want (true, nil)", inProgress, err)
		}
	})

	t.Run("MergeSyncsATargetBehindAnUnfetchedUpstream", func(t *testing.T) {
		t.Parallel()
		h, target, commitOnSourceWarp, commitOnSourceWeft := newMergeTargetFixture(t, ".")
		seedSourceAndTarget(t, commitOnSourceWarp, commitOnSourceWeft)
		advanceRemoteBranch(t, h.CodeBare, "target", "remote-warp.txt", "remote content\n", "origin: advance target")
		upstream := gitkit.RevParse(t, h.CodeBare, "target")
		source := gitkit.RevParse(t, h.PrimeWorktree(), "feature")
		worktree := h.PairCodeWorktree("target")

		snapshot, res, err := fabricengine.MergeSnapshotForTest(target, fabriclayout.MergeVerbMerge, "feature", fabriclayout.MergeOptions{})
		if err != nil {
			t.Fatalf("Merge(feature) error = %v", err)
		}

		head := gitkit.RevParse(t, worktree, "HEAD")
		rel := hubRelForTest(t, target, worktree)
		checkRun(t, snapshot, res, []fabriclayout.Mutation{
			{Kind: fabriclayout.KindRepoAdvanced, Target: rel, Detail: upstream},
			{Kind: fabriclayout.KindMergeStaged, Target: rel, Detail: source},
			{Kind: fabriclayout.KindMergeCommitted, Target: rel, Detail: head},
		})
		facts := snapshot.Merge
		if facts.SyncClass != fabriccore.SyncBehind || facts.SyncUpstream != upstream || facts.CodeStart != upstream {
			t.Errorf("sync facts = (%s, %s) and start %s; want behind %s and a start there", facts.SyncClass, facts.SyncUpstream, facts.CodeStart, upstream)
		}
		if !res.Committed {
			t.Errorf("Committed = false; want true")
		}
		for _, name := range []string{"remote-warp.txt", "warp-feature.txt"} {
			if _, err := os.Stat(filepath.Join(worktree, name)); err != nil {
				t.Errorf("%s after Merge: %v; want both the upstream advance and the source merged", name, err)
			}
		}
	})

	t.Run("MergeWithNoFastForwardMakesAMergeCommitOfAFastForwardableSource", func(t *testing.T) {
		t.Parallel()
		h, target, commitOnSourceWarp, commitOnSourceWeft := newMergeTargetFixture(t, ".")
		seedSourceAndTarget(t, commitOnSourceWarp, commitOnSourceWeft)
		worktree := h.PairCodeWorktree("target")
		start := gitkit.RevParse(t, worktree, "HEAD")
		source := gitkit.RevParse(t, h.PrimeWorktree(), "feature")
		if !gitkit.IsAncestor(t, worktree, start, source) {
			t.Fatalf("target HEAD %s is no ancestor of the source %s; want a source that could fast-forward", start, source)
		}

		if _, err := target.Merge("feature", fabriclayout.MergeOptions{NoFastForward: true}); err != nil {
			t.Fatalf("Merge(feature) error = %v", err)
		}

		if parents := gitkit.Git(t, worktree, "log", "-1", "--format=%P"); parents != start+" "+source {
			t.Errorf("parents of the target HEAD = %q; want %s and %s", parents, start, source)
		}
	})

	t.Run("AnUntrackedFileInTheWayFailsTheStartAndLeavesNoRecord", func(t *testing.T) {
		t.Parallel()
		h, target, commitOnSourceWarp, commitOnSourceWeft := newMergeTargetFixture(t, ".")
		seedSourceAndTarget(t, commitOnSourceWarp, commitOnSourceWeft)
		worktree := h.PairCodeWorktree("target")
		start := gitkit.RevParse(t, worktree, "HEAD")
		inTheWay := filepath.Join(worktree, "warp-feature.txt")
		if err := os.WriteFile(inTheWay, []byte("in the way\n"), 0o644); err != nil {
			t.Fatalf("WriteFile(%s): %v", inTheWay, err)
		}

		_, err := target.Merge("feature", fabriclayout.MergeOptions{})

		if err == nil || !strings.HasPrefix(err.Error(), "fabricengine: merge attempt failed: ") {
			t.Fatalf("Merge(feature) error = %v; want the failed merge attempt", err)
		}
		if exists, err := fabricengine.MergeRecordExistsForTest(target); err != nil || exists {
			t.Errorf("MergeRecordExistsForTest() = (%v, %v); want (false, nil)", exists, err)
		}
		if got := gitkit.RevParse(t, worktree, "HEAD"); got != start {
			t.Errorf("target HEAD = %s; want %s unchanged", got, start)
		}
		if data, err := os.ReadFile(inTheWay); err != nil || string(data) != "in the way\n" {
			t.Errorf("untracked file after the failed merge = %q, %v; want it kept", data, err)
		}
	})

	t.Run("AFailedFetchStillMergesALocalSource", func(t *testing.T) {
		t.Parallel()
		h, f, _, _, _, _ := newMergeLayerFixture(t, &nonFastForwardLayer)
		prime := h.PrimeWorktree()
		gitkit.Git(t, prime, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "missing"))

		snapshot, res, err := fabricengine.MergeSnapshotForTest(f, fabriclayout.MergeVerbMergeIn, "feature", fabriclayout.MergeOptions{})
		if err != nil {
			t.Fatalf("MergeIn(feature) error = %v; want the failed fetch only logged", err)
		}
		if len(snapshot.ReadFailures) != 0 || !res.Committed {
			t.Errorf("ReadFailures = %v, Committed = %v; want none and a landed merge", snapshot.ReadFailures, res.Committed)
		}
	})
}
