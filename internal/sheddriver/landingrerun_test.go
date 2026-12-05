// landingrerun_test.go pins lym's one re-run of a landing halted on a transient kind.
// It drives the driver over fake seams and a temp run directory.

package sheddriver

import (
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// landingTransientKind is the one halt kind the fake transient check marks transient.
const landingTransientKind = "budget-only"

// landingEnvelope is the envelope of a step that halted blocked at Build on a landing halt the loop marks hand_back.
func landingEnvelope(t *testing.T, historyLength int) []byte {
	t.Helper()
	return driveEnvelopeJSON(t, map[string]any{"ok": true, "state": "blocked", "reason": "landing stop: the gate's only failures are over budget"},
		map[string]any{"state": "blocked", "current_producer": "Build", "history_length": historyLength, "hand_back": true})
}

// landingStatus is the run halted at Build on a landing halt of kind, over history.
func landingStatus(kind string, history ...shedengine.HistoryEntry) shedengine.Status {
	return shedengine.Status{State: shedengine.StateBlocked, CurrentProducer: "Build", Error: "landing stop: the gate's only failures are over budget", HaltKind: kind, History: history}
}

// landingEntry is the history entry at row with outcome, folding repeats further calls into it.
func landingEntry(row string, outcome shedengine.Outcome, repeats int) shedengine.HistoryEntry {
	return shedengine.HistoryEntry{Producer: row, Outcome: outcome, Repeats: repeats, At: driveTestEpoch.Format(time.RFC3339)}
}

// TestGoDriver_LandingRerun pins when lym re-runs a landing halt once and when it hands the halt back.
// A transient kind at full autonomy is re-run once per visit of the row, across a driver restart;
// a second halt in the same visit, any other kind and any other level are handed back,
// and a halt the re-run left counts toward the row's third halt.
func TestGoDriver_LandingRerun(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	plan := landingEntry("Plan", shedengine.Done, 0)
	halt := landingEntry("Build", shedengine.Stuck, 0)
	refolded := landingEntry("Build", shedengine.Stuck, 1)
	earlierRerun := SettleRecord{
		StopKey: StopKey{CurrentProducer: "Build", HistoryLength: 2, State: string(shedengine.StateBlocked)},
		Settler: shedrun.SettlerGoRule, Action: shedrun.SettleLandingRerun, Class: string(stopclass.ClassLanding), At: driveTestEpoch.Add(-time.Hour),
	}
	tests := []struct {
		name   string
		level  stopclass.Level
		seeded []SettleRecord
		// afters is the status after each step; each step's envelope names its history length.
		afters      []shedengine.Status
		wantActions []string
		wantSettle  stopclass.Verdict
		wantHalts   int
	}{
		{
			name:        "a transient halt at full is re-run once, and the second in the visit is handed back",
			level:       stopclass.LevelFull,
			afters:      []shedengine.Status{landingStatus(landingTransientKind, plan, halt), landingStatus(landingTransientKind, plan, refolded)},
			wantActions: []string{shedrun.SettleLandingRerun, shedrun.SettleHandBack},
			wantSettle:  stopclass.VerdictOrch, wantHalts: 2,
		},
		{
			name:        "a spent fixer's halt at full is handed back at once",
			level:       stopclass.LevelFull,
			afters:      []shedengine.Status{landingStatus("fixer-spent", plan, halt)},
			wantActions: []string{shedrun.SettleHandBack},
			wantSettle:  stopclass.VerdictOrch, wantHalts: 1,
		},
		{
			name:        "a transient halt at halts is handed back as before",
			level:       stopclass.LevelHalts,
			afters:      []shedengine.Status{landingStatus(landingTransientKind, plan, halt)},
			wantActions: []string{shedrun.SettleHandBack},
			wantSettle:  stopclass.VerdictOrch, wantHalts: 1,
		},
		{
			name:        "a driver restarted after the re-run hands the visit's next halt back",
			level:       stopclass.LevelFull,
			seeded:      []SettleRecord{earlierRerun},
			afters:      []shedengine.Status{landingStatus(landingTransientKind, plan, refolded)},
			wantActions: []string{shedrun.SettleLandingRerun, shedrun.SettleHandBack},
			wantSettle:  stopclass.VerdictOrch, wantHalts: 2,
		},
		{
			name:   "a later visit of the row is re-run again, and its next halt is the row's third",
			level:  stopclass.LevelFull,
			seeded: []SettleRecord{earlierRerun},
			afters: []shedengine.Status{
				landingStatus(landingTransientKind, plan, halt, plan, halt),
				landingStatus(landingTransientKind, plan, halt, plan, refolded),
			},
			wantActions: []string{shedrun.SettleLandingRerun, shedrun.SettleLandingRerun, shedrun.SettleHandBack},
			wantSettle:  stopclass.VerdictOperator, wantHalts: 3,
		},
		{
			name:   "a goto onto the row starts a new visit",
			level:  stopclass.LevelFull,
			seeded: []SettleRecord{earlierRerun},
			afters: []shedengine.Status{
				landingStatus(landingTransientKind, plan, halt, landingEntry("Build", shedengine.OutcomeGoto, 0), halt),
				landingStatus(landingTransientKind, plan, halt, landingEntry("Build", shedengine.OutcomeGoto, 0), refolded),
			},
			wantActions: []string{shedrun.SettleLandingRerun, shedrun.SettleLandingRerun, shedrun.SettleHandBack},
			wantSettle:  stopclass.VerdictOperator, wantHalts: 3,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			seedHaltRecords(t, root, nil, tt.seeded)
			envelopes := make([][]byte, len(tt.afters))
			for i, after := range tt.afters {
				envelopes[i] = landingEnvelope(t, len(after.History))
			}

			outcome := driveHaltRun(t, root, haltRun{
				steps: len(tt.afters), level: tt.level, envelopes: envelopes, afters: tt.afters,
				transientLandingHalt: func(kind string) bool { return kind == landingTransientKind },
			})

			var actions []string
			for _, record := range outcome.settle {
				actions = append(actions, record.Action)
				if record.Action == shedrun.SettleLandingRerun && (record.Settler != shedrun.SettlerGoRule || record.Class != string(stopclass.ClassLanding)) {
					t.Errorf("re-run settle record = %+v; want a go-rule record of class %q", record, stopclass.ClassLanding)
				}
			}
			if !slices.Equal(actions, tt.wantActions) {
				t.Fatalf("settle actions = %q; want %q", actions, tt.wantActions)
			}
			if want := outcome.settle[len(tt.seeded):]; !slices.EqualFunc(outcome.recorded, want, func(a, b SettleRecord) bool { return a.Action == b.Action && a.StopID == b.StopID }) {
				t.Errorf("RecordSettlement calls = %+v; want the appended records %+v", outcome.recorded, want)
			}
			wantFacts := shedengine.HaltFacts{Class: string(stopclass.ClassLanding), Settle: string(tt.wantSettle), HaltsAtRow: tt.wantHalts, Halt: "Build/" + outcome.record.Stop.ID}
			if outcome.record.Stop.Facts != wantFacts {
				t.Errorf("facts on the stop record = %+v; want %+v", outcome.record.Stop.Facts, wantFacts)
			}
			checkHandBackStamp(t, outcome)
		})
	}
}
