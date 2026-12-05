// lymsettle_test.go pins the rule table's bounded rows over fake seams and a temp run directory.
// Each row settles its class itself within the settlement table's bound and sends no notice.
// It hands the next stop past the bound back with the table's verdict.
// The bound counts lym's settles over the row's whole history, across a hand-back, a resume and a wake.

package sheddriver

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// failedTransientEnvelope is the envelope of a step that failed at Build with transient, leaving no history entry.
func failedTransientEnvelope(t *testing.T, transient shedengine.TransientClass) []byte {
	t.Helper()
	return driveEnvelopeJSON(t, map[string]any{"ok": false, "kind": "producer", "transient": string(transient), "error": "the step failed"},
		map[string]any{"state": "failed", "current_producer": "Build", "history_length": 1})
}

// failedTransientStatus is the run after a step that failed at Build with transient.
func failedTransientStatus(transient shedengine.TransientClass) shedengine.Status {
	status := haltFailedStatus
	status.Transient = string(transient)
	return status
}

// blockedEnvelope is the envelope of a step that halted blocked at Build with reason and the history length given.
func blockedEnvelope(t *testing.T, reason string, historyLength int) []byte {
	t.Helper()
	return driveEnvelopeJSON(t, map[string]any{"ok": true, "state": "blocked", "reason": reason},
		map[string]any{"state": "blocked", "current_producer": "Build", "history_length": historyLength})
}

// stuckStatus is the run blocked at Build with reason, its history a done Plan followed by the Build Stucks given.
func stuckStatus(reason string, stucks ...shedengine.HistoryEntry) shedengine.Status {
	status := shedengine.Status{State: shedengine.StateBlocked, CurrentProducer: "Build", Error: reason,
		History: []shedengine.HistoryEntry{{Producer: "Plan", Outcome: shedengine.Done, At: driveTestEpoch.Format(time.RFC3339)}}}
	for i, stuck := range stucks {
		stuck.Producer, stuck.Outcome = "Build", shedengine.Stuck
		stuck.At = driveTestEpoch.Add(time.Duration(i+1) * time.Second).Format(time.RFC3339)
		status.History = append(status.History, stuck)
	}
	return status
}

// TestGoDriver_BoundedRowsSettleOnceThenHandBack pins each bounded row over two stops of its class at one row.
// The first is settled by the row's own action, which leaves a go-rule re-step record of the class and sends no notice.
// The second is past the table's bound and is handed back with settle orch.
// Each row's class comes from the stop's transient class, its halt entry's Stuck cause or the bounce-budget prefix.
func TestGoDriver_BoundedRowsSettleOnceThenHandBack(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const timedOut = "Build (seats): the chair's session timed out and was stopped"
	const gateFailed = "gate did not pass after 3 attempts; findings: f.md"
	budget := shedengine.ReasonBounceBudgetExhausted + " for Build; way forward: resume the row"
	tests := []struct {
		name string
		// transient, when set, makes both stops failures of that class, and envelopes and afters go unread.
		transient shedengine.TransientClass
		envelopes [][]byte
		afters    []shedengine.Status
		boardSync bool
		wantClass stopclass.Class
		// wantIndex is the history index the hand-back's settle record names, nil for a stop with no entry.
		wantIndex *int
	}{
		{name: "a refused board claim is synced and re-stepped", transient: shedengine.TransientBoardClaim, boardSync: true, wantClass: stopclass.ClassBoardClaim},
		{name: "a launch that never became ready starts afresh", transient: shedengine.TransientAgentStart, wantClass: stopclass.ClassAgentFailure},
		{name: "a lost strand starts afresh", transient: shedengine.TransientStrandLost, wantClass: stopclass.ClassAgentFailure},
		{name: "a failed fixer spawn starts afresh", transient: shedengine.TransientFixerFork, wantClass: stopclass.ClassAgentFailure},
		{
			name:      "a session timeout starts afresh",
			envelopes: [][]byte{blockedEnvelope(t, timedOut, 2), blockedEnvelope(t, timedOut, 2)},
			afters: []shedengine.Status{
				stuckStatus(timedOut, shedengine.HistoryEntry{StuckCause: shedengine.StuckSessionTimeout, BudgetExempt: true}),
				stuckStatus(timedOut, shedengine.HistoryEntry{StuckCause: shedengine.StuckSessionTimeout, BudgetExempt: true, Repeats: 1}),
			},
			wantClass: stopclass.ClassAgentFailure, wantIndex: historyIndex(1),
		},
		{
			name:      "an exhausted bounce budget is resumed",
			envelopes: [][]byte{blockedEnvelope(t, budget, 2), blockedEnvelope(t, budget, 3)},
			afters: []shedengine.Status{
				stuckStatus(budget, shedengine.HistoryEntry{BudgetCapped: true}),
				stuckStatus(budget, shedengine.HistoryEntry{BudgetCapped: true}, shedengine.HistoryEntry{BudgetCapped: true}),
			},
			wantClass: stopclass.ClassBounceBudget, wantIndex: historyIndex(2),
		},
		{
			name:      "a gate-attempts Stuck is re-stepped in a fresh session",
			envelopes: [][]byte{blockedEnvelope(t, gateFailed, 2), blockedEnvelope(t, gateFailed, 2)},
			afters: []shedengine.Status{
				stuckStatus(gateFailed, shedengine.HistoryEntry{StuckCause: shedengine.StuckGateAttempts, BudgetExempt: true}),
				stuckStatus(gateFailed, shedengine.HistoryEntry{StuckCause: shedengine.StuckGateAttempts, BudgetExempt: true, Repeats: 1}),
			},
			wantClass: stopclass.ClassGateAttempts, wantIndex: historyIndex(1),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			envelopes, afters := tt.envelopes, tt.afters
			if tt.transient != "" {
				envelope := failedTransientEnvelope(t, tt.transient)
				envelopes, afters = [][]byte{envelope, envelope}, []shedengine.Status{failedTransientStatus(tt.transient)}
			}
			syncs := 0
			run := haltRun{steps: 2, level: stopclass.LevelHalts, envelopes: envelopes, afters: afters}
			if tt.boardSync {
				run.boardSync = func() error {
					syncs++
					return nil
				}
			}

			outcome := driveHaltRun(t, t.TempDir(), run)

			var actions []string
			for _, record := range outcome.settle {
				actions = append(actions, record.Action)
			}
			if want := []string{shedrun.SettleRestep, shedrun.SettleHandBack}; !slices.Equal(actions, want) {
				t.Fatalf("settle actions = %q; want %q", actions, want)
			}
			if len(outcome.recorded) != len(outcome.settle) {
				t.Fatalf("RecordSettlement calls = %d; want one per appended record, %d", len(outcome.recorded), len(outcome.settle))
			}
			for i, record := range outcome.recorded {
				if record.Action != outcome.settle[i].Action || record.StopID != outcome.settle[i].StopID {
					t.Errorf("RecordSettlement call %d = %+v; want the appended record %+v", i, record, outcome.settle[i])
				}
			}
			settled, handedBack := outcome.settle[0], outcome.settle[1]
			if settled.Settler != shedrun.SettlerGoRule || settled.Class != string(tt.wantClass) {
				t.Errorf("settle record of the first stop = %+v; want a go-rule re-step of class %q", settled, tt.wantClass)
			}
			if handedBack.Class != string(tt.wantClass) || !equalIndex(handedBack.HistoryIndex, tt.wantIndex) || handedBack.StopID == settled.StopID {
				t.Errorf("hand-back settle record = %+v; want class %q, history index %v and a stop other than %q", handedBack, tt.wantClass, tt.wantIndex, settled.StopID)
			}
			want := shedengine.HaltFacts{Class: string(tt.wantClass), Settle: string(stopclass.VerdictOrch), HaltsAtRow: 2, Halt: "Build/" + outcome.record.Stop.ID}
			if outcome.record.Stop.Facts != want {
				t.Errorf("facts on the stop record = %+v; want %+v", outcome.record.Stop.Facts, want)
			}
			checkHandBackStamp(t, outcome)
			wantSyncs := 0
			if tt.boardSync {
				wantSyncs = 1
			}
			if syncs != wantSyncs {
				t.Errorf("board syncs = %d; want %d", syncs, wantSyncs)
			}
		})
	}
}

// TestGoDriver_FailedBoardSyncHandsBackWithNoRestep pins that a board claim whose board sync fails is not re-stepped.
func TestGoDriver_FailedBoardSyncHandsBackWithNoRestep(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	root := t.TempDir()
	status := failedTransientStatus(shedengine.TransientBoardClaim)

	outcome := driveHaltRun(t, root, haltRun{
		steps: 1, level: stopclass.LevelHalts, after: &status,
		envelope:  failedTransientEnvelope(t, shedengine.TransientBoardClaim),
		boardSync: func() error { return errors.New("the board diverged") },
	})

	var actions []string
	for _, record := range outcome.settle {
		actions = append(actions, record.Action)
	}
	if want := []string{shedrun.SettleHandBack}; !slices.Equal(actions, want) {
		t.Errorf("settle actions = %q; want %q", actions, want)
	}
	report, err := os.ReadFile(filepath.Join(root, "reports", "report-1.md"))
	if err != nil {
		t.Fatalf("read the stop report: %v", err)
	}
	for _, want := range []string{"syncing the board before the re-step: the board diverged", "the board sync failed, hand back"} {
		if !strings.Contains(string(report), want) {
			t.Errorf("stop report = %q; want it to contain %q", report, want)
		}
	}
	if unwanted := "sync the board, then re-step"; strings.Contains(string(report), unwanted) {
		t.Errorf("stop report = %q; want no re-step rule %q", report, unwanted)
	}
}

// TestClassOf_GateParentStuckIsARunQuestion pins the class of a blocked stop whose Stuck names the gate-parent cause.
// That class is run-question.
// The settle records read that class, and no bounded row settles it.
func TestClassOf_GateParentStuckIsARunQuestion(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	stop := Stop{State: string(shedengine.StateBlocked), CurrentProducer: "Build", HistoryLength: 2}

	got := classOf(stop, driveDecision{Action: driveActionHandBack}, driveFacts{StuckCause: shedengine.StuckGateParent})

	if got != stopclass.ClassRunQuestion {
		t.Errorf("classOf(blocked, hand-back, gate-parent) = %q; want %q", got, stopclass.ClassRunQuestion)
	}
}

// equalIndex reports whether two history indexes name the same entry, or both none.
func equalIndex(a, b *int) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}

// TestGoDriver_ThirdAgentFailureAtARowIsAKnockOff pins that a third failed agent launch at one row reaches the operator.
// The failed launches leave no history entry.
// The first failure gets lym's one fresh start and the second is handed back;
// the parent's resume then meets the third, which is a knock-off whoever settled the first two.
func TestGoDriver_ThirdAgentFailureAtARowIsAKnockOff(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	root := t.TempDir()
	envelope := failedTransientEnvelope(t, shedengine.TransientAgentStart)
	status := failedTransientStatus(shedengine.TransientAgentStart)

	first := driveHaltRun(t, root, haltRun{steps: 2, level: stopclass.LevelHalts, envelope: envelope, after: &status})
	if facts := first.record.Stop.Facts; facts.Settle != string(stopclass.VerdictOrch) || facts.HaltsAtRow != 2 {
		t.Errorf("first hand-back facts = %+v; want settle orch at 2 halts", facts)
	}

	resumed := driveHaltRun(t, root, haltRun{steps: 1, level: stopclass.LevelHalts, initial: &status, envelope: envelope, after: &status})

	want := shedengine.HaltFacts{Class: string(stopclass.ClassAgentFailure), Settle: string(stopclass.VerdictOperator), HaltsAtRow: 3, Halt: "Build/" + resumed.record.Stop.ID}
	if resumed.record.Stop.Facts != want {
		t.Errorf("facts after the resume = %+v; want %+v", resumed.record.Stop.Facts, want)
	}
	var actions []string
	for _, record := range resumed.settle {
		actions = append(actions, record.Action)
	}
	if want := []string{shedrun.SettleRestep, shedrun.SettleHandBack, shedrun.SettleHandBack}; !slices.Equal(actions, want) {
		t.Errorf("settle actions = %q; want %q", actions, want)
	}
	checkHandBackStamp(t, resumed)
}

// TestGoDriver_WakeRestoresNoLymBound pins that a completed wake restores none of lym's bound.
// A wake past wakeRestartGap restarts the repair count only.
// A stop of a class lym already settled once at the row is handed back, not settled again.
func TestGoDriver_WakeRestoresNoLymBound(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	root := t.TempDir()
	failedKey := StopKey{CurrentProducer: "Build", HistoryLength: 1, State: "failed"}
	lastRestep := driveTestEpoch.Add(-time.Hour)
	seedHaltRecords(t, root, nil, []SettleRecord{
		{StopKey: failedKey, StopID: "earlier-1", Class: string(stopclass.ClassAgentFailure), Settler: shedrun.SettlerGoRule, Action: shedrun.SettleRestep, At: lastRestep},
	})
	status := failedTransientStatus(shedengine.TransientAgentStart)
	wake := func(string) (time.Time, bool, error) { return lastRestep.Add(wakeRestartGap), true, nil }

	outcome := driveHaltRun(t, root, haltRun{steps: 1, level: stopclass.LevelOff, envelope: failedTransientEnvelope(t, shedengine.TransientAgentStart), after: &status, completedWake: wake})

	last := outcome.settle[len(outcome.settle)-1]
	if len(outcome.settle) != 2 || last.Action != shedrun.SettleHandBack {
		t.Errorf("settle records = %+v; want the seeded re-step and one hand-back", outcome.settle)
	}
	want := shedengine.HaltFacts{Class: string(stopclass.ClassAgentFailure), Settle: string(stopclass.VerdictOrch), HaltsAtRow: 2, Halt: "Build/" + outcome.record.Stop.ID}
	if outcome.record.Stop.Facts != want {
		t.Errorf("facts on the stop record = %+v; want %+v", outcome.record.Stop.Facts, want)
	}
}
