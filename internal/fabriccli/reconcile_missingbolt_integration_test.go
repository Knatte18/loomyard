// reconcile_missingbolt_integration_test.go drives a hub whose Bolt checkout is gone, and a checkout in no hub.
// A clone killed after its records store and before its Bolt checkout leaves such a hub.
// It shares the single TestMain in testmain_test.go.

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

func TestCommand_WithoutABoltNamesTheResetCloneOnlyInAHub(t *testing.T) {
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

	projects := filepath.Join(h.Container, "src")
	checkout := filepath.Join(projects, "goshop")
	if err := os.MkdirAll(checkout, 0o755); err != nil {
		t.Fatalf("make the plain checkout: %v", err)
	}
	gitkit.Git(t, checkout, "init", "-q")
	noHub := checkout + " is no hub worktree: the folder above it, " + projects + ", is no hub; " +
		"way forward: run the command in <hub>/<project>, or make a hub with `lym fabric clone`"
	for _, verb := range []string{"reconcile", "pairs"} {
		code, output := runFabric(t, checkout, verb)
		if code == 0 {
			t.Errorf("Execute(%s) in a plain checkout = 0; want a refusal\noutput: %s", verb, output)
			continue
		}
		envelope.RequireErr(t, output, noHub)
	}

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
