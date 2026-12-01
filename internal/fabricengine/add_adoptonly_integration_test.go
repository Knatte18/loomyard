// add_adoptonly_integration_test.go covers Add under AddOptions.AdoptOnly over hubforge hubs.
// It checks re-making a live pair whose task worktree is gone.
// It checks the typed answer for a pair that cannot be re-made, and the reuse of a records worktree that stands.
//
// Package fabricengine_test; shares the single TestMain in testmain_test.go.

package fabricengine_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// adoptOnlyOptions are the options batten's resume passes: it adopts the local branch and forks nothing.
var adoptOnlyOptions = fabricengine.AddOptions{AdoptLocal: true, AdoptOnly: true}

// pushedAdoptPair returns a hub holding slug's pair with both branches pushed.
func pushedAdoptPair(t *testing.T, slug string) *hubforge.Hub {
	t.Helper()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPairWith(t, h, slug, fabricengine.AddOptions{})
	return h
}

// dropTaskWorktree removes slug's task worktree and leaves its local branch.
func dropTaskWorktree(h *hubforge.Hub, slug string) {
	mustGit(h.PrimeWorktree(), "worktree", "remove", "--force", fabricengine.WorktreePath(h.Location, slug))
}

// dropRecordsWorktree removes slug's records worktree and its local weft branch.
func dropRecordsWorktree(h *hubforge.Hub, slug string) {
	mustGit(h.PrimeRecords(), "worktree", "remove", "--force", fabricengine.RecordsWorktreePath(h.Location, slug))
	mustGit(h.PrimeRecords(), "branch", "-D", fabriclayout.RecordsBranchName(slug))
}

// goneLocally returns a hub whose pushed slug pair has lost both worktrees and local branches, which remain on origin.
func goneLocally(t *testing.T, slug string) *hubforge.Hub {
	t.Helper()

	h := pushedAdoptPair(t, slug)
	dropTaskWorktree(h, slug)
	dropRecordsWorktree(h, slug)
	mustGit(h.PrimeWorktree(), "branch", "-D", slug)
	return h
}

// addAdoptOnly runs the adopt-only Add of slug.
func addAdoptOnly(h *hubforge.Hub, slug string) (fabriclayout.AddResult, error) {
	return h.Topology.Add(h.Location, slug, adoptOnlyOptions)
}

// requireRemade asserts slug's task worktree stands on the task branch and its records worktree on the weft branch.
func requireRemade(t *testing.T, h *hubforge.Hub, slug string) {
	t.Helper()

	if got := gitkit.CurrentBranch(t, fabricengine.WorktreePath(h.Location, slug)); got != slug {
		t.Errorf("task worktree branch = %q; want %q", got, slug)
	}
	if got, want := gitkit.CurrentBranch(t, fabricengine.RecordsWorktreePath(h.Location, slug)), fabriclayout.RecordsBranchName(slug); got != want {
		t.Errorf("records worktree branch = %q; want %q", got, want)
	}
}

func TestAdd_AdoptOnly(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	t.Run("re-makes a pair whose worktrees and local branches are gone", func(t *testing.T) {
		t.Parallel()

		const slug = "gone"
		h := goneLocally(t, slug)

		if _, err := addAdoptOnly(h, slug); err != nil {
			t.Fatalf("Add: %v", err)
		}

		requireRemade(t, h, slug)
		if _, found, err := fabricengine.ReadOriginFor(h.Location, slug); err != nil || !found {
			t.Errorf("ReadOriginFor = (found %v, %v); want the pair's run records back", found, err)
		}
	})

	t.Run("re-makes a pair over a kept local branch whose worktree registration is stale", func(t *testing.T) {
		t.Parallel()

		const slug = "stale-reg"
		h := pushedAdoptPair(t, slug)
		dropRecordsWorktree(h, slug)
		tip := gitkit.RevParse(t, h.PrimeWorktree(), slug)
		if err := os.RemoveAll(fabricengine.WorktreePath(h.Location, slug)); err != nil {
			t.Fatalf("delete the task worktree by hand: %v", err)
		}
		if err := fabricengine.PruneRegistrations(h.Location); err != nil {
			t.Fatalf("PruneRegistrations: %v", err)
		}

		if _, err := addAdoptOnly(h, slug); err != nil {
			t.Fatalf("Add: %v", err)
		}

		requireRemade(t, h, slug)
		if got := gitkit.RevParse(t, fabricengine.WorktreePath(h.Location, slug), "HEAD"); got != tip {
			t.Errorf("task worktree HEAD = %s; want the kept branch's tip %s", got, tip)
		}
	})

	t.Run("re-makes a beam's pair at the anchor its weft records", func(t *testing.T) {
		t.Parallel()

		const slug = "beam"
		h := newAtAnchorHub(t)
		hubforge.AddPairWith(t, h, slug, fabricengine.AddOptions{Anchor: "y", Beam: true})
		dropTaskWorktree(h, slug)
		dropRecordsWorktree(h, slug)
		mustGit(h.PrimeWorktree(), "branch", "-D", slug)

		if _, err := addAdoptOnly(h, slug); err != nil {
			t.Fatalf("Add: %v", err)
		}

		requireWeftAtY(t, h, slug)
	})

	t.Run("re-makes a pair from a prime that a forking add would refuse", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name  string
			spoil func(t *testing.T, h *hubforge.Hub)
		}{
			{"tracked dirt", func(t *testing.T, h *hubforge.Hub) {
				t.Helper()
				tracked := gitkit.LsFiles(t, h.PrimeWorktree())[0]
				if err := os.WriteFile(filepath.Join(h.PrimeWorktree(), tracked), []byte("dirt\n"), 0o644); err != nil {
					t.Fatalf("dirty %s: %v", tracked, err)
				}
			}},
			{"a detached HEAD", func(t *testing.T, h *hubforge.Hub) {
				t.Helper()
				mustGit(h.PrimeWorktree(), "checkout", "--detach")
			}},
			{"an empty anchor marker", func(t *testing.T, h *hubforge.Hub) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(h.PrimeRecords(), lymcwd.AnchorFileName), nil, 0o644); err != nil {
					t.Fatalf("empty the anchor marker: %v", err)
				}
			}},
			{"a standing anchor move record", func(t *testing.T, h *hubforge.Hub) {
				t.Helper()
				writeMoveRecord(t, h.PrimeRecords(), fabriclayout.MoveRecord{A: ".", B: "sub", Kind: fabriclayout.MoveKindMove, PID: 4242})
			}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()

				const slug = "spoiled-prime"
				h := goneLocally(t, slug)
				tt.spoil(t, h)

				if _, err := addAdoptOnly(h, slug); err != nil {
					t.Fatalf("Add over a prime with %s: %v", tt.name, err)
				}

				requireRemade(t, h, slug)
			})
		}
	})

	t.Run("answers a weft an archive tag covers with ErrNotLive and creates nothing", func(t *testing.T) {
		t.Parallel()

		const slug = "stopped"
		h := removedPair(t, slug)

		_, err := addAdoptOnly(h, slug)

		if !errors.Is(err, fabricengine.ErrPairNotLive) {
			t.Fatalf("Add error = %v; want it to match ErrPairNotLive", err)
		}
		var notLive *fabricengine.ErrNotLive
		if want := fabriclayout.RecordsBranchName(slug); !errors.As(err, &notLive) || notLive.Branch != want || !notLive.Records {
			t.Errorf("Add error = %#v; want *ErrNotLive{Branch: %q, Records: true}", err, want)
		}
		requireNothingCreated(t, h, slug)
	})

	t.Run("reuses a records worktree and fast-forwards its weft branch to origin's tip", func(t *testing.T) {
		t.Parallel()

		const slug = "reuse-behind"
		weftBranch := fabriclayout.RecordsBranchName(slug)
		h := pushedAdoptPair(t, slug)
		dropTaskWorktree(h, slug)
		pushCommitToOrigin(t, h.RecordsBare, weftBranch)
		marker := filepath.Join(fabricengine.RecordsWorktreePath(h.Location, slug), "reused.marker")
		if err := os.WriteFile(marker, []byte("x"), 0o644); err != nil {
			t.Fatalf("write the marker file: %v", err)
		}

		if _, err := addAdoptOnly(h, slug); err != nil {
			t.Fatalf("Add: %v", err)
		}

		requireRemade(t, h, slug)
		if _, err := os.Stat(marker); err != nil {
			t.Errorf("the reused records worktree lost its untracked file: %v", err)
		}
		if got, want := gitkit.RevParse(t, fabricengine.RecordsWorktreePath(h.Location, slug), "HEAD"), gitkit.RevParse(t, h.RecordsBare, weftBranch); got != want {
			t.Errorf("weft branch = %s; want origin's tip %s", got, want)
		}
	})
}
