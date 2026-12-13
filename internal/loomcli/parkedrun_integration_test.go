// parkedrun_integration_test.go drives a parked run's Dependency-Await and Ahead-Await rows on a bare-origin hub.
// It covers a Stuck on a refused merge, which unparks the run and halts it, and a goto the recipe's guard refuses.
// It covers the rows' next call after a goto to their own row or to Plan-Write, as `lym loom resume` re-enters them.
// It also covers the dobby's resume pass of a parked run whose dependency landed, as far as the start admits it.
// It reuses the hub fixtures of aheadawait_integration_test.go.

package loomcli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/shedbuild"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shedverbs"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// gotoCLI returns the receiver `lym loom goto` runs over, with the run's routing loaded.
func (a *awaitHub) gotoCLI() *loomCLI {
	a.t.Helper()
	c := &loomCLI{
		location: a.location,
		runID:    shedrun.SelfRunID,
		recipe:   shedrun.RecipeArras,
		shedPaths: shedbuild.ShedPaths{
			StatusPath:     shedrun.StatusFile(a.location, shedrun.SelfRunID),
			StatusLockPath: shedrun.StatusLock(a.location, shedrun.SelfRunID),
			LockPath:       shedrun.RunLock(a.location, shedrun.SelfRunID),
		},
		parentCodeDirt: func() (string, []string, bool, error) { return "", nil, false, nil },
		endFixers:      func() error { return nil },
		retireRuns:     func() (int, error) { return 0, nil },
	}
	if err := c.loadRouting(); err != nil {
		a.t.Fatalf("loadRouting() error = %v", err)
	}
	return c
}

// gotoRow runs `lym loom goto --to target` over c and returns its error.
func (a *awaitHub) gotoRow(c *loomCLI, target string) error {
	a.t.Helper()
	spec := c.specFor("goto")
	_, err := shedverbs.RunGoto(context.Background(), &spec, target, "")
	return err
}

// writeStatus writes the run's status file standing at row in status.
func (a *awaitHub) writeStatus(row string, status shedengine.State) {
	a.t.Helper()
	written := shedengine.Status{CurrentProducer: row, State: status}
	if err := state.WriteJSON(shedrun.StatusFile(a.location, shedrun.SelfRunID), shedrun.StatusLock(a.location, shedrun.SelfRunID), written); err != nil {
		a.t.Fatalf("write the run's status file: %v", err)
	}
}

// readStatus reads the run's status file.
func (a *awaitHub) readStatus() shedengine.Status {
	a.t.Helper()
	status, found, err := state.ReadJSON[shedengine.Status](shedrun.StatusFile(a.location, shedrun.SelfRunID), shedrun.StatusLock(a.location, shedrun.SelfRunID))
	if err != nil || !found {
		a.t.Fatalf("read the run's status file = %v, %v; want one", found, err)
	}
	return status
}

// judgedState returns the state runfsm.Judge derives for the run from its tracked records, with nothing set aside.
func (a *awaitHub) judgedState() runfsm.State {
	a.t.Helper()
	records, inputs, err := pairteardown.ReadRun(a.prime(), seedSlug(a.location.WorktreeName))
	if err != nil {
		a.t.Fatalf("pairteardown.ReadRun() error = %v", err)
	}
	reading, _ := runfsm.Judge(records, inputs, runfsm.Aside{})
	return reading.State
}

// landDependency lands a commit on the parent's upstream and returns it.
// The first call also marks the dependency done on the board; each call commits a file of its own,
// so a hub that lands more than once over its steps never commits the same content twice.
func (a *awaitHub) landDependency() string {
	a.t.Helper()
	a.landings++
	landed := gitkit.CommitOnBare(a.t, a.h.CodeBare, a.parentBranch, fmt.Sprintf("landed-%d.txt", a.landings), "landed\n", "the dependency landed")
	if !a.dependencyDone {
		a.land()
		a.dependencyDone = true
	}
	return landed
}

// callThroughMerge runs one pass of an after-plan row and discards its result.
// The pass merges the parent before the plan re-align, whose later steps need a plan this hub does not hold,
// so a caller reads the marks the merge left.
func (a *awaitHub) callThroughMerge(producer shedengine.ShedProducer) {
	a.t.Helper()
	_, _, _ = producer.Call(context.Background())
}

// resumeParkedPass drives the dobby's resume pass over a run parked at row, whose dependency then lands.
// Without the flag the act rule makes the parked run wait, and the start refuses it with the parked kind.
// With it the start's checks admit the run, and the row's next call merges the parent's upstream tip and clears the mark.
// The start's later steps spawn a driver and are not driven; the row is called in this process in their place.
func (a *awaitHub) resumeParkedPass(row, phase string, wantSettled bool) {
	a.t.Helper()
	landed := a.landDependency()
	slug := seedSlug(a.location.WorktreeName)
	prime := a.prime()
	geometry, err := hubgeom.DobbyGeometry(prime, prime.WorktreeName)
	if err != nil {
		a.t.Fatalf("hubgeom.DobbyGeometry() error = %v", err)
	}
	if err := dobbyengine.UpdateState(geometry.StatePath, func(dobby *dobbyengine.State) error {
		dobby.Runs = map[string]dobbyengine.RunState{slug: {}}
		return nil
	}); err != nil {
		a.t.Fatalf("dobbyengine.UpdateState() error = %v", err)
	}
	c := &loomCLI{
		location:   a.location,
		runID:      shedrun.SelfRunID,
		shedPaths:  shedbuild.ShedPaths{StatusPath: shedrun.StatusFile(a.location, shedrun.SelfRunID)},
		runVerdict: hubRunVerdict,
	}
	waiting, err := c.runVerdict(a.location, slug, c.restartAside())
	if err != nil || waiting.Answer != runfsm.AnswerWait || waiting.Reason != runfsm.ReasonParked || waiting.ParkedAt != row {
		a.t.Fatalf("verdict without the flag = %+v, %v; want a wait, parked at %q", waiting, err, row)
	}

	parkedCtx, _ := clihelp.NewExitContext(context.Background())
	var parked bytes.Buffer
	var envelope struct {
		Kind string `json:"kind"`
	}
	if !c.refuseByAct(parkedCtx, &parked, `"`+retryStart+`"`) || json.Unmarshal(parked.Bytes(), &envelope) != nil || envelope.Kind != shedrun.StartParkedKind {
		a.t.Fatalf("start without --%s refused with %q; want a refusal of kind %q", shedrun.ResumeParkedFlag, parked.String(), shedrun.StartParkedKind)
	}

	ctx, _ := clihelp.NewExitContext(context.Background())
	var out bytes.Buffer
	refusedUndriven := c.refuseUndrivenResume(ctx, &out)
	c.resumeParked = true
	refusedByAct := c.refuseByAct(ctx, &out, `"`+retryStart+`"`)

	if refusedUndriven || refusedByAct || out.Len() != 0 {
		a.t.Fatalf("start under --%s refused (undriven %v, act %v) with %q; want the run admitted", shedrun.ResumeParkedFlag, refusedUndriven, refusedByAct, out.String())
	}
	a.callThroughMerge(a.row(row, phase))

	if got := a.taskHead(); got != landed {
		a.t.Errorf("task head = %s; want the upstream tip %s", got, landed)
	}
	committed := a.committedRecord()
	if committed.Parked != "" || committed.MergedTip != landed || committed.Settled != wantSettled {
		a.t.Errorf("committed record = %+v; want no park mark, merged tip %s and settled %v", committed, landed, wantSettled)
	}
}

// awaitRunOverOwnCopy runs body as a subtest over a copy of the await hub that only that subtest touches.
// A step that lands the dependency while it still must find it pending takes its own copy this way.
func awaitRunOverOwnCopy(t *testing.T, name string, body func(a *awaitHub)) {
	t.Helper()
	t.Run(name, func(t *testing.T) {
		body(newAwaitHub(t))
	})
}

// TestAwait_ParkedRunGotoLeavesTheRunPausedOrParkedOverARealHub drives `lym loom goto` over a run parked on one hub.
// A goto the recipe's guard refuses leaves the status, the committed park mark and the judged state as they were.
// A goto to the parked row clears the park mark and leaves the run paused, and the row's next call parks it again.
// The goto cases of a parked, running, merged or corrupted record then run in order over the same hub.
// Each starts from a committed record with no park mark; the case that corrupts the working record is last.
// The dependency stays pending throughout, so no step lands it.
// The steps that do take hubs of their own in TestAwait_ParkedRunMergesTheParentOnceItsDependencyLands.
// The test is parallel and shares no process-global state; its steps run in order.
func TestAwait_ParkedRunGotoLeavesTheRunPausedOrParkedOverARealHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	a := newAwaitHub(t)
	step := a.steps(t)
	forkPoint := a.taskHead()

	step("GotoRefusedByTheRecipeGuardLeavesTheRunParked", func(t *testing.T) {
		a.commitParkedRecord(loomshed.NameDependencyAwait, "")
		a.writeStatus(loomshed.NameDependencyAwait, shedengine.StateRunning)
		gitkit.CommitFile(t, a.h.PairCodeWorktree(hubforge.TemplatePairSlug), "own.txt", "own\n", "the task's own work")
		before := a.readStatus()

		err := a.gotoRow(a.gotoCLI(), loomshed.NameAheadCheck)

		for _, want := range []string{`goto target "` + loomshed.NameAheadCheck + `" refused`, "holds a commit of its own"} {
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("RunGoto() error = %v; want it to carry %q", err, want)
			}
		}
		if after := a.readStatus(); !reflect.DeepEqual(after, before) {
			t.Errorf("status after the refusal = %+v; want it unchanged from %+v", after, before)
		}
		if committed := a.committedRecord(); committed.Parked != loomshed.NameDependencyAwait {
			t.Errorf("committed park mark = %q; want %q", committed.Parked, loomshed.NameDependencyAwait)
		}
		if got := a.judgedState(); got != runfsm.Parked {
			t.Errorf("judged state = %q; want %q", got, runfsm.Parked)
		}
		a.returnCodeBranchesTo(forkPoint)
	})

	step("GotoToItsOwnRowThenAPendingDependencyParksItAgain", func(t *testing.T) {
		a.parkAtAheadAwait()
		if err := a.gotoRow(a.gotoCLI(), loomshed.NameAheadAwait); err != nil {
			t.Fatalf("RunGoto() error = %v; want none", err)
		}
		if committed := a.committedRecord(); committed.Parked != "" {
			t.Fatalf("committed park mark after the goto = %q; want none", committed.Parked)
		}
		if status := a.readStatus(); status.State != shedengine.StatePaused || status.CurrentProducer != loomshed.NameAheadAwait {
			t.Fatalf("status after the goto = %q at %q; want paused at %q", status.State, status.CurrentProducer, loomshed.NameAheadAwait)
		}

		outcome, _ := a.call(a.row(loomshed.NameAheadAwait, loomshed.DependencyAwaitBeforePlan))

		if committed := a.committedRecord(); outcome != shedengine.Yield || committed.Parked != loomshed.NameAheadAwait || committed.MergedTip != "" {
			t.Errorf("Call() = %v with committed record %+v; want Yield and the park mark %q committed again", outcome, committed, loomshed.NameAheadAwait)
		}
	})

	step("GotoCasesOfAParkedRunOverOneHub", func(t *testing.T) {
		awaitParkedGotoCases(t, a)
	})
}

// TestAwait_ParkedRunMergesTheParentOnceItsDependencyLands drives the rows of a parked run past the dependency's landing.
// One hub, whose dependency lands at its first step, holds the steps that need no pending dependency, in order:
// a goto from a blocked Dependency-Await to Plan-Write settles the record, so the row's next call merges nothing;
// the dobby's resume pass of a run parked at Dependency-Await reaches the merge of the parent's upstream tip;
// a Stuck on a refused merge unparks and halts the run, and once the cause is removed the next call merges.
// A step whose run must find the dependency pending when it parks takes a hub of its own.
// A landed dependency would merge where the park is meant to hold.
// Those are the goto of a parked Ahead-Await to its own row followed by a landed dependency,
// and the resume pass at Ahead-Await.
// The test is parallel and shares no process-global state; its steps run in order.
func TestAwait_ParkedRunMergesTheParentOnceItsDependencyLands(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	a := newAwaitHub(t)
	step := a.steps(t)

	step("GotoFromABlockedDependencyAwaitToPlanWriteSettlesTheRecordSoTheNextAwaitMergesNothing", func(t *testing.T) {
		a.commitParkedRecord("", "merged-tip")
		a.writeStatus(loomshed.NameDependencyAwait, shedengine.StateBlocked)

		if err := a.gotoRow(a.gotoCLI(), loomshed.NamePlanWrite); err != nil {
			t.Fatalf("RunGoto() error = %v; want none", err)
		}

		if status := a.readStatus(); status.State != shedengine.StatePaused || status.CurrentProducer != loomshed.NamePlanWrite {
			t.Errorf("status after the goto = %q at %q; want paused at %q", status.State, status.CurrentProducer, loomshed.NamePlanWrite)
		}
		committed := a.committedRecord()
		if committed.Parked != "" || committed.MergedTip != "merged-tip" || !committed.Merged || !committed.Settled {
			t.Errorf("committed record = %+v; want merged tip merged-tip, merged and settled with no park mark", committed)
		}

		a.landDependency()
		head := a.taskHead()

		outcome, pointer := a.call(a.row(loomshed.NameDependencyAwait, loomshed.DependencyAwaitAfterPlan))

		if outcome != shedengine.Done {
			t.Errorf("Call() = %v (%s); want Done", outcome, pointer.Reason)
		}
		if a.taskHead() != head {
			t.Errorf("task head = %s; want it left at %s, with no merge", a.taskHead(), head)
		}
		if _, err := os.Stat(a.mergeRecordPath()); !os.IsNotExist(err) {
			t.Errorf("stat the merge record = %v; want none written", err)
		}
	})

	step("ResumeParkedPassAtDependencyAwaitReachesTheMerge", func(t *testing.T) {
		a.commitParkedRecord(loomshed.NameDependencyAwait, "")
		a.writeStatus(loomshed.NameDependencyAwait, shedengine.StateRunning)
		a.resumeParkedPass(loomshed.NameDependencyAwait, loomshed.DependencyAwaitAfterPlan, false)
	})

	step("StuckOnARefusedMergeUnparksHaltsAndMergesOnceTheCauseIsFixed", func(t *testing.T) {
		a.commitParkedRecord(loomshed.NameDependencyAwait, "")
		a.writeStatus(loomshed.NameDependencyAwait, shedengine.StateRunning)
		landed := a.landDependency()
		dirt := filepath.Join(a.h.PairCodeWorktree(hubforge.TemplatePairSlug), "dirt.txt")
		if err := os.WriteFile(dirt, []byte("dirt\n"), 0o644); err != nil {
			t.Fatalf("write the uncommitted file: %v", err)
		}
		row := a.row(loomshed.NameDependencyAwait, loomshed.DependencyAwaitAfterPlan)
		head := a.taskHead()

		outcome, pointer := a.call(row)

		if outcome != shedengine.Stuck {
			t.Fatalf("Call() = %v; want Stuck", outcome)
		}
		for _, want := range []string{"uncommitted changes before the merge-in", "dirt.txt", "remove them from the task worktree", "lym loom resume"} {
			if !strings.Contains(pointer.Reason, want) {
				t.Errorf("Stuck reason = %q; want it to hold %q", pointer.Reason, want)
			}
		}
		if committed := a.committedRecord(); committed.Parked != "" || committed.MergedTip != "" {
			t.Errorf("committed record = %+v; want no park mark and no merged tip", committed)
		}
		if a.taskHead() != head {
			t.Errorf("task head = %s; want it left at %s", a.taskHead(), head)
		}
		a.writeStatus(loomshed.NameDependencyAwait, shedengine.StateBlocked)
		if got := a.judgedState(); got != runfsm.Halted {
			t.Errorf("judged state of the blocked run = %q; want %q", got, runfsm.Halted)
		}

		if err := os.Remove(dirt); err != nil {
			t.Fatalf("remove the uncommitted file: %v", err)
		}
		a.callThroughMerge(row)

		if got := a.taskHead(); got != landed {
			t.Errorf("task head after the re-entry = %s; want the upstream tip %s", got, landed)
		}
		if record := a.committedRecord(); record.MergedTip != landed || record.Parked != "" {
			t.Errorf("committed record after the re-entry = %+v; want merged tip %s and no park mark", record, landed)
		}
	})

	awaitRunOverOwnCopy(t, "GotoToItsOwnRowThenALandedDependencyMergesTheParent", func(a *awaitHub) {
		a.parkAtAheadAwait()
		if err := a.gotoRow(a.gotoCLI(), loomshed.NameAheadAwait); err != nil {
			a.t.Fatalf("RunGoto() error = %v; want none", err)
		}
		landed := a.landDependency()

		outcome, pointer := a.call(a.row(loomshed.NameAheadAwait, loomshed.DependencyAwaitBeforePlan))

		if outcome != shedengine.Done {
			a.t.Fatalf("Call() = %v (%s); want Done", outcome, pointer.Reason)
		}
		committed := a.committedRecord()
		if committed.Parked != "" || committed.MergedTip != landed || !committed.Merged || !committed.Settled || a.taskHead() != landed {
			a.t.Errorf("committed record = %+v at task head %s; want unparked, merged and settled at %s", committed, a.taskHead(), landed)
		}
	})

	awaitRunOverOwnCopy(t, "ResumeParkedPassAtAheadAwaitReachesTheMerge", func(a *awaitHub) {
		a.parkAtAheadAwait()
		a.resumeParkedPass(loomshed.NameAheadAwait, loomshed.DependencyAwaitBeforePlan, true)
	})
}
