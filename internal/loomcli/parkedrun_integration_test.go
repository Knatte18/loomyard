// parkedrun_integration_test.go drives a parked run's Dependency-Await and Ahead-Await rows on a bare-origin hub.
// It covers the goto cases of a parked run, which leave it paused with its park mark cleared and committed.
// It also covers the dobby's resume pass of a run parked at Dependency-Await whose dependency landed.
// That pass runs as far as the start admits the run and the row's next call merges the parent.
// It reuses the hub fixtures of aheadawait_integration_test.go.

package loomcli

import (
	"bytes"
	"context"
	"fmt"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/shedbuild"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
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
// Under the flag the start's checks admit the run.
// The row's next call then merges the parent's upstream tip and clears the mark.
// The start's later steps spawn a driver and are not driven; the row is called in this process in their place.
func (a *awaitHub) resumeParkedPass(row, phase string) {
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
	if committed.Parked != "" || committed.MergedTip != landed || committed.Settled {
		a.t.Errorf("committed record = %+v; want no park mark, merged tip %s and not settled", committed, landed)
	}
}

// TestAwait_ParkedRunGotoLeavesTheRunPausedOverARealHub drives `lym loom goto` over a run parked on one hub.
// The goto cases of a parked run run in order over the hub, each starting from a committed record with no park mark.
// The dependency stays pending throughout, so no step lands it.
// The test is parallel and shares no process-global state.
func TestAwait_ParkedRunGotoLeavesTheRunPausedOverARealHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	a := newAwaitHub(t)
	step := a.steps(t)

	step("GotoCasesOfAParkedRunOverOneHub", func(t *testing.T) {
		awaitParkedGotoCases(t, a)
	})
}

// TestAwait_ParkedRunMergesTheParentOnceItsDependencyLands drives the row of a parked run past the dependency's landing.
// The dobby's resume pass of a run parked at Dependency-Await reaches the merge of the parent's upstream tip.
// The test is parallel and shares no process-global state.
func TestAwait_ParkedRunMergesTheParentOnceItsDependencyLands(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	a := newAwaitHub(t)
	step := a.steps(t)

	step("ResumeParkedPassAtDependencyAwaitReachesTheMerge", func(t *testing.T) {
		a.commitParkedRecord(loomshed.NameDependencyAwait, "")
		a.writeStatus(loomshed.NameDependencyAwait, shedengine.StateRunning)
		a.resumeParkedPass(loomshed.NameDependencyAwait, loomshed.DependencyAwaitAfterPlan)
	})
}
