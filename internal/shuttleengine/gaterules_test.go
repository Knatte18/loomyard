// gaterules_test.go tables the gated wait's pure decisions.

package shuttleengine

import (
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestGateRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("boundary", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name  string
			facts gateBoundaryFacts
			want  gateBoundaryStep
		}{
			{"pending", gateBoundaryFacts{pending: true, failedAt: -1}, gateBoundaryPending},
			{"no failing entry", gateBoundaryFacts{failedAt: -1}, gateBoundaryFinalize},
			{"terminal failure", gateBoundaryFacts{failedAt: 0, terminal: true, attempts: 3}, gateBoundaryFinalize},
			{"spent budget", gateBoundaryFacts{failedAt: 1, fails: 2, attempts: 2}, gateBoundaryFinalize},
			{"budget left", gateBoundaryFacts{failedAt: 0, fails: 1, attempts: 2}, gateBoundaryReprompt},
		}
		for _, tt := range tests {
			if got := decideGateBoundary(tt.facts); got != tt.want {
				t.Errorf("%s: decideGateBoundary(%+v) = %d; want %d", tt.name, tt.facts, got, tt.want)
			}
		}
	})

	t.Run("held_reprompts", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name        string
			count       int
			noInputBox  bool
			wantCount   int
			wantReached bool
		}{
			{"first hold", 0, true, 1, false},
			{"one below the bound", 3, true, 4, false},
			{"at the bound", 4, true, 5, true},
			{"an input box resets", 4, false, 0, false},
		}
		for _, tt := range tests {
			count, reached := heldRepromptCount(tt.count, tt.noInputBox)
			if count != tt.wantCount || reached != tt.wantReached {
				t.Errorf("%s: heldRepromptCount(%d, %t) = %d, %t; want %d, %t",
					tt.name, tt.count, tt.noInputBox, count, reached, tt.wantCount, tt.wantReached)
			}
		}
	})

	t.Run("entry_declaration", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name  string
			facts gateEntryFacts
			want  string
		}{
			{"final on a must-pass entry", gateEntryFacts{setsFinal: true}, "sets Final but is not pass_on_cap"},
			{"final on a pass_on_cap entry", gateEntryFacts{setsFinal: true, passOnCap: true}, ""},
			{"final on a may-hold entry", gateEntryFacts{setsFinal: true, mayHold: true}, ""},
			{"no final", gateEntryFacts{}, ""},
		}
		for _, tt := range tests {
			if got := gateEntrySpecProblem(tt.facts); got != tt.want {
				t.Errorf("%s: gateEntrySpecProblem(%+v) = %q; want %q", tt.name, tt.facts, got, tt.want)
			}
		}
	})

	t.Run("state_without_closure", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name        string
			facts       gateEntryFacts
			want        GateEntryState
			wantSettled bool
		}{
			{"off", gateEntryFacts{}, GateEntryOff, true},
			{"off after the stop", gateEntryFacts{stopped: true, passOnCap: true}, GateEntryOff, true},
			{"after the stop", gateEntryFacts{attempts: 3, stopped: true}, GateEntryNotReached, true},
			{"pass_on_cap past its cap", gateEntryFacts{attempts: 1, fails: 1, passOnCap: true}, GateEntryLetThrough, true},
			{"pass_on_cap below its cap", gateEntryFacts{attempts: 2, fails: 1, passOnCap: true}, "", false},
			{"must-pass past its budget", gateEntryFacts{attempts: 1, fails: 1}, "", false},
		}
		for _, tt := range tests {
			got, settled := gateEntryStateBefore(tt.facts)
			if got != tt.want || settled != tt.wantSettled {
				t.Errorf("%s: gateEntryStateBefore(%+v) = %q, %t; want %q, %t",
					tt.name, tt.facts, got, settled, tt.want, tt.wantSettled)
			}
		}
	})

	t.Run("state_from_result", func(t *testing.T) {
		t.Parallel()
		mustPass, mayHold, passOnCap := gateEntryFacts{}, gateEntryFacts{mayHold: true}, gateEntryFacts{passOnCap: true}
		tests := []struct {
			name        string
			facts       gateEntryFacts
			result      GateResult
			want        GateEntryState
			wantProblem string
		}{
			{"passed", mustPass, GateResult{Passed: true}, GateEntryPassed, ""},
			{"failed", mustPass, GateResult{}, GateEntryFailed, ""},
			{"terminal failure", mayHold, GateResult{Terminal: true}, GateEntryFailed, ""},
			{"pending on may-hold", mayHold, GateResult{Pending: true}, GateEntryWaiting, ""},
			{"pending on pass_on_cap", passOnCap, GateResult{Pending: true}, GateEntryWaiting, ""},
			{"pending on must-pass", mustPass, GateResult{Pending: true}, "", "returned pending but is not pass_on_cap"},
			{"terminal pending", mayHold, GateResult{Pending: true, Terminal: true}, "", "returned a terminal pending result"},
			{"terminal passed", mayHold, GateResult{Passed: true, Terminal: true}, "", "returned a terminal passed result"},
			{"terminal on pass_on_cap", passOnCap, GateResult{Terminal: true}, "", "returned a terminal result but is pass_on_cap"},
		}
		for _, tt := range tests {
			got, problem := gateResultState(tt.facts, tt.result)
			if got != tt.want || problem != tt.wantProblem {
				t.Errorf("%s: gateResultState(%+v, %+v) = %q, %q; want %q, %q",
					tt.name, tt.facts, tt.result, got, problem, tt.want, tt.wantProblem)
			}
		}
	})

	t.Run("recheck", func(t *testing.T) {
		t.Parallel()
		last := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
		tests := []struct {
			name      string
			last, now time.Time
			want      bool
		}{
			{"never evaluated", time.Time{}, last, true},
			{"early", last, last.Add(4 * time.Second), false},
			{"due", last, last.Add(5 * time.Second), true},
		}
		for _, tt := range tests {
			if got := gateRecheckDueAt(tt.last, tt.now); got != tt.want {
				t.Errorf("%s: gateRecheckDueAt(%v, %v) = %t; want %t", tt.name, tt.last, tt.now, got, tt.want)
			}
		}
	})
}
