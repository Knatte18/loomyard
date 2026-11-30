// checkout_anchor_integration_test.go covers the anchor checks Checkout makes before it switches anything.
// It refuses a target anchored elsewhere, and a worktree whose own anchor is empty or mid-change.
// A target with no weft branch yet is forked, not refused.
// The target is a second pair, re-anchored with hubforge.ReanchorPair and then parked.
// Parking detaches both worktrees, so the pair's branches are free to check out elsewhere.
//
// The package's single TestMain lives in testmain_test.go.

package fabricengine_test

import (
	"errors"
	"maps"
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
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// newCheckoutHub builds a "." hub whose prime warp tracks sub/ before any pair is added.
// That makes sub a tracked directory in every pair's warp.
func newCheckoutHub(t *testing.T) *hubforge.Hub {
	t.Helper()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	gitkit.CommitFile(t, h.PrimeWorktree(), "sub/.keep", "", "track sub")
	return h
}

// parkedPairAt adds the pair slug and moves it to anchor.
// It then detaches both its worktrees, so its branches are free to check out elsewhere.
func parkedPairAt(t *testing.T, h *hubforge.Hub, slug, anchor string) {
	t.Helper()

	hubforge.AddPair(t, h, slug)
	hubforge.ReanchorPair(t, h, slug, anchor)
	gitkit.Git(t, h.PairCodeWorktree(slug), "switch", "--detach")
	gitkit.Git(t, h.PairRecordsSibling(slug), "switch", "--detach")
}

// requireCheckoutLeftAlone fails the test unless the prime still sits on its branches and its _lym junction exists,
// and the checkout recorded no mutation.
func requireCheckoutLeftAlone(t *testing.T, h *hubforge.Hub, res fabriclayout.CheckoutResult, warpBranch, weftBranch string) {
	t.Helper()

	if got := gitkit.CurrentBranch(t, h.PrimeWorktree()); got != warpBranch {
		t.Errorf("warp branch = %q; want %q, nothing switched", got, warpBranch)
	}
	if got := gitkit.CurrentBranch(t, h.PrimeRecords()); got != weftBranch {
		t.Errorf("weft branch = %q; want %q, nothing switched", got, weftBranch)
	}
	if _, err := os.Lstat(filepath.Join(h.PrimeWorktree(), lymdirs.LymDirName)); err != nil {
		t.Errorf("the prime's junction went missing: %v", err)
	}
	if res.Mutated().Len() != 0 {
		t.Errorf("Checkout() mutations = %v; want none", res.Mutated().Entries())
	}
}

// TestCheckout_RefusesAnotherAnchor covers each way Checkout refuses an anchor, and the one where it forks instead.
func TestCheckout_RefusesAnotherAnchor(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	t.Run("A target re-anchored at a directory the warp tracks names the anchor change and its cost", func(t *testing.T) {
		t.Parallel()

		h := newCheckoutHub(t)
		parkedPairAt(t, h, "mover", "sub")
		warpBranch, weftBranch := gitkit.CurrentBranch(t, h.PrimeWorktree()), gitkit.CurrentBranch(t, h.PrimeRecords())

		res, err := h.Topology.Checkout(h.Location, "mover")

		if !errors.Is(err, fabricengine.ErrAnchorChange) {
			t.Fatalf("Checkout() error = %v; want it to wrap ErrAnchorChange", err)
		}
		for _, want := range []string{"lym fabric anchor --set sub", "shared by every machine that checks it out", "run the checkout again"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("Checkout() error = %q; want it to contain %q", err, want)
			}
		}
		if strings.Contains(err.Error(), "update this warp checkout") {
			t.Errorf("Checkout() error = %q; want no warp update, since sub is tracked here", err)
		}
		requireCheckoutLeftAlone(t, h, res, warpBranch, weftBranch)
	})

	t.Run("A target re-anchored at a directory only its warp branch tracks names the warp update first", func(t *testing.T) {
		t.Parallel()

		h := newCheckoutHub(t)
		parkedPairAt(t, h, "mover", "only-there")
		warpBranch, weftBranch := gitkit.CurrentBranch(t, h.PrimeWorktree()), gitkit.CurrentBranch(t, h.PrimeRecords())

		res, err := h.Topology.Checkout(h.Location, "mover")

		if !errors.Is(err, fabricengine.ErrAnchorChange) {
			t.Fatalf("Checkout() error = %v; want it to wrap ErrAnchorChange", err)
		}
		update, anchorChange := strings.Index(err.Error(), "first update this warp checkout"), strings.Index(err.Error(), "lym fabric anchor --set only-there")
		if update < 0 || anchorChange < 0 || update > anchorChange {
			t.Errorf("Checkout() error = %q; want the warp update named before `lym fabric anchor --set only-there`", err)
		}
		requireCheckoutLeftAlone(t, h, res, warpBranch, weftBranch)
	})

	t.Run("A target pushed from a second clone and never fetched is refused with no local weft branch created", func(t *testing.T) {
		t.Parallel()

		h := newCheckoutHub(t)
		second := hubforge.CloneSecond(t, h)
		hubforge.AddPair(t, second, "remote-mover")
		hubforge.ReanchorPair(t, second, "remote-mover", "sub")
		if _, err := fabricengine.CoalescePushBothAt(second.PairCodeWorktree("remote-mover"), second.PairRecordsSibling("remote-mover"), fabricengine.SyncOptions{}); err != nil {
			t.Fatalf("push the re-anchored pair from the second clone: %v", err)
		}
		warpBranch, weftBranch := gitkit.CurrentBranch(t, h.PrimeWorktree()), gitkit.CurrentBranch(t, h.PrimeRecords())

		res, err := h.Topology.Checkout(h.Location, "remote-mover")

		if !errors.Is(err, fabricengine.ErrAnchorChange) || !strings.Contains(err.Error(), "lym fabric anchor --set sub") {
			t.Fatalf("Checkout() error = %v; want an ErrAnchorChange refusal naming `lym fabric anchor --set sub`", err)
		}
		if gitkit.BranchExists(t, mustRecordsRepoRoot(t, h.Location), fabriclayout.RecordsBranchName("remote-mover")) {
			t.Errorf("a local weft branch for the refused target exists; want none")
		}
		requireCheckoutLeftAlone(t, h, res, warpBranch, weftBranch)
	})

	t.Run("The worktree's own empty marker or move record refuses a checkout at the same anchor", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name  string
			spoil func(t *testing.T, records string)
			want  string
		}{
			{"EmptyMarker", func(t *testing.T, records string) {
				writeFile(t, filepath.Join(records, lymcwd.AnchorFileName), "\n")
			}, lymcwd.AnchorFileName},
			{"MoveRecord", func(t *testing.T, records string) {
				writeMoveRecord(t, records, fabriclayout.MoveRecord{A: ".", B: "sub", Kind: fabriclayout.MoveKindMove, PID: 4242})
			}, "lym fabric anchor"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()

				h := newCheckoutHub(t)
				gitkit.Git(t, h.PrimeWorktree(), "branch", "fresh")
				warpBranch, weftBranch := gitkit.CurrentBranch(t, h.PrimeWorktree()), gitkit.CurrentBranch(t, h.PrimeRecords())
				tt.spoil(t, h.PrimeRecords())

				res, err := h.Topology.Checkout(h.Location, "fresh")

				if !errors.Is(err, fabricengine.ErrAnchorChange) || !strings.Contains(err.Error(), tt.want) {
					t.Fatalf("Checkout() error = %v; want an ErrAnchorChange refusal naming %q", err, tt.want)
				}
				requireCheckoutLeftAlone(t, h, res, warpBranch, weftBranch)
			})
		}
	})

	t.Run("A checkout to a new branch forks its weft branch and succeeds", func(t *testing.T) {
		t.Parallel()

		h := newCheckoutHub(t)
		gitkit.Git(t, h.PrimeWorktree(), "branch", "fresh")

		warpBranch, weftBranch := gitkit.CurrentBranch(t, h.PrimeWorktree()), gitkit.CurrentBranch(t, h.PrimeRecords())

		snapshot, res, err := fabricengine.CheckoutSnapshotForTest(h.Topology, h.Location, "fresh")
		if err != nil {
			t.Fatalf("Checkout() error = %v; want nil, a forked branch inherits the marker", err)
		}

		forked := fabriclayout.RecordsBranchName("fresh")
		if got := gitkit.CurrentBranch(t, h.PrimeRecords()); got != forked {
			t.Errorf("weft branch = %q; want the forked %q", got, forked)
		}
		facts := snapshot.Checkout
		wantRead := map[fabriccore.Field]bool{
			fabriccore.FieldCheckoutGuards: true, fabriccore.FieldCheckoutTarget: true, fabriccore.FieldCheckoutBranches: true,
		}
		if !maps.Equal(facts.Read, wantRead) || facts.CodeBranch != warpBranch || facts.RecordsBranch != weftBranch || !facts.RecordsBranchCreated {
			t.Errorf("facts = %+v; want every field read, the branches %q and %q left and the target's weft branch created", facts, warpBranch, weftBranch)
		}
		var ran []fabriccore.ActionKind
		for _, outcome := range snapshot.Outcomes {
			ran = append(ran, outcome.Action.Kind)
		}
		wantRan := []fabriccore.ActionKind{
			fabriccore.ActionCodeSwitch, fabriccore.ActionRecordsSwitch, fabriccore.ActionJunctionWire, fabriccore.ActionCorrespondenceRefresh,
		}
		if !slices.Equal(ran, wantRan) {
			t.Errorf("actions = %v; want %v", ran, wantRan)
		}
		prime, records := filepath.Base(h.PrimeWorktree()), filepath.Base(h.PrimeRecords())
		wantEntries := []fabriclayout.Mutation{
			{Kind: fabriclayout.KindWorktreeSwitched, Target: prime, Detail: "fresh"},
			{Kind: fabriclayout.KindWorktreeSwitched, Target: records, Detail: forked},
			{Kind: fabriclayout.KindBranchCreated, Target: forked, Detail: "side=records repo=" + filepath.ToSlash(h.PrimeRecords())},
		}
		if got := res.Mutated().Entries(); !slices.Equal(got, wantEntries) {
			t.Errorf("entries = %#v; want %#v", got, wantEntries)
		}
	})
}
