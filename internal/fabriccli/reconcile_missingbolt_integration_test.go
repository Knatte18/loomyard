// reconcile_missingbolt_integration_test.go drives a hub whose Bolt checkout is gone.
// A clone killed after its records store and before its Bolt checkout leaves such a hub.
// Package fabriccli_test, sharing the single TestMain in testmain_test.go.

package fabriccli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestCommand_HubWithoutItsBoltNamesTheResetClone asserts that a reconcile refuses and names the re-clone.
// That reset counts a local tag as work unless origin holds a tag of that name whose commit records the same tree.
func TestCommand_HubWithoutItsBoltNamesTheResetClone(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	records := h.PrimeRecords()
	// The refusal names the plain --reset only for a hub whose records origin holds.
	gitkit.Git(t, records, "push", "-q", "origin", "--all")
	if err := os.RemoveAll(fabriclayout.BoltDir(h.Path)); err != nil {
		t.Fatalf("remove the Bolt checkout: %v", err)
	}

	code, output := runFabric(t, h.PrimeWorktree(), "reconcile")
	if code == 0 {
		t.Fatalf("Execute(reconcile) = 0; want a refusal\noutput: %s", output)
	}
	recordsURL, codeURL := filepath.ToSlash(h.RecordsBare), filepath.ToSlash(h.CodeBare)
	envelope.RequireErr(t, output, "`lym fabric clone "+recordsURL+" "+codeURL+" --into "+h.Container+" --reset`")

	// Origin's history is rewritten under two archive tags the records store holds under other commits:
	// one rewritten commit records the store's tree, the other an empty tree.
	// The rewritten commits exist in origin alone, so the reset must fetch them to compare trees.
	// Only the empty-tree tag's local commit is work origin lacks.
	tree := gitkit.Git(t, records, "rev-parse", "HEAD^{tree}")
	emptyTree := gitkit.Git(t, h.RecordsBare, "hash-object", "-w", "-t", "tree", os.DevNull)
	parent := gitkit.RevParse(t, records, "HEAD")
	for tag, originTree := range map[string]string{"archive/same-tree": tree, "archive/other-tree": emptyTree} {
		rewritten := gitkit.Git(t, h.RecordsBare, "commit-tree", originTree, "-p", parent, "-m", "rewritten "+tag)
		gitkit.Git(t, h.RecordsBare, "update-ref", "refs/tags/"+tag, rewritten)
		local := gitkit.Git(t, records, "commit-tree", tree, "-p", "HEAD", "-m", "local "+tag)
		gitkit.Git(t, records, "tag", tag, local)
	}
	refsBefore := gitkit.Git(t, records, "for-each-ref", "refs/heads", "refs/remotes")

	_, err := fabricengine.CloneHub(h.Container, fabriclayout.CloneOptions{WeftURL: recordsURL, WarpURL: codeURL, Reset: true})

	if want := "1 commit(s) of " + records + " that origin lacks"; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("CloneHub(reset) over rewritten tags error = %v; want a refusal naming %q", err, want)
	}
	// The fetch of origin's commits must write no branch or remote-tracking ref.
	if refsAfter := gitkit.Git(t, records, "for-each-ref", "refs/heads", "refs/remotes"); refsAfter != refsBefore {
		t.Errorf("CloneHub(reset) changed the records store's refs\nbefore: %s\nafter: %s", refsBefore, refsAfter)
	}
}
