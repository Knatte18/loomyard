// add_adoptlocal_integration_test.go covers Add with AddOptions.AdoptLocal over a hubforge hub.
// It checks adopting an unmarked local branch and the refusal without the flag.
//
// Package fabricengine_test; shares the single TestMain in testmain_test.go.

package fabricengine_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestAdd_AdoptLocal(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	l := h.Location
	prime := h.PrimeWorktree()
	defaultBranch := gitOut(t, prime, "rev-parse", "--abbrev-ref", "HEAD")
	addAdopting := func(acting *lymcwd.Location, slug string) (fabriclayout.AddResult, error) {
		return h.Topology.Add(acting, slug, fabricengine.AddOptions{SkipPush: true, AdoptLocal: true})
	}
	// branchPrefix is what a pair's slug is prefixed with to name its warp branch.
	probe := hubforge.AddPairWith(t, h, "probe", fabricengine.AddOptions{SkipPush: true})
	branchPrefix := strings.TrimSuffix(probe.Branch, "probe")

	// commitOnNewBranch makes branch with one commit on top of the default branch, leaving the prime on the default branch.
	commitOnNewBranch := func(t *testing.T, branch string) string {
		t.Helper()
		gitOut(t, prime, "switch", "-c", branch)
		gitkit.CommitFile(t, prime, branch+".txt", branch+"\n", "commit on "+branch)
		sha := gitOut(t, prime, "rev-parse", "HEAD")
		gitOut(t, prime, "switch", defaultBranch)
		return sha
	}

	t.Run("adopts an unmarked local branch only when asked", func(t *testing.T) {
		const slug = "x"
		commit := commitOnNewBranch(t, branchPrefix+slug)

		_, err := h.Topology.Add(l, slug, fabricengine.AddOptions{SkipPush: true})
		var exists *fabricengine.ErrBranchExists
		if !errors.As(err, &exists) {
			t.Fatalf("Add(%q) without AdoptLocal error = %v; want *ErrBranchExists", slug, err)
		}
		// A removal leaves the warp branch behind, so the refusal names every way past it.
		for _, want := range []string{"already exists", "lym fabric checkout " + branchPrefix + slug, "git branch -D " + branchPrefix + slug, "lym fabric add <slug> --adopt-local"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("Add(%q) error = %q; want substring %q", slug, err, want)
			}
		}

		if _, err := addAdopting(l, slug); err != nil {
			t.Fatalf("Add(%q, AdoptLocal): %v", slug, err)
		}
		if got := gitOut(t, fabricengine.WorktreePath(l, slug), "rev-parse", "HEAD"); got != commit {
			t.Errorf("adopted pair HEAD = %s; want the branch's commit %s", got, commit)
		}
		origin, found, err := fabricengine.ReadOriginFor(l, slug)
		if err != nil || !found {
			t.Fatalf("ReadOriginFor(%q) = (%+v, %v, %v); want a record", slug, origin, found, err)
		}
		want := fabriclayout.Origin{ParentBranch: defaultBranch, ParentWorktree: l.WorktreeName}
		if origin != want {
			t.Errorf("adopted pair origin record = %+v; want %+v", origin, want)
		}
	})
}
