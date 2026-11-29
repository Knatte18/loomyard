// remove_records_integration_test.go covers Remove's pre-archive record commit and its read-only refusal probe.
// Dirt outside the record pathspec refuses without force, before any mutation.
// With force the removal proceeds, and commits the record inside the pathspec into the pushed archive tag.
// RemoveRefusal reports the same refusal and changes nothing.
//
// Package fabricengine_test; shares the single TestMain in testmain_test.go.

package fabricengine_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// writeFile creates the parent directories of path and writes content to it.
func writeFile(t *testing.T, path, content string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create the directory of %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// showAtTag returns the content of rel in the tree tag points at in the repo at repoRoot.
func showAtTag(t *testing.T, repoRoot, tag, rel string) string {
	t.Helper()

	out, err := gitexec.Run([]string{"show", "refs/tags/" + tag + ":" + rel}, repoRoot)
	if err != nil {
		t.Fatalf("show %s:%s in %s: %v", tag, rel, repoRoot, err)
	}
	return out
}

// TestRemove_OutOfPathspecSiblingDirtRefusesBeforeAnyMutation asserts that a no-force Remove refuses:
// a stray file outside the record pathspec in the sibling worktree leaves no tag or commit and keeps the sibling tip.
// With force, Remove proceeds.
//
//testtiming:keep no archive tag on origin and an unchanged sibling tip after a refused Remove, then the archive on force
func TestRemove_OutOfPathspecSiblingDirtRefusesBeforeAnyMutation(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const slug = "records-stray"
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	l := h.Location
	weftRoot := mustRecordsRepoRoot(t, l)
	hubforge.AddPairWith(t, h, slug, fabricengine.AddOptions{})

	weftWorktree := fabricengine.RecordsWorktreePath(l, slug)
	writeFile(t, filepath.Join(weftWorktree, "stray.txt"), "not a record\n")
	writeFile(t, filepath.Join(weftWorktree, "_lym", "record.txt"), "a record\n")
	tipBefore := gitkit.RevParse(t, weftWorktree, "HEAD")

	if err := h.Topology.RemoveRefusal(l, slug, false); !errors.Is(err, fabricengine.ErrPairSiblingDirty) {
		t.Errorf("RemoveRefusal with out-of-pathspec sibling dirt = %v; want ErrPairSiblingDirty", err)
	}

	res, err := h.Topology.Remove(l, slug, false, false, "")
	if err == nil {
		t.Fatalf("Remove(force=false) with out-of-pathspec sibling dirt = nil error; want the refusal")
	}
	if !errors.Is(err, fabricengine.ErrPairSiblingDirty) {
		t.Errorf("error = %v; want it to wrap ErrPairSiblingDirty", err)
	}
	if !strings.Contains(err.Error(), "uncommitted changes") || !strings.Contains(err.Error(), "stray.txt") {
		t.Errorf("error = %q; want it to name the uncommitted out-of-pathspec path", err.Error())
	}
	if strings.Contains(err.Error(), "_lym/record.txt") {
		t.Errorf("error = %q; the in-pathspec record must not be named as dirt", err.Error())
	}
	if n := res.Mutated().Len(); n != 0 {
		t.Errorf("refused Remove recorded %d mutations; want 0", n)
	}
	assertNoArchiveTag(t, h.RecordsBare, weftRoot)
	requirePairIntact(t, h, slug)
	if !gitkit.BranchExists(t, l.WorktreePath(), slug) {
		t.Errorf("warp branch gone after a refused Remove")
	}
	if tipAfter := gitkit.RevParse(t, weftRoot, fabriclayout.RecordsBranchName(slug)); tipAfter != tipBefore {
		t.Errorf("sibling branch tip = %s after a refused Remove; want unchanged %s", tipAfter, tipBefore)
	}

	forced, err := h.Topology.Remove(l, slug, true, false, "")
	if err != nil {
		t.Fatalf("Remove(force=true) error = %v", err)
	}
	if forced.ArchiveTag == "" {
		t.Errorf("forced Remove ArchiveTag is empty; want the archive to run")
	}
	if got := showAtTag(t, h.RecordsBare, forced.ArchiveTag, "_lym/record.txt"); got != "a record\n" {
		t.Errorf("forced Remove archived _lym/record.txt = %q; want the committed record", got)
	}
}

// TestCommitPendingRecords_NothingPresentCommitsNothingWithoutGit asserts a no-op commit:
// the sibling is a plain directory holding no record path, and the task worktree and branch are both absent.
// With nothing to commit, the commit returns no error, and resolving the Warp-SHA trailer must not run git there.
func TestCommitPendingRecords_NothingPresentCommitsNothingWithoutGit(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const slug = "records-plain-sibling"
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	l := h.Location
	if err := os.MkdirAll(fabricengine.RecordsWorktreePath(l, slug), 0o755); err != nil {
		t.Fatalf("create the plain sibling directory: %v", err)
	}

	committed, err := fabricengine.CommitPendingRecordsForTest(l, slug, slug)
	if err != nil {
		t.Fatalf("commitPendingRecords() error = %v; want nil with no record path present", err)
	}
	if committed {
		t.Error("commitPendingRecords() committed = true; want false with no record path present")
	}
}
