// mergestate_integration_test.go covers the on-disk merge-state record.
// It tests the save and load roundtrip, absence, and delete idempotence against a real hubforge pair.

package fabricengine_test

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// newMergeStateFixture builds a fresh hubforge pair and the *Fabric handle over its prime warp and weft worktrees.
// Every test in this file uses it to drive the merge-state record and foreign-probe helpers.
func newMergeStateFixture(t *testing.T) (f *fabricengine.Fabric, h *hubforge.Hub) {
	t.Helper()

	h = hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	f = fabricengine.NewFabricForTest(t, h.PrimeWorktree(), h.PrimeRecords())
	return f, h
}

// assertNoZeroFields fails the test for any field of v, a struct value, that holds its type's zero value.
// It keeps a whole-record roundtrip assertion honest as the record grows fields.
func assertNoZeroFields(t *testing.T, label string, v any) {
	t.Helper()

	value := reflect.ValueOf(v)
	typ := value.Type()
	for i := 0; i < typ.NumField(); i++ {
		if value.Field(i).IsZero() {
			t.Errorf("%s.%s is the zero value; populate every field or the roundtrip assertion cannot detect that field failing to roundtrip", label, typ.Field(i).Name)
		}
	}
}

// TestMergeState_Record drives the on-disk merge-state record through one pair, in this order:
// the save->load roundtrip preserves every field;
// the record lands at <weft gitdir>/fabric-merge.json, and git status on both sides does not show it;
// and deleteMergeState removes a saved record and tolerates a second call against an absent one.
// The steps run serially on one fixture, each starting from the record state the step before left.
//
//lym:seam internal/fabricengine#MergeStateForTest
//testtiming:keep the merge-state record kept out of git status on both the warp and the weft; coverage of its blocks by other tests does not show an assertion of this
func TestMergeState_Record(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	f, h := newMergeStateFixture(t)

	t.Run("save and load roundtrip preserves every field", func(t *testing.T) {
		want := fabricengine.MergeStateForTest{
			Verb:          "merge-in",
			Source:        "some-branch",
			Squash:        true,
			Message:       "a merge message",
			WarpStart:     "warpstartsha",
			WeftStart:     "weftstartsha",
			WarpSource:    "warpsourcesha",
			WeftSource:    "weftsourcesha",
			WarpOutcome:   "staged",
			WeftOutcome:   "conflicted",
			WarpCommitted: "warpcommittedsha",
			WeftCommitted: "weftcommittedsha",
			StartedAt:     time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		}

		// "EveryField" is only true if want populates every field with a non-zero value.
		// A field added to the record and left out of want would roundtrip zero-to-zero and pass,
		// so the test would stay green while the property it names goes unchecked.
		assertNoZeroFields(t, "want", want)

		if err := fabricengine.SaveMergeStateForTest(f, want); err != nil {
			t.Fatalf("SaveMergeStateForTest() error = %v", err)
		}

		got, found, err := fabricengine.LoadMergeStateForTest(f)
		if err != nil {
			t.Fatalf("LoadMergeStateForTest() error = %v", err)
		}
		if !found {
			t.Fatal("LoadMergeStateForTest() found = false; want true after save")
		}
		if !got.StartedAt.Equal(want.StartedAt) {
			t.Errorf("LoadMergeStateForTest().StartedAt = %v; want %v", got.StartedAt, want.StartedAt)
		}
		got.StartedAt = want.StartedAt // time.Time equality via == is unreliable across encode/decode; compared above.
		if got != want {
			t.Errorf("LoadMergeStateForTest() = %+v; want %+v", got, want)
		}

		path, err := fabricengine.MergeStatePathForTest(f)
		if err != nil {
			t.Fatalf("MergeStatePathForTest() error = %v", err)
		}
		weftGitDir, err := fabricengine.WeftGitDirForTest(f)
		if err != nil {
			t.Fatalf("WeftGitDirForTest() error = %v", err)
		}
		wantPath := filepath.Join(weftGitDir, "fabric-merge.json")
		if path != wantPath {
			t.Errorf("MergeStatePathForTest() = %q; want %q", path, wantPath)
		}

		assertMergeStateFileInvisibleToGit(t, "warp", h.PrimeWorktree())
		assertMergeStateFileInvisibleToGit(t, "weft", h.PrimeRecords())
	})

	t.Run("delete removes the record and tolerates a second call", func(t *testing.T) {
		if err := fabricengine.SaveMergeStateForTest(f, fabricengine.MergeStateForTest{Verb: "merge", Source: "x"}); err != nil {
			t.Fatalf("SaveMergeStateForTest() error = %v", err)
		}

		if err := fabricengine.DeleteMergeStateForTest(f); err != nil {
			t.Fatalf("DeleteMergeStateForTest() first call error = %v", err)
		}
		if exists, err := fabricengine.MergeRecordExistsForTest(f); err != nil || exists {
			t.Fatalf("MergeRecordExistsForTest() after delete = (%v, %v); want (false, nil)", exists, err)
		}

		if err := fabricengine.DeleteMergeStateForTest(f); err != nil {
			t.Fatalf("DeleteMergeStateForTest() second call (already absent) error = %v; want nil (tolerates absence)", err)
		}
	})
}

// assertMergeStateFileInvisibleToGit fails the test if `git status --porcelain` in dir mentions mergeStateFileName.
// That means saving the record produced a visible git-status entry.
// It does not require dir to be otherwise clean.
// A prime weft worktree can carry its own untracked scaffolding, such as the _lym junction target.
// That scaffolding is independent of the merge-state record.
func assertMergeStateFileInvisibleToGit(t *testing.T, label, dir string) {
	t.Helper()

	out := gitkit.GitStatusPorcelain(t, dir)
	if strings.Contains(out, "fabric-merge.json") {
		t.Errorf("git status --porcelain in %s worktree %s = %q; want no mention of fabric-merge.json (the merge-state record must be invisible to git)", label, dir, out)
	}
}

// driveConflictedMergeStart builds a divergent "conflict-branch" in dir off the current HEAD.
// It then runs repo.MergeStart against it.
// The merge leaves dir with conflict markers present and the tracked worktree dirty.
// It fails the test unless the merge is classified as conflicted.
func driveConflictedMergeStart(t *testing.T, dir string, repo *gitrepo.Repo) {
	t.Helper()

	gitkit.MustRun(t, dir, "git", "checkout", "-q", "-b", "conflict-branch")
	gitkit.CommitFile(t, dir, "conflict-target.txt", "branch content", "branch content commit")

	gitkit.MustRun(t, dir, "git", "checkout", "-q", "-")
	gitkit.CommitFile(t, dir, "conflict-target.txt", "main content", "main content commit")

	outcome, err := repo.MergeStart("conflict-branch", false)
	if err != nil {
		t.Fatalf("MergeStart(conflict-branch) error = %v", err)
	}
	if outcome != gitrepo.MergeConflicted {
		t.Fatalf("MergeStart(conflict-branch) outcome = %v; want MergeConflicted", outcome)
	}
}
