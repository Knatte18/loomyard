// mergecrucible_integration_test.go holds the regression scenarios for merge defects, run against real git repositories.
// Each test's doc comment states the defect it pins.
// The file reuses newMergePairFixture and its sibling helpers from mergein_integration_test.go.

package fabricengine_test

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// assertSoleGuardReason fails unless err is a *fabricengine.MergeGuardError carrying exactly the reason want.
func assertSoleGuardReason(t *testing.T, label string, err error, want string) {
	t.Helper()

	var guardErr *fabricengine.MergeGuardError
	if !errors.As(err, &guardErr) {
		t.Fatalf("%s error = %v (%T); want *fabricengine.MergeGuardError", label, err, err)
	}
	if len(guardErr.Reasons) != 1 || guardErr.Reasons[0] != want {
		t.Errorf("%s guard reasons = %v; want exactly [%q]", label, guardErr.Reasons, want)
	}
}

// TestMergeCrucible_DetachedHeadRefused pins that a merge refuses while the warp checkout has a detached HEAD.
// Without that refusal, MergeIn reported success and finalized the weft merge commit.
// It also deleted its record.
// The warp merge commit was reachable from no ref and was lost at the next checkout.
func TestMergeCrucible_DetachedHeadRefused(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h, f := newCleanMergeablePair(t)
	gitkit.MustRun(t, h.PrimeWorktree(), "git", "checkout", "-q", "--detach", "HEAD")

	_, err := f.MergeIn("feature")

	assertSoleGuardReason(t, "MergeIn(feature)", err, "checkout is not on a branch")
}

// fileExistsInWorktree reports whether name exists at the root of the worktree at dir.
func fileExistsInWorktree(t *testing.T, dir, name string) bool {
	t.Helper()

	_, err := os.Stat(filepath.Join(dir, name))
	if err == nil {
		return true
	}
	if os.IsNotExist(err) {
		return false
	}
	t.Fatalf("stat %s in %s: %v", name, dir, err)
	return false
}

// TestMergeCrucible_RemoveRefusesAPairSomeOtherMergeIsConsuming checks one refusal of Topology.Remove.
// Remove must refuse a pair whose branches another pair's merge is resolving against.
// Checking only whether the pair being removed is mid-merge misses this case; the other pair's merge counts too:
// with the prime pair mid-merge on merge-in <slug>, removing <slug> must not delete branch <slug>-weft:
// the source work would then be reachable only from the remote if the operator aborted.
// Once the merge is aborted the same Remove must succeed,
// so the guard closes a window rather than blocking the pair forever.
func TestMergeCrucible_RemoveRefusesAPairSomeOtherMergeIsConsuming(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	const slug = "merge-crucible-source"
	hubforge.AddPair(t, h, slug)

	sourceWarpDir := h.PairCodeWorktree(slug)
	sourceWeftDir := h.PairRecordsSibling(slug)
	sourceBranch := gitkit.CurrentBranch(t, sourceWarpDir)

	// The divergence conflicts on the warp side only:
	// a weft-root conflict would be unmappable and self-abort the whole attempt.
	// So MergeIn on the prime leaves a live record naming sourceBranch rather than concluding immediately.
	gitkit.CommitFile(t, sourceWarpDir, "conflict.txt", "source side\n", "source: warp conflict")
	gitkit.CommitFile(t, sourceWeftDir, "source-only.txt", "source weft\n", "source: weft advance")
	gitkit.CommitFile(t, h.PrimeWorktree(), "conflict.txt", "prime side\n", "prime: warp conflict")
	gitkit.CommitFile(t, h.PrimeRecords(), "prime-only.txt", "prime weft\n", "prime: weft advance")

	primeLocation, err := lymcwd.ResolveWorktree(h.PrimeWorktree())
	if err != nil {
		t.Fatalf("lymcwd.ResolveWorktree(%s): %v", h.PrimeWorktree(), err)
	}
	prime, err := fabricengine.Open(primeLocation)
	if err != nil {
		t.Fatalf("fabricengine.Open(prime): %v", err)
	}

	res, err := prime.MergeIn(sourceBranch)
	if err != nil {
		t.Fatalf("MergeIn(%s) on the prime pair error = %v; want a conflict result", sourceBranch, err)
	}
	if len(res.Conflicts) == 0 {
		t.Fatalf("MergeIn(%s).Conflicts is empty; the fixture must leave a live merge record", sourceBranch)
	}

	_, err = h.Topology.Remove(primeLocation, slug, false, false, "")
	var refused *fabricengine.ErrMergeInProgress
	if !errors.As(err, &refused) {
		t.Fatalf("Remove(%s) while the prime pair is mid-merge on its branches: error = %v (%T); want *ErrMergeInProgress", slug, err, err)
	}
	if !fileExistsInWorktree(t, sourceWarpDir, "conflict.txt") {
		t.Errorf("source warp worktree %s was torn down by the refused Remove", sourceWarpDir)
	}
	if !gitkit.BranchExists(t, h.PrimeRecords(), fabriclayout.RecordsBranchName(sourceBranch)) {
		t.Errorf("weft branch %q was deleted by the refused Remove; want it intact", fabriclayout.RecordsBranchName(sourceBranch))
	}

	// force answers dirtiness only, never a live merge record.
	if _, err := h.Topology.Remove(primeLocation, slug, true, false, ""); !errors.As(err, &refused) {
		t.Fatalf("Remove(%s, force=true): error = %v (%T); want *ErrMergeInProgress even with force", slug, err, err)
	}

	// Once the merge is aborted the window is closed and the same Remove must succeed.
	if _, err := prime.MergeAbort(); err != nil {
		t.Fatalf("MergeAbort: %v", err)
	}
	if _, err := h.Topology.Remove(primeLocation, slug, true, false, ""); err != nil {
		t.Fatalf("Remove(%s) after MergeAbort: %v; want success — the guard must close a window, not block the pair forever", slug, err)
	}
}

// TestMergeCrucible_ConflictsIsEmptyNeverNil checks that MergeResult.Conflicts is never nil on any verb's return.
// A nil slice marshals as "conflicts": null, which a consumer does not read as an empty list.
// The check is on the marshalled JSON, since null versus [] is the property a consumer depends on.
func TestMergeCrucible_ConflictsIsEmptyNeverNil(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	assertConflictsMarshalsAsArray := func(t *testing.T, label string, res fabriclayout.MergeResult) {
		t.Helper()
		if res.Conflicts == nil {
			t.Errorf("%s.Conflicts is nil; want an empty non-nil slice", label)
		}
		data, err := json.Marshal(res)
		if err != nil {
			t.Fatalf("json.Marshal(%s): %v", label, err)
		}
		if !strings.Contains(string(data), `"conflicts":[]`) {
			t.Errorf("%s marshalled to %s; want it to carry \"conflicts\":[] rather than null", label, data)
		}
	}

	t.Run("MergeContinue", func(t *testing.T) {
		h, f := mergeCrucibleWarpConflictFixture(t)
		resolveWarpConflict(t, h.PrimeWorktree(), "conflict.txt")
		res, err := f.MergeContinue("")
		if err != nil {
			t.Fatalf("MergeContinue: %v", err)
		}
		assertConflictsMarshalsAsArray(t, "MergeContinue", res)
	})

	t.Run("MergeAbort", func(t *testing.T) {
		_, f := mergeCrucibleWarpConflictFixture(t)
		res, err := f.MergeAbort()
		if err != nil {
			t.Fatalf("MergeAbort: %v", err)
		}
		assertConflictsMarshalsAsArray(t, "MergeAbort", res)
	})

	// The error returns are not reached by the two success subtests above.
	// Every verb's error returns are zero MergeResults.
	// A zero MergeResult marshals with "conflicts": null.
	// Each subtest below picks a refusal that needs no mid-merge fixture.
	// What is under test is the return shape rather than the refusal.
	t.Run("MergeInGuardRefusal", func(t *testing.T) {
		_, f, _, _, _, _ := newMergePairFixture(t, ".")
		res, err := f.MergeIn("no-such-branch")
		if err == nil {
			t.Fatal("MergeIn(no-such-branch) error = nil; want a guard refusal — this subtest is about the error return's shape")
		}
		assertConflictsMarshalsAsArray(t, "MergeIn error return", res)
	})

	t.Run("MergeGuardRefusal", func(t *testing.T) {
		_, f, _, _, _, _ := newMergePairFixture(t, ".")
		res, err := f.Merge("no-such-branch", fabriclayout.MergeOptions{})
		if err == nil {
			t.Fatal("Merge(no-such-branch) error = nil; want a guard refusal")
		}
		assertConflictsMarshalsAsArray(t, "Merge error return", res)
	})

	t.Run("MergeContinueNoMergeInProgress", func(t *testing.T) {
		_, f, _, _, _, _ := newMergePairFixture(t, ".")
		res, err := f.MergeContinue("")
		if !errors.As(err, new(*fabricengine.ErrNoMergeInProgress)) {
			t.Fatalf("MergeContinue() error = %v (%T); want *fabricengine.ErrNoMergeInProgress", err, err)
		}
		assertConflictsMarshalsAsArray(t, "MergeContinue error return", res)
	})

	t.Run("MergeAbortNoMergeInProgress", func(t *testing.T) {
		_, f, _, _, _, _ := newMergePairFixture(t, ".")
		res, err := f.MergeAbort()
		if !errors.As(err, new(*fabricengine.ErrNoMergeInProgress)) {
			t.Fatalf("MergeAbort() error = %v (%T); want *fabricengine.ErrNoMergeInProgress", err, err)
		}
		assertConflictsMarshalsAsArray(t, "MergeAbort error return", res)
	})
}

// mergeCrucibleWarpConflictFixture builds a pair left mid-merge by a real MergeIn that conflicted on
// the warp side only.
// The weft side diverges cleanly.
// A conflict on the weft root is unmappable and aborts the whole attempt before any record survives.
func mergeCrucibleWarpConflictFixture(t *testing.T) (*hubforge.Hub, *fabricengine.Fabric) {
	t.Helper()

	hub, fabric, onWarpBranch, onWeftBranch, onWarpCurrent, onWeftCurrent := newMergePairFixture(t, ".")
	onWarpBranch("feature", "conflict.txt", "feature side\n", "feature: warp conflict")
	onWeftBranch("feature-weft", "weft-only.txt", "weft feature\n", "feature: weft advance")
	onWarpCurrent("conflict.txt", "target side\n", "target: warp conflict")
	onWeftCurrent("target-only.txt", "weft target\n", "target: weft advance")

	res, err := fabric.MergeIn("feature")
	if err != nil {
		t.Fatalf("MergeIn(feature): %v", err)
	}
	if len(res.Conflicts) == 0 {
		t.Fatal("MergeIn(feature).Conflicts is empty; the fixture must leave the pair mid-merge")
	}
	return hub, fabric
}

// resolveWarpConflict writes a resolution for name in the warp worktree at dir and stages it.
// Staging it lets MergeContinue's unresolved-conflicts guard pass.
func resolveWarpConflict(t *testing.T, dir, name string) {
	t.Helper()

	if err := os.WriteFile(filepath.Join(dir, name), []byte("resolved\n"), 0o644); err != nil {
		t.Fatalf("write resolution for %s in %s: %v", name, dir, err)
	}
	gitkit.MustRun(t, dir, "git", "add", name)
}

// mergeHeadPresentInCheckout reports whether dir's checkout holds a live MERGE_HEAD.
// It probes with plain git rather than through the engine,
// so a test can assert what git believes independently of what fabric's record says.
func mergeHeadPresentInCheckout(t *testing.T, dir string) bool {
	t.Helper()

	cmd := exec.Command("git", "rev-parse", "--verify", "--quiet", "MERGE_HEAD")
	cmd.Dir = dir
	return cmd.Run() == nil
}

// TestMergeCrucible_AbortRefusesAnAttemptWhoseConcludeLanded pins that MergeAbort refuses to reset
// a landed conclude-commit, and that MergeContinue then adopts it.
// MergeAbort restores the warp side from its recorded pre-merge SHA,
// so an abort against a half-concluded attempt would discard a conclude-commit that has landed.
// With force: true the reset succeeds and drops the landed commit with no warning.
// That commit may carry the operator's hand-written conflict resolutions.
// The record is not always honest about what landed.
// Here the operator concludes the warp side by hand with plain git:
// warp HEAD moves past its recorded start while warp_committed stays empty.
// The conclude actions of the core's rule leave this shape too.
// They do so when CurrentSHA or the record re-save fails after `git commit` succeeds.
// A guard keyed only on the recorded SHA would sail straight through it.
//
// The abort must refuse, and the landed commit must survive.
// MergeContinue must then finish by adopting that commit, creating none of its own.
//
//testtiming:keep a conclude commit the operator landed by hand, unknown to the record, surviving a refused MergeAbort; coverage of its blocks by other tests does not show an assertion of this
func TestMergeCrucible_AbortRefusesAnAttemptWhoseConcludeLanded(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h, f := mergeCrucibleWarpConflictFixture(t)
	resolveWarpConflict(t, h.PrimeWorktree(), "conflict.txt")
	warpStart := readMergeRecordWarpStart(t, h)
	gitkit.Git(t, h.PrimeWorktree(), "commit", "--no-edit")
	landedSHA := fabricengine.CurrentSHAForTest(t, h.PrimeWorktree())
	if landedSHA == warpStart {
		t.Fatalf("fixture broken: warp HEAD = %q is still its recorded pre-merge SHA; no conclude landed", landedSHA)
	}

	res, err := f.MergeAbort()
	assertSoleGuardReason(t, "MergeAbort()", err, "merge conclude already landed")
	if res.Mutated().Len() != 0 {
		t.Errorf("MergeAbort() mutations = %v; want none — a refusal must not touch either checkout", res.Mutated().Entries())
	}
	if got := fabricengine.CurrentSHAForTest(t, h.PrimeWorktree()); got != landedSHA {
		t.Errorf("warp HEAD = %q after the refused abort; want the landed conclude-commit %q still in place", got, landedSHA)
	}
	if inProgress, err := f.MergeInProgress(); err != nil || !inProgress {
		t.Errorf("MergeInProgress() after a refused abort = (%v, %v); want (true, nil)", inProgress, err)
	}

	continued, err := f.MergeContinue("")
	if err != nil || !continued.Committed {
		t.Fatalf("MergeContinue() = committed %v, error %v; want the landed conclude adopted", continued.Committed, err)
	}
	adopted := []fabriclayout.Mutation{{Kind: fabriclayout.KindMergeCommitted, Target: hubRelForTest(t, f, h.PrimeWorktree()), Detail: landedSHA}}
	if got := continued.Mutated().Entries(); !slices.Equal(got, adopted) {
		t.Errorf("MergeContinue() mutations = %+v; want %+v", got, adopted)
	}
	if got := fabricengine.CurrentSHAForTest(t, h.PrimeWorktree()); got != landedSHA {
		t.Errorf("warp HEAD after the adoption = %q; want unchanged %q", got, landedSHA)
	}
}

// readMergeRecordWarpStart reads the pre-merge SHA that the live merge-state record holds for the warp side.
// The value read is the one MergeAbort would reset the warp side to.
func readMergeRecordWarpStart(t *testing.T, h *hubforge.Hub) string {
	t.Helper()

	path := filepath.Join(strings.TrimSpace(gitOutput(t, h.PrimeRecords(), "rev-parse", "--absolute-git-dir")), "fabric-merge.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read merge record %s: %v", path, err)
	}
	var record struct {
		WarpStart string `json:"warp_start"`
	}
	if err := json.Unmarshal(raw, &record); err != nil {
		t.Fatalf("unmarshal merge record %s: %v", path, err)
	}
	if record.WarpStart == "" {
		t.Fatalf("merge record %s has an empty warp_start", path)
	}
	return record.WarpStart
}
