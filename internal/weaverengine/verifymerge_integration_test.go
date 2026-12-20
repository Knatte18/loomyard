// verifymerge_integration_test.go covers the plan-level verify's parent merge over a real task and parent pair.

package weaverengine_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/mergekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/verifytree"
	"github.com/Knatte18/loomyard/internal/weaverengine"
)

// TestRunVerify_MergesTheParentForItsCostBaselines drives the plan-level verify on one kind of result.
// That is a budget-only result whose cost baselines the task branch lacks.
// The steps run in order over one pair, so none is parallel.
func TestRunVerify_MergesTheParentForItsCostBaselines(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPair(t, h, "task")
	hubforge.AddPair(t, h, "parent")
	task, parent := h.PairCodeWorktree("task"), h.PairCodeWorktree("parent")
	// The steps commit to the parent and push nothing, so the parent branch tracks no upstream.
	gitkit.Git(t, parent, "branch", "--unset-upstream")
	gitkit.CommitFile(t, parent, "landed.txt", "baselines\n", "land the baselines")

	report := filepath.Join(t.TempDir(), "budget.txt")
	budgetLine := gateslot.BudgetLine([]string{"example.com/m/a"}, nil, []string{"example.com/m/a"}, false)
	if err := os.WriteFile(report, []byte(budgetLine+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	failsBehind := "cat '" + filepath.ToSlash(report) + "'; exit 1"
	paths := verifytree.NewPaths(task, t.TempDir())
	reports := t.TempDir()
	// run evaluates the plan-level verify once, running command in place of the hub's gate call.
	run := func(t *testing.T, command string) (passed, halts bool, findings string) {
		t.Helper()
		deps := weaverengine.RunDeps{
			Geom: weaverengine.Geometry{
				PaneCwd: task, WorktreeRoot: task, ReportsDir: reports,
				GateConfig: func() (gateslot.Config, error) { return testGateConfig(), nil },
			},
			Config: weaverengine.Config{VerifyGate: "webster"},
			Verify: func(site verifytree.Site, _ string) (verifytree.Result, error) {
				return verifytree.Verify(context.Background(), paths, site, command)
			},
			MergeParent: mergekit.CleanMerge(t, task, "task", "parent", "Implementer"),
		}
		passed, halts, findings, err := weaverengine.RunVerify(deps)
		if err != nil {
			t.Fatalf("RunVerify() error = %v; want nil", err)
		}
		return passed, halts, findings
	}

	if !t.Run("merges the parent and passes on the merged tree", func(t *testing.T) {
		passed, _, findings := run(t, "test -f landed.txt || { "+failsBehind+"; }")
		if _, err := os.Stat(filepath.Join(task, "landed.txt")); !passed || err != nil {
			t.Errorf("RunVerify() passed = %v, findings %q, landed.txt: %v; want a pass with landed.txt merged in", passed, findings, err)
		}
	}) {
		return
	}

	t.Run("halts with the merged tip when the finding stands on the merged tree", func(t *testing.T) {
		tip := gitkit.CommitFile(t, parent, "later.txt", "later\n", "land a later change")
		passed, halts, findings := run(t, failsBehind)
		if passed || !halts || !strings.Contains(findings, "merged the parent branch's tip "+tip) || !strings.Contains(findings, "merge its parent branch") {
			t.Errorf("RunVerify() = passed %v, halts %v, findings %q; want a halt naming the merged tip %s, with the merge the verify still asks for", passed, halts, findings, tip)
		}
	})
}
