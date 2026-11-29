// midmerge_integration_test.go covers MidMerge against a real hubforge pair, one case per state.
// The states are: a clean pair; a fabric-parked pair, with and without remaining conflicts;
// each foreign shape on each side; and a pair that cannot be opened at all.

package fabricengine_test

import (
	"errors"
	"os/exec"
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

//testtiming:keep a clean pair reporting no mid-merge state; coverage of its blocks by other tests does not show an assertion of this
func TestMidMerge_CleanPair_None(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h, _, _, _, _, _ := newMergePairFixture(t, ".")

	got, err := fabricengine.MidMerge(h.Location)
	if err != nil {
		t.Fatalf("MidMerge() error = %v", err)
	}
	if got.Kind != fabriclayout.MidMergeNone || len(got.Conflicts) != 0 || got.Conflicts == nil {
		t.Errorf("MidMerge() = %+v; want MidMergeNone with empty non-nil Conflicts", got)
	}
	if got.Verb != "" || got.Source != "" || got.SourceSHA != "" || got.StartSHA != "" {
		t.Errorf("MidMerge() identity = %+v; want empty on a clean pair", got)
	}
	assertMergeBlocked(t, h.Location, false)
}

func TestMidMerge_FabricParkedWithConflicts_Parked(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h, f, _, _, _, _ := newMergeLayerFixture(t, &clashLayer)
	wantStartSHA := gitkit.RevParse(t, h.PrimeWorktree(), "HEAD")
	wantSourceSHA := gitkit.RevParse(t, h.PrimeWorktree(), "feature")

	res, err := f.MergeIn("feature")
	if err != nil {
		t.Fatalf("MergeIn(feature) error = %v", err)
	}
	if len(res.Conflicts) == 0 {
		t.Fatalf("MergeIn(feature).Conflicts is empty; want a conflict to park on")
	}

	got, err := fabricengine.MidMerge(h.Location)
	if err != nil {
		t.Fatalf("MidMerge() error = %v", err)
	}
	if got.Kind != fabriclayout.MidMergeParked {
		t.Errorf("MidMerge().Kind = %v; want MidMergeParked", got.Kind)
	}
	if !reflect.DeepEqual(got.Conflicts, res.Conflicts) {
		t.Errorf("MidMerge().Conflicts = %v; want MergeIn's own %v", got.Conflicts, res.Conflicts)
	}
	if got.Verb != "merge-in" || got.Source != "feature" || got.StartSHA != wantStartSHA || got.SourceSHA != wantSourceSHA {
		t.Errorf("MidMerge() identity = (%q, %q, start %q, source %q); want (merge-in, feature, start %q, source %q)", got.Verb, got.Source, got.StartSHA, got.SourceSHA, wantStartSHA, wantSourceSHA)
	}
	assertMergeBlocked(t, h.Location, true)

	fromFabric, err := f.MidMerge()
	if err != nil {
		t.Fatalf("Fabric.MidMerge() error = %v", err)
	}
	if !reflect.DeepEqual(fromFabric, got) {
		t.Errorf("Fabric.MidMerge() = %+v; want MidMerge(location) = %+v", fromFabric, got)
	}
}

// foreignShape names one of three git-level merge states that fabric did not start.
// Each state is seen by a different subset of the probes that detect a foreign merge:
// the MERGE_HEAD file and the unmerged index entries.
// The states shapeMergeHeadOnly and shapeConflictedIndexOnly are each seen by one probe alone,
// so they are what make each probe load-bearing.
type foreignShape int

const (
	// shapeConflictedAndMergeHead is an ordinary conflicted `git merge`: MERGE_HEAD live and unmerged index entries.
	// Either probe alone sees it, which is why it cannot pin either one.
	shapeConflictedAndMergeHead foreignShape = iota
	// shapeMergeHeadOnly is a foreign merge resolved but not concluded: MERGE_HEAD live, no unmerged entries.
	// Only the MERGE_HEAD probe sees it.
	// It is the most dangerous shape, because nothing about the worktree looks wrong.
	shapeMergeHeadOnly
	// shapeConflictedIndexOnly is a conflicted `git merge --squash`: unmerged index entries, no MERGE_HEAD.
	// --squash writes no MERGE_HEAD, so only the conflicted-index probe sees it.
	// Plain cherry-pick and `checkout -m` conflicts land in this same shape.
	shapeConflictedIndexOnly
)

// gitMergeSquashAllowConflict runs a plain `git merge --squash ref` in dir.
// It ignores the nonzero exit that a conflicted squash returns.
// The result is a conflicted index with no MERGE_HEAD, because --squash writes none.
// Only the conflicted-index probe sees that state.
func gitMergeSquashAllowConflict(t *testing.T, dir, ref string) {
	t.Helper()

	cmd := exec.Command("git", "merge", "--squash", ref)
	cmd.Dir = dir
	_ = cmd.Run()
}

func TestMidMerge_ForeignState_EverySideAndShape(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	tests := []struct {
		name   string
		onWeft bool
		shape  foreignShape
	}{
		{name: "WarpConflictedIndexAndMergeHead", onWeft: false, shape: shapeConflictedAndMergeHead},
		{name: "WarpMergeHeadOnlyResolvedNotConcluded", onWeft: false, shape: shapeMergeHeadOnly},
		{name: "WarpConflictedIndexOnlyFromSquash", onWeft: false, shape: shapeConflictedIndexOnly},
		{name: "WeftConflictedIndexAndMergeHead", onWeft: true, shape: shapeConflictedAndMergeHead},
		{name: "WeftMergeHeadOnlyResolvedNotConcluded", onWeft: true, shape: shapeMergeHeadOnly},
		{name: "WeftConflictedIndexOnlyFromSquash", onWeft: true, shape: shapeConflictedIndexOnly},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, f, _, _, _, _ := newMergePairFixture(t, ".")

			dir := h.PrimeWorktree()
			branch, conflictPath := "other", "plain-conflict.txt"
			if tt.onWeft {
				dir = h.PrimeRecords()
				branch, conflictPath = "other-weft", "_lym/plain-conflict.txt"
			}

			setupConflictingDivergence(t, dir, branch, conflictPath)
			if tt.shape == shapeConflictedIndexOnly {
				gitMergeSquashAllowConflict(t, dir, branch)
			} else {
				gitMergeAllowConflict(t, dir, branch)
			}
			if tt.shape == shapeMergeHeadOnly {
				gitkit.MustRun(t, dir, "git", "add", "--", conflictPath)
			}

			want := []string{}
			if tt.shape != shapeMergeHeadOnly {
				want = []string{conflictPath}
			}

			got, err := fabricengine.MidMerge(h.Location)
			if err != nil {
				t.Fatalf("MidMerge() error = %v", err)
			}
			if got.Kind != fabriclayout.MidMergeForeign {
				t.Errorf("MidMerge().Kind = %v; want MidMergeForeign", got.Kind)
			}
			if !reflect.DeepEqual(got.Conflicts, want) {
				t.Errorf("MidMerge().Conflicts = %#v; want %#v", got.Conflicts, want)
			}
			if got.Verb != "" || got.Source != "" || got.SourceSHA != "" || got.StartSHA != "" {
				t.Errorf("MidMerge() identity = %+v; want empty on foreign state", got)
			}
			assertMergeBlocked(t, h.Location, true)
			if inProgress, err := f.MergeInProgress(); err != nil || inProgress {
				t.Errorf("MergeInProgress() with foreign state = (%v, %v); want (false, nil)", inProgress, err)
			}
			var foreign *fabricengine.ErrForeignMergeState
			if _, err := f.MergeAbort(); !errors.As(err, &foreign) {
				t.Errorf("MergeAbort() error = %v; want *fabricengine.ErrForeignMergeState", err)
			}
		})
	}
}

func TestMidMerge_UnopenablePair_Errors(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	l := &lymcwd.Location{RepoName: "ghost", HubPath: t.TempDir(), WorktreeName: "ghost", AnchorRel: "."}

	if _, err := fabricengine.MidMerge(l); err == nil {
		t.Fatalf("MidMerge() over an unopenable pair error = nil; want an error, never MidMergeNone")
	}
}

func assertMergeBlocked(t *testing.T, l *lymcwd.Location, want bool) {
	t.Helper()
	f, err := fabricengine.Open(l)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	got, err := f.MergeBlocked()
	if err != nil {
		t.Fatalf("MergeBlocked() error = %v", err)
	}
	if got != want {
		t.Errorf("MergeBlocked() = %v; want %v", got, want)
	}
}
