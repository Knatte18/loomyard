// extraround.go holds the arbiter's rule for a review segment's one extra round past its perch's hard cap,
// and the reading of an escalation only the operator settles, which that rule narrows.
// The extra round reads that the round is at the hard cap, never the operator-alone mark.

package arbiterstop

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// ExtraRoundOpen reports whether the escalated round facts describe may take its segment's extra round past the hard cap.
// When it may not, closed says why.
// It may where the settlement table has lym grant the round at level, the round awaits a decision,
// and the Bouncer recorded it at or past the perch's hard cap, whether or not as the operator's alone.
// Every input must also have read, a BLOCKING finding must be open, and the segment must hold no grant yet.
func ExtraRoundOpen(level stopclass.Level, facts shedadapters.EscalationFacts) (open bool, closed string) {
	verdict := stopclass.Decide(stopclass.ActionHardCapExtend, stopclass.Reading{Level: level, Read: true})
	switch {
	case verdict != stopclass.VerdictLym:
		return false, fmt.Sprintf("the settlement table's verdict for an extra review round at the hard cap at autonomy level `%s` is %s", level, verdict)
	case facts.GrantRound != 0:
		return false, fmt.Sprintf("the segment's one extra round was granted at round %d", facts.GrantRound)
	case facts.Decision != "":
		return false, fmt.Sprintf("round %d already carries a recorded %s", facts.Round, facts.Decision)
	case !facts.AtHardCap:
		return false, fmt.Sprintf("round %d is not at or past its perch's hard cap", facts.Round)
	case facts.Unreadable != "":
		return false, fmt.Sprintf("an input of round %d could not be read (%s)", facts.Round, facts.Unreadable)
	case len(facts.OpenBlocking) == 0:
		return false, fmt.Sprintf("round %d holds no open BLOCKING finding", facts.Round)
	}
	return true, ""
}

// AwaitsOperator reports whether the escalated round facts describe goes to the operator alone, with no arbiter.
// It does when no decision answers the round and the Bouncer recorded it as the operator's alone.
// It does not when the segment's extra round is open at level or was granted at this round.
// The Bouncer writes its mark at the perch's hard cap before any grant, so the grant read here overrides the mark.
func AwaitsOperator(level stopclass.Level, facts shedadapters.EscalationFacts) bool {
	if facts.Decision != "" || !facts.AwaitsOperator || facts.GrantedHere() {
		return false
	}
	open, _ := ExtraRoundOpen(level, facts)
	return !open
}
