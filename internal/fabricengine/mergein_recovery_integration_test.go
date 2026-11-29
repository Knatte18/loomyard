// mergein_recovery_integration_test.go covers MergeIn's crash recovery and its guards.
// It tests a fresh Fabric handle resuming a mid-merge record,
// and a conclude-phase partial failure with its idempotent retry.
// It tests the freshness rule's source-resolution outcomes.
// It reuses newMergePairFixture and its sibling helpers from mergein_integration_test.go.
// Both files share package fabricengine_test.

package fabricengine_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// openFreshFabric opens a brand-new *fabricengine.Fabric handle over warpPath, independent of any
// handle a fixture already returned.
// Crash-recovery tests use it to model a fresh process resuming a merge.
func openFreshFabric(t *testing.T, warpPath string) *fabricengine.Fabric {
	t.Helper()

	l, err := lymcwd.ResolveWorktree(warpPath)
	if err != nil {
		t.Fatalf("lymcwd.ResolveWorktree(%s): %v", warpPath, err)
	}
	f, err := fabricengine.Open(l)
	if err != nil {
		t.Fatalf("fabricengine.Open: %v", err)
	}
	return f
}

// installFailingPreCommitHook installs a pre-commit hook in repoDir's .git/hooks that always exits 1,
// so any commit attempted there fails.
func installFailingPreCommitHook(t *testing.T, repoDir string) {
	t.Helper()

	hookPath := filepath.Join(repoDir, ".git", "hooks", "pre-commit")
	if err := os.WriteFile(hookPath, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatalf("write pre-commit hook at %s: %v", hookPath, err)
	}
}

// removePreCommitHook removes the pre-commit hook in repoDir, tolerating its absence.
func removePreCommitHook(t *testing.T, repoDir string) {
	t.Helper()

	hookPath := filepath.Join(repoDir, ".git", "hooks", "pre-commit")
	if err := os.Remove(hookPath); err != nil && !os.IsNotExist(err) {
		t.Fatalf("remove pre-commit hook at %s: %v", hookPath, err)
	}
}

// gitMergeAllowConflict runs `git merge ref` in dir directly, bypassing fabric, and tolerates a non-zero exit.
// The non-zero exit is the plain-git conflict that foreign-merge-state tests need.
func gitMergeAllowConflict(t *testing.T, dir, ref string) {
	t.Helper()

	cmd := exec.Command("git", "merge", ref)
	cmd.Dir = dir
	_ = cmd.Run()
}

// pushDetachedContentAsRemoteBranch commits filename and content on a detached HEAD in dir.
// It then pushes that commit to origin as branch, so the branch exists only on the remote.
// Then it checks dir back out to the branch that was checked out before.
func pushDetachedContentAsRemoteBranch(t *testing.T, dir, branch, filename, content, msg string) {
	t.Helper()

	original := gitkit.CurrentBranch(t, dir)
	gitkit.MustRun(t, dir, "git", "checkout", "-q", "--detach", "HEAD")
	gitkit.CommitFile(t, dir, filename, content, msg)
	gitkit.MustRun(t, dir, "git", "push", "origin", "HEAD:refs/heads/"+branch)
	gitkit.MustRun(t, dir, "git", "checkout", "-q", original)
}

// TestMergeContinue_ConcludeFailureThenRetryConcludes covers a conclude-phase failure on the warp side.
// The conclude-commit is sabotaged to fail, so MergeIn returns *ErrMergeIncomplete,
// and the record stays retained with no WarpCommitted recorded.
// Removing the sabotage and re-running MergeContinue then lands the conclude-commit.
func TestMergeContinue_ConcludeFailureThenRetryConcludes(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	// The layer forks the branch off the pre-divergence HEAD and advances current separately.
	// The target is a genuine non-fast-forward merge, so it lands a real conclude commit.
	// A fast-forward would make the conclude actions of the core's rule skip the conclude commit.
	h, f, _, _, _, _ := newMergeLayerFixture(t, &nonFastForwardLayer)

	installFailingPreCommitHook(t, h.PrimeWorktree())

	_, err := f.MergeIn("feature")
	var incompleteErr *fabricengine.ErrMergeIncomplete
	if !errors.As(err, &incompleteErr) {
		t.Fatalf("MergeIn(feature) with warp conclude sabotaged: error = %v (%T); want *fabricengine.ErrMergeIncomplete", err, err)
	}

	if exists, err := fabricengine.MergeRecordExistsForTest(f); err != nil || !exists {
		t.Errorf("MergeRecordExistsForTest() after conclude failure = (%v, %v); want (true, nil)", exists, err)
	}
	st, found, err := fabricengine.LoadMergeStateForTest(f)
	if err != nil || !found {
		t.Fatalf("LoadMergeStateForTest() = (_, %v, %v); want found", found, err)
	}
	if st.WarpCommitted != "" {
		t.Fatalf("merge state WarpCommitted = %q; want empty — the sabotaged conclude must not have landed anything", st.WarpCommitted)
	}

	removePreCommitHook(t, h.PrimeWorktree())

	res, err := f.MergeContinue("")
	if err != nil {
		t.Fatalf("MergeContinue() after removing sabotage: error = %v", err)
	}
	if !res.Committed {
		t.Errorf("MergeContinue().Committed = false; want true")
	}
	if exists, err := fabricengine.MergeRecordExistsForTest(f); err != nil || exists {
		t.Errorf("MergeRecordExistsForTest() after the retry = (%v, %v); want (false, nil)", exists, err)
	}
}

// TestMergeIn_Freshness_SourceOnlyRemote covers the fetch and the remote-tracking read:
// a source branch existing only on the remote (no local ref at all) merges cleanly once fetched.
func TestMergeIn_Freshness_SourceOnlyRemote(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h, f, _, _, _, _ := newMergePairFixture(t, ".")

	pushDetachedContentAsRemoteBranch(t, h.PrimeWorktree(), "feature", "remote-only.txt", "remote only content\n", "warp: remote-only feature")
	pushDetachedContentAsRemoteBranch(t, h.PrimeRecords(), "feature-weft", "remote-only-weft.txt", "remote only weft content\n", "weft: remote-only feature")

	if gitkit.BranchExists(t, h.PrimeWorktree(), "feature") {
		t.Fatal("test setup produced a local \"feature\" ref; want remote-only")
	}

	res, err := f.MergeIn("feature")
	if err != nil {
		t.Fatalf("MergeIn(feature) error = %v", err)
	}
	// Both sides fast-forward onto the remote-only tip, so no conclude-commit is fabricated.
	if res.Committed {
		t.Fatalf("MergeIn(feature).Committed = true; want false — a fast-forward fabricates no commit")
	}
	if _, err := os.Stat(filepath.Join(h.PrimeWorktree(), "remote-only.txt")); err != nil {
		t.Errorf("remote-only.txt not present in warp worktree after merge: %v", err)
	}
}

// setupWarpStagedPendingConclude builds a pair whose merge is staged and not yet concluded.
// The warp side merges cleanly: a real non-fast-forward merge, outcome staged, MERGE_HEAD live.
// No conclude has landed yet.
// The merge-state record on disk reflects that: WarpOutcome "staged" and WarpCommitted empty.
// WeftOutcome is "up_to_date", since the weft is not a merge participant.
// It builds this state directly through gitrepo.Repo.MergeStart and SaveMergeStateForTest.
// A MergeIn call cannot leave this window open.
// When the warp side merges cleanly, MergeIn concludes and deletes its record at once.
// It returns the hub and the manufactured record, after asserting the fixture has the described shape.
func setupWarpStagedPendingConclude(t *testing.T) (*hubforge.Hub, fabricengine.MergeStateForTest) {
	t.Helper()

	h, f, _, _, _, _ := newMergePairFixture(t, ".")
	setupCleanNonFastForward(t, h.PrimeWorktree(), "feature", "warp-branch.txt", "warp-current.txt")

	warpStart := fabricengine.CurrentSHAForTest(t, h.PrimeWorktree())
	weftStart := fabricengine.CurrentSHAForTest(t, h.PrimeRecords())
	warpRepo := fabricengine.WarpForTest(f)
	warpSourceSHA, err := warpRepo.ResolveSHA("feature")
	if err != nil {
		t.Fatalf("ResolveSHA(feature) error = %v", err)
	}
	if _, err := warpRepo.MergeStart(warpSourceSHA, false); err != nil {
		t.Fatalf("warp MergeStart(%s) error = %v", warpSourceSHA, err)
	}

	st := fabricengine.MergeStateForTest{
		Verb:        "merge-in",
		Source:      "feature",
		WarpStart:   warpStart,
		WeftStart:   weftStart,
		WarpSource:  warpSourceSHA,
		WarpOutcome: "staged",
		WeftOutcome: "up_to_date",
		StartedAt:   time.Now(),
	}
	if err := fabricengine.SaveMergeStateForTest(f, st); err != nil {
		t.Fatalf("SaveMergeStateForTest() error = %v", err)
	}
	return h, st
}

// assertConcludeRefusedWithoutCommitting asserts the disposition of a refused conclude.
// The conclude is refused with the aggregated guard error naming the recorded-merge-gone reason.
// No conclude commit is recorded or landed.
// The record stays on disk, and the operator's own warp state is left exactly as it was.
func assertConcludeRefusedWithoutCommitting(t *testing.T, h *hubforge.Hub, warpHEADBefore string, res fabriclayout.MergeResult, err error) {
	t.Helper()

	var guardErr *fabricengine.MergeGuardError
	if !errors.As(err, &guardErr) {
		t.Fatalf("MergeContinue() over a checkout carrying a different merge: (committed %v, error %v (%T)); want *fabricengine.MergeGuardError", res.Committed, err, err)
	}
	if len(guardErr.Reasons) != 1 || guardErr.Reasons[0] != "checkout no longer carries the recorded merge" {
		t.Errorf("guard reasons = %v; want exactly [\"checkout no longer carries the recorded merge\"]", guardErr.Reasons)
	}
	if res.Committed {
		t.Error("MergeContinue().Committed = true; want false — nothing was concluded")
	}
	for _, entry := range res.Mutated().Entries() {
		if entry.Kind == fabriclayout.KindMergeCommitted {
			t.Errorf("MergeContinue() recorded %v; want no KindMergeCommitted — fabric must not claim a merge it did not start", entry)
		}
	}
	if got := fabricengine.CurrentSHAForTest(t, h.PrimeWorktree()); got != warpHEADBefore {
		t.Errorf("warp HEAD after the refusal = %q; want %q — the operator's own merge must be left uncommitted and untouched", got, warpHEADBefore)
	}
}

// TestMergeContinue_StagedContentWithNoLiveMergeAtConcludeTime_IsNeverCommitted covers a conclude:
// the merge is gone, but tracked content is staged in the index.
// A clean index with no live merge refuses by itself, because a plain `git commit` fails there.
// With content staged, `git commit --no-edit` succeeds and lands an ordinary one-parent commit of whatever was staged;
// the conclude then records that commit as this merge's conclude SHA and reports it as committed.
// The commit is then paired into the correspondence index, and the merge record is erased.
// The outcome is a silent false success, reached with no second merge: one `git merge --abort` and one `git add`.
func TestMergeContinue_StagedContentWithNoLiveMergeAtConcludeTime_IsNeverCommitted(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h, st := setupWarpStagedPendingConclude(t)

	// The operator discards fabric's staged merge and stages unrelated content of their own.
	gitkit.MustRun(t, h.PrimeWorktree(), "git", "merge", "--abort")
	if err := os.WriteFile(filepath.Join(h.PrimeWorktree(), "operator-staged.txt"), []byte("staged by hand\n"), 0o644); err != nil {
		t.Fatalf("write operator-staged.txt: %v", err)
	}
	gitkit.MustRun(t, h.PrimeWorktree(), "git", "add", "operator-staged.txt")

	// Preconditions, asserted rather than assumed: no merge is live, HEAD is back on the recorded
	// start, and a plain `git commit` really WOULD succeed here — without that last fact the conclude
	// would fail on its own and this test would prove nothing.
	warpHEADBefore := fabricengine.CurrentSHAForTest(t, h.PrimeWorktree())
	if warpHEADBefore != st.WarpStart {
		t.Fatalf("warp HEAD = %q; want the recorded start %q", warpHEADBefore, st.WarpStart)
	}
	if mergeHeadPresentInCheckout(t, h.PrimeWorktree()) {
		t.Fatal("warp checkout still carries a live MERGE_HEAD; this test needs the no-live-merge arm")
	}
	if !stagedContentPresentForTest(t, h.PrimeWorktree()) {
		t.Fatal("warp index carries nothing staged; `git commit` would fail on its own and this test would prove nothing")
	}

	fresh := openFreshFabric(t, h.PrimeWorktree())
	res, err := fresh.MergeContinue("")
	assertConcludeRefusedWithoutCommitting(t, h, warpHEADBefore, res, err)

	if exists, err := fabricengine.MergeRecordExistsForTest(fresh); err != nil || !exists {
		t.Errorf("MergeRecordExistsForTest() after the refusal = (%v, %v); want (true, nil)", exists, err)
	}
}

// stagedContentPresentForTest reports whether dir's index differs from HEAD.
// It reads the answer through `git diff --cached --quiet`,
// so a fixture can assert its precondition without trusting the code under test.
func stagedContentPresentForTest(t *testing.T, dir string) bool {
	t.Helper()

	cmd := exec.Command("git", "diff", "--cached", "--quiet")
	cmd.Dir = dir
	err := cmd.Run()
	if err == nil {
		return false
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
		t.Fatalf("git diff --cached --quiet in %s: %v", dir, err)
	}
	return true
}
