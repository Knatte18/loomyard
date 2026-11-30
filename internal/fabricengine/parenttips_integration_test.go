// parenttips_integration_test.go proves the code-side reads a parent merge needs:
// ReadParentTips, ChangedPaths and HoldsWork.
// It also covers FastForwardPair's fast-forward-only move and its refusals.
// It reuses buildReconcileFixture and rewriteWarpRemoteHistory from pull_integration_test.go.

package fabricengine_test

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// pushFromSecondClone commits one new file on main in a fresh clone of bareDir and pushes it.
// It returns the SHA of that commit, the new upstream tip.
func pushFromSecondClone(t *testing.T, fixturesDir, bareDir, name string) string {
	t.Helper()

	clone := filepath.Join(fixturesDir, "clone-"+name)
	gitkit.MustRun(t, fixturesDir, "git", "clone", bareDir, clone)
	gitkit.Git(t, clone, "config", "user.email", "test@test.com")
	gitkit.Git(t, clone, "config", "user.name", "Test")
	sha := gitkit.CommitFile(t, clone, name+".txt", name, name)
	gitkit.MustRun(t, clone, "git", "push")
	return sha
}

// TestReadParentTips covers the engine reads behind a branch's relation to its upstream,
// and that an upstream push is seen only when the read fetches.
func TestReadParentTips(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	type env struct {
		f           *fabricengine.Fabric
		warpPath    string
		fixturesDir string
		bareDir     string
	}
	tests := []struct {
		name         string
		branch       string
		fetch        bool
		setup        func(t *testing.T, e env) (wantLocal, wantUpstream string)
		wantRelation fabriclayout.ParentRelation
		// seam reads through the flow's snapshot and asserts what it read.
		seam bool
	}{
		{
			name:   "an upstream push is unseen without a fetch",
			branch: "main",
			setup: func(t *testing.T, e env) (string, string) {
				head := fabricengine.CurrentSHAForTest(t, e.warpPath)
				pushFromSecondClone(t, e.fixturesDir, e.bareDir, "other")
				return head, head
			},
			wantRelation: fabriclayout.ParentEqual,
		},
		{
			name:   "behind after an upstream push",
			branch: "main",
			fetch:  true,
			setup: func(t *testing.T, e env) (string, string) {
				head := fabricengine.CurrentSHAForTest(t, e.warpPath)
				return head, pushFromSecondClone(t, e.fixturesDir, e.bareDir, "other")
			},
			wantRelation: fabriclayout.ParentBehind,
		},
		{
			name:   "diverged after a commit on each side",
			branch: "main",
			fetch:  true,
			seam:   true,
			setup: func(t *testing.T, e env) (string, string) {
				upstream := pushFromSecondClone(t, e.fixturesDir, e.bareDir, "other")
				return gitkit.CommitFile(t, e.warpPath, "local.txt", "local", "local"), upstream
			},
			wantRelation: fabriclayout.ParentDiverged,
		},
		{
			name:   "no upstream for a local-only branch",
			branch: "local-only",
			fetch:  true,
			setup: func(t *testing.T, e env) (string, string) {
				gitkit.Git(t, e.warpPath, "branch", "local-only")
				return fabricengine.CurrentSHAForTest(t, e.warpPath), ""
			},
			wantRelation: fabriclayout.ParentNoUpstream,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fixturesDir := t.TempDir()
			f, warpPath, bareDir, _, _, _, _ := buildReconcileFixture(t, fixturesDir, 1)
			wantLocal, wantUpstream := tc.setup(t, env{f: f, warpPath: warpPath, fixturesDir: fixturesDir, bareDir: bareDir})

			if tc.seam {
				snapshot, err := fabricengine.ReadParentTipsSnapshotForTest(f, tc.fetch)
				if err != nil {
					t.Fatalf("ReadParentTips() error = %v", err)
				}
				wantPhases := []fabriccore.Phase{fabriccore.PhaseOrigin, fabriccore.PhasePreLock}
				if !slices.Equal(snapshot.Phases, wantPhases) {
					t.Errorf("phases read = %v; want %v", snapshot.Phases, wantPhases)
				}
				wantFacts := fabriccore.ParentTipFacts{
					Fetch: true, TipsRead: true, Local: wantLocal, Upstream: wantUpstream, HasUpstream: true,
					BehindRead: true, AheadRead: true,
				}
				if snapshot.ParentTips != wantFacts {
					t.Errorf("facts read = %+v; want %+v", snapshot.ParentTips, wantFacts)
				}
				if got := fabriccore.ParentTipsVerdict(snapshot); got != tc.wantRelation {
					t.Errorf("ParentTipsVerdict() = %q; want %q", got, tc.wantRelation)
				}
				return
			}

			got, err := f.ReadParentTips(tc.branch, tc.fetch)
			if err != nil {
				t.Fatalf("ReadParentTips(%q, %v) error = %v", tc.branch, tc.fetch, err)
			}
			want := fabriclayout.ParentTips{Local: wantLocal, Upstream: wantUpstream, Relation: tc.wantRelation}
			if got != want {
				t.Errorf("ReadParentTips(%q, %v) = %+v; want %+v", tc.branch, tc.fetch, got, want)
			}
		})
	}
}

// TestReadParentTips_MissingBranchIsAnError covers a missing local branch, which the error names.
func TestReadParentTips_MissingBranchIsAnError(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	f, _, _, _, _, _, _ := buildReconcileFixture(t, t.TempDir(), 1)
	got, err := f.ReadParentTips("no-such-branch", false)
	if err == nil {
		t.Fatalf("ReadParentTips(no-such-branch) = %+v, nil; want an error naming the branch", got)
	}
	if !strings.Contains(err.Error(), "no-such-branch") {
		t.Errorf("ReadParentTips(no-such-branch) error = %q; want it to name the branch", err)
	}
}

// TestChangedPaths_NamesExactlyTheCommittedFiles asserts the sorted paths between two commits.
func TestChangedPaths_NamesExactlyTheCommittedFiles(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	f, warpPath, _, _, _, _, _ := buildReconcileFixture(t, t.TempDir(), 1)
	before := fabricengine.CurrentSHAForTest(t, warpPath)
	gitkit.CommitFile(t, warpPath, "z/last.txt", "z", "z")
	after := gitkit.CommitFile(t, warpPath, "a/first.txt", "a", "a")

	got, err := f.ChangedPaths(before, after)
	if err != nil {
		t.Fatalf("ChangedPaths() error = %v", err)
	}
	if want := []string{"a/first.txt", "z/last.txt"}; !slices.Equal(got, want) {
		t.Errorf("ChangedPaths() = %v; want %v", got, want)
	}

	none, err := f.ChangedPaths(after, after)
	if err != nil {
		t.Fatalf("ChangedPaths(same) error = %v", err)
	}
	if len(none) != 0 {
		t.Errorf("ChangedPaths(same) = %v; want none", none)
	}
}

// TestChangedPathsBothSides_NamesRenamesAndRawPaths asserts that a rename is named by both paths.
// It also asserts that a non-ASCII path arrives raw and that an empty range names nothing.
// An unknown ref is an error naming it.
//
//testtiming:keep ChangedPathsBothSides returning a non-ASCII path raw and an empty range as none, which LineChange never asserts
func TestChangedPathsBothSides_NamesRenamesAndRawPaths(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	f, warpPath, _, _, _, _, _ := buildReconcileFixture(t, t.TempDir(), 1)
	first := gitkit.CommitFile(t, warpPath, "internal/x/x.go", "package x", "x")
	gitkit.CommitFile(t, warpPath, "docs/ä.md", "a", "a")
	if err := os.MkdirAll(filepath.Join(warpPath, "tools"), 0o755); err != nil {
		t.Fatalf("mkdir tools: %v", err)
	}
	gitkit.Git(t, warpPath, "mv", "internal/x/x.go", "tools/x.go")
	gitkit.Git(t, warpPath, "commit", "-m", "move")
	head := fabricengine.CurrentSHAForTest(t, warpPath)

	got, err := f.ChangedPathsBothSides(first, head)
	if err != nil {
		t.Fatalf("ChangedPathsBothSides() error = %v", err)
	}
	if want := []string{"docs/ä.md", "internal/x/x.go", "tools/x.go"}; !slices.Equal(got, want) {
		t.Errorf("ChangedPathsBothSides() = %q; want %q", got, want)
	}

	none, err := f.ChangedPathsBothSides(head, head)
	if err != nil {
		t.Fatalf("ChangedPathsBothSides(same) error = %v", err)
	}
	if len(none) != 0 {
		t.Errorf("ChangedPathsBothSides(same) = %q; want none", none)
	}

	if _, err := f.ChangedPathsBothSides("no-such-ref", head); err == nil || !strings.Contains(err.Error(), "no-such-ref") {
		t.Errorf("ChangedPathsBothSides(no-such-ref) error = %v; want one naming the ref", err)
	}
}

// TestLineChange_CountsLinesAndListsPaths asserts the added and deleted line counts of a commit range.
// It also asserts the paths it lists, the text of the added lines, and that an unknown ref is an error naming it.
func TestLineChange_CountsLinesAndListsPaths(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	f, warpPath, _, _, _, _, _ := buildReconcileFixture(t, t.TempDir(), 1)
	gitkit.CommitFile(t, warpPath, "text.txt", "k1\nk2\nk3\nk4\n", "text")
	from := gitkit.CommitFile(t, warpPath, "keep.txt", "unchanged\n", "keep")

	if err := os.WriteFile(filepath.Join(warpPath, "text.txt"), []byte("k1\nk4\nn1\nn2\nn3\n"), 0o644); err != nil {
		t.Fatalf("write text.txt: %v", err)
	}
	if err := os.WriteFile(filepath.Join(warpPath, "blob.bin"), []byte{0, 1, 2, 0, 3}, 0o644); err != nil {
		t.Fatalf("write blob.bin: %v", err)
	}
	gitkit.Git(t, warpPath, "mv", "keep.txt", "moved.txt")
	gitkit.Git(t, warpPath, "add", "-A")
	gitkit.Git(t, warpPath, "commit", "-m", "change")
	to := fabricengine.CurrentSHAForTest(t, warpPath)

	got, err := f.LineChange(from, to)
	if err != nil {
		t.Fatalf("LineChange() error = %v", err)
	}
	if want := []string{"blob.bin", "keep.txt", "moved.txt", "text.txt"}; !slices.Equal(got.Paths, want) {
		t.Errorf("LineChange().Paths = %q; want %q", got.Paths, want)
	}
	if got.Lines != 6 {
		t.Errorf("LineChange().Lines = %d; want 6", got.Lines)
	}
	if want := []string{"n1", "n2", "n3"}; !slices.Equal(got.AddedLines, want) {
		t.Errorf("LineChange().AddedLines = %q; want %q", got.AddedLines, want)
	}

	if _, err := f.LineChange("no-such-ref", to); err == nil || !strings.Contains(err.Error(), "no-such-ref") {
		t.Errorf("LineChange(no-such-ref) error = %v; want one naming the ref", err)
	}
}

// TestFabric_DiffSize asserts the added lines, deleted lines and changed files of a commit range.
// A binary file and a pure rename each count as one file and no lines.
// An unknown ref is an error naming it.
func TestFabric_DiffSize(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	commitAll := func(t *testing.T, warpPath, message string) string {
		t.Helper()
		gitkit.Git(t, warpPath, "add", "-A")
		gitkit.Git(t, warpPath, "commit", "-m", message)
		return fabricengine.CurrentSHAForTest(t, warpPath)
	}
	write := func(t *testing.T, warpPath, name string, content []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(warpPath, name), content, 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	tests := []struct {
		name    string
		setup   func(t *testing.T, warpPath string) (from, to string)
		want    fabriclayout.DiffSize
		wantErr string
	}{
		{
			name: "AddingAndDeletingLinesInTwoFiles",
			setup: func(t *testing.T, warpPath string) (string, string) {
				gitkit.CommitFile(t, warpPath, "a.txt", "a1\na2\na3\n", "a")
				from := gitkit.CommitFile(t, warpPath, "b.txt", "b1\nb2\n", "b")
				write(t, warpPath, "a.txt", []byte("a1\nn1\nn2\n"))
				write(t, warpPath, "b.txt", []byte("b1\nb2\nb3\n"))
				return from, commitAll(t, warpPath, "change")
			},
			want: fabriclayout.DiffSize{LinesAdded: 3, LinesDeleted: 2, FilesChanged: 2},
		},
		{
			name: "BinaryFile",
			setup: func(t *testing.T, warpPath string) (string, string) {
				from := fabricengine.CurrentSHAForTest(t, warpPath)
				write(t, warpPath, "blob.bin", []byte{0, 1, 2, 0, 3})
				return from, commitAll(t, warpPath, "binary")
			},
			want: fabriclayout.DiffSize{FilesChanged: 1},
		},
		{
			name: "PureRename",
			setup: func(t *testing.T, warpPath string) (string, string) {
				from := gitkit.CommitFile(t, warpPath, "keep.txt", "unchanged\n", "keep")
				gitkit.Git(t, warpPath, "mv", "keep.txt", "moved.txt")
				return from, commitAll(t, warpPath, "rename")
			},
			want: fabriclayout.DiffSize{FilesChanged: 1},
		},
		{
			name: "UnknownRef",
			setup: func(t *testing.T, warpPath string) (string, string) {
				return "no-such-ref", fabricengine.CurrentSHAForTest(t, warpPath)
			},
			wantErr: "no-such-ref",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f, warpPath, _, _, _, _, _ := buildReconcileFixture(t, t.TempDir(), 1)
			from, to := tt.setup(t, warpPath)

			got, err := f.DiffSize(from, to)

			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("DiffSize(%s, %s) error = %v; want one naming %q", from, to, err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("DiffSize(%s, %s) error = %v", from, to, err)
			}
			if got != tt.want {
				t.Errorf("DiffSize(%s, %s) = %+v; want %+v", from, to, got, tt.want)
			}
		})
	}
}

// TestCommitLog_ListsTheRangeNewestFirst asserts the range's commits as seven-character SHA prefixes and subjects.
// They list newest first, an empty range gives an empty result, and an unknown ref is an error naming it.
func TestCommitLog_ListsTheRangeNewestFirst(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	f, warpPath, _, _, _, _, _ := buildReconcileFixture(t, t.TempDir(), 1)
	base := fabricengine.CurrentSHAForTest(t, warpPath)
	first := gitkit.CommitFile(t, warpPath, "a.txt", "a", "first change")
	second := gitkit.CommitFile(t, warpPath, "b.txt", "b", "second change")

	got, err := f.CommitLog(base, second)
	if err != nil {
		t.Fatalf("CommitLog() error = %v", err)
	}
	if want := []string{second[:7] + " second change", first[:7] + " first change"}; !slices.Equal(got, want) {
		t.Errorf("CommitLog() = %v; want %v", got, want)
	}

	none, err := f.CommitLog(second, second)
	if err != nil {
		t.Fatalf("CommitLog(same) error = %v", err)
	}
	if len(none) != 0 {
		t.Errorf("CommitLog(same) = %v; want none", none)
	}

	if _, err := f.CommitLog(base, "no-such-ref"); err == nil || !strings.Contains(err.Error(), "no-such-ref") {
		t.Errorf("CommitLog(unknown ref) error = %v; want it to name the ref", err)
	}
}

// TestCommittedFileDiffs_ListsFilesThatExistAtTheBase asserts the listing of modified, deleted and renamed files.
// Each is listed by its base path.
// Each diff holds its own change only, and an added file is not listed.
// A base that does not resolve is an error naming it.
func TestCommittedFileDiffs_ListsFilesThatExistAtTheBase(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	f, warpPath, _, _, _, _, _ := buildReconcileFixture(t, t.TempDir(), 1)
	gitkit.CommitFile(t, warpPath, "mod.txt", "m1\n", "mod")
	gitkit.CommitFile(t, warpPath, "del.txt", "d1\n", "del")
	base := gitkit.CommitFile(t, warpPath, "old.txt", "o1\n", "old")

	gitkit.CommitFile(t, warpPath, "mod.txt", "m2\n", "modify")
	gitkit.Git(t, warpPath, "rm", "del.txt")
	gitkit.Git(t, warpPath, "commit", "-m", "delete")
	gitkit.Git(t, warpPath, "mv", "old.txt", "new.txt")
	gitkit.Git(t, warpPath, "commit", "-m", "rename")
	gitkit.CommitFile(t, warpPath, "added.txt", "a1\n", "add")

	got, err := f.CommittedFileDiffs(base)
	if err != nil {
		t.Fatalf("CommittedFileDiffs() error = %v", err)
	}
	var paths []string
	for _, entry := range got {
		paths = append(paths, entry.Path)
	}
	if want := []string{"del.txt", "mod.txt", "old.txt"}; !slices.Equal(paths, want) {
		t.Fatalf("CommittedFileDiffs() paths = %v; want %v", paths, want)
	}
	wantChanges := [][2]string{{"-d1", ""}, {"-m1", "+m2"}, {"-o1", ""}}
	for i, entry := range got {
		if !strings.Contains(entry.Diff, wantChanges[i][0]) || !strings.Contains(entry.Diff, wantChanges[i][1]) {
			t.Errorf("CommittedFileDiffs() diff of %s = %q; want it to hold %q and %q", entry.Path, entry.Diff, wantChanges[i][0], wantChanges[i][1])
		}
		for j, other := range wantChanges {
			if j != i && strings.Contains(entry.Diff, other[0]) {
				t.Errorf("CommittedFileDiffs() diff of %s = %q; want none of %s's change", entry.Path, entry.Diff, paths[j])
			}
		}
	}

	if _, err := f.CommittedFileDiffs("no-such-ref"); err == nil || !strings.Contains(err.Error(), "no-such-ref") {
		t.Errorf("CommittedFileDiffs(unknown ref) error = %v; want it to name the ref", err)
	}
}

// TestCommitMessages_ListsWholeMessagesNewestFirst asserts the range's full messages come newest first.
// A trailer paragraph is kept.
// An unresolvable ref is an error naming it.
func TestCommitMessages_ListsWholeMessagesNewestFirst(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	f, warpPath, _, _, _, _, _ := buildReconcileFixture(t, t.TempDir(), 1)
	base := fabricengine.CurrentSHAForTest(t, warpPath)
	firstMessage := "first change\n\nBody of the first change."
	secondMessage := "second change\n\nBody of the second change.\n\nLoosened-Check: TestX widened its limit"
	gitkit.CommitFile(t, warpPath, "a.txt", "a", firstMessage)
	second := gitkit.CommitFile(t, warpPath, "b.txt", "b", secondMessage)

	got, err := f.CommitMessages(base, second)
	if err != nil {
		t.Fatalf("CommitMessages() error = %v", err)
	}
	want := []string{secondMessage + "\n", firstMessage + "\n"}
	if !slices.Equal(got, want) {
		t.Errorf("CommitMessages() = %q; want %q", got, want)
	}

	if _, err := f.CommitMessages("no-such-ref", second); err == nil || !strings.Contains(err.Error(), "no-such-ref") {
		t.Errorf("CommitMessages(unknown from) error = %v; want it to name the ref", err)
	}
}

// TestLandingCommitsBetween_KeysTheRangesLandingsByRun asserts the range's landing commits are keyed by run.
// Each run's commits come newest first.
// A commit with no landing trailer is left out, and an unresolvable ref is an error naming it.
func TestLandingCommitsBetween_KeysTheRangesLandingsByRun(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	f, warpPath, _, _, _, _, _ := buildReconcileFixture(t, t.TempDir(), 1)
	base := fabricengine.CurrentSHAForTest(t, warpPath)
	first := gitkit.CommitFile(t, warpPath, "a.txt", "a", "land dep-a\n\nLym-Landing: dep-a")
	gitkit.CommitFile(t, warpPath, "b.txt", "b", "a hand commit")
	second := gitkit.CommitFile(t, warpPath, "c.txt", "c", "land dep-a again\n\nLym-Landing: dep-a")
	third := gitkit.CommitFile(t, warpPath, "d.txt", "d", "land dep-b\n\nLym-Landing: dep-b")

	got, err := f.LandingCommitsBetween(base, third)
	if err != nil {
		t.Fatalf("LandingCommitsBetween() error = %v", err)
	}
	want := map[string][]string{"dep-a": {second[:7], first[:7]}, "dep-b": {third[:7]}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("LandingCommitsBetween() = %v; want %v", got, want)
	}

	if _, err := f.LandingCommitsBetween(base, "no-such-ref"); err == nil || !strings.Contains(err.Error(), "no-such-ref") {
		t.Errorf("LandingCommitsBetween(unknown to) error = %v; want it to name the ref", err)
	}
}

// TestHeadHoldsCommitsNotIn asserts that HEAD holds a commit not in a ref only when a commit sits past the ref.
// An unknown ref is an error naming it.
func TestHeadHoldsCommitsNotIn(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	f, warpPath, _, _, _, _, _ := buildReconcileFixture(t, t.TempDir(), 1)
	base := fabricengine.CurrentSHAForTest(t, warpPath)

	level, err := f.HeadHoldsCommitsNotIn(base)
	if err != nil || level {
		t.Errorf("HeadHoldsCommitsNotIn(base) = %v, %v; want false, nil", level, err)
	}

	ahead := gitkit.CommitFile(t, warpPath, "a.txt", "a", "first change")
	past, err := f.HeadHoldsCommitsNotIn(base)
	if err != nil || !past {
		t.Errorf("HeadHoldsCommitsNotIn(base) = %v, %v; want true, nil", past, err)
	}

	atTip, err := f.HeadHoldsCommitsNotIn(ahead)
	if err != nil || atTip {
		t.Errorf("HeadHoldsCommitsNotIn(HEAD tip) = %v, %v; want false, nil", atTip, err)
	}

	if _, err := f.HeadHoldsCommitsNotIn("no-such-ref"); err == nil || !strings.Contains(err.Error(), "no-such-ref") {
		t.Errorf("HeadHoldsCommitsNotIn(unknown ref) error = %v; want it to name the ref", err)
	}
}

// TestHoldsWork covers a source the base lacks, one the base holds after a squash, and a conflicting one.
func TestHoldsWork(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	f, warpPath, _, _, _, _, _ := buildReconcileFixture(t, t.TempDir(), 1)
	gitkit.Git(t, warpPath, "checkout", "-b", "feature")
	featureTip := gitkit.CommitFile(t, warpPath, "feature.txt", "feature", "feature work")
	gitkit.Git(t, warpPath, "checkout", "main")

	check := func(step, base, source string, want bool) {
		t.Helper()
		got, err := f.HoldsWork(base, source)
		if err != nil {
			t.Fatalf("%s: HoldsWork() error = %v", step, err)
		}
		if got != want {
			t.Errorf("%s: HoldsWork(%s, %s) = %v; want %v", step, base, source, got, want)
		}
	}

	check("before the squash", "main", featureTip, false)

	gitkit.Git(t, warpPath, "merge", "--squash", "feature")
	gitkit.Git(t, warpPath, "commit", "-m", "squash feature")
	check("after the squash", "main", featureTip, true)

	gitkit.Git(t, warpPath, "checkout", "-b", "clash", "feature")
	clashTip := gitkit.CommitFile(t, warpPath, "feature.txt", "clash", "clash work")
	gitkit.Git(t, warpPath, "checkout", "main")
	check("conflicting source", "main", clashTip, false)
}

// TestFastForwardPair_MovesBehindPairToUpstream asserts that the code side lands on the upstream tip.
// The weft is advanced and recorded when its upstream also moved.
// A weft whose upstream carries another anchor marker stays where it is, while the code side still moves.
// The first row also asserts the phases and facts the flow read and its whole mutation record.
func TestFastForwardPair_MovesBehindPairToUpstream(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	tests := []struct {
		name string
		// originRel and originContent are the file the weft's origin gains from a second clone.
		originRel, originContent string
		wantWeftMoves            bool
		// moveRecord places a move record on the weft before the fast-forward.
		moveRecord bool
		// seam moves through the flow's snapshot and asserts what it read.
		seam bool
	}{
		{"WeftWhoseUpstreamAlsoMovedIsAdvanced", "from-clone-b.txt", "b", true, false, true},
		{"WeftWhoseUpstreamCarriesAnotherMarkerStaysPut", lymcwd.AnchorFileName, "sub\n", false, false, false},
		{"WeftWithAMoveRecordStaysPut", "from-clone-b.txt", "b", false, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fixturesDir := t.TempDir()
			f, warpPath, bareDir, weftFixture, _, _, _ := buildReconcileFixture(t, fixturesDir, 1)
			weftWas := fabricengine.CurrentSHAForTest(t, weftFixture.PrimeRecords())

			weftBranch := fabriclayout.RecordsBranchName("main")
			gitkit.MustRun(t, weftFixture.PrimeRecords(), "git", "push", "-u", "origin", weftBranch)
			weftTip := gitkit.CommitOnBare(t, weftFixture.RecordsBare, weftBranch, tt.originRel, tt.originContent, "b")

			upstream := pushFromSecondClone(t, fixturesDir, bareDir, "other")
			if tt.moveRecord {
				writeMoveRecord(t, weftFixture.PrimeRecords(), fabriclayout.MoveRecord{A: ".", B: "x", Kind: fabriclayout.MoveKindMove, PID: 4242})
			}

			warpWas := fabricengine.CurrentSHAForTest(t, warpPath)
			var res fabriclayout.FastForwardResult
			var err error
			if tt.seam {
				var snapshot fabriccore.Snapshot
				snapshot, res, err = fabricengine.FastForwardPairSnapshotForTest(f, fabricengine.SyncOptions{})
				wantPhases := []fabriccore.Phase{fabriccore.PhasePreLock, fabriccore.PhaseOrigin}
				if !slices.Equal(snapshot.Phases, wantPhases) {
					t.Errorf("phases read = %v; want %v", snapshot.Phases, wantPhases)
				}
				facts := snapshot.FastForward
				if facts.Upstream != upstream || facts.Head != warpWas || facts.Dirty || !facts.FastForward {
					t.Errorf("facts read = %+v; want upstream %s, head %s, a clean worktree and a fast-forward", facts, upstream, warpWas)
				}
				warpTarget := hubRelForTest(t, f, warpPath)
				wantEntries := []fabriclayout.Mutation{
					{Kind: fabriclayout.KindRepoAdvanced, Target: hubRelForTest(t, f, weftFixture.PrimeRecords()), Detail: weftTip},
					{Kind: fabriclayout.KindWorktreeReset, Target: warpTarget, Detail: upstream},
					{Kind: fabriclayout.KindRepoAdvanced, Target: warpTarget, Detail: upstream},
				}
				if got := res.Mutations.Entries(); !slices.Equal(got, wantEntries) {
					t.Errorf("mutation entries = %+v; want %+v", got, wantEntries)
				}
			} else {
				res, err = f.FastForwardPair(fabricengine.SyncOptions{})
			}
			if err != nil {
				t.Fatalf("FastForwardPair() error = %v", err)
			}
			if res.Refusal != "" || res.NewHead != upstream {
				t.Errorf("FastForwardPair() Refusal = %q, NewHead = %q; want no refusal and %q", res.Refusal, res.NewHead, upstream)
			}
			if got := fabricengine.CurrentSHAForTest(t, warpPath); got != upstream {
				t.Errorf("code HEAD = %q; want the upstream tip %q", got, upstream)
			}
			wantWeft := weftWas
			if tt.wantWeftMoves {
				wantWeft = weftTip
			}
			if got := fabricengine.CurrentSHAForTest(t, weftFixture.PrimeRecords()); got != wantWeft {
				t.Errorf("weft HEAD = %q; want %q", got, wantWeft)
			}

			var kinds []fabriclayout.Kind
			var details []string
			for _, entry := range res.Mutated().Entries() {
				kinds = append(kinds, entry.Kind)
				details = append(details, entry.Detail)
			}
			if !slices.Contains(kinds, fabriclayout.KindWorktreeReset) {
				t.Errorf("record kinds = %v; want the reset entry", kinds)
			}
			if !slices.Contains(details, upstream) {
				t.Errorf("record details = %v; want an advance entry carrying %q", details, upstream)
			}
			if slices.Contains(details, weftTip) != tt.wantWeftMoves {
				t.Errorf("record details = %v; want the weft advance entry %q present: %v", details, weftTip, tt.wantWeftMoves)
			}
		})
	}
}

// TestFastForwardPair_WeftWithoutUpstreamStillMovesCodeSide asserts a weft with no upstream is skipped, not an error.
func TestFastForwardPair_WeftWithoutUpstreamStillMovesCodeSide(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	fixturesDir := t.TempDir()
	warpPath := fabricengine.NewPlainWarpRepoForTest(t)
	bareDir := addWarpBareRemote(t, fixturesDir, warpPath)

	weftPath := t.TempDir()
	gitkit.Git(t, weftPath, "init", "-q", "-b", "main-weft")
	gitkit.Git(t, weftPath, "config", "user.email", "test@test.com")
	gitkit.Git(t, weftPath, "config", "user.name", "Test")
	gitkit.CommitFile(t, weftPath, "seed.txt", "weft", "init")
	f := fabricengine.NewFabricForTest(t, warpPath, weftPath)

	upstream := pushFromSecondClone(t, fixturesDir, bareDir, "other")

	res, err := f.FastForwardPair(fabricengine.SyncOptions{})
	if err != nil {
		t.Fatalf("FastForwardPair() error = %v; want the weft skipped", err)
	}
	if res.NewHead != upstream {
		t.Errorf("FastForwardPair() NewHead = %q; want %q", res.NewHead, upstream)
	}
	if got := fabricengine.CurrentSHAForTest(t, warpPath); got != upstream {
		t.Errorf("code HEAD = %q; want the upstream tip %q", got, upstream)
	}
}

// TestFastForwardPair_RefusalsLeavePairUnmovedWithNilError covers each refusal: nil error, no movement, an empty record.
func TestFastForwardPair_RefusalsLeavePairUnmovedWithNilError(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	tests := []struct {
		name string
		// arrange leaves the pair in the refused state; the upstream is already ahead of the pair when it runs.
		arrange func(t *testing.T, f *fabricengine.Fabric, warpPath, fixturesDir, bareDir string)
		want    fabriclayout.FastForwardRefusal
	}{
		{
			name: "a modified tracked file",
			arrange: func(t *testing.T, _ *fabricengine.Fabric, warpPath, _, _ string) {
				if err := os.WriteFile(filepath.Join(warpPath, "README"), []byte("uncommitted edit"), 0o644); err != nil {
					t.Fatalf("dirty tracked file: %v", err)
				}
			},
			want: fabriclayout.FastForwardDirty,
		},
		{
			name: "a fabric merge record on the pair",
			arrange: func(t *testing.T, f *fabricengine.Fabric, warpPath, _, _ string) {
				head := fabricengine.CurrentSHAForTest(t, warpPath)
				if err := fabricengine.SaveMergeStateForTest(f, fabricengine.MergeStateForTest{
					Verb:        "merge-in",
					Source:      "feature",
					WarpStart:   head,
					WarpOutcome: "staged",
					StartedAt:   time.Now(),
				}); err != nil {
					t.Fatalf("SaveMergeStateForTest() error = %v", err)
				}
			},
			want: fabriclayout.FastForwardMergeInProgress,
		},
		{
			name: "an upstream force-pushed after the caller's read",
			arrange: func(t *testing.T, f *fabricengine.Fabric, warpPath, fixturesDir, bareDir string) {
				if _, err := f.ReadParentTips("main", true); err != nil {
					t.Fatalf("ReadParentTips() error = %v", err)
				}
				rewriteWarpRemoteHistory(t, fixturesDir, bareDir, fabricengine.CurrentSHAForTest(t, warpPath)+"~1")
			},
			want: fabriclayout.FastForwardNotFastForward,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fixturesDir := t.TempDir()
			f, warpPath, bareDir, _, _, _, _ := buildReconcileFixture(t, fixturesDir, 1)
			pushFromSecondClone(t, fixturesDir, bareDir, "other")
			tc.arrange(t, f, warpPath, fixturesDir, bareDir)
			before := fabricengine.CurrentSHAForTest(t, warpPath)

			res, err := f.FastForwardPair(fabricengine.SyncOptions{})
			if err != nil {
				t.Fatalf("FastForwardPair() error = %v; want a refusal with a nil error", err)
			}
			if res.Refusal != tc.want {
				t.Errorf("FastForwardPair() Refusal = %q; want %q", res.Refusal, tc.want)
			}
			if res.NewHead != "" {
				t.Errorf("FastForwardPair() NewHead = %q; want empty on a refusal", res.NewHead)
			}
			if got := fabricengine.CurrentSHAForTest(t, warpPath); got != before {
				t.Errorf("code HEAD = %q after a refusal; want unmoved %q", got, before)
			}
			if n := res.Mutated().Len(); n != 0 {
				t.Errorf("record length = %d after a refusal; want 0", n)
			}
		})
	}
}
