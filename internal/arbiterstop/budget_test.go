// budget_test.go pins the accept and continue RuleBudget leaves open over one escalated round.

package arbiterstop

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestRuleBudget pins which of accept and continue RuleBudget leaves open.
// It also pins how many reasons RuleBudget gives for the closed ones.
// The rules read no autonomy level, so each row holds at every one.
func TestRuleBudget(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	deferred := []shedadapters.DeferredFinding{{}}
	blocking := []string{"F1"}
	tests := []struct {
		name         string
		facts        shedadapters.EscalationFacts
		wantAccept   bool
		wantContinue bool
		// wantClosed is the count of Closed reasons: one per closed option, one when an unreadable input closes both.
		wantClosed int
	}{
		{name: "unreadable input closes both over deferred blocking", facts: shedadapters.EscalationFacts{Unreadable: "the ledger", OpenBlocking: blocking, Deferred: deferred}, wantClosed: 1},
		{name: "unreadable input closes both", facts: shedadapters.EscalationFacts{Unreadable: "the review"}, wantClosed: 1},
		{name: "green round opens the accept", facts: shedadapters.EscalationFacts{}, wantAccept: true, wantClosed: 1},
		{name: "deferred blocking opens both", facts: shedadapters.EscalationFacts{OpenBlocking: blocking, Deferred: deferred}, wantAccept: true, wantContinue: true},
		{name: "fewer deferrals than open blocking entries closes the accept", facts: shedadapters.EscalationFacts{OpenBlocking: []string{"F1", "F3"}, Deferred: deferred}, wantContinue: true, wantClosed: 1},
		{name: "undeferred blocking closes the accept", facts: shedadapters.EscalationFacts{OpenBlocking: blocking}, wantContinue: true, wantClosed: 1},
		{name: "live red over deferred blocking closes the accept and leaves the continue open", facts: shedadapters.EscalationFacts{LiveRed: true, OpenBlocking: blocking, Deferred: deferred}, wantContinue: true, wantClosed: 1},
		{name: "live red with no open blocking leaves the continue open", facts: shedadapters.EscalationFacts{LiveRed: true}, wantContinue: true, wantClosed: 1},
		{name: "spent continue over deferred blocking closes only the continue", facts: shedadapters.EscalationFacts{OpenBlocking: blocking, Deferred: deferred, ContinueSpent: true}, wantAccept: true, wantClosed: 1},
		{name: "spent continue with an undeferred blocking closes both", facts: shedadapters.EscalationFacts{OpenBlocking: blocking, ContinueSpent: true}, wantClosed: 2},
		{name: "a grant at the escalated round opens a spent continue", facts: shedadapters.EscalationFacts{Round: 4, GrantRound: 4, OpenBlocking: blocking, ContinueSpent: true}, wantContinue: true, wantClosed: 1},
		{name: "a grant at an earlier round leaves a spent continue closed", facts: shedadapters.EscalationFacts{Round: 5, GrantRound: 4, OpenBlocking: blocking, ContinueSpent: true}, wantClosed: 2},
		{name: "a grant carried into a later generation's round of the same number leaves a spent continue closed", facts: shedadapters.EscalationFacts{Round: 4, GrantRound: 4, GrantCarried: true, OpenBlocking: blocking, ContinueSpent: true}, wantClosed: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := RuleBudget(tt.facts)

			if got.MayAccept != tt.wantAccept {
				t.Errorf("RuleBudget(%+v).MayAccept = %v; want %v", tt.facts, got.MayAccept, tt.wantAccept)
			}
			if got.MayContinue != tt.wantContinue {
				t.Errorf("RuleBudget(%+v).MayContinue = %v; want %v", tt.facts, got.MayContinue, tt.wantContinue)
			}
			if len(got.Closed) != tt.wantClosed {
				t.Errorf("RuleBudget(%+v) gave %d Closed reasons %q; want %d", tt.facts, len(got.Closed), got.Closed, tt.wantClosed)
			}
		})
	}
}
