// innerrun_parentlock_test.go covers the inner-run's parent lock duties over a fake clock and fake seams.
// It covers keeping or releasing the lock of the child's run on every probe check;
// the idle watch is carried from pass to pass in the memory record.

package battenshed

import (
	"errors"
	"testing"

	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func loopRecord() *parentlock.Record {
	return &parentlock.Record{Branch: "main", Owner: parentlock.Owner{Slug: "myslug", Pair: "/pair", RunID: "run-1", PID: lockLoopPID, StartTime: "loop-start"}}
}

func awaitingAt(row string) shedengine.Status {
	return shedengine.Status{State: shedengine.StateAwaiting, CurrentProducer: row, Error: "waiting on review"}
}

// TestInnerRun_ParentLockReleasesAStalledLoopsRecord asserts a record owned by the child's loop is released.
// The release comes once every agent has waited for the idle bound with none busy.
// It asserts the record is kept when the owner changed meanwhile, beside a busy agent and on a failed agent read.
// It asserts the record is kept while KeepsLock answers true or fails.
// It asserts the record is released once the bound passes again after KeepsLock answers false.
func TestInnerRun_ParentLockReleasesAStalledLoopsRecord(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	waiting := []parentlock.AgentState{{Name: "writer", Waiting: true}}
	busyBeside := []parentlock.AgentState{{Name: "writer", Waiting: true}, {Name: "fixer", Busy: true}}
	keepsThrough := func(n int) func(int) (bool, error) {
		return func(call int) (bool, error) { return call <= n, nil }
	}
	tests := []struct {
		name         string
		agents       []parentlock.AgentState
		agentsErr    error
		keeps        func(n int) (bool, error)
		newOwnerAt   int
		coveredUntil int
		// checks is how many checks the Call makes; zero means eleven, past the bound.
		checks       int
		wantReleased bool
	}{
		{name: "released once the agents waited the bound", agents: waiting, wantReleased: true},
		{name: "kept while a pause covers it", agents: waiting, coveredUntil: 12},
		{name: "kept when the bound has not passed again since the resume", agents: waiting, coveredUntil: 6},
		{name: "released once the bound passes again after the resume", agents: waiting, coveredUntil: 6, checks: 18, wantReleased: true},
		{name: "kept when the owner changed meanwhile", agents: waiting, newOwnerAt: 6},
		{name: "kept beside a busy agent", agents: busyBeside},
		{name: "kept on a failed read", agents: waiting, agentsErr: errors.New("unreadable")},
		{name: "kept while a landing holds it", agents: waiting, keeps: keepsThrough(100), checks: 18},
		{name: "released once the bound passes again after the landing", agents: waiting, keeps: keepsThrough(6), checks: 18, wantReleased: true},
		{name: "kept when the landing hold cannot be read", agents: waiting, keeps: func(int) (bool, error) { return false, errors.New("unreadable") }, checks: 18},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newLockHarness(t, shedengine.Status{State: shedengine.StateRunning, CurrentProducer: "Webster"})
			h.record = loopRecord()
			h.agents, h.agentsErr = tt.agents, tt.agentsErr
			h.keeps = tt.keeps
			h.coveredThrough = tt.coveredUntil
			if tt.newOwnerAt > 0 {
				h.clock.onSleep = func(call int) {
					if call == tt.newOwnerAt {
						h.record.Owner.PID, h.record.Owner.StartTime = lockLoopPID+1, "fresh-loop-start"
					}
				}
			}

			checks := tt.checks
			if checks == 0 {
				checks = 11
			}
			h.runChecks(checks)

			if got := len(h.released) == 1; got != tt.wantReleased {
				t.Errorf("released = %v; want released %v", h.released, tt.wantReleased)
			}
		})
	}
}
