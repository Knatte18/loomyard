// pairbranch_integration_test.go covers a branch prefix set while pairs made under the empty prefix are live:
// a pair is read from its own worktrees, local branches and origin.
// Remove, discard and the pair's name lookups reach it by the branches it was made under.
// A new pair gets the prefixed branch.
// Package fabricengine_test; shares the single TestMain in testmain_test.go.

package fabricengine_test

import (
	"os"
	"reflect"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// laterBranchPrefix is the fabric.branch_prefix the tests set after their pairs were made under the empty prefix.
const laterBranchPrefix = "hanf/"

// earlierBranchPrefix is a non-empty fabric.branch_prefix a pair was made under before the prefix changed to another.
const earlierBranchPrefix = "earlier/"

// topologyWithPrefix returns a Topology over l's hub config with fabric.branch_prefix set to prefix.
// It models a prefix changed after the hub's pairs were made.
func topologyWithPrefix(t *testing.T, l *lymcwd.Location, prefix string) *fabricengine.Topology {
	t.Helper()

	cfg, err := fabricengine.LoadConfig(fabricengine.ConfigDirs(l))
	if err != nil {
		t.Fatalf("LoadConfig() error = %v", err)
	}
	cfg.BranchPrefix = prefix
	return fabricengine.NewTopology(cfg)
}

// pairOnOriginOnly makes slug's pair under the empty prefix and removes it locally.
// Both its branches stay on origin.
// It returns the hub with a Topology whose fabric.branch_prefix is laterBranchPrefix.
func pairOnOriginOnly(t *testing.T, slug string) (*hubforge.Hub, *fabricengine.Topology) {
	t.Helper()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPair(t, h, slug)
	recordsBranch := fabriclayout.RecordsBranchName(slug)
	gitkit.MustRun(t, h.PairCodeWorktree(slug), "git", "push", "origin", slug)
	gitkit.MustRun(t, h.PrimeRecords(), "git", "push", "origin", recordsBranch)
	if _, err := h.Topology.Remove(h.Location, slug, false, false, ""); err != nil {
		t.Fatalf("Remove(%q) under the empty prefix: %v", slug, err)
	}
	if parts, err := h.Topology.PairParts(h.Location, slug); err != nil || parts.Any() {
		t.Fatalf("PairParts(%q) = %+v, %v after the local removal; want nothing left locally", slug, parts, err)
	}
	if !gitkit.BranchExists(t, h.CodeBare, slug) || !gitkit.BranchExists(t, h.RecordsBare, recordsBranch) {
		t.Fatalf("origin lacks a branch of %q after the local removal; want both", slug)
	}
	return h, topologyWithPrefix(t, h.Location, laterBranchPrefix)
}

// TestBranchPrefixChange_PairWithNothingLeftLocally pins that a pair left with only origin branches:
// made under the empty prefix is still found and torn down by its bare-slug names once fabric.branch_prefix is set.
func TestBranchPrefixChange_PairWithNothingLeftLocally(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	t.Run("RemoveDeletesTheBareSlugBranchesOnOrigin", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			slug string
		}{
			{"NothingLeftLocally", "pn-remove"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()

				h, top := pairOnOriginOnly(t, tt.slug)
				recordsBranch := fabriclayout.RecordsBranchName(tt.slug)

				res, err := top.Remove(h.Location, tt.slug, false, true, "")
				if err != nil {
					t.Fatalf("Remove(%q, remote) error = %v", tt.slug, err)
				}
				if res.SiblingBranch != recordsBranch {
					t.Errorf("Remove(%q).SiblingBranch = %q; want the bare records name %q", tt.slug, res.SiblingBranch, recordsBranch)
				}
				if gitkit.BranchExists(t, h.CodeBare, tt.slug) {
					t.Errorf("task branch %q still on origin after Remove with remote; want it deleted", tt.slug)
				}
				if gitkit.BranchExists(t, h.RecordsBare, recordsBranch) {
					t.Errorf("records branch %q still on origin after Remove with remote; want it deleted", recordsBranch)
				}
			})
		}
	})

	t.Run("DiscardDeletesTheBareSlugTaskBranchOnOrigin", func(t *testing.T) {
		t.Parallel()

		const slug = "pn-discard"
		h, top := pairOnOriginOnly(t, slug)

		res, err := top.DiscardTaskBranch(h.Location, slug, "")
		if err != nil {
			t.Fatalf("DiscardTaskBranch(%q) error = %v", slug, err)
		}
		if !res.OriginDeleted || gitkit.BranchExists(t, h.CodeBare, slug) {
			t.Errorf("DiscardTaskBranch(%q) OriginDeleted = %v; want the bare-slug task branch deleted on origin", slug, res.OriginDeleted)
		}
	})
}

// TestPairTaskBranch_ReadsThePairItself pins what PairTaskBranch reads on a real pair.
// The pair is made under the empty prefix, and fabric.branch_prefix is set afterwards.
func TestPairTaskBranch_ReadsThePairItself(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const slug = "pt-pair"

	// The snapshot shows which fields a real read asked: the local name stops the flow before origin,
	// and a name that answers first is the one recorded.
	t.Run("ALocalNameAnswersWithoutAskingOrigin", func(t *testing.T) {
		t.Parallel()

		h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
		hubforge.AddPair(t, h, slug)
		removePairWorktreesByHand(t, h, slug)
		gitkit.MustRun(t, h.PrimeWorktree(), "git", "branch", laterBranchPrefix+slug)

		top := topologyWithPrefix(t, h.Location, laterBranchPrefix)
		snapshot, err := fabricengine.PairBranchSnapshotForTest(top, h.Location, slug)
		if err != nil {
			t.Fatalf("PairBranchSnapshotForTest(%q) error = %v", slug, err)
		}
		facts := snapshot.PairBranch
		if want := laterBranchPrefix + slug; facts.LocalName != want {
			t.Errorf("LocalName = %q; want the first name %q, though the bare branch exists too", facts.LocalName, want)
		}
		wantRead := map[fabriccore.Field]bool{
			fabriccore.FieldPairTaskWorktree: true, fabriccore.FieldPairRecordsWorktree: true, fabriccore.FieldPairLocalBranches: true,
		}
		if !reflect.DeepEqual(facts.Read, wantRead) || slices.Contains(snapshot.Phases, fabriccore.PhaseOrigin) {
			t.Errorf("fields read = %v, phases %v; want the local fields only", facts.Read, snapshot.Phases)
		}
	})

	// A half-torn pair whose records repository cannot be resolved stays readable:
	// the records step is skipped and a local branch names the pair.
	// The anchor directory is deleted from the prime worktree,
	// so the worktree list RecordsRepoRoot resolves through cannot run.
	t.Run("UnresolvableRecordsRepositoryLeavesTheLocalBranchStep", func(t *testing.T) {
		t.Parallel()

		h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "backend"})
		hubforge.AddPair(t, h, slug)
		gitkit.MustRun(t, h.PrimeWorktree(), "git", "worktree", "remove", "--force", h.PairCodeWorktree(slug))
		if err := os.RemoveAll(h.Location.AnchorPath()); err != nil {
			t.Fatalf("delete the anchor directory: %v", err)
		}
		if _, err := fabricengine.RecordsRepoRoot(h.Location); err == nil {
			t.Fatalf("RecordsRepoRoot() error = nil; want the records repository unresolvable")
		}

		top := topologyWithPrefix(t, h.Location, laterBranchPrefix)
		if got, err := top.PairTaskBranch(h.Location, slug); err != nil || got != slug {
			t.Errorf("PairTaskBranch(%q) = %q, %v; want %q", slug, got, err, slug)
		}
		if _, err := top.PairParts(h.Location, slug); err != nil {
			t.Errorf("PairParts(%q) error = %v; want none", slug, err)
		}
	})
}

// pairOnOriginUnderPrefixes makes slug's pair and removes it locally.
// Origin holds its two branches under each of prefixes and not under the bare slug.
// It returns the hub with a Topology whose fabric.branch_prefix is laterBranchPrefix, a prefix none of the pairs carries.
func pairOnOriginUnderPrefixes(t *testing.T, slug string, prefixes ...string) (*hubforge.Hub, *fabricengine.Topology) {
	t.Helper()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPair(t, h, slug)
	recordsBranch := fabriclayout.RecordsBranchName(slug)
	gitkit.MustRun(t, h.PairCodeWorktree(slug), "git", "push", "origin", slug)
	gitkit.MustRun(t, h.PrimeRecords(), "git", "push", "origin", recordsBranch)
	for _, prefix := range prefixes {
		gitkit.MustRun(t, h.PairCodeWorktree(slug), "git", "push", "origin", slug+":refs/heads/"+prefix+slug)
		gitkit.MustRun(t, h.PrimeRecords(), "git", "push", "origin",
			recordsBranch+":refs/heads/"+fabriclayout.RecordsBranchName(prefix+slug))
	}
	// The pair goes by hand, not through Remove, which would archive its records and so end the pair's life.
	removePairWorktreesByHand(t, h, slug)
	gitkit.MustRun(t, h.PrimeWorktree(), "git", "branch", "-D", slug)
	gitkit.MustRun(t, h.PrimeRecords(), "git", "branch", "-D", recordsBranch)
	if parts, err := h.Topology.PairParts(h.Location, slug); err != nil || parts.Any() {
		t.Fatalf("PairParts(%q) = %+v, %v after the local removal; want nothing left locally", slug, parts, err)
	}
	gitkit.Git(t, h.CodeBare, "branch", "-D", slug)
	gitkit.Git(t, h.RecordsBare, "branch", "-D", recordsBranch)
	return h, topologyWithPrefix(t, h.Location, laterBranchPrefix)
}

// TestBranchPrefixChange_PairMadeUnderAnotherMachinesPrefix pins two behaviors for a pair whose branches origin holds.
// The prefix they carry is one the current machine does not use.
// The pair is found by its slug and re-adopted on its own branch.
func TestBranchPrefixChange_PairMadeUnderAnotherMachinesPrefix(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	t.Run("OneOtherPrefixIsFoundAndReAdopted", func(t *testing.T) {
		t.Parallel()

		const slug = "pm-readopt"
		h, top := pairOnOriginUnderPrefixes(t, slug, earlierBranchPrefix)
		want := earlierBranchPrefix + slug

		if got, err := top.PairTaskBranchOrOrigin(h.Location, slug); err != nil || got != want {
			t.Errorf("PairTaskBranchOrOrigin(%q) = %q, %v; want %q", slug, got, err, want)
		}
		if _, err := top.Add(h.Location, slug, fabricengine.AddOptions{AdoptLocal: true, AdoptOnly: true}); err != nil {
			t.Fatalf("Add(%q, AdoptOnly) error = %v", slug, err)
		}
		if !gitkit.BranchExists(t, h.PrimeWorktree(), want) {
			t.Errorf("Add(%q, AdoptOnly) left no local branch %q; want the pair re-made on it", slug, want)
		}
		if gitkit.BranchExists(t, h.PrimeWorktree(), laterBranchPrefix+slug) {
			t.Errorf("Add(%q, AdoptOnly) made the branch %q; want the pair's own branch only", slug, laterBranchPrefix+slug)
		}
	})

	t.Run("TwoOtherPrefixesAreRefused", func(t *testing.T) {
		t.Parallel()

		const slug = "pm-ambiguous"
		h, top := pairOnOriginUnderPrefixes(t, slug, earlierBranchPrefix, "second/")
		if got, err := top.PairTaskBranchOrOrigin(h.Location, slug); err == nil {
			t.Errorf("PairTaskBranchOrOrigin(%q) = %q, nil; want an error naming both candidates", slug, got)
		}
	})
}
