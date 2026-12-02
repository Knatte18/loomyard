// add_rollback_adopt_test.go covers the reason a git failure inside Add carries.
// It also holds the records-root and failed-wiring helpers the package's Add tests share.

package fabricengine_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// mustRecordsRepoRoot resolves fabricengine.RecordsRepoRoot(l), failing the test on any error.
// The many call sites across this package's tests use it to get the weft prime worktree path.
func mustRecordsRepoRoot(t *testing.T, l *lymcwd.Location) string {
	t.Helper()

	root, err := fabricengine.RecordsRepoRoot(l)
	if err != nil {
		t.Fatalf("RecordsRepoRoot: %v", err)
	}
	return root
}

// failAddBeforeWiring makes Add on topology fail once the pair's worktrees and weft branch exist.
// Before the junctions are wired it plants a real directory where the pair's `_lym` junction goes, which wiring refuses.
// The failure sends Add through its rollback.
func failAddBeforeWiring(tb testing.TB, topology *fabricengine.Topology, l *lymcwd.Location, slug string) {
	tb.Helper()

	fabricengine.SetBeforeWireForTest(topology, func() {
		if err := os.MkdirAll(fabricengine.CodeLymLink(l, slug), 0o755); err != nil {
			tb.Errorf("plant the real directory at the _lym junction of %s: %v", slug, err)
		}
	})
}

// TestAdd_GitFailureCarriesGitsOwnReason pins that a git failure inside Add reaches the operator
// with git's explanation attached, not a bare exit code and not a claim about cwd.
//
// Every RunGit failure in Add names its operation and carries git's output.
// A message with only an exit code, or one that blames the cwd, hides the cause.
func TestAdd_GitFailureCarriesGitsOwnReason(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	l := h.Location

	// Point origin at a path that does not exist, so the warp origin probe fails for a reason
	// only git can state while every fabric-side precondition still passes.
	gitkit.MustRun(t, l.WorktreePath(), "git", "remote", "set-url", "origin",
		filepath.Join(t.TempDir(), "no-such-remote.git"))

	topology := fabricengine.NewTopology(fabricengine.Config{})
	_, err := topology.Add(l, "probe-fail", fabricengine.AddOptions{})
	if err == nil {
		t.Fatal("Add() error = nil; want a probe failure against a nonexistent remote")
	}
	if !strings.Contains(err.Error(), "look up branch") {
		t.Errorf("Add() error = %q; want the warp origin probe failure", err.Error())
	}
	if strings.Contains(err.Error(), "cwd is not a valid git worktree") {
		t.Errorf("Add() error = %q; want the real cause, not a claim about cwd", err.Error())
	}
	if !strings.Contains(err.Error(), "does not appear to be a git repository") &&
		!strings.Contains(err.Error(), "fatal:") {
		t.Errorf("Add() error = %q; want git's own explanation included, not just an exit code", err.Error())
	}
}
