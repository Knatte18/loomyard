// extraround.go holds the arbiter's rule for a review segment's one extra round past its perch's hard cap.

package arbiterstop

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/shedadapters"
)

// ExtraRoundOpen reports whether the escalated round facts describe may take its segment's extra round past the hard cap.
// When it may not, closed says why.
// It may where the round awaits a decision and the Bouncer recorded it at or past the perch's hard cap.
// Every input must also have read, a BLOCKING finding must be open, and the segment must hold no grant yet.
func ExtraRoundOpen(facts shedadapters.EscalationFacts) (open bool, closed string) {
	switch {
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
