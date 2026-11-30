// warpforward_integration_test.go is the Tier-2 real-git coverage for the warp-only Fabric methods in warpforward.go.
// It covers CurrentBranch, IsAncestor and ResetHard.
// Each test builds a real paired Fabric from a hubforge hub's warp worktree and asserts the git state directly.
// There is no fake or mock, because the point is to prove the delegation reaches real git.
//
// The file is package fabricengine_test and shares the TestMain in testmain_test.go.

package fabricengine_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestFabricWarp_IsAncestorOrdersWarpCommits proves IsAncestor reaches the warp checkout's history:
// an older warp commit is an ancestor of a later one, and not the other way round.
//
//testtiming:keep IsAncestor returning true older-to-later and false later-to-older, which BeamCommitsPast never asserts directly
func TestFabricWarp_IsAncestorOrdersWarpCommits(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	f, err := fabricengine.Open(h.Location)
	if err != nil {
		t.Fatalf("fabricengine.Open: %v", err)
	}

	olderSHA := gitkit.RevParse(t, h.PrimeWorktree(), "HEAD")
	laterSHA := gitkit.CommitFile(t, h.PrimeWorktree(), "ancestry.txt", "v1", "ancestry commit")

	if got, err := f.IsAncestor(olderSHA, laterSHA); err != nil || !got {
		t.Errorf("IsAncestor(older, later) = %v, %v; want true, nil", got, err)
	}
	if got, err := f.IsAncestor(laterSHA, olderSHA); err != nil || got {
		t.Errorf("IsAncestor(later, older) = %v, %v; want false, nil", got, err)
	}
}

// TestFabricWarp_ResetHardDiscardsCommitsOnCleanWorktree proves ResetHard discards a later commit.
// It lands HEAD exactly at the older sha when the warp checkout has no uncommitted changes.
// A clean tracked worktree is never dirty, so dirtyScopeTracked never refuses it.
//
//testtiming:keep ResetHard discarding a later commit and landing HEAD at the older sha on a clean worktree; coverage of its blocks by other tests does not show an assertion of this
func TestFabricWarp_ResetHardDiscardsCommitsOnCleanWorktree(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	f, err := fabricengine.Open(h.Location)
	if err != nil {
		t.Fatalf("fabricengine.Open: %v", err)
	}

	olderSHA := gitkit.RevParse(t, h.PrimeWorktree(), "HEAD")

	// A committed change past olderSHA, with no uncommitted change on top, is still discarded.
	laterPath := filepath.Join(h.PrimeWorktree(), "reset-hard-later.txt")
	gitkit.CommitFile(t, h.PrimeWorktree(), "reset-hard-later.txt", "committed", "later commit past olderSHA")

	if err := f.ResetHard(fabricengine.NewMutations(""), olderSHA); err != nil {
		t.Fatalf("ResetHard(%q): %v", olderSHA, err)
	}

	if got := gitkit.RevParse(t, h.PrimeWorktree(), "HEAD"); got != olderSHA {
		t.Errorf("HEAD SHA after ResetHard = %q; want %q", got, olderSHA)
	}
	if _, err := os.Stat(laterPath); !os.IsNotExist(err) {
		t.Errorf("file %s still present after ResetHard; want discarded (err=%v)", laterPath, err)
	}
}

// TestFabricWarp_ResetHardRefusesDirtyWarpCheckout proves ResetHard refuses to run on uncommitted tracked changes.
// It leaves both the later commit and the uncommitted working-tree change on disk.
// The check lives in ResetHard itself, not only in callers that guard it.
//
//testtiming:keep ResetHard refusing a dirty tracked checkout and leaving the commit and the change on disk; coverage of its blocks by other tests does not show an assertion of this
func TestFabricWarp_ResetHardRefusesDirtyWarpCheckout(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	f, err := fabricengine.Open(h.Location)
	if err != nil {
		t.Fatalf("fabricengine.Open: %v", err)
	}

	olderSHA := gitkit.RevParse(t, h.PrimeWorktree(), "HEAD")

	// A committed change past olderSHA, then an uncommitted change on top:
	// ResetHard must refuse rather than discard either one.
	laterPath := filepath.Join(h.PrimeWorktree(), "reset-hard-later.txt")
	gitkit.CommitFile(t, h.PrimeWorktree(), "reset-hard-later.txt", "committed", "later commit past olderSHA")
	const uncommittedContent = "uncommitted edit"
	if err := os.WriteFile(laterPath, []byte(uncommittedContent), 0o644); err != nil {
		t.Fatalf("write uncommitted change: %v", err)
	}

	err = f.ResetHard(fabricengine.NewMutations(""), olderSHA)
	if err == nil {
		t.Fatalf("ResetHard(%q) on dirty warp checkout error = nil; want a refusal", olderSHA)
	}
	if !strings.Contains(err.Error(), "dirtiness check failed") {
		t.Errorf("ResetHard(%q) error = %q; want a dirtiness-gate refusal", olderSHA, err)
	}

	if got := gitkit.RevParse(t, h.PrimeWorktree(), "HEAD"); got == olderSHA {
		t.Errorf("HEAD SHA after refused ResetHard = %q; want the later commit to remain (refusal must not discard history)", got)
	}
	gotContent, err := os.ReadFile(laterPath)
	if err != nil {
		t.Fatalf("read %s after refused ResetHard: %v", laterPath, err)
	}
	if string(gotContent) != uncommittedContent {
		t.Errorf("content of %s after refused ResetHard = %q; want uncommitted change left on disk (%q)", laterPath, gotContent, uncommittedContent)
	}
}

// TestFabricWarp_CurrentBranchErrorsOnDetachedHead proves CurrentBranch errors when warp's HEAD is detached.
func TestFabricWarp_CurrentBranchErrorsOnDetachedHead(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	f, err := fabricengine.Open(h.Location)
	if err != nil {
		t.Fatalf("fabricengine.Open: %v", err)
	}

	gitkit.MustRun(t, h.PrimeWorktree(), "git", "checkout", "--detach")

	if _, err := f.CurrentBranch(); err == nil {
		t.Fatalf("CurrentBranch() on detached HEAD error = nil; want non-nil")
	}
}
