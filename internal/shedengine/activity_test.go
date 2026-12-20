// activity_test.go is a table test over composeActivity's rules.

package shedengine

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestComposeActivity(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name            string
		currentProducer string
		history         []HistoryEntry
		state           State
		errText         string
		routedTo        string
		want            Activity
	}{
		{
			name:            "routed stuck composes as a bounce",
			currentProducer: "Plan-Write",
			history:         []HistoryEntry{{Producer: "Plan-Review", Outcome: Stuck}},
			state:           StateRunning,
			routedTo:        "Plan-Write",
			want:            Activity{Now: "Plan-Write", Last: "Plan-Review → bounced to Plan-Write"},
		},
		{
			name:            "the last entry's outcome, with no routing target",
			currentProducer: "Plan-Review",
			history:         []HistoryEntry{{Producer: "Preflight", Outcome: Done}, {Producer: "Plan-Write", Outcome: Done}},
			state:           StateRunning,
			want:            Activity{Now: "Plan-Review", Last: "Plan-Write → done"},
		},
		{
			name:            "skipped entry composes as skipped whatever routedTo is",
			currentProducer: "Finalize",
			history:         []HistoryEntry{{Producer: "Code-Review", Outcome: OutcomeSkipped}},
			state:           StateRunning,
			routedTo:        "Finalize",
			want:            Activity{Now: "Finalize", Last: "Code-Review → skipped"},
		},
		{
			name:            "a halted state fills Wait",
			currentProducer: "Plan-Write",
			history:         []HistoryEntry{{Producer: "Plan-Write", Outcome: Stuck}},
			state:           StateBlocked,
			errText:         ReasonBounceBudgetExhausted,
			want:            Activity{Now: "Plan-Write", Last: "Plan-Write → stuck", Wait: ReasonBounceBudgetExhausted},
		},
		{
			name:            "a running state leaves Wait empty and an empty history leaves Last empty",
			currentProducer: "Plan-Write",
			state:           StateRunning,
			errText:         "should not surface",
			want:            Activity{Now: "Plan-Write"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := composeActivity(tt.currentProducer, tt.history, tt.state, tt.errText, tt.routedTo)
			if got != tt.want {
				t.Errorf("composeActivity(%q, %v, %q, %q, %q) = %+v; want %+v", tt.currentProducer, tt.history, tt.state, tt.errText, tt.routedTo, got, tt.want)
			}
		})
	}
}
