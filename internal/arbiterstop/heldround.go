// heldround.go reads whether an escalated round is one the settlement table holds with no option left open.
// lym then holds its run.

package arbiterstop

import (
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// RoundHeld reports whether the escalated round facts describe leaves no accept and no continue open at reading.
// It returns the hold note naming why and the way forward.
// It holds only where the settlement table's accept-held row reads held at reading.
// A round a decision answers is never held.
// A round escalated over an input that could not be read is held.
// So is a budget round whose one continue is spent and not granted again.
// Such a round is held only while a BLOCKING finding is open or the gate is red.
// No accept passes such a round, and its continue is gone.
func RoundHeld(reading stopclass.Reading, facts shedadapters.EscalationFacts) (note string, held bool) {
	if facts.Decision != "" || stopclass.Decide(stopclass.ActionAcceptHeld, reading) != stopclass.VerdictHeld {
		return "", false
	}
	const wayForward = "way forward: the operator changes what holds the accept-held cell, the override, the place or the " +
		"beam.autonomy value `lym beam autonomy` names, then settles the round and lifts the hold with `lym tender resume <slug>`"
	if facts.Unreadable != "" {
		return fmt.Sprintf("review round %d was escalated over an input that could not be read (%s), so no accept passes it; %s",
			facts.Round, facts.Unreadable, wayForward), true
	}
	if facts.Cause != shedadapters.EscalationBudget || !facts.ContinueSpent || facts.GrantedHere() {
		return "", false
	}
	var open []string
	if len(facts.OpenBlocking) > 0 {
		open = append(open, "the open BLOCKING findings "+strings.Join(facts.OpenBlocking, ", "))
	}
	if facts.LiveRed {
		open = append(open, "a red gate")
	}
	if len(open) == 0 {
		return "", false
	}
	return fmt.Sprintf("review round %d is past its spent budget with %s, and its one continue is spent, so no accept or continue passes it; %s",
		facts.Round, strings.Join(open, " and "), wayForward), true
}
