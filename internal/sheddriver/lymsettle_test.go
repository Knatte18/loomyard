// lymsettle_test.go pins the rule table's bounded rows over fake seams and a temp run directory.
// Each row settles its class itself within the settlement table's bound and sends no notice.
// It hands the next stop past the bound back with the table's verdict.
// The bound counts lym's settles over the row's whole history, across a hand-back, a resume and a wake.

package sheddriver

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestGoDriver_BoundedRowsSettleOnceThenHandBack pins each bounded row over the stops of its class at one row.
// The first is settled by the row's own action, which leaves a go-rule re-step record of the class and sends no notice.
// The next is past the table's bound and is handed back, and the third halt at the row reaches the operator.
// Each row's class comes from the stop's transient class, its halt entry's Stuck cause or the bounce-budget prefix.
// Neither a completed wake nor a failed board sync gets a settle of its own.
func TestGoDriver_BoundedRowsSettleOnceThenHandBack(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const timedOut = "Build (seats): the chair's session timed out and was stopped"
	const gateFailed = "gate did not pass after 3 attempts; findings: f.md"
	budget := shedengine.ReasonBounceBudgetExhausted + " for Build; way forward: resume the row"
	lastRestep := driveTestEpoch.Add(-time.Hour)
	earlier := func(id string) SettleRecord {
		return SettleRecord{
			StopKey: StopKey{CurrentProducer: "Build", HistoryLength: 1, State: "failed"}, StopID: id,
			Class: string(stopclass.ClassAgentFailure), Settler: shedrun.SettlerGoRule, Action: shedrun.SettleRestep, At: lastRestep,
		}
	}
	settledThenHandedBack := []string{shedrun.SettleRestep, shedrun.SettleHandBack}

	tests := []struct {
		name string
		// transient, when set, makes every stop a failure of that class, and envelopes and afters go unread.
		transient shedengine.TransientClass
		envelopes [][]byte
		afters    []shedengine.Status
		// seeded holds the settle records an earlier driver left.
		seeded []SettleRecord
		// wake reports a completed wake wakeRestartGap after the seeded re-steps.
		wake      bool
		boardSync bool
		syncErr   error
		steps     int
		// wantActions lists every settle record, the seeded ones included.
		wantActions []string
		wantClass   stopclass.Class
		// wantIndex is the history index the hand-back's settle record names, nil for a stop with no entry.
		wantIndex   *int
		wantHalts   int
		wantVerdict stopclass.Verdict
		// wantReport lists substrings of the first stop report.
		wantReport []string
	}{
		{name: "a refused board claim is synced and re-stepped", transient: shedengine.TransientBoardClaim, boardSync: true, steps: 2, wantActions: settledThenHandedBack, wantClass: stopclass.ClassBoardClaim, wantHalts: 2, wantVerdict: stopclass.VerdictOrch},
		{name: "a launch that never became ready starts afresh", transient: shedengine.TransientAgentStart, steps: 2, wantActions: settledThenHandedBack, wantClass: stopclass.ClassAgentFailure, wantHalts: 2, wantVerdict: stopclass.VerdictOrch},
		{
			name:      "a session timeout starts afresh",
			envelopes: [][]byte{blockedEnvelope(t, timedOut, 2), blockedEnvelope(t, timedOut, 2)},
			afters: []shedengine.Status{
				stuckStatus(timedOut, shedengine.HistoryEntry{StuckCause: shedengine.StuckSessionTimeout, BudgetExempt: true}),
				stuckStatus(timedOut, shedengine.HistoryEntry{StuckCause: shedengine.StuckSessionTimeout, BudgetExempt: true, Repeats: 1}),
			},
			steps: 2, wantActions: settledThenHandedBack, wantClass: stopclass.ClassAgentFailure, wantIndex: historyIndex(1), wantHalts: 2, wantVerdict: stopclass.VerdictOrch,
		},
		{
			name:      "an exhausted bounce budget is resumed",
			envelopes: [][]byte{blockedEnvelope(t, budget, 2), blockedEnvelope(t, budget, 3)},
			afters: []shedengine.Status{
				stuckStatus(budget, shedengine.HistoryEntry{BudgetCapped: true}),
				stuckStatus(budget, shedengine.HistoryEntry{BudgetCapped: true}, shedengine.HistoryEntry{BudgetCapped: true}),
			},
			steps: 2, wantActions: settledThenHandedBack, wantClass: stopclass.ClassBounceBudget, wantIndex: historyIndex(2), wantHalts: 2, wantVerdict: stopclass.VerdictOrch,
		},
		{
			name:      "a gate-attempts Stuck is re-stepped in a fresh session",
			envelopes: [][]byte{blockedEnvelope(t, gateFailed, 2), blockedEnvelope(t, gateFailed, 2)},
			afters: []shedengine.Status{
				stuckStatus(gateFailed, shedengine.HistoryEntry{StuckCause: shedengine.StuckGateAttempts, BudgetExempt: true}),
				stuckStatus(gateFailed, shedengine.HistoryEntry{StuckCause: shedengine.StuckGateAttempts, BudgetExempt: true, Repeats: 1}),
			},
			steps: 2, wantActions: settledThenHandedBack, wantClass: stopclass.ClassGateAttempts, wantIndex: historyIndex(1), wantHalts: 2, wantVerdict: stopclass.VerdictOrch,
		},
		{
			name: "a completed wake restores none of lym's bound", transient: shedengine.TransientAgentStart, seeded: []SettleRecord{earlier("earlier-1")}, wake: true,
			steps: 1, wantActions: settledThenHandedBack, wantClass: stopclass.ClassAgentFailure, wantHalts: 2, wantVerdict: stopclass.VerdictOrch,
		},
		{
			name: "a third failed launch at the row is a knock-off", transient: shedengine.TransientAgentStart, seeded: []SettleRecord{earlier("earlier-1"), earlier("earlier-2")},
			steps: 1, wantActions: []string{shedrun.SettleRestep, shedrun.SettleRestep, shedrun.SettleHandBack}, wantClass: stopclass.ClassAgentFailure, wantHalts: 3, wantVerdict: stopclass.VerdictOperator,
		},
		{
			name: "a failed board sync hands back with no re-step", transient: shedengine.TransientBoardClaim, boardSync: true, syncErr: errors.New("the board diverged"),
			steps: 1, wantActions: []string{shedrun.SettleHandBack}, wantClass: stopclass.ClassBoardClaim, wantHalts: 1, wantVerdict: stopclass.VerdictOrch,
			wantReport: []string{"the board diverged"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			seedHaltRecords(t, root, nil, tt.seeded)
			run := haltRun{steps: tt.steps, envelopes: tt.envelopes, afters: tt.afters}
			if tt.transient != "" {
				envelope := failedTransientEnvelope(t, tt.transient)
				run.envelopes, run.afters = [][]byte{envelope, envelope}, []shedengine.Status{failedTransientStatus(tt.transient)}
			}
			syncs := 0
			if tt.boardSync {
				run.boardSync = func() error {
					syncs++
					return tt.syncErr
				}
			}
			if tt.wake {
				run.completedWake = func(string) (time.Time, bool, error) { return lastRestep.Add(wakeRestartGap), true, nil }
			}

			outcome := driveHaltRun(t, root, run)

			var actions []string
			for _, record := range outcome.settle {
				actions = append(actions, record.Action)
			}
			if !slices.Equal(actions, tt.wantActions) {
				t.Fatalf("settle actions = %q; want %q", actions, tt.wantActions)
			}
			appended := outcome.settle[len(tt.seeded):]
			if !slices.EqualFunc(outcome.recorded, appended, func(a, b SettleRecord) bool { return a.Action == b.Action && a.StopID == b.StopID }) {
				t.Errorf("RecordSettlement calls = %+v; want the appended records %+v", outcome.recorded, appended)
			}
			handedBack := appended[len(appended)-1]
			if len(appended) == 2 {
				settled := appended[0]
				if settled.Settler != shedrun.SettlerGoRule || settled.Class != string(tt.wantClass) || settled.StopID == handedBack.StopID {
					t.Errorf("settle record of the first stop = %+v; want a go-rule re-step of class %q and a stop of its own", settled, tt.wantClass)
				}
			}
			if handedBack.Class != string(tt.wantClass) || !reflect.DeepEqual(handedBack.HistoryIndex, tt.wantIndex) {
				t.Errorf("hand-back settle record = %+v; want class %q and history index %v", handedBack, tt.wantClass, tt.wantIndex)
			}
			want := shedengine.HaltFacts{Class: string(tt.wantClass), Settle: string(tt.wantVerdict), HaltsAtRow: tt.wantHalts, Halt: "Build/" + outcome.record.Stop.ID}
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
			if tt.wantReport == nil {
				return
			}
			report, err := os.ReadFile(filepath.Join(root, "reports", "report-1.md"))
			if err != nil {
				t.Fatalf("read the stop report: %v", err)
			}
			for _, want := range tt.wantReport {
				if !strings.Contains(string(report), want) {
					t.Errorf("stop report = %q; want it to contain %q", report, want)
				}
			}
		})
	}
}
