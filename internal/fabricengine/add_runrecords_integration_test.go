// add_runrecords_integration_test.go proves Add forks a new pair's weft branch without the parent's shed run records.
// It covers a hub anchored at a subpath and a parent pair re-anchored elsewhere.
// The records never reach the new worktree's disk, and the pair's first weft commit records their deletion.
//
// It is package fabricengine_test to reuse hubforge.NewHub.
// It also reuses the add_rollback_adopt_test.go helper mustRecordsRepoRoot.
// It shares the single TestMain in testmain_test.go.

package fabricengine_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// runRecordFiles returns the two run directories' record files every test seeds, each joined under the run-records root.
// A test calls it after building its hub, which supplies that root.
func runRecordFiles() []string {
	root := fabricengine.RunsRootRelForTest()
	return []string{
		filepath.Join(root, "run-a", "seed.json"),
		filepath.Join(root, "run-b", "status.json"),
	}
}

// commitRunRecords writes runRecordFiles under l's anchor in the weft worktree at weftDir and commits them there.
func commitRunRecords(t *testing.T, l *lymcwd.Location, weftDir string) {
	t.Helper()

	for _, rel := range runRecordFiles() {
		full := filepath.Join(weftDir, l.AnchorRel, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", filepath.Dir(full), err)
		}
		if err := os.WriteFile(full, []byte("{}\n"), 0o644); err != nil {
			t.Fatalf("write %s: %v", full, err)
		}
	}
	gitkit.Git(t, weftDir, "add", "-A")
	gitkit.Git(t, weftDir, "commit", "-m", "seed run records")
}

// trackedUnderRoot returns what branch tracks under l's run-records root, read in the repo at dir.
func trackedUnderRoot(t *testing.T, l *lymcwd.Location, dir, branch string) string {
	t.Helper()

	root := filepath.ToSlash(filepath.Join(l.AnchorRel, fabricengine.RunsRootRelForTest()))
	return gitkit.Git(t, dir, "ls-tree", "-r", "--name-only", branch, "--", root)
}

// TestAdd_AtAnotherAnchorCommitsTheDeletionOfTheOnlyTrackedRunRecords covers a fork point.
// Its only tracked content under the wired `_lym` name is run records.
// The new pair's move to another anchor finds `_lym` untracked once the fork drops those records from the index.
// Its commit must still carry their staged deletion, leaving nothing staged.
func TestAdd_AtAnotherAnchorCommitsTheDeletionOfTheOnlyTrackedRunRecords(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := newAnchorHub(t)
	l := h.Location
	const slug = "moves-with-deletion"
	weftRoot := mustRecordsRepoRoot(t, l)
	commitRunRecords(t, l, weftRoot)
	runsPrefix := filepath.ToSlash(fabricengine.RunsRootRelForTest()) + "/"
	for _, tracked := range strings.Fields(gitkit.Git(t, weftRoot, "ls-files", "--", lymdirs.LymDirName)) {
		if !strings.HasPrefix(tracked, runsPrefix) {
			gitkit.Git(t, weftRoot, "rm", "-q", "--", tracked)
		}
	}
	gitkit.Git(t, weftRoot, "commit", "-q", "--allow-empty", "-m", "fixture: run records are the only tracked content under the wired name")
	forkPoint := gitkit.RevParse(t, weftRoot, fabriclayout.RecordsBranchName("main"))

	hubforge.AddPairWith(t, h, slug, fabricengine.AddOptions{SkipPush: true, Anchor: "sub"})

	pairWeft := fabricengine.RecordsWorktreePath(l, slug)
	committed := gitkit.Git(t, weftRoot, "diff", "--name-status", forkPoint, fabriclayout.RecordsBranchName(slug))
	for _, rel := range runRecordFiles() {
		if want := "D\t" + filepath.ToSlash(rel); !strings.Contains(committed, want) {
			t.Errorf("the pair's commits since the fork point hold %q; want them to carry %q", committed, want)
		}
	}
	if staged := gitkit.Git(t, pairWeft, "diff", "--cached", "--name-only"); staged != "" {
		t.Errorf("staged paths after the add = %q; want none", staged)
	}
}

// TestAdd_DropsParentRunRecords_SubpathAnchor repeats the drop in a hub anchored at a subpath.
// The run-records root is joined under AnchorRel for both the fork's index drop and the first weft commit,
// so those two joins must name the same tree.
//
//testtiming:keep the run-records drop at a subpath anchor joining the root under AnchorRel for both the index drop and the first weft commit; coverage of its blocks by other tests does not show an assertion of this
func TestAdd_DropsParentRunRecords_SubpathAnchor(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "backend"})
	l := h.Location
	const slug = "drops-records-subpath"
	weftRoot := mustRecordsRepoRoot(t, l)

	commitRunRecords(t, l, weftRoot)
	forkPoint := gitkit.RevParse(t, weftRoot, fabriclayout.RecordsBranchName("main"))

	hubforge.AddPairWith(t, h, slug, fabricengine.AddOptions{SkipPush: true})

	weftBranch := fabriclayout.RecordsBranchName(slug)
	if got := gitkit.RevListCount(t, weftRoot, forkPoint+".."+weftBranch); got != 1 {
		t.Errorf("weft branch is %d commits ahead of the fork point; want exactly 1", got)
	}
	if got := trackedUnderRoot(t, l, weftRoot, weftBranch); got != "" {
		t.Errorf("pair weft branch still tracks run records:\n%s", got)
	}
	if _, err := os.Stat(filepath.Join(fabricengine.RecordsWorktreePath(l, slug), l.AnchorRel, fabricengine.RunsRootRelForTest())); !os.IsNotExist(err) {
		t.Errorf("run-records root exists on the pair's weft disk (stat err = %v)", err)
	}

	// A parent pair re-anchored at another directory than the hub's holds its run records under its own anchor,
	// and the child forked from it drops them there.
	t.Run("ParentPairAtAnotherAnchor", func(t *testing.T) {
		const parentSlug, childSlug, parentAnchor = "anchored-parent", "anchored-child", "other"

		hubforge.AddPairWith(t, h, parentSlug, fabricengine.AddOptions{SkipPush: true})
		hubforge.ReanchorPair(t, h, parentSlug, parentAnchor)
		parentL, err := lymcwd.NamedWorktree(h.Path, parentSlug)
		if err != nil {
			t.Fatalf("NamedWorktree(%q): %v", parentSlug, err)
		}
		if parentL.AnchorRel != parentAnchor {
			t.Fatalf("parent AnchorRel = %q; want %q after ReanchorPair", parentL.AnchorRel, parentAnchor)
		}

		parentWeftPath := fabricengine.RecordsWorktreePath(l, parentSlug)
		for _, rel := range runRecordFiles() {
			gitkit.CommitFile(t, parentWeftPath, filepath.Join(parentAnchor, rel), "{}\n", "seed run records under the parent's anchor")
		}
		parentRecordsBranch := fabriclayout.RecordsBranchName(gitkit.Git(t, fabricengine.WorktreePath(l, parentSlug), "rev-parse", "--abbrev-ref", "HEAD"))
		forkPoint := gitkit.RevParse(t, weftRoot, parentRecordsBranch)
		if got := trackedUnderRoot(t, parentL, weftRoot, parentRecordsBranch); got == "" {
			t.Fatalf("setup: the parent's records branch tracks no run records under %q", parentAnchor)
		}

		if _, err := h.Topology.Add(l, childSlug, fabricengine.AddOptions{SkipPush: true, Parent: parentSlug}); err != nil {
			t.Fatalf("Add(%q, Parent %q): %v", childSlug, parentSlug, err)
		}

		childBranch := fabriclayout.RecordsBranchName(childSlug)
		if _, err := os.Stat(filepath.Join(fabricengine.RecordsWorktreePath(l, childSlug), parentAnchor, fabricengine.RunsRootRelForTest())); !os.IsNotExist(err) {
			t.Errorf("run-records root exists on the child's records disk under %q (stat err = %v)", parentAnchor, err)
		}
		if got := trackedUnderRoot(t, parentL, weftRoot, childBranch); got != "" {
			t.Errorf("child records branch still tracks run records under %q:\n%s", parentAnchor, got)
		}
		deleted := 0
		diff := gitkit.Git(t, weftRoot, "diff", "--name-status", forkPoint, childBranch)
		for _, line := range strings.Split(diff, "\n") {
			if strings.HasPrefix(line, "D\t"+filepath.ToSlash(filepath.Join(parentAnchor, fabricengine.RunsRootRelForTest()))) {
				deleted++
			}
		}
		if deleted != len(runRecordFiles()) {
			t.Errorf("the child's first records commit deletes %d run records under %q; want %d\ndiff:\n%s", deleted, parentAnchor, len(runRecordFiles()), diff)
		}
	})
}
