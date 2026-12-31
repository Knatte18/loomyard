// actionflow_integration_test.go walks a hub's actions from their release to their settling over one real hub.
// The runner runs in the test's own process, not detached, bar in the step that stops one.

package actioncli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/actionengine"
	"github.com/Knatte18/loomyard/internal/battencli"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/pacedwait"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// flowWait bounds every wait of the flow for something the runner does.
const flowWait = 30 * time.Second

// actionFlow is one hub, its keeper and the runner in flight.
type actionFlow struct {
	t      *testing.T
	hub    *hubforge.Hub
	keeper *actionengine.Keeper
	// marks is the directory the scripts write to and wait on.
	marks string
	// ended delivers the end of the runner in flight.
	ended  chan error
	branch string
}

// newActionFlow returns a flow over a hub that configures one script per way a script can end.
func newActionFlow(t *testing.T) *actionFlow {
	t.Helper()
	f := &actionFlow{t: t, hub: hubforge.CopyHub(t, hubforge.Shape{Anchor: "."}), marks: t.TempDir(), ended: make(chan error, 1)}
	f.branch = gitkit.CurrentBranch(t, f.hub.PrimeWorktree())
	wait := fmt.Sprintf(`git rev-parse HEAD > '%[1]s/commit' && while [ ! -e '%[1]s/go' ]; do sleep 0.05; done`, f.marks)
	hubforge.SeedBoltConfig(t, f.hub, map[string]string{"action": "scripts:\n" +
		"  deploy:\n    command: " + fmt.Sprintf("%q", wait) + "\n" +
		"  broken:\n    command: echo boom; exit 3\n" +
		"  install:\n    command: " + fmt.Sprintf("mv '%[1]s/built' '%[1]s/lym'", f.marks) + "\n    replaces_lym: true\n" +
		"  slow:\n    command: sleep 600\n" +
		"  commits:\n    command: git commit --quiet --allow-empty -m moved\n"})
	f.keeper = hubKeeper(f.hub.Location, f.launch)
	// The flow reads board.json alone, so its writes commit nothing and start no pusher.
	f.keeper.OpenBoard = func() (*boardengine.Board, error) {
		config, err := boardengine.HubConfig(f.hub.Location.HubPath)
		config.SkipGit = true
		return boardengine.New(config), err
	}
	return f
}

// launch runs the runner in this process, with short waits and a short timeout.
func (f *actionFlow) launch(slug, runID string) error {
	runner := hubRunner(f.hub.Location, slug, runID)
	runner.Waits.Sleep = func(ctx context.Context, _ time.Duration) { _ = pacedwait.Sleep(ctx, 20*time.Millisecond) }
	configured := runner.ScriptOf
	runner.ScriptOf = func(name string) (actionengine.Script, bool, error) {
		script, found, err := configured(name)
		if name == "slow" {
			script.Timeout = 200 * time.Millisecond
		}
		return script, found, err
	}
	go func() { f.ended <- runner.Execute(context.Background()) }()
	return nil
}

// release writes the board afresh with the released action ship, which runs script.
// The action waits on the task dep, whose status is depStatus, and on another hub's entry the board has recorded done.
// The released task after waits on the action.
func (f *actionFlow) release(script, depStatus string) {
	f.t.Helper()
	f.releaseFor(script, depStatus, "")
}

// releaseFor releases as release does, for the one commit given, or for any when it is empty.
func (f *actionFlow) releaseFor(script, depStatus, commit string) {
	f.t.Helper()
	boardkit.WriteBoard(f.t, f.hub.BoardDir(),
		`{"id":1,"handle":"T1","slug":"dep","title":"Dep","kind":"task","labels":["bug"],"issues":[],"status":`+depStatus+`}`,
		`{"id":2,"handle":"A1","slug":"ship","title":"Ship","kind":"action","labels":[],"issues":[],"script":"`+script+`","operator_release_commit":"`+commit+`","status":null,"depends_on":["dep","ten:landed"],"released":"2026-12-01T00:00:00Z"}`,
		`{"id":3,"handle":"T2","slug":"after","title":"After","kind":"task","labels":["bug"],"issues":[],"status":null,"depends_on":["ship"]}`)
	board, err := f.keeper.OpenBoard()
	if err != nil {
		f.t.Fatal(err)
	}
	done := boardengine.StatusDone
	otherHub := func(string) ([]boardengine.Task, error) {
		return []boardengine.Task{{Slug: "landed", Handle: "T3", Kind: boardengine.KindTask, Status: &done}}, nil
	}
	if _, err := board.RefreshForeignWaits(otherHub, boardengine.ForeignRefs); err != nil {
		f.t.Fatalf("RefreshForeignWaits() = %v; want nil", err)
	}
}

// start starts the next action and reports whether one started.
func (f *actionFlow) start() bool {
	f.t.Helper()
	step, err := f.keeper.StartNext(time.Now())
	if err != nil {
		f.t.Fatalf("StartNext() error = %v; want nil", err)
	}
	return step.Line != ""
}

// settle waits for the runner in flight, settles its action and returns the action and whether after may start.
func (f *actionFlow) settle() (action boardengine.Task, afterReady bool) {
	f.t.Helper()
	select {
	case err := <-f.ended:
		if err != nil {
			f.t.Fatalf("Execute() = %v; want nil", err)
		}
	case <-time.After(flowWait):
		f.t.Fatal("the runner did not end")
	}
	return f.settleNow()
}

// settleNow takes one settling step and returns the action ship and whether after waits on nothing.
func (f *actionFlow) settleNow() (action boardengine.Task, afterReady bool) {
	f.t.Helper()
	if _, err := f.keeper.SettleRunning(time.Now(), false); err != nil {
		f.t.Fatalf("SettleRunning() error = %v; want nil", err)
	}
	return f.entries()
}

// entries returns the action ship and whether after waits on nothing.
func (f *actionFlow) entries() (action boardengine.Task, afterReady bool) {
	f.t.Helper()
	reading, err := readBoard(f.hub.Location)
	if err != nil {
		f.t.Fatalf("readBoard() error = %v; want nil", err)
	}
	for _, task := range reading.Tasks {
		switch task.Slug {
		case "ship":
			action = task
		case "after":
			afterReady = len(reading.Dependencies.Pending(task)) == 0
		}
	}
	return action, afterReady
}

// statusOf returns the status of action, empty for a released one.
func statusOf(action boardengine.Task) string {
	if action.Status == nil {
		return ""
	}
	return *action.Status
}

// flowInterval is the interval of a poll of the flow, bounded by flowWait.
const flowInterval = 10 * time.Millisecond

// landing returns the parent locks of the hub and an owner that is no run of an action.
func (f *actionFlow) landing() (*parentlock.Store, parentlock.Owner) {
	self := proc.SelfRecord()
	return hubRunner(f.hub.Location, "ship", "none").ParentLocks, parentlock.Owner{Slug: "landing", RunID: "l1", PID: self.PID, StartTime: self.StartTime}
}

// landLockFree reports whether a landing could take the land lock now.
func (f *actionFlow) landLockFree() bool {
	f.t.Helper()
	release, free, err := battencli.HubLock(battencli.LandLock(f.hub.Location)).Acquire()
	if err != nil {
		f.t.Fatalf("try the land lock: %v", err)
	}
	if free {
		if err := release(); err != nil {
			f.t.Fatalf("release the land lock: %v", err)
		}
	}
	return free
}

func TestActionFlow_OverOneHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	f := newActionFlow(t)

	// The steps share the hub, so they run in order.
	for _, step := range []struct {
		name string
		run  func(t *testing.T, f *actionFlow)
	}{
		{"AnActionRunsOnceItsWaitIsDoneAndHoldsLandingsMeanwhile", flowRunsToDone},
		{"APauseOrAFrontTaskDuringTheLockWaitReleasesTheActionAgain", flowGivesWay},
		{"AScriptLeftByADeadRunnerIsEnded", flowEndsAStrayScript},
		{"AStopEndsTheScriptAndFreesTheLocks", flowStops},
		{"AScriptThatReplacesLymIsDoneOnceTheDobbyRunsTheNewBinary", flowReplacesLym},
		{"AFailedScriptNamesItsStepAndKeepsTheWait", flowFailures},
		{"AReleasedActionWhoseProjectWasRemovedIsReported", flowReportsARemovedWait},
	} {
		if !t.Run(step.name, func(t *testing.T) {
			f.t = t
			step.run(t, f)
		}) {
			t.FailNow()
		}
	}
}

// flowReportsARemovedWait removes the project a released action waits on before that project lands.
func flowReportsARemovedWait(t *testing.T, f *actionFlow) {
	f.release("deploy", `"done"`)
	board, err := f.keeper.OpenBoard()
	if err != nil {
		t.Fatal(err)
	}
	for _, fields := range []map[string]any{
		{"slug": "area", "title": "Area", "kind": boardengine.KindProject, "labels": []string{"bug"}},
		{"slug": "ship", "depends_on": []string{"area"}},
	} {
		if _, err := board.UpsertTask(fields); err != nil {
			t.Fatalf("UpsertTask(%v) = %v; want nil", fields, err)
		}
	}
	if err := board.RemoveTask("area"); err != nil {
		t.Fatalf("RemoveTask(area) = %v; want nil", err)
	}
	if f.start() {
		t.Fatal("the action started without the project it waits on")
	}

	reports, err := f.keeper.Reports(func(string, string) bool { return false })

	if err != nil || len(reports) != 1 || reports[0].Slug != "ship" || reports[0].Status != "" ||
		!strings.Contains(reports[0].Blocked, `"ship" waits on area`) || !slices.Equal(reports[0].Waiting, []string{"T2 after"}) {
		t.Errorf("Reports() = %+v, %v; want ship alone, blocked by the removed area, with T2 after waiting", reports, err)
	}
}

// flowRunsToDone takes the action from its release to done.
func flowRunsToDone(t *testing.T, f *actionFlow) {
	f.release("deploy", "null")
	if f.start() {
		t.Fatal("the action started before the task it waits on was done")
	}
	f.release("deploy", `"done"`)
	elsewhere := machinename.Identity{ID: "id-elsewhere", Name: "elsewhere"}
	adopt := boardengine.AdoptRequest{Machine: elsewhere.Name, Identity: elsewhere, Prime: true, Now: time.Now()}
	if _, err := boardengine.WriteAdopt(f.hub.BoardDir(), adopt); err != nil {
		t.Fatalf("write the adopt: %v", err)
	}
	if f.start() {
		t.Fatal("the action started under a standing adopt hold")
	}
	// The release writes the board afresh, without the hold.
	f.release("deploy", `"done"`)
	if !f.start() {
		t.Fatal("the action did not start once the task it waits on was done")
	}
	pollkit.WaitFor(t, flowWait, flowInterval, "the script to run", func() bool {
		commit, err := os.ReadFile(filepath.Join(f.marks, "commit"))
		return err == nil && len(commit) > 0
	})

	locks, landing := f.landing()
	landed := make(chan error, 1)
	go func() {
		_, err := locks.Acquire(context.Background(), f.branch, landing, parentlock.Waiter{})
		landed <- err
	}()
	pollkit.WaitFor(t, flowWait, flowInterval, "the landing to queue", func() bool { return f.waiters(locks) == 1 })
	if f.landLockFree() {
		t.Error("the land lock is free while the script runs; want it held")
	}
	if action, ready := f.settleNow(); statusOf(action) != boardengine.StatusRunning || ready {
		t.Errorf("while the script runs the action is %q and the waiting task ready = %t; want running and false", statusOf(action), ready)
	}
	select {
	case err := <-landed:
		t.Fatalf("the landing got the parent lock while the script ran (error %v)", err)
	default:
	}
	if err := os.WriteFile(filepath.Join(f.marks, "go"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	action, ready := f.settle()
	head := gitkit.RevParse(t, f.hub.PrimeWorktree(), "HEAD")
	if statusOf(action) != boardengine.StatusDone || action.ActionCommit != head || action.ActionSettled.IsZero() || !ready {
		t.Errorf("settled as %q at %q (%s), the waiting task ready = %t; want done at %q and true", statusOf(action), action.ActionCommit, action.ActionFailure, ready, head)
	}
	if ranAt, err := os.ReadFile(filepath.Join(f.marks, "commit")); err != nil || strings.TrimSpace(string(ranAt)) != head {
		t.Errorf("the script ran at %q (error %v); want the prime at %q", ranAt, err, head)
	}
	select {
	case err := <-landed:
		if err != nil {
			t.Fatalf("the landing's wait for the parent lock = %v; want nil", err)
		}
	case <-time.After(flowWait):
		t.Fatal("the landing never got the parent lock")
	}
	if released, err := locks.Release(f.branch, landing); err != nil || !released {
		t.Fatalf("release the landing's lock = %t, %v; want true, nil", released, err)
	}
}

// waiters returns how many owners queue for a parent lock of locks.
func (f *actionFlow) waiters(locks *parentlock.Store) int {
	f.t.Helper()
	entries, err := locks.List()
	if err != nil {
		f.t.Fatalf("list the parent locks: %v", err)
	}
	waiting := 0
	for _, entry := range entries {
		waiting += len(entry.Waiters)
	}
	return waiting
}

// flowGivesWay lets a landing hold the parent lock while the run queues for it, and then gives the run a reason to end.
func flowGivesWay(t *testing.T, f *actionFlow) {
	locks, landing := f.landing()
	pausePath := hubgeom.PauseGeometryAs(f.hub.Location, true).RecordPath
	pause := func(live ...pauserecord.Entry) {
		t.Helper()
		if _, err := pauserecord.Update(pausePath, time.Now(), func(record *pauserecord.Record) error { record.Live = live; return nil }); err != nil {
			t.Fatalf("write the pause record: %v", err)
		}
	}
	freeParent := func() {
		t.Helper()
		if _, err := locks.Release(f.branch, landing); err != nil {
			t.Fatalf("release the landing's lock: %v", err)
		}
	}
	prime := f.hub.Location
	movePath := fabriclayout.MoveRecordPath(fabricengine.RecordsWorktreePath(prime, prime.WorktreeName))
	tests := []struct {
		name string
		// interrupt gives the queued run its reason,
		// and clear takes it away again.
		interrupt, clear func()
	}{
		{"pause", func() { pause(pauserecord.Entry{Scope: pauserecord.ScopeHub, PausedAt: time.Now()}) }, func() { pause(); freeParent() }},
		{"anchor change", func() {
			record := fabriclayout.MoveRecord{A: ".", B: "sub", Kind: fabriclayout.MoveKindMove}
			if err := state.WriteJSON(movePath, movePath+".lock", record); err != nil {
				t.Fatalf("write the move record: %v", err)
			}
			freeParent()
		}, func() {
			if err := os.Remove(movePath); err != nil {
				t.Fatalf("remove the move record: %v", err)
			}
		}},
		{"front task", func() {
			board, err := f.keeper.OpenBoard()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := board.FileFrontTask(map[string]any{"slug": "front", "title": "Front", "kind": "task", "labels": []string{"bug"}}, ""); err != nil {
				t.Fatalf("file the front task: %v", err)
			}
			if err := board.SetStatus("front", nil); err != nil {
				t.Fatalf("release the front task: %v", err)
			}
			freeParent()
		}, func() {
			if f.start() {
				t.Error("the action started again while the front task was open")
			}
		}},
	}
	if err := os.Remove(filepath.Join(f.marks, "commit")); err != nil {
		t.Fatal(err)
	}
	for _, tt := range tests {
		f.release("deploy", `"done"`)
		if _, err := locks.Acquire(context.Background(), f.branch, landing, parentlock.Waiter{}); err != nil {
			t.Fatalf("%s: hold the parent lock: %v", tt.name, err)
		}
		if !f.start() {
			t.Fatalf("%s: the action did not start", tt.name)
		}
		pollkit.WaitFor(t, flowWait, flowInterval, "the run to queue in case "+tt.name, func() bool { return f.waiters(locks) == 1 })
		tt.interrupt()

		action, ready := f.settle()

		if statusOf(action) != "" || action.Released.IsZero() || action.ActionRun != "" || ready {
			t.Errorf("%s: the action is %q with the run %q, its release kept = %t; want released with no run", tt.name, statusOf(action), action.ActionRun, !action.Released.IsZero())
		}
		if !f.landLockFree() {
			t.Errorf("%s: the land lock is still held", tt.name)
		}
		tt.clear()
	}
	if _, err := os.Stat(filepath.Join(f.marks, "commit")); err == nil {
		t.Error("the script ran; want it never started")
	}
}

// flowEndsAStrayScript settles a run whose record names a live script and a runner that is gone.
func flowEndsAStrayScript(t *testing.T, f *actionFlow) {
	f.release("deploy", `"done"`)
	stray := exec.Command("sleep", "600")
	proc.Detach(stray)
	if err := stray.Start(); err != nil {
		t.Fatalf("start the stray script: %v", err)
	}
	died := make(chan struct{})
	go func() { _ = stray.Wait(); close(died) }()
	t.Cleanup(func() { _ = stray.Process.Kill() })

	launch := f.keeper.Launch
	defer func() { f.keeper.Launch = launch }()
	f.keeper.Launch = func(slug, runID string) error {
		pid := stray.Process.Pid
		started, _ := proc.StartTime(pid)
		path := filepath.Join(runOf(f.hub.Location, slug, runID).Dir, "run.json")
		f.ended <- nil
		return state.WriteJSON(path, path+".lock", actionengine.RunRecord{
			Runner: proc.TreeRecord{PID: pid, StartTime: "another start"},
			Script: proc.TreeRecord{PID: pid, PGID: pid, StartTime: started},
		})
	}
	if !f.start() {
		t.Fatal("the action did not start")
	}

	action, ready := f.settle()

	if statusOf(action) != boardengine.StatusFailed || !strings.Contains(action.ActionFailure, "without an outcome") || ready {
		t.Errorf("settled as %q (%s), the waiting task ready = %t; want failed with no outcome and false", statusOf(action), action.ActionFailure, ready)
	}
	select {
	case <-died:
	case <-time.After(flowWait):
		t.Error("the stray script still runs")
	}
}

// requireStopRefused fails the test unless strand's stop of the action is refused with an error that holds want.
func (f *actionFlow) requireStopRefused(strand, want string) {
	f.t.Helper()
	if err := stopAction(f.hub.Location, "ship", strand); err == nil || !strings.Contains(err.Error(), want) {
		f.t.Errorf("the stop by %q = %v; want a refusal that names %q", strand, err, want)
	}
}

// flowStops stops an action whose runner is a process of its own, as the stop ends that process.
func flowStops(t *testing.T, f *actionFlow) {
	for _, mark := range []string{"commit", "go"} {
		if err := os.Remove(filepath.Join(f.marks, mark)); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	lym := lymbin.Build(t)
	launch := f.keeper.Launch
	defer func() { f.keeper.Launch = launch }()
	var record string
	f.keeper.Launch = func(slug, runID string) error {
		record = filepath.Join(runOf(f.hub.Location, slug, runID).Dir, "run.json")
		runner := execkit.Command(lym, groupName, runnerVerb, slug, runID)
		runner.Dir = f.hub.Location.AnchorPath()
		// With no user bus to ask, the runner stays in the scope that caps the test run.
		runner.Env = append(battencli.CommandEnv(os.Environ()), "DBUS_SESSION_BUS_ADDRESS=", "XDG_RUNTIME_DIR=")
		proc.Detach(runner)
		if err := runner.Start(); err != nil {
			return err
		}
		t.Cleanup(func() { _ = runner.Process.Kill() })
		go func() { _ = runner.Wait(); f.ended <- nil }()
		return nil
	}
	f.release("deploy", `"done"`)
	if !f.start() {
		t.Fatal("the action did not start")
	}
	pollkit.WaitFor(t, flowWait, flowInterval, "the script to run", func() bool {
		commit, err := os.ReadFile(filepath.Join(f.marks, "commit"))
		return err == nil && len(commit) > 0
	})
	var run actionengine.RunRecord
	pollkit.WaitFor(t, flowWait, flowInterval, "the run's record to name the script's process", func() bool {
		var err error
		run, _, err = state.ReadJSON[actionengine.RunRecord](record, record+".lock")
		return err == nil && run.Script.PID != 0
	})
	reading, err := readBoard(f.hub.Location)
	if err != nil {
		t.Fatal(err)
	}
	if holder, err := actionengine.LandLockHolder(runsDir(f.hub.Location), reading.Tasks); err != nil || holder != "ship" {
		t.Errorf("LandLockHolder() = %q, %v; want ship", holder, err)
	}

	f.requireStopRefused("ly:task:darn", "only the operator and an orch")
	if err := stopAction(f.hub.Location, "ship", "ly:orch"); err != nil {
		t.Fatalf("the orch's stop = %v; want nil", err)
	}

	action, ready := f.settle()
	if statusOf(action) != boardengine.StatusFailed || action.ActionFailure != "stopped by ly:orch" || ready {
		t.Errorf("settled as %q (%s), the waiting task ready = %t; want failed, stopped by ly:orch, and false", statusOf(action), action.ActionFailure, ready)
	}
	pollkit.WaitFor(t, flowWait, flowInterval, "the script's process to end", func() bool { return !proc.IsRunning(run.Script.PID) })
	if !f.landLockFree() {
		t.Error("the land lock is still held after the stop")
	}
	locks, landing := f.landing()
	ctx, cancel := context.WithTimeout(context.Background(), flowWait)
	defer cancel()
	if _, err := locks.Acquire(ctx, f.branch, landing, parentlock.Waiter{}); err != nil {
		t.Fatalf("a landing's wait for the parent lock after the stop = %v; want nil", err)
	}
	if _, err := locks.Release(f.branch, landing); err != nil {
		t.Fatalf("release the landing's lock: %v", err)
	}
	f.requireStopRefused("", "failed")
}

// flowReplacesLym runs a script that renames a new file over the binary the dobby started from.
func flowReplacesLym(t *testing.T, f *actionFlow) {
	installed := filepath.Join(f.marks, "lym")
	for _, name := range []string{"lym", "built"} {
		if err := os.WriteFile(filepath.Join(f.marks, name), []byte(name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// startDobby makes the keeper that of a dobby started from the binary installed now.
	startDobby := func() {
		started, err := os.Stat(installed)
		if err != nil {
			t.Fatal(err)
		}
		f.keeper.CanReexec = func() bool { return true }
		f.keeper.RunsInstalled = func() bool {
			now, err := os.Stat(installed)
			return err == nil && os.SameFile(started, now)
		}
	}
	startDobby()
	f.release("install", `"done"`)
	if !f.start() {
		t.Fatal("the action did not start")
	}

	if action, ready := f.settle(); statusOf(action) != boardengine.StatusRunning || action.ActionSucceeded.IsZero() || ready {
		t.Errorf("with the old binary running the action is %q, its success recorded at %s and the waiting task ready = %t; want running, a time and false",
			statusOf(action), action.ActionSucceeded, ready)
	}
	f.requireStopRefused("", `outcome "done"`)
	startDobby()
	if action, ready := f.settleNow(); statusOf(action) != boardengine.StatusDone || !ready {
		t.Errorf("with the new binary running the action is %q (%s) and the waiting task ready = %t; want done and true", statusOf(action), action.ActionFailure, ready)
	}
}

// flowFailures runs each script that fails.
// The one that commits comes last, since it leaves the prime ahead of origin.
func flowFailures(t *testing.T, f *actionFlow) {
	head := gitkit.RevParse(t, f.hub.PrimeWorktree(), "HEAD")
	for _, tt := range []struct {
		script, commit, want, output string
		// logged reports whether the script started, and so has a log.
		logged bool
	}{
		{"broken", strings.Repeat("0", len(head)), "the script did not start", "", false},
		{"broken", head, "exited with code 3", "boom", true},
		{"slow", "", "ran past its timeout", "", true},
		{"commits", "", "moved the prime's HEAD", "", true},
	} {
		f.releaseFor(tt.script, `"done"`, tt.commit)
		if !f.start() {
			t.Fatalf("%s: the action did not start", tt.script)
		}

		action, ready := f.settle()

		if statusOf(action) != boardengine.StatusFailed || !strings.Contains(action.ActionFailure, tt.want) || ready {
			t.Errorf("%s: settled as %q (%s), the waiting task ready = %t; want failed, a reason holding %q, and false", tt.script, statusOf(action), action.ActionFailure, ready, tt.want)
		}
		if strings.Contains(action.ActionFailure, f.hub.Location.HubPath) {
			t.Errorf("%s: the reason %q holds the hub's path; want none of this machine's paths", tt.script, action.ActionFailure)
		}
		reports, err := f.keeper.Reports(func(string, string) bool { return false })
		if err != nil || len(reports) != 1 || reports[0].Output != tt.output || (reports[0].LogPath != "") != tt.logged || !slices.Equal(reports[0].Waiting, []string{"T2 after"}) {
			t.Errorf("%s: Reports() = %+v, %v; want one with the output %q, its log and T2 after waiting", tt.script, reports, err, tt.output)
		}
		if f.start() {
			t.Errorf("%s: the failed action started again by itself", tt.script)
		}
	}
}
