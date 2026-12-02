// remove_archive_integration_test.go covers the retry of an archive tag push the remote refuses during Remove.
// It also holds the archive tag listing the package's tests share.

package fabricengine_test

import (
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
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
