// runshedflow_integration_test.go walks a child's whole life through the Run-Shed row over a real pair.
// It covers the pair's directory and each state change the row ends a pass on.
// It ends in the landing and teardown that archive the child's committed records on the records origin.

package battencli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/shedbuild"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// archiveTipHexLen is how many leading hex digits of the records tip the archive tag name carries.
const archiveTipHexLen = 12

// shortPollBattenRecipe is the batten recipe with a one-second poll interval in the Run-Shed row.
// It differs from the shipped recipe only in poll_interval_s, which is 1 here and 2 in the recipe.
// That value reaches only the floor check.
// The tier1 flows build their shed from this copy.
// The integration tier exercises the assembled wiring:
// the recipe's config value flows through shedbuild into innerRunEntry.
// Battenshed's own untagged tests cover the InnerRun producer in isolation.
const shortPollBattenRecipe = `
version: 1
entry: Worktree-Create
terminals:
  - Worktree-Teardown

producers:
  - name: Worktree-Create
    engine: WorktreeCreate
    on_done: Seed-Child

  - name: Seed-Child
    engine: SeedChild
    on_done: Run-Shed

  - name: Run-Shed
    engine: InnerRun
    on_done: Land
    on_stuck: Run-Shed
    config:
      poll_interval_s: 1
      driver_exit_grace_s: 900

  - name: Land
    engine: Land
    on_done: Worktree-Teardown

  - name: Worktree-Teardown
    engine: WorktreeTeardown
    on_done: ""
`

// TestRunShedFlow_FollowsOneChildFromRunningToItsArchivedTeardown follows one child over a re-anchored task pair.
// PairDir names the task worktree root while the pair's anchor is a subdirectory.
// Each state change of the child ends one Run-Shed pass Stuck, naming the change and staying running;
// a pass over an unchanged running, paused or awaiting child yields and spawns nothing.
// A halted child leaves the pair intact.
// A done child goes on to Land and to a Worktree-Teardown that removes the pair.
// The teardown archives the child's committed records on the records origin under the anchor-relative paths.
func TestRunShedFlow_FollowsOneChildFromRunningToItsArchivedTeardown(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const (
		slug     = taskHubSlug
		producer = "loom-side-producer"
	)
	h := copyRegistered(t, &taskHub)
	hubforge.ReanchorPair(t, h, slug, "backend")
	childLocation, err := taskWorktreeLocation(h.Location, slug)
	if err != nil {
		t.Fatalf("resolve the task location: %v", err)
	}
	if childLocation.AnchorPath() == childLocation.WorktreePath() {
		t.Fatalf("task location anchor %q equals its worktree root; want a subdirectory anchor", childLocation.AnchorPath())
	}

	childState := shedengine.StateRunning
	c := wireForHub(t, h, slug, func(statusPath, statusLockPath string) (shedengine.Status, bool, error) {
		status := shedengine.Status{State: childState, CurrentProducer: producer}
		switch childState {
		case shedengine.StatePaused:
			status.Error = "loom session paused"
		case shedengine.StateAwaiting:
			status.Error = "awaiting a review decision"
		}
		return status, true, nil
	})
	spawns := 0
	c.env.InnerRun.DriverAlive = func(ctx context.Context) (bool, error) { return false, nil }
	c.env.InnerRun.Spawn = func(ctx context.Context) error {
		spawns++
		return nil
	}
	// The clock stays fixed while the child runs, so no probe check happens then.
	// From the paused phase on, a minute passes between two passes.
	// So every pass is a probe check, and a done child's driver is read.
	clockStart := time.Now()
	var elapsed time.Duration
	c.env.InnerRun.Now = func() time.Time { return clockStart.Add(elapsed) }

	got, err := c.env.InnerRun.PairDir()
	if err != nil {
		t.Fatalf("PairDir() error = %v; want nil", err)
	}
	if got != childLocation.WorktreePath() {
		t.Errorf("PairDir() = %q; want the task worktree root %q", got, childLocation.WorktreePath())
	}

	seedEntryStatus(t, c, battenrecipe.NameRunShed, shedengine.StateRunning, []shedengine.HistoryEntry{
		{Producer: battenrecipe.NameWorktreeCreate, Outcome: shedengine.Done},
		{Producer: battenrecipe.NameSeedChild, Outcome: shedengine.Done},
	})
	shed, err := shedbuild.NewShed([]byte(shortPollBattenRecipe), c.env, c.shedPaths)
	if err != nil {
		t.Fatalf("shedbuild.NewShed: %v", err)
	}
	childStatusPath, _, err := c.env.InnerRun.ResolveStatus()
	if err != nil {
		t.Fatalf("resolve the child's status path: %v", err)
	}
	ensureStatusFile(t, childStatusPath)
	ctx := context.Background()
	pairPath := h.PairCodeWorktree(slug)

	minutesPass := false
	step := func(label string) shedengine.StepResult {
		t.Helper()
		if minutesPass {
			elapsed += time.Minute
		}
		result, err := shed.Step(ctx)
		if err != nil {
			t.Fatalf("Step (%s): %v", label, err)
		}
		return result
	}
	changes := 0
	moveChildTo := func(to shedengine.State) {
		t.Helper()
		changes++
		childState = to
		at := time.Now().Add(time.Duration(changes) * time.Hour)
		if err := os.Chtimes(childStatusPath, at, at); err != nil {
			t.Fatalf("rewrite the child's status file: %v", err)
		}
	}
	wantChange := func(label string, result shedengine.StepResult, output string) {
		t.Helper()
		if result.Producer != battenrecipe.NameRunShed || result.Outcome != shedengine.Stuck ||
			result.Next != battenrecipe.NameRunShed || result.State != shedengine.StateRunning || result.Output != output {
			t.Fatalf("Step (%s) = producer %q outcome %q next %q state %q output %q; want a Stuck self-route of Run-Shed that stays running with output %q",
				label, result.Producer, result.Outcome, result.Next, result.State, result.Output, output)
		}
	}
	wantYield := func(label string, result shedengine.StepResult) {
		t.Helper()
		if result.Outcome != shedengine.Yield || result.Next != battenrecipe.NameRunShed || result.State != shedengine.StateRunning {
			t.Fatalf("Step (%s) = outcome %q next %q state %q; want a Yield at Run-Shed, running", label, result.Outcome, result.Next, result.State)
		}
	}
	wantPairStands := func(label string) {
		t.Helper()
		if !pathExists(pairPath) {
			t.Fatalf("pair does not exist after %s; want it left intact: %s", label, pairPath)
		}
	}

	// Running: passes yield, leaving the run at Run-Shed, running, with nothing added to its history.
	for pass := 0; pass < 3; pass++ {
		result := step("running")
		wantYield("running", result)
		if len(result.History) != 2 {
			t.Fatalf("Step (running) history = %d entries; want the two seeded entries", len(result.History))
		}
	}

	moveChildTo(shedengine.StateBlocked)
	wantChange("blocked", step("blocked"), "child running → blocked at "+producer)

	minutesPass = true
	moveChildTo(shedengine.StatePaused)
	wantChange("paused", step("paused"), "child blocked → paused at "+producer)
	wantPairStands("the child paused")
	wantYield("paused, unchanged", step("paused, unchanged"))
	wantPairStands("a pass over the paused child")

	moveChildTo(shedengine.StateAwaiting)
	spawns = 0
	wantChange("awaiting", step("awaiting"), "child paused → awaiting at "+producer)
	wantPairStands("the child awaited")
	wantYield("awaiting, unchanged", step("awaiting, unchanged"))
	if spawns != 0 {
		t.Errorf("spawns while the child awaits = %d; want 0, batten never resumes the child itself", spawns)
	}

	// The operator resumes the child, which commits its records and reaches done.
	var frictionRel, reportRel, tip string
	frictionPath := filepath.Join(loomengine.LoomFrictionDir(childLocation), "agent.md")
	reportPath := filepath.Join(shedrun.DriveReportsDir(childLocation, shedrun.SelfRunID), "drive-1.md")
	for path, body := range map[string]string{frictionPath: "friction note\n", reportPath: "drive report\n"} {
		writeTestFile(t, path, body)
	}
	if frictionRel, err = filepath.Rel(childLocation.AnchorPath(), frictionPath); err != nil {
		t.Fatalf("relate the friction path to the anchor: %v", err)
	}
	if reportRel, err = filepath.Rel(childLocation.AnchorPath(), reportPath); err != nil {
		t.Fatalf("relate the report path to the anchor: %v", err)
	}
	_, committed, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), childLocation,
		[]string{frictionRel, reportRel}, "test: child run records", fabricengine.EnvSyncOptions())
	if err != nil || !committed {
		t.Fatalf("commit the child's records: committed=%v err=%v", committed, err)
	}
	tipOut, err := exec.Command("git", "-C", h.PairRecordsSibling(slug), "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatalf("read the records tip: %v", err)
	}
	tip = strings.TrimSpace(string(tipOut))

	moveChildTo(shedengine.StateDone)
	wantChange("done, the change", step("done, the change"), "child awaiting → done at "+producer)
	doneStep := step("done")
	if doneStep.Outcome != shedengine.Done {
		t.Fatalf("done step outcome = %q; want %q", doneStep.Outcome, shedengine.Done)
	}
	if spawns != 0 {
		t.Errorf("spawns after done = %d; want 0", spawns)
	}

	landStep := step("Land")
	if landStep.Producer != battenrecipe.NameLand || landStep.Outcome != shedengine.Done {
		t.Fatalf("land step = producer %q outcome %q reason %q; want %q Done", landStep.Producer, landStep.Outcome, landStep.Reason, battenrecipe.NameLand)
	}

	// The teardown pushes nothing itself, so the pair's tips are brought to origin here, as the pair's pusher does.
	if _, err := pairteardown.PushRun(h.Location, childLocation, slug, pairteardown.RunPush{LockWait: fabriclayout.LockWaitUnbounded}); err != nil {
		t.Fatalf("push the task pair: %v", err)
	}

	teardownStep := step("Worktree-Teardown")
	if teardownStep.Producer != battenrecipe.NameWorktreeTeardown || teardownStep.Outcome != shedengine.Done || teardownStep.State != shedengine.StateDone {
		t.Errorf("teardown step = producer %q outcome %q state %q; want %q done with the run done",
			teardownStep.Producer, teardownStep.Outcome, teardownStep.State, battenrecipe.NameWorktreeTeardown)
	}
	if pathExists(h.PairCodeWorktree(slug)) || pathExists(h.PairRecordsSibling(slug)) {
		t.Errorf("the task pair still exists after Worktree-Teardown")
	}

	tag := "archive/" + slug + "/" + tip[:archiveTipHexLen]
	anchorRel := filepath.ToSlash(childLocation.AnchorRel)
	for _, rel := range []string{frictionRel, reportRel} {
		path := filepath.ToSlash(filepath.Join(anchorRel, rel))
		if archived := gitShow(t, h.RecordsBare, tag+":"+path); len(archived) == 0 {
			t.Errorf("%s:%s is empty on the records origin", tag, path)
		}
	}
}
