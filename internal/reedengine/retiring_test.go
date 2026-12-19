// retiring_test.go pins that the unknown-guid refusals wrap the ErrUnknownStrand sentinel.
// The function here is a subtest of a verb-family test in verbfamilies_test.go.

package reedengine

import (
	"errors"
	"testing"
)

// testUnknownStrandRefusals pins that every refusal naming an unknown guid wraps ErrUnknownStrand.
// The wrap holds whether the state file holds other strands, is absent, or is handed to the locked remove.
func testUnknownStrandRefusals(t *testing.T) {
	tests := []struct {
		name    string
		saved   *ReedState
		refused func(e *Engine) error
	}{
		{
			name:  "MarkRetiringUnknownGUID",
			saved: &ReedState{Strands: []Strand{{GUID: "a", Name: "a"}}},
			refused: func(e *Engine) error {
				return e.MarkRetiring("missing", true)
			},
		},
		{
			name: "MarkRetiringNoStateFile",
			refused: func(e *Engine) error {
				return e.MarkRetiring("missing", true)
			},
		},
		{
			name: "RemoveStrandLockedUnknownGUID",
			refused: func(e *Engine) error {
				_, _, err := e.removeStrandLocked(&ReedState{}, "missing", false)
				return err
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newTestEngine(t)
			if tt.saved != nil {
				if err := SaveState(e.stateDir(), tt.saved); err != nil {
					t.Fatalf("SaveState: %v", err)
				}
			}
			if err := tt.refused(e); !errors.Is(err, ErrUnknownStrand) {
				t.Fatalf("refusal = %v; want it to wrap ErrUnknownStrand", err)
			}
		})
	}
}
