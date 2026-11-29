// remove_refusal_remedy_integration_test.go pins what a Remove whose status probe fails reports and leaves behind.
//
// Package fabricengine_test; shares the single TestMain in testmain_test.go.

package fabricengine_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// assertNoArchiveTag fails when any archive/ tag exists in any of the given repositories.
func assertNoArchiveTag(t *testing.T, repoRoots ...string) {
	t.Helper()

	for _, root := range repoRoots {
		if tags := archiveTagsAt(t, root); len(tags) != 0 {
			t.Errorf("archive tags in %s after a refused Remove = %v; want none", root, tags)
		}
	}
}

// TestRemove_StatusFailureNamesPathAndCommandOnce drives Remove into a status probe that fails.
// A plain sibling directory makes the composed error name the probed path once and the git command once:
// each layer contributes exactly one new fact, what fabric was doing, where it probed, and what git said.
// A task worktree whose gitfile names a missing git directory is refused with no tag and nothing torn down.
func TestRemove_StatusFailureNamesPathAndCommandOnce(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	t.Run("PlainSiblingDirectory", func(t *testing.T) {
		t.Parallel()

		h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
		const slug = "not-a-checkout"
		notACheckout := fabricengine.RecordsWorktreePath(h.Location, slug)
		if err := os.MkdirAll(notACheckout, 0o755); err != nil {
			t.Fatalf("create %s: %v", notACheckout, err)
		}

		_, err := h.Topology.Remove(h.Location, slug, false, false, "")
		if err == nil {
			t.Fatalf("Remove on a non-checkout directory returned nil error; want a failure from the dirtiness probe")
		}

		msg := err.Error()
		if occurrences := strings.Count(msg, notACheckout); occurrences != 1 {
			t.Errorf("error names the probed path %d time(s); want exactly 1 — only one layer should own the \"where\":\n%s", occurrences, msg)
		}
		if occurrences := strings.Count(msg, "git status --porcelain"); occurrences != 1 {
			t.Errorf("error names the git command %d time(s); want exactly 1 — *gitexec.GitError renders it, so no wrapper should:\n%s", occurrences, msg)
		}
		if !strings.Contains(msg, "not a git repository") {
			t.Errorf("error dropped git's own stderr, the only actionable part:\n%s", msg)
		}
	})

	t.Run("TaskWorktreeWithAMissingGitDirectory", func(t *testing.T) {
		t.Parallel()

		const slug = "remove-probe-failure"
		h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
		l := h.Location
		weftRoot := mustRecordsRepoRoot(t, l)
		hubforge.AddPairWith(t, h, slug, fabricengine.AddOptions{SkipPush: true})

		gitFile := filepath.Join(fabricengine.WorktreePath(l, slug), ".git")
		missing := filepath.Join(l.HubPath, "no-such-gitdir")
		if err := os.WriteFile(gitFile, []byte("gitdir: "+filepath.ToSlash(missing)+"\n"), 0o644); err != nil {
			t.Fatalf("overwrite %s: %v", gitFile, err)
		}

		_, err := h.Topology.Remove(l, slug, false, false, "")
		if err == nil || !strings.Contains(err.Error(), "check warp worktree status") {
			t.Fatalf("Remove with a failing status probe = %v; want it to name the failed probe", err)
		}
		assertNoArchiveTag(t, h.RecordsBare, weftRoot)
		if _, statErr := os.Lstat(fabricengine.RecordsWorktreePath(l, slug)); statErr != nil {
			t.Errorf("sibling worktree missing after a refused Remove: %v", statErr)
		}
	})
}
