// cleanupremotewarp_integration_test.go covers Topology.CleanupRemoteWarp against hubforge bare origins.
// Apply deletes only the candidate, and a tip that moves after it was observed keeps its branch.
//
// Every hub is built through hubforge.CopyHub with an empty fabric.branch_prefix.
// A branch is fabric-managed when the weft origin holds its weft branch.
// One test sets a prefix afterwards.
// Package fabricengine_test; shares the single TestMain in testmain_test.go.

package fabricengine_test

import (
	"errors"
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

// markManaged gives branch a weft branch on the weft origin, which is what makes it fabric-managed.
func markManaged(t *testing.T, h *hubforge.Hub, branch string) {
	t.Helper()

	gitkit.MustRun(t, mustRecordsRepoRoot(t, h.Location), "git", "push", "origin", "HEAD:refs/heads/"+fabriclayout.RecordsBranchName(branch))
}

// pushLandedLeftover pushes the prime's HEAD to origin as branch,
// so all its work is already on the default branch.
func pushLandedLeftover(t *testing.T, h *hubforge.Hub, branch string) {
	t.Helper()

	gitkit.MustRun(t, h.Location.WorktreePath(), "git", "push", "origin", "HEAD:refs/heads/"+branch)
}

// pushUnlandedLeftover pushes a commit reachable from no other ref to origin as branch.
// It uses force, so it can also move an existing tip.
func pushUnlandedLeftover(t *testing.T, h *hubforge.Hub, branch, file string) {
	t.Helper()

	prime := h.Location.WorktreePath()
	home := gitkit.CurrentBranch(t, prime)
	const scratch = "scratch-unlanded"
	gitkit.Git(t, prime, "checkout", "-b", scratch)
	gitkit.CommitFile(t, prime, file, file, file)
	gitkit.MustRun(t, prime, "git", "push", "--force", "origin", scratch+":refs/heads/"+branch)
	gitkit.Git(t, prime, "checkout", home)
	gitkit.Git(t, prime, "branch", "-D", scratch)
}

// remoteWarpEntries indexes res.Entries by branch.
func remoteWarpEntries(res fabriclayout.RemoteWarpCleanupResult) map[string]fabriclayout.RemoteWarpBranchEntry {
	byBranch := map[string]fabriclayout.RemoteWarpBranchEntry{}
	for _, e := range res.Entries {
		byBranch[e.Branch] = e
	}
	return byBranch
}

// sweepFixture builds a hub whose warp origin holds one of each branch kind the sweep classifies.
func sweepFixture(t *testing.T) *hubforge.Hub {
	t.Helper()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPairWith(t, h, "live", fabricengine.AddOptions{})
	gitkit.MustRun(t, fabricengine.WorktreePath(h.Location, "live"), "git", "push", "origin", "live")

	pushLandedLeftover(t, h, "gone-landed")
	markManaged(t, h, "gone-landed")

	pushLandedLeftover(t, h, "unmanaged")

	pushLandedLeftover(t, h, "has-pr")
	markManaged(t, h, "has-pr")

	pushUnlandedLeftover(t, h, "gone-unlanded", "unlanded.txt")
	markManaged(t, h, "gone-unlanded")
	return h
}

func TestCleanupRemoteWarp_ApplyDeletesOnlyTheCandidate(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	t.Run("DeletesOnlyTheCandidate", func(t *testing.T) {
		t.Parallel()

		h := sweepFixture(t)
		defaultBranch := gitkit.CurrentBranch(t, h.Location.WorktreePath())

		snapshot, err := fabricengine.RemoteWarpSnapshotForTest(h.Topology, h.Location, true, map[string]bool{"has-pr": true})
		if err != nil {
			t.Fatalf("RemoteWarpSnapshotForTest: %v", err)
		}
		if want := []fabriccore.Phase{fabriccore.PhaseUnderLock}; !slices.Equal(snapshot.Phases, want) {
			t.Errorf("phases = %v; want %v", snapshot.Phases, want)
		}
		facts := snapshot.RemoteWarp
		if facts.Current != "gone-landed" || facts.DefaultBranch != defaultBranch || facts.OriginRemote != "origin" || !facts.OpenPRsKnown ||
			!facts.CheckedOut["live"] || facts.Slugs["gone-landed"] != "gone-landed" || facts.Unlanded["gone-unlanded"] == "" {
			t.Errorf("facts = %+v; want gone-landed swept over what origin and the hub hold", facts)
		}
		if got, want := facts.Tips["gone-landed"], gitkit.RevParse(t, h.CodeBare, "refs/heads/gone-landed"); got != want {
			t.Errorf("Tips[gone-landed] = %q; want %q", got, want)
		}
		if got, want := facts.Candidates["gone-landed"], (fabriccore.RemoteWarpCandidate{LandedRead: true}); got != want {
			t.Errorf("candidate = %+v; want %+v", got, want)
		}

		res, err := h.Topology.CleanupRemoteWarp(h.Location, true, map[string]bool{"has-pr": true})
		if err != nil {
			t.Fatalf("CleanupRemoteWarp error = %v", err)
		}
		got := remoteWarpEntries(res)

		if e := got["gone-landed"]; !e.Deleted || e.Error != "" {
			t.Errorf("gone-landed = %+v; want deleted", e)
		}
		if originHasBranch(t, h.CodeBare, "gone-landed") {
			t.Errorf("gone-landed still on origin")
		}
		for _, kept := range []string{"unmanaged", "live", "has-pr", "gone-unlanded"} {
			if !originHasBranch(t, h.CodeBare, kept) {
				t.Errorf("%q was deleted from origin", kept)
			}
		}
		if got, want := mutationLines(res.Mutations), []string{"remote_branch_deleted gone-landed"}; !slices.Equal(got, want) {
			t.Errorf("mutations = %q; want %q", got, want)
		}
	})

	t.Run("PushesTheLocalArchiveTagThatHoldsTheCandidatesWork", func(t *testing.T) {
		t.Parallel()

		h := sweepFixture(t)
		const slug = "gone-tagged"
		pushUnlandedLeftover(t, h, slug, "tagged.txt")
		markManaged(t, h, slug)
		tip := gitkit.RevParse(t, h.CodeBare, "refs/heads/"+slug)
		tag := fabriclayout.ArchiveTagName(slug, tip)
		gitkit.Git(t, h.PrimeWorktree(), "tag", tag, tip)

		res, err := h.Topology.CleanupRemoteWarp(h.Location, true, map[string]bool{"has-pr": true})
		if err != nil {
			t.Fatalf("CleanupRemoteWarp error = %v", err)
		}

		if e := remoteWarpEntries(res)[slug]; !e.Deleted || e.Error != "" {
			t.Errorf("%s = %+v; want deleted", slug, e)
		}
		if got := gitkit.Git(t, h.CodeBare, "for-each-ref", "--format=%(objectname)", "refs/tags/"+tag); got != tip {
			t.Errorf("origin's %s = %q; want it pushed at %s before the branch it holds was deleted", tag, got, tip)
		}
	})

	t.Run("KeepsTheCandidateOnlyAnotherLocalBranchHolds", func(t *testing.T) {
		t.Parallel()

		h := sweepFixture(t)
		const slug = "gone-branched"
		pushUnlandedLeftover(t, h, slug, "branched.txt")
		markManaged(t, h, slug)
		gitkit.Git(t, h.PrimeWorktree(), "branch", "keeper", gitkit.RevParse(t, h.CodeBare, "refs/heads/"+slug))

		res, err := h.Topology.CleanupRemoteWarp(h.Location, true, map[string]bool{"has-pr": true})
		if err != nil {
			t.Fatalf("CleanupRemoteWarp error = %v", err)
		}

		e := remoteWarpEntries(res)[slug]
		if e.Deleted || e.Error != "" || !strings.Contains(e.Reason, "local branches left out") {
			t.Errorf("%s = %+v; want kept with a reason and no Error", slug, e)
		}
		if !originHasBranch(t, h.CodeBare, slug) {
			t.Errorf("%s was deleted from origin though only a local branch holds its tip", slug)
		}
	})

	t.Run("KeepsTheCandidateWhenOriginsTagsAreUnreachable", func(t *testing.T) {
		t.Parallel()

		h := sweepFixture(t)
		tip := gitkit.RevParse(t, h.CodeBare, "refs/heads/gone-landed")
		tag := fabriclayout.ArchiveTagName("gone-landed", tip)
		gitkit.Git(t, h.PrimeWorktree(), "tag", tag, tip)
		repoDir := h.Location.WorktreePath()

		res, err := fabricengine.CleanupRemoteWarpWithHookForTest(h.Topology, h.Location, true, map[string]bool{"has-pr": true}, func() {
			mustBreakOrigin(t, repoDir)
		})
		if err != nil {
			t.Fatalf("CleanupRemoteWarp error = %v; want the listing failure on the entry only", err)
		}

		e := remoteWarpEntries(res)["gone-landed"]
		want := fabricengine.ErrArchiveFailed.Error() + `: push the archive tags of "gone-landed" that only ` + repoDir + ` holds: list the archive tags on "origin": `
		if e.Deleted || !strings.HasPrefix(e.Error, want) || strings.Count(e.Error, "list the archive tags") != 1 || strings.Contains(e.Error, "read archive_tags") {
			t.Errorf("gone-landed = %+v; want kept with an Error starting %q, the listing named once", e, want)
		}
		if !originHasBranch(t, h.CodeBare, "gone-landed") {
			t.Errorf("gone-landed was deleted from origin though its archive tags could not be listed")
		}
		if got := gitkit.Git(t, h.CodeBare, "for-each-ref", "refs/tags/"+tag); got != "" {
			t.Errorf("origin holds %q; want no tag pushed", got)
		}
	})

	t.Run("KeepsTheCandidateAWorktreeNowHolds", func(t *testing.T) {
		t.Parallel()

		h := sweepFixture(t)

		res, err := fabricengine.CleanupRemoteWarpWithHookForTest(h.Topology, h.Location, true, map[string]bool{"has-pr": true}, func() {
			gitkit.Git(t, h.PrimeWorktree(), "worktree", "add", "-b", "gone-landed", filepath.Join(t.TempDir(), "live"))
		})
		if err != nil {
			t.Fatalf("CleanupRemoteWarp error = %v", err)
		}

		e := remoteWarpEntries(res)["gone-landed"]
		if e.Deleted || e.Error != "" || !strings.Contains(e.Reason, "pair is live") {
			t.Errorf("gone-landed = %+v; want kept with a reason naming the live pair and no Error", e)
		}
		if !originHasBranch(t, h.CodeBare, "gone-landed") {
			t.Errorf("gone-landed was deleted from origin despite the checked-out worktree")
		}
	})
}

// A refused archive tag push keeps the branch the tag's tip sits on.
// It is not parallel: the tag push hook is process-wide.
func TestCleanupRemoteWarp_FailedTagPushKeepsTheCandidate(t *testing.T) {
	tiergate.Require(t, 1)

	h := sweepFixture(t)
	const slug = "gone-tagged"
	pushUnlandedLeftover(t, h, slug, "tagged.txt")
	markManaged(t, h, slug)
	tip := gitkit.RevParse(t, h.CodeBare, "refs/heads/"+slug)
	gitkit.Git(t, h.PrimeWorktree(), "tag", fabriclayout.ArchiveTagName(slug, tip), tip)
	fabricengine.SetArchiveTagPushHookForTest(t, func(string) error { return errors.New("origin refuses the tag push") })

	res, err := h.Topology.CleanupRemoteWarp(h.Location, true, map[string]bool{"has-pr": true})
	if err != nil {
		t.Fatalf("CleanupRemoteWarp error = %v; want the push failure on the entry only", err)
	}

	e := remoteWarpEntries(res)[slug]
	if e.Deleted || !strings.Contains(e.Error, "origin refuses the tag push") {
		t.Errorf("%s = %+v; want kept with an Error carrying the push failure", slug, e)
	}
	if got := gitkit.RevParse(t, h.CodeBare, "refs/heads/"+slug); got != tip {
		t.Errorf("origin's %s = %s; want it still at %s", slug, got, tip)
	}
}

// With fabric.branch_prefix set, the sweep takes the teardown lock of a bare branch's own slug.
// It keeps the branch while that lock is held.
//
//testtiming:keep the bare branch left on origin while the teardown lock of its own slug is held; coverage of its blocks by other tests does not show an assertion of this
func TestCleanupRemoteWarp_BranchPrefixSetTakesTheBareSlugsLock(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := sweepFixture(t)
	holdTeardownLock(t, h, "gone-landed")
	top := topologyWithPrefix(t, h.Location, laterBranchPrefix)

	res, err := top.CleanupRemoteWarp(h.Location, true, map[string]bool{"has-pr": true})
	if err != nil {
		t.Fatalf("CleanupRemoteWarp error = %v", err)
	}

	e := remoteWarpEntries(res)["gone-landed"]
	if e.Deleted || e.Error != "" || !strings.Contains(e.Reason, "teardown lock") {
		t.Errorf("gone-landed = %+v; want kept with a reason naming the teardown lock and no Error", e)
	}
	if !originHasBranch(t, h.CodeBare, "gone-landed") {
		t.Errorf("gone-landed was deleted from origin despite the held lock")
	}
}

func TestCleanupRemoteWarp_MovedTipKeepsTheBranchWithAnError(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := sweepFixture(t)

	res, err := fabricengine.CleanupRemoteWarpWithHookForTest(h.Topology, h.Location, true, map[string]bool{}, func() {
		pushUnlandedLeftover(t, h, "gone-landed", "moved.txt")
	})
	if err != nil {
		t.Fatalf("CleanupRemoteWarp error = %v", err)
	}
	e := remoteWarpEntries(res)["gone-landed"]
	if e.Deleted || e.Error == "" {
		t.Errorf("gone-landed = %+v; want kept with an error after its tip moved", e)
	}
	if !originHasBranch(t, h.CodeBare, "gone-landed") {
		t.Errorf("gone-landed was deleted despite the moved tip")
	}
}
