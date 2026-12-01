// healthreason_integration_test.go pins what Healthy reads from a real paired fixture.
// The junction shapes on disk must read as the cause the verdict rule expects,
// and an unborn weft branch must read as a verdict, not an abort.
//
// Package fabricengine_test; shares the single TestMain in testmain_test.go.

package fabricengine_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestHealthy_ReadsJunctionShapesFromDisk checks the cause Healthy reads from each junction shape on disk.
// A missing entry, a real directory and a link to another directory each read as their own cause.
func TestHealthy_ReadsJunctionShapesFromDisk(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	tests := []struct {
		name string
		// shape replaces the wired junction at link with the shape under test.
		shape func(t *testing.T, link, wrongTarget string)
		want  fabriclayout.HealthCause
	}{
		{"JunctionMissing", func(t *testing.T, link, wrongTarget string) {}, fabriclayout.CauseJunctionMissing},
		{"NotAJunction", func(t *testing.T, link, wrongTarget string) {
			if err := os.Mkdir(link, 0o755); err != nil {
				t.Fatalf("mkdir real dir in junction's place: %v", err)
			}
		}, fabriclayout.CauseNotAJunction},
		{"JunctionPointsElsewhere", func(t *testing.T, link, wrongTarget string) {
			if err := os.MkdirAll(wrongTarget, 0o755); err != nil {
				t.Fatalf("mkdir wrong target: %v", err)
			}
			if err := fslink.CreateDirLink(link, wrongTarget); err != nil {
				t.Fatalf("seed wrong-target junction: %v", err)
			}
		}, fabriclayout.CauseJunctionPointsElsewhere},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
			l := h.Location
			slug := filepath.Base(h.PrimeWorktree())

			if err := fabricengine.WireJunctions(l, slug, []string{"_lym"}); err != nil {
				t.Fatalf("WireJunctions: %v", err)
			}
			link := fabricengine.WarpLymLinkHere(l)
			if err := fslink.Remove(link); err != nil {
				t.Fatalf("remove junction: %v", err)
			}
			tt.shape(t, link, filepath.Join(filepath.Dir(fabricengine.WeftLymDirFor(l, slug)), "not-the-weft-target"))

			ok, reason, err := fabricengine.Healthy(l)
			if err != nil {
				t.Fatalf("Healthy: %v", err)
			}
			if ok || reason.Cause != tt.want {
				t.Errorf("Healthy = (%v, %+v); want (false, cause %q)", ok, reason, tt.want)
			}
		})
	}
}

// TestHealthy_UnbornWeftBranchIsAVerdictNotAnAbort covers a hub freshly cloned from an empty remote.
// Its weft primary sits on a branch with no commits; there `git rev-parse --abbrev-ref HEAD` exits 128.
// Healthy must classify that state as a verdict, not return a Go error that aborts the preflight.
// The pair is still correctly wired and paired.
//
//testtiming:keep Healthy returning a healthy verdict, not an error, on an unborn weft branch, which the repo-wide-config test never builds
func TestHealthy_UnbornWeftBranchIsAVerdictNotAnAbort(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	l := h.Location

	weftWorktree := fabricengine.RecordsWorktree(l)
	warpBranch := gitkit.CurrentBranch(t, l.WorktreePath())
	weftBranch := fabriclayout.RecordsBranchName(warpBranch)

	// Re-create the pair's weft branch as an orphan so it carries no commits.
	// A clone against an empty remote leaves the weft branch in this shape.
	gitkit.MustRun(t, weftWorktree, "git", "checkout", "--orphan", "unborn-scratch")
	gitkit.MustRun(t, weftWorktree, "git", "branch", "-D", weftBranch)
	gitkit.MustRun(t, weftWorktree, "git", "checkout", "--orphan", weftBranch)

	// The orphan checkouts emptied the weft working tree and took the junction targets with them;
	// re-wiring restores the wiring of a real post-clone hub,
	// so the unborn branch is the only difference from a healthy pair.
	names, err := fabricengine.RepoWiredNames(l)
	if err != nil {
		t.Fatalf("RepoWiredNames: %v", err)
	}
	if err := fabricengine.WireJunctions(l, filepath.Base(l.WorktreePath()), names); err != nil {
		t.Fatalf("re-wire junctions: %v", err)
	}

	ok, reason, err := fabricengine.Healthy(l)
	if err != nil {
		t.Fatalf("Healthy on an unborn weft branch = error %v; want a verdict, not an abort", err)
	}
	if !ok {
		t.Errorf("Healthy = false (reason %+v); want true — the pair is correctly wired and paired", reason)
	}
}
