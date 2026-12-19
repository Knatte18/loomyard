// halfmadepair_integration_test.go covers, on a hub anchored at a subdirectory, a half-made pair.
// The create of such a pair died between the code checkout and the records sibling.
// Package fabriccli_test, sharing the single TestMain in testmain_test.go.

package fabriccli_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestCommand_APairWithNoRecordsSiblingIsIncompleteAndRemovable checks that such a pair breaks no listing.
// The pair also reads as incomplete and is removed by `lym fabric remove --force`.
func TestCommand_APairWithNoRecordsSiblingIsIncompleteAndRemovable(t *testing.T) {
	tiergate.Require(t, 1)
	boardkit.InstallReplay(t)
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "backend", Pairs: []string{hubforge.TemplatePairSlug}})

	// The refusal of a pair with no records sibling also names reconcile, for one whose records worktree was deleted.
	sibling := h.PairRecordsSibling(hubforge.TemplatePairSlug)
	if err := os.RemoveAll(sibling); err != nil {
		t.Fatalf("remove %s: %v", sibling, err)
	}
	if code, output := runFabric(t, h.Location.AnchorPath(), "reconcile"); code != 0 {
		t.Fatalf("Execute(reconcile) = %d; want 0\noutput: %s", code, output)
	}
	if _, err := os.Stat(filepath.Join(sibling, lymcwd.AnchorFileName)); err != nil {
		t.Errorf("after reconcile, the deleted records worktree has no anchor marker: %v", err)
	}

	half := filepath.Join(h.Path, "half")
	gitkit.Git(t, h.PrimeWorktree(), "worktree", "add", "-b", "half", half)

	ok, reason, err := fabricengine.PairCompleteAt(half)
	if ok || reason != "the pair's other-side worktree is missing" || err != nil {
		t.Errorf("PairCompleteAt(half) = (%v, %q, %v); want incomplete for its missing sibling and no error", ok, reason, err)
	}
	worktrees, err := fabricengine.CodeWorktrees(h.PrimeWorktree())
	if err != nil || len(worktrees) != 2 {
		t.Errorf("CodeWorktrees() = (%+v, %v); want the prime and the whole pair, and no error", worktrees, err)
	}

	if code, output := runFabric(t, h.Location.AnchorPath(), "remove", "--force", "half"); code != 0 {
		t.Fatalf("Execute(remove --force half) = %d; want 0\noutput: %s", code, output)
	}
	if _, err := os.Stat(half); !os.IsNotExist(err) {
		t.Errorf("os.Stat(%q) error = %v; want not exist", half, err)
	}
}
