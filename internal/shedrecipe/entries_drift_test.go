// entries_drift_test.go covers the subject and gates keys of the Drift entries.

package shedrecipe

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestDriftEntries asserts a board-entry subject builds,
// and that a bad subject or a wrong gates list is refused naming the way forward.
func TestDriftEntries(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	verifyCfg := func(gates ...any) Config {
		return Config{"subject": "decision-record", "gates": gates}
	}
	verifyGate := map[string]any{"name": "judgement", "attempts": 3}
	expectGate := map[string]any{"name": "expectation", "attempts": 3}
	otherGate := map[string]any{"name": "description", "attempts": 3}
	tests := []struct {
		name  string
		entry Constructor
		cfg   Config
		// wantErr is what a refusal must mention; a case with none builds.
		wantErr string
	}{
		{"BaselineBoardEntry", driftBaselineEntry, Config{"subject": "board-entry"}, ""},
		{"BaselineMissingSubject", driftBaselineEntry, Config{}, "way forward: set subject"},
		{"BaselineUnknownSubject", driftBaselineEntry, Config{"subject": "issue"}, "way forward: set subject"},
		{"ExpectNoGates", driftExpectEntry, Config{"subject": "decision-record"}, "way forward: set gates"},
		{"ExpectOtherGate", driftExpectEntry, verifyCfg(otherGate), "way forward: set gates"},
		{"ExpectSecondGate", driftExpectEntry, verifyCfg(expectGate, otherGate), "way forward: set gates"},
		{"VerifyNoGates", driftVerifyEntry, Config{"subject": "decision-record"}, "way forward: set gates"},
		{"VerifyOnlyOtherGate", driftVerifyEntry, verifyCfg(otherGate), "way forward: set gates"},
		{"VerifySecondGate", driftVerifyEntry, verifyCfg(verifyGate, otherGate), "way forward: set gates"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			producer, err := tt.entry(RowIdentity{Name: "Drift-Row"}, tt.cfg, driftTestEnv(t))

			if tt.wantErr != "" {
				assertErrContains(t, err, tt.wantErr)
				return
			}
			if err != nil || producer == nil {
				t.Fatalf("entry() = %v, %v; want a producer", producer, err)
			}
		})
	}
}
