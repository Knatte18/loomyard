// budget.go holds the arbiter's rules for a review escalation of cause budget:
// which of accept and continue they leave the arbiter over one escalated round, at the run's autonomy level.

package arbiterstop

import (
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// BudgetRuling is what the arbiter's budget rules leave open over one escalated round.
// With neither open the arbiter hands the escalation on.
type BudgetRuling struct {
	// MayAccept reports that the accept is open.
	// The arbiter then still accepts only when every open BLOCKING finding is one the fixer report defers.
	MayAccept bool
	// MayContinue reports that the segment's one continue is open.
	// The continue verb still refuses it at or past the perch's hard cap, raised by one where the segment holds a grant.
	MayContinue bool
	// Closed says why each closed option is closed, in the order accept, continue.
	Closed []string
}

// RuleBudget applies the arbiter's budget rules to facts at autonomy level.
// An input that could not be read closes both options.
// The accept is open only where the settlement table has lym take an accept past a spent budget.
// It also needs the live gate green.
// It also needs either no open BLOCKING finding,
// or a current fixer report that defers at least as many BLOCKING findings as BLOCKING ledger entries are open.
// The continue is closed when the segment's continue is spent.
// A grant of the segment's extra round past the hard cap at the escalated round opens it again.
// It is also closed over a green gate with no open BLOCKING finding, which leaves another round nothing to fix.
func RuleBudget(level stopclass.Level, facts shedadapters.EscalationFacts) BudgetRuling {
	if facts.Unreadable != "" {
		return BudgetRuling{Closed: []string{fmt.Sprintf("an input could not be read (%s), so neither accept nor continue is open", facts.Unreadable)}}
	}
	nothingToFix := !facts.LiveRed && len(facts.OpenBlocking) == 0
	acceptVerdict := stopclass.Decide(stopclass.ActionBudgetAccept, stopclass.Reading{Level: level, Read: true})
	var ruling BudgetRuling
	switch {
	case facts.LiveRed:
		ruling.Closed = append(ruling.Closed, "the accept is closed: the round's live gate is red")
	case !nothingToFix && len(facts.Deferred) == 0:
		ruling.Closed = append(ruling.Closed, fmt.Sprintf("the accept is closed: BLOCKING findings are open (%s) and no current fixer report defers a BLOCKING finding", strings.Join(facts.OpenBlocking, ", ")))
	case len(facts.Deferred) < len(facts.OpenBlocking):
		ruling.Closed = append(ruling.Closed, fmt.Sprintf("the accept is closed: fewer BLOCKING findings are deferred than BLOCKING ledger entries are open (%s)", strings.Join(facts.OpenBlocking, ", ")))
	case acceptVerdict != stopclass.VerdictLym:
		ruling.Closed = append(ruling.Closed, fmt.Sprintf("the accept is closed: the settlement table's verdict for an arbiter's accept past a spent budget at autonomy level `%s` is %s", level, acceptVerdict))
	default:
		ruling.MayAccept = true
	}
	switch {
	case nothingToFix:
		ruling.Closed = append(ruling.Closed, "the continue is closed: no BLOCKING finding is open and the live gate is green, so another round has nothing to fix")
	case facts.ContinueSpent && !facts.GrantedHere():
		ruling.Closed = append(ruling.Closed, "the continue is closed: the segment's one continue past a spent budget is spent")
	default:
		ruling.MayContinue = true
	}
	return ruling
}
