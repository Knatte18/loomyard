// heldround_test.go pins which escalated rounds RoundHeld holds, and what its note names.

package arbiterstop_test

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/arbiterstop"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRoundHeld(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	spent := shedadapters.EscalationFacts{Round: 4, Cause: shedadapters.EscalationBudget, ContinueSpent: true, OpenBlocking: []string{"F1", "F2"}}
	unread := shedadapters.EscalationFacts{Round: 2, Cause: shedadapters.EscalationHardCap, Unreadable: "the ledger"}
	tests := []struct {
		name     string
		level    stopclass.Level
		facts    shedadapters.EscalationFacts
		wantHeld bool
		wantNote string
	}{
		{"SpentBudgetWithOpenFindingsAtFull", stopclass.LevelFull, spent, true, "the open BLOCKING findings F1, F2"},
		{"UnreadInputAtFull", stopclass.LevelFull, unread, true, "could not be read (the ledger)"},
		{"SpentBudgetAtHalts", stopclass.LevelHalts, spent, false, ""},
		{"ContinueNotSpent", stopclass.LevelFull, shedadapters.EscalationFacts{Round: 4, Cause: shedadapters.EscalationBudget, OpenBlocking: []string{"F1"}}, false, ""},
		{"NothingToFix", stopclass.LevelFull, shedadapters.EscalationFacts{Round: 4, Cause: shedadapters.EscalationBudget, ContinueSpent: true}, false, ""},
		{"AnsweredByADecision", stopclass.LevelFull, shedadapters.EscalationFacts{Round: 2, Unreadable: "the ledger", Decision: shedadapters.CirclingAccept}, false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			note, held := arbiterstop.RoundHeld(tt.level, tt.facts)
			if held != tt.wantHeld || !strings.Contains(note, tt.wantNote) {
				t.Errorf("RoundHeld(%s, %+v) = %q, %t; want held %t and a note holding %q", tt.level, tt.facts, note, held, tt.wantHeld, tt.wantNote)
			}
		})
	}
}
