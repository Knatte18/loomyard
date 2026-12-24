// rig_test.go is the package's one test rig: the envelope, status and stop builders the driver tests share.
// A test that needs a new envelope, status or stop builder adds it here.

package sheddriver

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// driveEnvelopeJSON renders the envelope a step prints for a stop with the given top-level fields and loop object.
func driveEnvelopeJSON(t *testing.T, fields map[string]any, loop map[string]any) []byte {
	t.Helper()
	if loop != nil {
		fields["loop"] = loop
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		t.Fatalf("encode envelope: %v", err)
	}
	return raw
}

// driveStatusFor derives the status an unmoved run shows at an envelope's stop.
func driveStatusFor(t *testing.T, raw []byte) shedengine.Status {
	t.Helper()
	stop, err := parseDriveStop(raw)
	if err != nil {
		t.Fatalf("parse envelope: %v", err)
	}
	status := shedengine.Status{State: shedengine.State(stop.Key().State), CurrentProducer: stop.CurrentProducer}
	for i := 0; i < stop.HistoryLength; i++ {
		status.History = append(status.History, shedengine.HistoryEntry{Producer: "Row", Outcome: shedengine.Done, At: driveTestEpoch.Add(time.Duration(i) * time.Second).Format(time.RFC3339)})
	}
	return status
}

// landingEnvelope returns the envelope of a step that halted blocked at Build on a landing halt marked hand_back.
func landingEnvelope(t *testing.T, historyLength int) []byte {
	t.Helper()
	return driveEnvelopeJSON(t, map[string]any{"ok": true, "state": "blocked", "reason": "landing stop: the gate's only failures are over budget"},
		map[string]any{"state": "blocked", "current_producer": "Build", "history_length": historyLength, "hand_back": true})
}

// landingStatus returns the run halted at Build on a landing halt of kind, over history.
func landingStatus(kind string, history ...shedengine.HistoryEntry) shedengine.Status {
	return shedengine.Status{State: shedengine.StateBlocked, CurrentProducer: "Build", Error: "landing stop: the gate's only failures are over budget", HaltKind: kind, History: history}
}

// landingEntry returns the history entry at row with outcome, folding repeats further calls into it.
func landingEntry(row string, outcome shedengine.Outcome, repeats int) shedengine.HistoryEntry {
	return shedengine.HistoryEntry{Producer: row, Outcome: outcome, Repeats: repeats, At: driveTestEpoch.Format(time.RFC3339)}
}

// failedTransientEnvelope returns the envelope of a step that failed at Build with transient, leaving no history entry.
func failedTransientEnvelope(t *testing.T, transient shedengine.TransientClass) []byte {
	t.Helper()
	return driveEnvelopeJSON(t, map[string]any{"ok": false, "kind": "producer", "transient": string(transient), "error": "the step failed"},
		map[string]any{"state": "failed", "current_producer": "Build", "history_length": 1})
}

// failedTransientStatus returns the run after a step that failed at Build with transient.
func failedTransientStatus(transient shedengine.TransientClass) shedengine.Status {
	status := haltFailedStatus
	status.Transient = string(transient)
	return status
}

// blockedEnvelope returns the envelope of a step that halted blocked at Build with reason and the history length given.
func blockedEnvelope(t *testing.T, reason string, historyLength int) []byte {
	t.Helper()
	return driveEnvelopeJSON(t, map[string]any{"ok": true, "state": "blocked", "reason": reason},
		map[string]any{"state": "blocked", "current_producer": "Build", "history_length": historyLength})
}

// stuckStatus returns the run blocked at Build with reason, its history a done Plan followed by the Build Stucks given.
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

// haltFailedStatus is the run after a step that failed at Build before it wrote a history entry.
var haltFailedStatus = shedengine.Status{
	State: shedengine.StateFailed, CurrentProducer: "Build", Error: "the agent never became ready",
	History: []shedengine.HistoryEntry{{Producer: "Plan", Outcome: shedengine.Done, At: driveTestEpoch.Format(time.RFC3339)}},
}

// haltStatus returns a run at Build in state, its history a done Plan followed by entries at Build of the given outcomes.
func haltStatus(state shedengine.State, outcomes ...shedengine.Outcome) *shedengine.Status {
	status := shedengine.Status{State: state, CurrentProducer: "Build", History: []shedengine.HistoryEntry{{Producer: "Plan", Outcome: shedengine.Done, At: driveTestEpoch.Format(time.RFC3339)}}}
	for i, outcome := range outcomes {
		status.History = append(status.History, shedengine.HistoryEntry{Producer: "Build", Outcome: outcome, At: driveTestEpoch.Add(time.Duration(i+1) * time.Second).Format(time.RFC3339)})
	}
	return &status
}

// handsOnArbiter returns an arbiter that answers the eligibility and budget readings given and hands every stop it judges on.
func handsOnArbiter(pending, budget bool, budgetErr error) *ArbiterSeam {
	return &ArbiterSeam{
		EscalationPending: func(string) (bool, error) { return pending, nil },
		BudgetEscalation:  func(string) (bool, error) { return budget, budgetErr },
		Judge: func(ArbiterRequest) (ArbiterOutcome, error) {
			return ArbiterOutcome{Verdict: "hand-on", Role: arbiterTestRole, Reason: "because", Attempt: 1, AttemptDir: "arbiter/1", VerdictPath: "arbiter/1/verdict.yaml"}, nil
		},
	}
}

// newerBuildSeam returns a hand-over seam that reads a changed build.
// readableOnce makes the on-disk build unreadable after its first reading.
func newerBuildSeam(readableOnce bool) *HandOverSeam {
	reads := 0
	return &HandOverSeam{
		OnDiskBuild: func() (buildvcs.Identity, error) {
			reads++
			if readableOnce && reads > 1 {
				return buildvcs.Identity{}, errors.New("the executable is gone")
			}
			return buildvcs.Identity{Revision: "abc123"}, nil
		},
		BuildChanged:   func(buildvcs.Identity) bool { return true },
		ReleaseLock:    func() error { return nil },
		SpawnSuccessor: func(string) error { return nil },
	}
}
