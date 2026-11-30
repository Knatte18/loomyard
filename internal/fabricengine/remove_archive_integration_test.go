// remove_archive_integration_test.go covers Remove's archive step.
// It covers the fail-closed shape of an unreachable origin and the retry of a refused archive tag push.
// A rolled-back Add never archives.
//
// Every hub is built through hubforge.NewHub, with the hub's RecordsBare as the weft origin.
// Package fabricengine_test; shares the single TestMain in testmain_test.go.

package fabricengine_test

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// archiveTagsAt lists the archive/ tags present in the repo at repoRoot.
func archiveTagsAt(t *testing.T, repoRoot string) []string {
	t.Helper()

	out, err := gitexec.Run([]string{"tag", "--list", "archive/*"}, repoRoot)
	if err != nil {
		t.Fatalf("list archive tags in %s: %v", repoRoot, err)
	}
	return strings.Fields(out)
}

// TestRemove_UnreachableOriginFailsClosed covers an unreachable origin.
// Remove errors, removes both worktrees and keeps the weft tip under its local archive tag.
func TestRemove_UnreachableOriginFailsClosed(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const slug = "remove-archive-unreachable"
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	l := h.Location
	weftRoot := mustRecordsRepoRoot(t, l)
	topology := h.Topology
	hubforge.AddPairWith(t, h, slug, fabricengine.AddOptions{})
	weftTip := gitkit.RevParse(t, weftRoot, fabriclayout.RecordsBranchName(slug))
	mustBreakOrigin(t, weftRoot)

	_, err := topology.Remove(l, slug, false, false, "")
	if !errors.Is(err, fabricengine.ErrArchiveFailed) {
		t.Fatalf("Remove with an unreachable origin error = %v; want one wrapping ErrArchiveFailed", err)
	}

	for _, p := range []string{
		fabricengine.WorktreePath(l, slug),
		fabricengine.RecordsWorktreePath(l, slug),
	} {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Errorf("%s after a failed remote archive: Lstat error = %v; want the local teardown done", p, err)
		}
	}
	if got := gitkit.RevParse(t, weftRoot, "refs/tags/"+fabriclayout.ArchiveTagName(slug, weftTip)); got != weftTip {
		t.Errorf("local archive tag points at %s; want the weft tip %s kept", got, weftTip)
	}
}

// TestRemove_ArchiveOrder covers the retry of a tag push the remote refuses retryably, with the archive sleep shortened.
// The retry row sets a package-level hook, so neither the test nor its rows are parallel.
//
//testtiming:keep a refused tag push retried inside the removal; coverage of its blocks by other tests does not show an assertion of this
func TestRemove_ArchiveOrder(t *testing.T) {
	tiergate.Require(t, 1)

	newPairHub := func(t *testing.T, slug string) *hubforge.Hub {
		t.Helper()
		h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
		hubforge.AddPairWith(t, h, slug, fabricengine.AddOptions{})
		fabricengine.SetArchiveSleepForTest(h.Topology, func(time.Duration) {})
		return h
	}

	t.Run("RefusedTagPushIsRetriedOnMissingObjects", func(t *testing.T) {
		const slug = "order-retry"
		h := newPairHub(t, slug)
		tip := gitkit.CommitFile(t, h.PairRecordsSibling(slug), "_lym/record.txt", "run record\n", "record")
		attempts := 0
		fabricengine.SetArchiveTagPushHookForTest(t, func(tagRef string) error {
			attempts++
			if attempts > 1 {
				return nil
			}
			return &gitexec.GitError{Args: []string{"push"}, ExitCode: 1, Stderr: " ! [remote rejected] " + tagRef + " -> " + tagRef + " (missing necessary objects)\n"}
		})

		if _, err := h.Topology.Remove(h.Location, slug, false, false, ""); err != nil {
			t.Fatalf("Remove error = %v; want the refused attempt retried", err)
		}
		wantTag := wantArchiveTag(slug, tip)
		if got := tagTargetAt(t, h.RecordsBare, wantTag); got != tip {
			t.Errorf("origin tag %s points at %q; want %s", wantTag, got, tip)
		}
		if attempts != 2 {
			t.Errorf("tag push attempts = %d; want the refused one and its retry", attempts)
		}
	})
}

// TestAddRollback_LeavesNoArchiveTag covers a rolled-back Add: it removes the weft branch it just created without archiving, so no archive/ tag appears locally or on the origin.
//
//testtiming:keep no archive tag locally or on origin after a rolled-back Add
func TestAddRollback_LeavesNoArchiveTag(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const slug = "add-rollback-no-archive"
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	l := h.Location
	weftRoot := mustRecordsRepoRoot(t, l)

	// A blocker directory at the _lym junction path fails Add after its weft branch exists.
	// The failure triggers Add's inverse action list.
	topology := h.Topology
	failAddBeforeWiring(t, topology, l, slug)
	if _, err := topology.Add(l, slug, fabricengine.AddOptions{}); err == nil {
		t.Fatalf("Add should have failed (junction blocker)")
	}

	if tags := archiveTagsAt(t, weftRoot); len(tags) != 0 {
		t.Errorf("local archive tags after a rolled-back Add = %v; want none", tags)
	}
	if tags := archiveTagsAt(t, h.RecordsBare); len(tags) != 0 {
		t.Errorf("origin archive tags after a rolled-back Add = %v; want none", tags)
	}
}
