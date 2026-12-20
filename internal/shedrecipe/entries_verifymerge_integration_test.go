// entries_verifymerge_integration_test.go covers the verify gate's parent merge over a real task and parent pair.
// The gate is built through the recipe's gate entry, so the merge it runs is the production one.

package shedrecipe

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestVerifyGateEntry_MergesTheParentForItsCostBaselines drives the "verify" gate entry on one kind of result.
// That is a budget-only result whose cost baselines the task branch lacks.
// The steps run in order over one pair and share its verify record, so none is parallel.
func TestVerifyGateEntry_MergesTheParentForItsCostBaselines(t *testing.T) {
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

	open := func() (*fabricengine.Fabric, error) {
		location, err := lymcwd.ResolveWorktree(task)
		if err != nil {
			return nil, err
		}
		return fabricengine.Open(location)
	}
	landing := validLandingDeps(t)
	landing.WorktreeRoot = task
	landing.TaskBranch = "task"
	landing.ParentBranch = "parent"
	landing.OpenFabric = open
	landing.TaskHead = func() (string, error) { return gitkit.RevParse(t, task, "HEAD"), nil }
	landing.MergeBase = nil
	landing.ReadParentTips = func(fetch bool) (fabriclayout.ParentTips, error) {
		fabric, err := open()
		if err != nil {
			return fabriclayout.ParentTips{}, err
		}
		return fabric.ReadParentTips("parent", fetch)
	}

	env := Env{WorktreeRoot: task, AnchorPath: task, VerifyDir: t.TempDir(), Landing: landing}
	// run arrives once at a gate built over env, told command as the hub's gate call.
	run := func(t *testing.T, command string) shuttleengine.GateResult {
		t.Helper()
		env.VerifyCommand = func(string) (string, error) { return command, nil }
		spec, err := resolveGateSpec("Code-Burler-Fix", Config{"gates": []any{map[string]any{"name": "verify", "attempts": 1}}}, env)
		if err != nil {
			t.Fatalf("resolveGateSpec() error = %v; want nil", err)
		}
		got, err := spec[0].Gate()
		if err != nil {
			t.Fatalf("gate() error = %v; want nil", err)
		}
		return got
	}
	landed := func() bool {
		_, err := os.Stat(filepath.Join(task, "landed.txt"))
		return err == nil
	}
	verifyRuns := func(t *testing.T) int {
		t.Helper()
		logs, err := filepath.Glob(filepath.Join(env.VerifyDir, "verify-*.log"))
		if err != nil {
			t.Fatal(err)
		}
		return len(logs)
	}
	const tried = "The gate tried to merge the parent branch"
	const mergeAdvice = "merge its parent branch"
	// requireHalt asserts a terminal failure that opens with opening and names want, with nothing merged.
	requireHalt := func(t *testing.T, got shuttleengine.GateResult, want string) {
		t.Helper()
		if got.Passed || !got.Terminal || !strings.HasPrefix(got.Findings, tried) || !strings.Contains(got.Findings, want) || !strings.Contains(got.Findings, mergeAdvice) || landed() {
			t.Errorf("gate() = %+v, landed %v; want a terminal failure naming %q and the merge as its way forward, nothing landed", got, landed(), want)
		}
	}

	if !t.Run("halts naming a merge that fails", func(t *testing.T) {
		origin := gitkit.Git(t, task, "remote", "get-url", "origin")
		gitkit.Git(t, task, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone"))
		t.Cleanup(func() { gitkit.Git(t, task, "remote", "set-url", "origin", origin) })
		requireHalt(t, run(t, failsBehind), "the merge failed")
	}) {
		return
	}

	if !t.Run("halts naming a refused merge", func(t *testing.T) {
		t.Cleanup(func() {
			if err := os.Remove(filepath.Join(task, "stray.txt")); err != nil {
				t.Error(err)
			}
		})
		requireHalt(t, run(t, "echo x > stray.txt; "+failsBehind), "uncommitted changes before the merge-in: stray.txt")
	}) {
		return
	}

	if !t.Run("halts on a paused parent lock wait, naming the step that clears the pause", func(t *testing.T) {
		store := &parentlock.Store{Dir: t.TempDir(), Alive: func(int, string) bool { return true }}
		if _, err := store.Acquire(context.Background(), "parent", parentlock.Owner{Slug: "other", RunID: "other"}, parentlock.Waiter{}); err != nil {
			t.Fatalf("Acquire() error = %v; want nil", err)
		}
		free := env.Landing.Lock
		t.Cleanup(func() { env.Landing.Lock = free })
		env.Landing.Lock.Store = store
		env.Landing.Lock.PauseRequested = func() (bool, error) { return true, nil }
		requireHalt(t, run(t, failsBehind), `run "lym loom pause --clear", then "lym loom resume"`)
	}) {
		return
	}

	if !t.Run("merges the parent and passes on the merged tree", func(t *testing.T) {
		if got := run(t, "test -f landed.txt || { "+failsBehind+"; }"); !got.Passed || !landed() {
			t.Errorf("gate() = %+v, landed %v; want a pass with landed.txt merged in", got, landed())
		}
	}) {
		return
	}

	if !t.Run("halts without a second run when the merge leaves the tree as it was", func(t *testing.T) {
		before := verifyRuns(t)
		got := run(t, failsBehind)
		if got.Passed || !got.Terminal || !strings.Contains(got.Findings, "left the tree as it was") || !strings.Contains(got.Findings, mergeAdvice) {
			t.Errorf("gate() = %+v; want a terminal failure naming the unchanged tree, with the merge the verify still asks for", got)
		}
		if runs := verifyRuns(t); runs != before+1 {
			t.Errorf("verify runs = %d after %d; want one more", runs, before)
		}
	}) {
		return
	}

	t.Run("halts opening with the merged tip when the finding stands on the merged tree", func(t *testing.T) {
		tip := gitkit.CommitFile(t, parent, "later.txt", "later\n", "land a later change")
		before := verifyRuns(t)
		got := run(t, failsBehind)
		if got.Passed || !got.Terminal || !strings.HasPrefix(got.Findings, "The gate merged the parent branch's tip "+tip) || !strings.Contains(got.Findings, mergeAdvice) {
			t.Errorf("gate() = %+v; want a terminal failure opening with the merged tip %s, with the merge the verify still asks for", got, tip)
		}
		if runs := verifyRuns(t); runs != before+2 {
			t.Errorf("verify runs = %d after %d; want two more, before and after the one merge", runs, before)
		}
	})
}
