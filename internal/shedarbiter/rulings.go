// rulings.go holds the arbiter call's side of the calls an arbiter takes on its own at a review escalation.
// That is what its prompt says of its rulings and of the segment's extra round past the hard cap.
// It is also the check that the settlement table gives it its rulings, and the board note each ruling leaves.

package shedarbiter

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/arbiterstop"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// rulingNoteLabel is the type label of a ruling's board note, which records a call rather than a defect.
const rulingNoteLabel = "enhancement"

// escalationFacts returns the facts of the review escalation the call's stop awaits, of any cause.
// found is false for a stop that awaits none, or where no facts reader is wired.
func (c *Call) escalationFacts() (shedadapters.EscalationFacts, bool, error) {
	if c.status.State != shedengine.StateAwaiting || c.deps.Stop.EscalationFacts == nil {
		return shedadapters.EscalationFacts{}, false, nil
	}
	return c.deps.Stop.EscalationFacts(c.status.CurrentProducer)
}

// rulingsReading renders what the arbiter's prompt says of its rulings at level:
// open where the settlement table has lym rule a decision finding, closed otherwise, with the table's verdict.
// An empty level reads as off.
func rulingsReading(level dobbyengine.AutonomyLevel) string {
	level = cmp.Or(level, dobbyengine.AutonomyOff)
	verdict := stopclass.Decide(stopclass.ActionArbiterRuling, level, true)
	state := "closed"
	if verdict == stopclass.VerdictLym {
		state = "open"
	}
	return fmt.Sprintf("%s: the settlement table's verdict for an arbiter's ruling at autonomy level `%s` is %s", state, level, verdict)
}

// extraRoundReading renders what the arbiter's prompt says of the segment's extra round past the hard cap at level.
// It is the literal none for a stop that awaits no review escalation whose facts read.
// A grant recorded at the escalated round reads as granted:
// the continue below the raised cap is still to be recorded, unless the round already holds it.
func (c *Call) extraRoundReading(level dobbyengine.AutonomyLevel) string {
	facts, found, err := c.escalationFacts()
	if err != nil || !found {
		return AbsentPath
	}
	if facts.GrantedHere() {
		if facts.Decision != "" {
			return fmt.Sprintf("granted at round %d, this round, and its continue is recorded: write the resume verdict", facts.Round)
		}
		return fmt.Sprintf("granted at round %d, this round: the segment's hard cap is raised by one, so `lym loom circling continue %s` runs below it", facts.Round, c.deps.Prompt.Slug)
	}
	open, closed := arbiterstop.ExtraRoundOpen(cmp.Or(level, dobbyengine.AutonomyOff), facts)
	if !open {
		return "closed: " + closed
	}
	return fmt.Sprintf("open: round %d is at its perch's hard cap with BLOCKING findings open (%s), and the segment holds no grant", facts.Round, strings.Join(facts.OpenBlocking, ", "))
}

// rulingPrecondition returns why rulings are not the arbiter's to make at the call's stop, or "" when they are.
// They are where the settlement table has lym rule a decision finding at the run's level.
// The stop must also await a review escalation whose facts read, of cause decision or with its extra round granted at it.
// The task's scope must be closed too, since an open scope records such a call as a decision instead.
// A verdict with no rulings needs none of these.
func (c *Call) rulingPrecondition(rulings []loomengine.ArbiterRuling) string {
	if len(rulings) == 0 {
		return ""
	}
	level := cmp.Or(c.deps.Stop.AutonomyLevel(), dobbyengine.AutonomyOff)
	if verdict := stopclass.Decide(stopclass.ActionArbiterRuling, level, true); verdict != stopclass.VerdictLym {
		return fmt.Sprintf("the verdict carries rulings, and the settlement table's verdict for an arbiter's ruling at autonomy level `%s` is %s", level, verdict)
	}
	facts, found, err := c.escalationFacts()
	if err != nil {
		return fmt.Sprintf("the verdict carries rulings, and the escalation's facts could not be read: %v", err)
	}
	if !found {
		return "the verdict carries rulings, and the stop awaits no review escalation whose findings they could answer"
	}
	if facts.Cause != shedadapters.EscalationDecision && !facts.GrantedHere() {
		return fmt.Sprintf("the verdict carries rulings, and the escalation's cause is %s with no extra round granted at round %d, so it holds no decision finding for the arbiter to rule", facts.Cause, facts.Round)
	}
	closed, err := c.deps.ScopeClosed(c.status.CurrentProducer)
	if err != nil {
		return fmt.Sprintf("the verdict carries rulings, and the task's scope could not be read: %v", err)
	}
	if !closed {
		return "the verdict carries rulings, and the task's scope is still open, so each call is recorded as a decision instead"
	}
	return ""
}

// RulingNotes returns the board note each of rulings leaves, titled as a decision for the task and naming the arbiter.
// A note's slug is made from the task's slug, the row, the escalated round and the finding's id,
// so a relaunched arbiter rewrites the same note and a later round's finding gets its own.
// An error is a facts read that failed.
func (c *Call) RulingNotes(rulings []loomengine.ArbiterRuling) ([]sheddriver.ArbiterNote, error) {
	if len(rulings) == 0 {
		return nil, nil
	}
	facts, _, err := c.escalationFacts()
	if err != nil {
		return nil, err
	}
	slug, producer := c.deps.Prompt.Slug, c.status.CurrentProducer
	notes := make([]sheddriver.ArbiterNote, 0, len(rulings))
	for _, ruling := range rulings {
		var body strings.Builder
		fmt.Fprintf(&body, "The arbiter of run %s ruled finding %s of round %d at %s on its own call, and closed the review segment on the ruling.\n\n", c.in.RunID, ruling.Finding, facts.Round, producer)
		fmt.Fprintf(&body, "Ruling: %s\n", strings.TrimSpace(ruling.Call))
		if followUp := strings.TrimSpace(ruling.FollowUp); followUp != "" {
			fmt.Fprintf(&body, "\nFollow-up, which the run does not wait on: %s\n", followUp)
		}
		notes = append(notes, sheddriver.ArbiterNote{
			Slug:  noteSlug(slug, "ruling", fmt.Appendf(nil, "%s\x00%s\x00%d\x00%s", slug, producer, facts.Round, ruling.Finding)),
			Title: c.deps.DecisionNoteTitle(slug) + " " + strings.Join(strings.Fields(ruling.Call), " "),
			Body:  body.String(),
			Label: rulingNoteLabel,
		})
	}
	return notes, nil
}
