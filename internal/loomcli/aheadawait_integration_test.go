// aheadawait_integration_test.go drives the Ahead-Await and Dependency-Await rows on a hub with a bare origin.
// The rows are built by their registry entry over the real wiring, and the hub is a copy of a registered template.
// It covers the refusal of a merge over an uncommitted file in the task worktree.
// It covers the parent merge with its merge record, the board's plan-ahead mark,
// and the branch point a drift capture is admitted on.
// It drives Dependency-Await's drift re-capture after the merge through the detached child.
// The re-capture runs as far as Drift-Await counting it.
// It also holds the await hub fixture and the goto cases of a parked run.
// TestAwait_ParkedRunGotoLeavesItPausedThenMergesTheParentOnceItsDependencyLands drives those cases.
// Each test runs its steps in order over one hub.
// This package's own testmain_test.go arms the hermetic git test environment for the whole binary,
// so this file adds no TestMain.

package loomcli

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrecipe"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shedverbs"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// awaitDependency is the slug of the board entry the run depends on.
const awaitDependency = "dependency"

// pushedPairHubRegistration is the template of a hub holding the template pair, whose prime branch is on origin.
// The pair hub's prime branch has no upstream, so the tests that read the parent's upstream copy this one.
var pushedPairHubRegistration = &hubforge.Registration{
	Key:  "loomcli-pushed-pair-hub",
	Base: pairHubShape,
	Build: func(tb testing.TB, h *hubforge.Hub) {
		gitkit.Git(tb, h.PrimeWorktree(), "push", "-q", "-u", "origin", "HEAD")
	},
}

// awaitHub is a hub whose prime branch is on origin, with the template pair as the run that depends on awaitDependency.
// landings counts the commits landDependency made on the parent's upstream.
// dependencyDone is set once landDependency marked the dependency done.
type awaitHub struct {
	t              *testing.T
	h              *hubforge.Hub
	location       *lymcwd.Location
	board          *boardengine.Board
	parentBranch   string
	taskBranch     string
	landings       int
	dependencyDone bool
}

// newAwaitHub forges the hub, pushes the prime branch to origin and seeds the run's and the dependency's board entries.
// It also writes and commits the run's status file, which a running run always holds.
// The dependency's run is past its plan's approval, and the run's entry carries it as its plan-ahead mark.
func newAwaitHub(t *testing.T) *awaitHub {
	t.Helper()
	h := copyHubTemplate(t, pushedPairHubRegistration)
	location, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(hubforge.TemplatePairSlug))
	if err != nil {
		t.Fatalf("lymcwd.ResolveWorktree() error = %v", err)
	}
	boardConfig, err := boardengine.LoadConfig(configengine.Dirs{Board: h.BoardDir()}, "board")
	if err != nil {
		t.Fatalf("load board config: %v", err)
	}
	boardConfig.Path = h.BoardDir()
	board := boardengine.New(boardConfig)
	for _, entry := range []struct {
		slug, status string
		depends      []string
	}{
		{awaitDependency, "running · Weave", nil},
		{hubforge.TemplatePairSlug, "running · Ahead-Await", []string{awaitDependency}},
	} {
		payload := map[string]any{"slug": entry.slug, "title": "Title of " + entry.slug, "kind": "task", "labels": []string{"bug"}, "recipe": shedrun.RecipeArras}
		if entry.depends != nil {
			payload["depends_on"] = entry.depends
		}
		if _, err := board.UpsertTask(payload); err != nil {
			t.Fatalf("seed board task %q: %v", entry.slug, err)
		}
		if err := board.SetRunStatus(entry.slug, entry.status); err != nil {
			t.Fatalf("set run status of %q: %v", entry.slug, err)
		}
	}
	if err := board.SetAheadOf(hubforge.TemplatePairSlug, []string{awaitDependency}); err != nil {
		t.Fatalf("set the run's plan-ahead mark: %v", err)
	}
	status := shedengine.Status{CurrentProducer: loomshed.NameAheadAwait, State: shedengine.StateRunning}
	if err := state.WriteJSON(shedrun.StatusFile(location, shedrun.SelfRunID), shedrun.StatusLock(location, shedrun.SelfRunID), status); err != nil {
		t.Fatalf("write the run's status file: %v", err)
	}
	if _, _, err := commitRunStatus(location, hubforge.TemplatePairSlug); err != nil {
		t.Fatalf("commit the run's status file: %v", err)
	}
	return &awaitHub{
		t:            t,
		h:            h,
		location:     location,
		board:        board,
		parentBranch: gitkit.CurrentBranch(t, h.PrimeWorktree()),
		taskBranch:   gitkit.CurrentBranch(t, h.PairCodeWorktree(hubforge.TemplatePairSlug)),
	}
}

// steps returns the function that runs one step of a test over the hub as a subtest, in order.
// A step's failures name the subtest, and a failed step ends the test since the steps after it read what it left.
// The hub's helpers fail through the subtest's own T while the step runs.
func (a *awaitHub) steps(t *testing.T) func(name string, body func(t *testing.T)) {
	return func(name string, body func(t *testing.T)) {
		t.Helper()
		if !t.Run(name, func(sub *testing.T) {
			a.t = sub
			defer func() { a.t = t }()
			body(sub)
		}) {
			t.FailNow()
		}
	}
}

// row builds the named row in phase through the DependencyAwait registry entry, over the run's real deps.
func (a *awaitHub) row(name, phase string) shedengine.ShedProducer {
	a.t.Helper()
	construct, err := shedrecipe.Lookup("DependencyAwait")
	if err != nil {
		a.t.Fatalf("shedrecipe.Lookup() error = %v", err)
	}
	env := shedrecipe.Env{Landing: a.landing(), DependencyAwait: dependencyAwaitDeps(a.location, shedrun.SelfRunID)}
	producer, err := construct(shedrecipe.RowIdentity{Name: name}, shedrecipe.Config{"phase": phase}, env)
	if err != nil {
		a.t.Fatalf("build %s: %v", name, err)
	}
	return producer
}

// landing returns the run's real landing deps.
func (a *awaitHub) landing() landingshed.Deps {
	return landingDeps(a.location, shedrun.RecipeArras, hubgeom.WebsterGeometry(a.location), a.taskBranch, a.parentBranch,
		false, modelspec.Registry{}, &shuttleengine.Runner{}, landingshed.Config{}, "", nil, nil, nil, planVerifySource(a.location),
		parentLockDeps(a.location, shedrun.SelfRunID, "", ""))
}

// call runs one pass of producer.
func (a *awaitHub) call(producer shedengine.ShedProducer) (shedengine.Outcome, shedengine.OutputPointer) {
	a.t.Helper()
	outcome, pointer, err := producer.Call(context.Background())
	if err != nil {
		a.t.Fatalf("Call() error = %v", err)
	}
	return outcome, pointer
}

// seedRecord writes a plan-ahead record holding verdict over the dependency.
func (a *awaitHub) seedRecord(verdict string) {
	a.t.Helper()
	err := loomshed.UpdatePlanAhead(loomengine.PlanAheadRecordPath(a.location), loomengine.PlanAheadRecordLockPath(a.location), func(loomshed.PlanAheadRecord, bool) (loomshed.PlanAheadRecord, error) {
		return loomshed.PlanAheadRecord{Verdict: verdict, Dependencies: []loomshed.PlanAheadDependency{{Slug: awaitDependency}}}, nil
	})
	if err != nil {
		a.t.Fatalf("seed the plan-ahead record: %v", err)
	}
}

// record reads the working plan-ahead record.
func (a *awaitHub) record() loomshed.PlanAheadRecord {
	a.t.Helper()
	record, _, err := loomshed.ReadPlanAhead(loomengine.PlanAheadRecordPath(a.location), loomengine.PlanAheadRecordLockPath(a.location))
	if err != nil {
		a.t.Fatalf("ReadPlanAhead() error = %v", err)
	}
	return record
}

// land marks the dependency done on the board.
func (a *awaitHub) land() {
	a.t.Helper()
	done := boardengine.StatusDone
	if err := a.board.SetStatus(awaitDependency, &done); err != nil {
		a.t.Fatalf("land the dependency: %v", err)
	}
}

// aheadOf returns the run's board entry's plan-ahead mark.
func (a *awaitHub) aheadOf() []string {
	a.t.Helper()
	task, found, err := a.board.GetTask(hubforge.TemplatePairSlug)
	if err != nil || !found {
		a.t.Fatalf("GetTask() = %v, %v", found, err)
	}
	return task.AheadOf
}

// recordsHead returns the head of the run's records checkout.
func (a *awaitHub) recordsHead() string {
	a.t.Helper()
	return gitkit.RevParse(a.t, fabricengine.RecordsWorktree(a.location), "HEAD")
}

// taskHead returns the head of the run's code checkout.
func (a *awaitHub) taskHead() string {
	a.t.Helper()
	return gitkit.RevParse(a.t, a.h.PairCodeWorktree(hubforge.TemplatePairSlug), "HEAD")
}

// mergeRecordPath is the run's merge record.
func (a *awaitHub) mergeRecordPath() string {
	return landingshed.MergeRecordPath(loomengine.LoomScratchDir(a.location))
}

// TestAwait_AheadAwaitMergesAndSettlesOverARealHub drives the DependencyAwait rows over a copy of the await hub.
// The flow runs from a wait verdict to a settled record.
// Once the dependency lands, a merge over an uncommitted file in the task worktree is refused, leaving the hub untouched.
// The row then merges the parent's upstream tip, with the local parent branch behind origin.
// The capture's branch point is then the merged tip, which Drift-Baseline's capture check admits.
// The drift re-capture after the merge ends the flow, over the same hub and a second upstream commit.
// It writes the drift config and the merge record's aligned tip, which the steps before it leave unset.
// The test is parallel and shares no process-global state; its steps run in order.
func TestAwait_AheadAwaitMergesAndSettlesOverARealHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	a := newAwaitHub(t)
	step := a.steps(t)
	aheadAwait := a.row(loomshed.NameAheadAwait, loomshed.DependencyAwaitBeforePlan)

	a.seedRecord(loomshed.AheadVerdictWait)
	forkPoint := a.taskHead()
	landed := gitkit.CommitOnBare(t, a.h.CodeBare, a.parentBranch, "landed.txt", "landed\n", "the dependency landed")
	a.land()

	// The refusal names its kind of work and its way forward.
	// It leaves the task head, the merge record and the plan-ahead record's merge marks untouched.
	step("MergeIsRefusedOverAnUncommittedFileInTheTaskWorktree", func(t *testing.T) {
		dirt := filepath.Join(a.h.PairCodeWorktree(hubforge.TemplatePairSlug), "dirt.txt")
		if err := os.WriteFile(dirt, []byte("dirt\n"), 0o644); err != nil {
			t.Fatalf("write the uncommitted file: %v", err)
		}
		head := a.taskHead()

		outcome, pointer := a.call(a.row(loomshed.NameAheadAwait, loomshed.DependencyAwaitBeforePlan))

		if outcome != shedengine.Stuck {
			t.Fatalf("Call() = %v; want Stuck", outcome)
		}
		for _, want := range []string{"uncommitted changes before the merge-in", "dirt.txt", "remove them from the task worktree", "lym loom resume"} {
			if !strings.Contains(pointer.Reason, want) {
				t.Errorf("Stuck reason = %q; want it to hold %q", pointer.Reason, want)
			}
		}
		if record := a.record(); record.MergedTip != "" || record.Merged || record.Settled || a.taskHead() != head {
			t.Errorf("plan-ahead record = %+v at task head %s; want no merge marks at %s", record, a.taskHead(), head)
		}
		if _, err := os.Stat(a.mergeRecordPath()); !os.IsNotExist(err) {
			t.Errorf("stat the merge record = %v; want none written", err)
		}
		if err := os.Remove(dirt); err != nil {
			t.Fatalf("remove the uncommitted file: %v", err)
		}
	})

	step("OnceTheDependencyLandsItMergesTheUpstreamTipAndSettles", func(t *testing.T) {
		recordsBefore := a.recordsHead()
		if outcome, pointer := a.call(aheadAwait); outcome != shedengine.Done {
			t.Fatalf("Call() = %v (%s); want Done", outcome, pointer.Reason)
		}
		if head := a.taskHead(); head != landed {
			t.Errorf("task head = %s; want the upstream tip %s", head, landed)
		}
		if local := gitkit.RevParse(t, a.h.PrimeWorktree(), "refs/heads/"+a.parentBranch); local != forkPoint {
			t.Errorf("local parent = %s; want it left behind origin at %s", local, forkPoint)
		}
		record := a.record()
		if record.Parked != "" || record.MergedTip != landed || !record.Merged || !record.Settled {
			t.Errorf("plan-ahead record = %+v; want unparked, merged and settled at %s", record, landed)
		}
		merge, found, err := landingshed.ReadMergeRecord(a.mergeRecordPath())
		if err != nil || !found || merge.MergedTip != landed || merge.AlignedTip != landed {
			t.Errorf("merge record = %+v, %v, %v; want merged and aligned tips %s", merge, found, err, landed)
		}
		if merge.ParentBranch != a.parentBranch || merge.TaskBase != forkPoint || merge.TaskHead != forkPoint || merge.MergeCommit != landed || merge.UpToDate {
			t.Errorf("merge record = %+v; want parent branch %s, task base and head %s, merge commit %s and not up to date", merge, a.parentBranch, forkPoint, landed)
		}
		if got := a.aheadOf(); len(got) != 0 {
			t.Errorf("ahead_of = %v; want it cleared", got)
		}
		if _, err := os.Stat(landingshed.FixerAttemptsPath(loomengine.LoomDurableDir(a.location), loomshed.NameAheadAwait)); !os.IsNotExist(err) {
			t.Errorf("stat the row's fixer attempts = %v; want none, since no fixer runs", err)
		}
		subjects := strings.Split(strings.TrimSpace(gitkit.Git(t, fabricengine.RecordsWorktree(a.location), "log", "--format=%s", recordsBefore+"..HEAD")), "\n")
		want := []string{
			"loom: Ahead-Await settled the plan-ahead record",
			"loom: Ahead-Await merged the parent at " + landed,
		}
		if len(subjects) < len(want) || !reflect.DeepEqual(subjects[:len(want)], want) {
			t.Errorf("records commits since the call, newest first = %q; want %q first", subjects, want)
		}

		base, err := pairMergeBase(a.location)()
		if err != nil || base != landed {
			t.Fatalf("pairMergeBase() = %s, %v; want the merged tip %s", base, err, landed)
		}
		status := shedengine.Status{CurrentProducer: loomshed.NameDriftBaseline, State: shedengine.StateRunning}
		if err := driftengine.CheckMainCapture(status, a.taskHead(), base, nil); err != nil {
			t.Errorf("CheckMainCapture() at Drift-Baseline = %v; want nil", err)
		}
	})

	t.Run("DriftRecaptureAfterTheMerge", a.recaptureAfterTheMerge)
}

// recaptureAfterTheMerge drives the drift re-capture over the loom wiring, on the hub of the merge steps before it.
// It runs on the tree Dependency-Await's merge leaves, with the local parent branch behind origin.
// A second upstream commit gives the merge a tip of its own to bring in.
// The capture passes through the detached child.
// Drift-Await then counts it, since its head is HEAD.
// The merge runs over a merge record that holds an aligned tip, which the merge keeps beside its merged tip.
func (a *awaitHub) recaptureAfterTheMerge(t *testing.T) {
	step := a.steps(t)
	driftFile := configengine.ConfigFile(a.h.BoardDir(), "drift")
	if err := os.MkdirAll(filepath.Dir(driftFile), 0o755); err != nil {
		t.Fatalf("make the config directory: %v", err)
	}
	driftYAML := "enabled: true\ncapture:\n  command: 'mkdir -p {baseline_dir} && echo ok > {baseline_dir}/profile.txt'\n  timeout_min: 1\n"
	if err := os.WriteFile(driftFile, []byte(driftYAML), 0o644); err != nil {
		t.Fatalf("write the drift config: %v", err)
	}
	if err := shedrun.WriteSeed(a.location, shedrun.SelfRunID, shedrun.Seed{Recipe: shedrun.RecipeArras, Driver: shedrun.DriverGo}); err != nil {
		t.Fatalf("write the run's seed: %v", err)
	}
	statusPath, statusLockPath := shedrun.StatusFile(a.location, shedrun.SelfRunID), shedrun.StatusLock(a.location, shedrun.SelfRunID)
	standAt := func(t *testing.T, row string) {
		t.Helper()
		status := shedengine.Status{CurrentProducer: row, State: shedengine.StateRunning}
		if err := state.WriteJSON(statusPath, statusLockPath, status); err != nil {
			t.Fatalf("write the run's status file: %v", err)
		}
	}
	paths := driftengine.NewPaths(a.location.AnchorPath())
	err := driftengine.UpdateScope(paths, func(driftengine.ScopeRecord, bool) (driftengine.ScopeRecord, error) {
		return driftengine.ScopeRecord{Scope: driftengine.ScopeFull, Diff: driftengine.DiffLines}, nil
	})
	if err != nil {
		t.Fatalf("write the scope record: %v", err)
	}
	localParent := gitkit.RevParse(t, a.h.PrimeWorktree(), "refs/heads/"+a.parentBranch)

	step("ThroughTheDetachedChild", func(t *testing.T) {
		standAt(t, loomshed.NameDependencyAwait)
		if err := landingshed.WriteMergeRecord(a.mergeRecordPath(), landingshed.MergeRecord{AlignedTip: "earlier"}); err != nil {
			t.Fatalf("WriteMergeRecord() error = %v", err)
		}
		landed := gitkit.CommitOnBare(t, a.h.CodeBare, a.parentBranch, "recaptured.txt", "recaptured\n", "the dependency landed again")
		tip, reason, err := landingshed.MergeParent(context.Background(), a.landing(), loomshed.NameDependencyAwait)
		if tip != landed || reason != "" || err != nil {
			t.Fatalf("MergeParent() = %q, %q, %v; want the tip %s", tip, reason, err, landed)
		}
		if local := gitkit.RevParse(t, a.h.PrimeWorktree(), "refs/heads/"+a.parentBranch); local != localParent {
			t.Fatalf("local parent = %s; want it left behind origin at %s", local, localParent)
		}
		record, _, err := landingshed.ReadMergeRecord(a.mergeRecordPath())
		if err != nil || record.AlignedTip != "earlier" || record.MergedTip != landed {
			t.Errorf("merge record = %+v, %v; want the earlier aligned tip kept beside the merged tip %s", record, err, landed)
		}

		deps := driftDeps(a.location, statusPath, statusLockPath, driftTables{runID: shedrun.SelfRunID})
		// The wiring starts the running binary, which under go test is the test binary, so the start is told here.
		bin := lymbin.Build(t)
		deps.StartCapture = func() error {
			_, err := driftengine.StartCapture(captureSpawnRequest(a.location, paths, bin))
			return err
		}

		reason, err = driftengine.Recapture(context.Background(), loomshed.NameDependencyAwait, deps, tip)

		if reason != "" || err != nil {
			t.Fatalf("Recapture() = %q, %v; want the capture passed", reason, err)
		}
		capture, found, err := driftengine.ReadCapture(paths)
		if err != nil || !found || capture.State != driftengine.CapturePassed || capture.Head != a.taskHead() || capture.Head != landed {
			t.Errorf("capture record = %+v, %v, %v; want a pass at HEAD, the merged tip %s", capture, found, err, landed)
		}
		standAt(t, loomshed.NameDriftAwait)
		outcome, pointer, err := driftengine.NewDriftAwait(loomshed.NameDriftAwait, deps).Call(context.Background())
		if err != nil || outcome != shedengine.Done {
			t.Errorf("Drift-Await Call() = %v (%s), %v; want Done", outcome, pointer.Reason, err)
		}
	})
}

// parkAtAheadAwait parks the run at Ahead-Await on a wait verdict, so its park mark is committed.
func (a *awaitHub) parkAtAheadAwait() {
	a.t.Helper()
	a.seedRecord(loomshed.AheadVerdictWait)
	if outcome, _ := a.call(a.row(loomshed.NameAheadAwait, loomshed.DependencyAwaitBeforePlan)); outcome != shedengine.Yield {
		a.t.Fatalf("Call() = %v; want Yield", outcome)
	}
}

// commitParkedRecord writes the plan-ahead record parked at row, holding mergedTip, and commits it.
func (a *awaitHub) commitParkedRecord(row, mergedTip string) {
	a.t.Helper()
	err := loomshed.UpdatePlanAhead(loomengine.PlanAheadRecordPath(a.location), loomengine.PlanAheadRecordLockPath(a.location), func(loomshed.PlanAheadRecord, bool) (loomshed.PlanAheadRecord, error) {
		return loomshed.PlanAheadRecord{Verdict: loomshed.AheadVerdictWait, Parked: row, MergedTip: mergedTip}, nil
	})
	if err != nil {
		a.t.Fatalf("write the parked plan-ahead record: %v", err)
	}
	rel := loomengine.PlanAheadRecordRel()
	if _, _, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), a.location, []string{rel}, "test: park the run", fabricengine.EnvSyncOptions()); err != nil {
		a.t.Fatalf("commit the parked plan-ahead record: %v", err)
	}
}

// holdLock takes the lock at lockPath until the test ends.
func (a *awaitHub) holdLock(lockPath string) {
	a.t.Helper()
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		a.t.Fatalf("make the lock's directory: %v", err)
	}
	held, free, err := lock.TryAcquireWriteLock(lockPath)
	if err != nil || !free {
		a.t.Fatalf("TryAcquireWriteLock() = %v, %v; want the lock taken", free, err)
	}
	a.t.Cleanup(func() { _ = held.Release() })
}

// prime resolves the hub's prime worktree.
func (a *awaitHub) prime() *lymcwd.Location {
	a.t.Helper()
	prime, err := primeOfHub(a.location)
	if err != nil {
		a.t.Fatalf("primeOfHub() error = %v", err)
	}
	return prime
}

// driverLockPath is the run's driver lock.
func (a *awaitHub) driverLockPath() string {
	return shedrun.DriverLock(a.location, shedrun.SelfRunID)
}

// battenRunLockPath is batten's run lock of the run, in the prime.
func (a *awaitHub) battenRunLockPath() string {
	return shedrun.RunLock(a.prime(), seedSlug(a.location.WorktreeName))
}

// heldLocks reports whether the run's driver lock and batten's run lock are held.
func (a *awaitHub) heldLocks() (driver, batten bool) {
	a.t.Helper()
	driver, err := lockHeldAt(a.driverLockPath())
	if err != nil {
		a.t.Fatalf("probe the driver lock: %v", err)
	}
	batten, err = lockHeldAt(a.battenRunLockPath())
	if err != nil {
		a.t.Fatalf("probe batten's run lock: %v", err)
	}
	return driver, batten
}

// committedRecord reads the plan-ahead record at the committed HEAD of the records checkout, zero when it holds none.
func (a *awaitHub) committedRecord() loomshed.PlanAheadRecord {
	a.t.Helper()
	data, found, err := fabricengine.CommittedAnchoredFile(a.location, loomengine.PlanAheadRecordRel())
	if err != nil {
		a.t.Fatalf("CommittedAnchoredFile() error = %v", err)
	}
	if !found {
		return loomshed.PlanAheadRecord{}
	}
	record, err := loomshed.ParsePlanAhead(data)
	if err != nil {
		a.t.Fatalf("ParsePlanAhead() error = %v", err)
	}
	return record
}

// awaitParkedGotoCases drives `lym loom goto` over the spec the loom receiver arms, against a run parked on a's hub.
// A running run whose committed plan-ahead record holds a park mark, with its driver lock free, is moved and left paused.
// The move clears the park mark and commits the clear, also for a clear left uncommitted.
// The driver lock and batten's run lock are both held until the move is done, and free after it.
// A goto to Plan-Write also settles a record holding a merged tip.
// The cases run in order as subtests of t over a's hub.
// Each starts from a committed record with no park mark and no merged tip.
// The hub's dependency must still be pending when it is called.
func awaitParkedGotoCases(t *testing.T, a *awaitHub) {
	t.Helper()
	parent := a.t

	tests := []struct {
		name string
		// row is the row the run's status stands at.
		row    string
		target string
		// arrange leaves the run in the state under test.
		arrange     func(a *awaitHub)
		wantState   shedengine.State
		wantMerged  bool
		wantSettled bool
		// wantJudged is the state runfsm.Judge derives for the run after the goto with nothing set aside, unchecked when empty.
		wantJudged runfsm.State
	}{
		{
			name:      "AParkedRunMovesToItsOwnRowAndIsUnparked",
			row:       loomshed.NameAheadAwait,
			target:    loomshed.NameAheadAwait,
			arrange:   func(a *awaitHub) { a.parkAtAheadAwait() },
			wantState: shedengine.StatePaused,
		},
		{
			name:        "AGotoToPlanWriteSettlesAMergedRecordThatIsNotSettled",
			row:         loomshed.NameDependencyAwait,
			target:      loomshed.NamePlanWrite,
			arrange:     func(a *awaitHub) { a.commitParkedRecord(loomshed.NameDependencyAwait, "merged-tip") },
			wantState:   shedengine.StatePaused,
			wantMerged:  true,
			wantSettled: true,
			wantJudged:  runfsm.Paused,
		},
		{
			name:   "AClearLeftUncommittedIsCommitted",
			row:    loomshed.NameAheadAwait,
			target: loomshed.NameAheadAwait,
			arrange: func(a *awaitHub) {
				a.parkAtAheadAwait()
				err := loomshed.UpdatePlanAhead(loomengine.PlanAheadRecordPath(a.location), loomengine.PlanAheadRecordLockPath(a.location),
					func(record loomshed.PlanAheadRecord, _ bool) (loomshed.PlanAheadRecord, error) {
						record.Parked = ""
						return record, nil
					})
				if err != nil {
					a.t.Fatalf("clear the working park mark: %v", err)
				}
			},
			wantState: shedengine.StatePaused,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a.t = t
			defer func() { a.t = parent }()
			a.commitParkedRecord("", "")
			c := a.gotoCLI()
			a.writeStatus(tt.row, shedengine.StateRunning)
			tt.arrange(a)
			spec := c.specFor("goto")
			admitted := spec.GotoAdmitted
			spec.GotoAdmitted = func(target string) error {
				if driver, batten := a.heldLocks(); !driver || !batten {
					t.Errorf("locks held during the move = driver %v, batten %v; want both held", driver, batten)
				}
				return admitted(target)
			}

			_, err := shedverbs.RunGoto(context.Background(), &spec, tt.target, "")

			if err != nil {
				t.Fatalf("RunGoto() error = %v; want none", err)
			}
			if driver, batten := a.heldLocks(); driver || batten {
				t.Errorf("locks held after the goto = driver %v, batten %v; want both free", driver, batten)
			}
			moved := a.readStatus()
			if moved.State != tt.wantState || moved.CurrentProducer != tt.target {
				t.Errorf("status = %q at %q; want %q at %q", moved.State, moved.CurrentProducer, tt.wantState, tt.target)
			}
			committed := a.committedRecord()
			if committed.Parked != "" || committed.Merged != tt.wantMerged || committed.Settled != tt.wantSettled {
				t.Errorf("committed record = %+v; want no park mark, merged %v and settled %v", committed, tt.wantMerged, tt.wantSettled)
			}
			if tt.wantJudged != "" {
				if got := a.judgedState(); got != tt.wantJudged {
					t.Errorf("judged state after the goto = %q; want %q", got, tt.wantJudged)
				}
			}
		})
	}
}
