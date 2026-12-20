// verifymerge_integration_test.go covers the verify gate's parent merge over a real task and parent pair.

package websterengine_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/mergekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// TestVerifyGate_MergesTheParentForItsCostBaselines drives the gate on a budget-only result the branch cannot judge yet.
// The steps run in order over one pair, so none is parallel.
func TestVerifyGate_MergesTheParentForItsCostBaselines(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPair(t, h, "task")
	hubforge.AddPair(t, h, "parent")
	task, parent := h.PairCodeWorktree("task"), h.PairCodeWorktree("parent")
	// The steps commit to the parent and push nothing, so the parent branch tracks no upstream.
	gitkit.Git(t, parent, "branch", "--unset-upstream")
	gitkit.CommitFile(t, parent, "landed.txt", "baselines\n", "land the baselines")

	websterDir := t.TempDir()
	if err := os.WriteFile(websterengine.OutcomePath(websterDir), []byte("outcome: done\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	geom := websterengine.Geometry{PaneCwd: task, WorktreeRoot: task, WebsterDir: websterDir, ScratchDir: t.TempDir(), ReportsDir: t.TempDir(), VerifyDir: t.TempDir()}

	report := filepath.Join(t.TempDir(), "budget.txt")
	budgetLine := gateslot.BudgetLine([]string{"example.com/m/a"}, nil, []string{"example.com/m/a"}, false)
	if err := os.WriteFile(report, []byte(budgetLine+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	failsBehind := "cat '" + filepath.ToSlash(report) + "'; exit 1"
	merge := mergekit.CleanMerge(t, task, "task", "parent", "Implementer")
	parentBranch := func() (string, error) { return "parent", nil }
	const mergeAdvice = "merge its parent branch"
	present := func(name string) bool {
		_, err := os.Stat(filepath.Join(task, name))
		return err == nil
	}

	if !t.Run("merges the parent and passes on the merged tree", func(t *testing.T) {
		got, err := websterengine.NewVerifyGateRunning(geom, "test -f landed.txt || { "+failsBehind+"; }", parentBranch, merge)()
		if err != nil || !got.Passed || !present("landed.txt") {
			t.Errorf("gate() = %+v, %v; want a pass with landed.txt merged in", got, err)
		}
	}) {
		return
	}

	if !t.Run("halts with the merged tip when the finding stands on the merged tree", func(t *testing.T) {
		tip := gitkit.CommitFile(t, parent, "later.txt", "later\n", "land a later change")
		got, err := websterengine.NewVerifyGateRunning(geom, failsBehind, parentBranch, merge)()
		if err != nil || got.Passed || !got.Terminal || !strings.Contains(got.Findings, "merged the parent branch's tip "+tip) || !strings.Contains(got.Findings, mergeAdvice) || !present("later.txt") {
			t.Errorf("gate() = %+v, %v; want a terminal failure naming the merged tip %s, with the merge the verify still asks for", got, err, tip)
		}
	}) {
		return
	}

	t.Run("halts and leaves the branch alone on a conflicting merge", func(t *testing.T) {
		gitkit.CommitFile(t, parent, "conflict.txt", "parent\n", "parent: add conflict.txt")
		head := gitkit.CommitFile(t, task, "conflict.txt", "task\n", "task: add conflict.txt")
		got, err := websterengine.NewVerifyGateRunning(geom, failsBehind, parentBranch, merge)()
		if err != nil || got.Passed || !got.Terminal || !strings.Contains(got.Findings, "conflicts in conflict.txt") || !strings.Contains(got.Findings, mergeAdvice) {
			t.Errorf("gate() = %+v, %v; want a terminal failure naming the conflict and the merge as its way forward", got, err)
		}
		if now, status := gitkit.RevParse(t, task, "HEAD"), gitkit.Git(t, task, "status", "--porcelain"); now != head || status != "" {
			t.Errorf("task HEAD = %s, status %q; want %s and a clean tree, the merge aborted", now, status, head)
		}
	})
}
