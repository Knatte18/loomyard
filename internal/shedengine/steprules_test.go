// steprules_test.go tables the arm each outcome of a step's producer call takes.

package shedengine

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestDecideOutcome covers the arm of each outcome over a row's routes, budget and reroute count.
func TestDecideOutcome(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// wired is a row with every route and a budget of three.
	wired := func(outcome Outcome) outcomeFacts {
		return outcomeFacts{outcome: outcome, onStuck: "S", onDone: "D", onReroute: "R", budget: 3}
	}
	with := func(outcome Outcome, change func(*outcomeFacts)) outcomeFacts {
		facts := wired(outcome)
		change(&facts)
		return facts
	}
	tests := []struct {
		name  string
		facts outcomeFacts
		want  outcomeArm
	}{
		{"CancelledCall", with("", func(f *outcomeFacts) { f.callFailed, f.cancelled = true, true }), armCancelledPause},
		{"FailedCallWinsOverItsOutcome", with(Done, func(f *outcomeFacts) { f.callFailed = true }), armFailedCall},
		{"RerouteWithNoRoute", with(Stuck, func(f *outcomeFacts) { f.reroute, f.onReroute = true, "" }), armRerouteUnwired},
		{"RerouteBelowTheCap", with(Stuck, func(f *outcomeFacts) { f.reroute, f.reroutes = true, 2 }), armReroute},
		{"RerouteAtTheCap", with(Stuck, func(f *outcomeFacts) { f.reroute, f.reroutes = true, 3 }), armRerouteCapped},
		{"HaltOverAStuckRoute", with(Stuck, func(f *outcomeFacts) { f.halt = true }), armHalt},
		{"HaltOverAReroute", with(Stuck, func(f *outcomeFacts) { f.halt, f.reroute = true, true }), armHalt},
		{"StuckWithNoRoute", with(Stuck, func(f *outcomeFacts) { f.onStuck = "" }), armHalt},
		{"StuckWithNoRouteOverASpentBudget", with(Stuck, func(f *outcomeFacts) { f.onStuck, f.stuckCount = "", 3 }), armHalt},
		{"StuckAtTheBudget", with(Stuck, func(f *outcomeFacts) { f.stuckCount = 3 }), armBudgetHalt},
		{"StuckBelowTheBudget", with(Stuck, func(f *outcomeFacts) { f.stuckCount = 2 }), armRoutedStuck},
		{"ExemptStuckAtTheBudget", with(Stuck, func(f *outcomeFacts) { f.stuckCount, f.budgetExempt = 3, true }), armRoutedStuck},
		{"GenerationStartAtTheBudget", with(Stuck, func(f *outcomeFacts) { f.stuckCount, f.generationStart = 3, true }), armRoutedStuck},
		{"Awaiting", wired(Awaiting), armAwaiting},
		{"DoneWithNoRoute", with(Done, func(f *outcomeFacts) { f.onDone = "" }), armTerminalDone},
		{"DoneWithARoute", wired(Done), armRoutedDone},
		{"Yield", wired(Yield), armYield},
		{"UnrecognisedOutcome", wired("maybe"), armUnrecognised},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := decideOutcome(tt.facts); got != tt.want {
				t.Errorf("decideOutcome(%+v) = %d; want %d", tt.facts, got, tt.want)
			}
		})
	}
}
