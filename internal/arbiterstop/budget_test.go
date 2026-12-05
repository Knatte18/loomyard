// budget_test.go pins the accept and continue RuleBudget leaves open over one escalated round at each autonomy level.

package arbiterstop

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestRuleBudget pins which of accept and continue RuleBudget leaves open.
// It also pins how many reasons RuleBudget gives for the closed ones.
func TestRuleBudget(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	deferred := []shedadapters.DeferredFinding{{}}
	blocking := []string{"F1"}
	tests := []struct {
		name         string
		level        dobbyengine.AutonomyLevel
		facts        shedadapters.EscalationFacts
		wantAccept   bool
		wantContinue bool
		// wantClosed is the count of Closed reasons: one per closed option, one when an unreadable input closes both.
		wantClosed int
		// wantClosedText, when set, is the first Closed reason, which names the settlement table's verdict.
		wantClosedText string
	}{
		{name: "unreadable input closes both at halts", level: dobbyengine.AutonomyHalts, facts: shedadapters.EscalationFacts{Unreadable: "the ledger", OpenBlocking: blocking, Deferred: deferred}, wantClosed: 1},
		{name: "unreadable input closes both at off", level: dobbyengine.AutonomyOff, facts: shedadapters.EscalationFacts{Unreadable: "the review"}, wantClosed: 1},
		{name: "green round opens the accept at halts", level: dobbyengine.AutonomyHalts, facts: shedadapters.EscalationFacts{}, wantAccept: true, wantClosed: 1},
		{name: "green round closes the accept at off", level: dobbyengine.AutonomyOff, facts: shedadapters.EscalationFacts{}, wantClosed: 2,
			wantClosedText: "the accept is closed: the settlement table's verdict for an arbiter's accept past a spent budget at autonomy level `off` is none"},
		{name: "green round closes the accept at full", level: dobbyengine.AutonomyFull, facts: shedadapters.EscalationFacts{}, wantClosed: 2,
			wantClosedText: "the accept is closed: the settlement table's verdict for an arbiter's accept past a spent budget at autonomy level `full` is none"},
		{name: "deferred blocking opens both at halts", level: dobbyengine.AutonomyHalts, facts: shedadapters.EscalationFacts{OpenBlocking: blocking, Deferred: deferred}, wantAccept: true, wantContinue: true},
		{name: "deferred blocking closes the accept at off", level: dobbyengine.AutonomyOff, facts: shedadapters.EscalationFacts{OpenBlocking: blocking, Deferred: deferred}, wantContinue: true, wantClosed: 1},
		{name: "deferred blocking closes the accept at full", level: dobbyengine.AutonomyFull, facts: shedadapters.EscalationFacts{OpenBlocking: blocking, Deferred: deferred}, wantContinue: true, wantClosed: 1},
		{name: "fewer deferrals than open blocking entries closes the accept at halts", level: dobbyengine.AutonomyHalts, facts: shedadapters.EscalationFacts{OpenBlocking: []string{"F1", "F3"}, Deferred: deferred}, wantContinue: true, wantClosed: 1},
		{name: "undeferred blocking closes the accept at halts", level: dobbyengine.AutonomyHalts, facts: shedadapters.EscalationFacts{OpenBlocking: blocking}, wantContinue: true, wantClosed: 1},
		{name: "undeferred blocking closes the accept at off", level: dobbyengine.AutonomyOff, facts: shedadapters.EscalationFacts{OpenBlocking: blocking}, wantContinue: true, wantClosed: 1},
		{name: "undeferred blocking closes the accept at full", level: dobbyengine.AutonomyFull, facts: shedadapters.EscalationFacts{OpenBlocking: blocking}, wantContinue: true, wantClosed: 1},
		{name: "live red closes the accept at halts", level: dobbyengine.AutonomyHalts, facts: shedadapters.EscalationFacts{LiveRed: true, OpenBlocking: blocking, Deferred: deferred}, wantContinue: true, wantClosed: 1},
		{name: "live red with no open blocking leaves the continue open", level: dobbyengine.AutonomyHalts, facts: shedadapters.EscalationFacts{LiveRed: true}, wantContinue: true, wantClosed: 1},
		{name: "spent continue closes only the continue at halts", level: dobbyengine.AutonomyHalts, facts: shedadapters.EscalationFacts{OpenBlocking: blocking, Deferred: deferred, ContinueSpent: true}, wantAccept: true, wantClosed: 1},
		{name: "spent continue with an undeferred blocking closes both", level: dobbyengine.AutonomyHalts, facts: shedadapters.EscalationFacts{OpenBlocking: blocking, ContinueSpent: true}, wantClosed: 2},
		{name: "a grant at the escalated round opens a spent continue at full", level: dobbyengine.AutonomyFull, facts: shedadapters.EscalationFacts{Round: 4, GrantRound: 4, OpenBlocking: blocking, ContinueSpent: true}, wantContinue: true, wantClosed: 1},
		{name: "a grant at an earlier round leaves a spent continue closed", level: dobbyengine.AutonomyFull, facts: shedadapters.EscalationFacts{Round: 5, GrantRound: 4, OpenBlocking: blocking, ContinueSpent: true}, wantClosed: 2},
		{name: "a grant carried into a later generation's round of the same number leaves a spent continue closed", level: dobbyengine.AutonomyFull, facts: shedadapters.EscalationFacts{Round: 4, GrantRound: 4, GrantCarried: true, OpenBlocking: blocking, ContinueSpent: true}, wantClosed: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := RuleBudget(tt.level, tt.facts)

			if got.MayAccept != tt.wantAccept {
				t.Errorf("RuleBudget(%s, %+v).MayAccept = %v; want %v", tt.level, tt.facts, got.MayAccept, tt.wantAccept)
			}
			if got.MayContinue != tt.wantContinue {
				t.Errorf("RuleBudget(%s, %+v).MayContinue = %v; want %v", tt.level, tt.facts, got.MayContinue, tt.wantContinue)
			}
			if len(got.Closed) != tt.wantClosed {
				t.Errorf("RuleBudget(%s, %+v) gave %d Closed reasons %q; want %d", tt.level, tt.facts, len(got.Closed), got.Closed, tt.wantClosed)
			}
			if tt.wantClosedText != "" && (len(got.Closed) == 0 || got.Closed[0] != tt.wantClosedText) {
				t.Errorf("RuleBudget(%s, %+v).Closed = %q; want it to open with %q", tt.level, tt.facts, got.Closed, tt.wantClosedText)
			}
		})
	}
}
