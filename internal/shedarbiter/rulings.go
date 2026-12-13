// rulings.go holds the arbiter call's side of the calls an arbiter takes on its own at a review escalation.
// That is what its prompt says of its rulings and of the segment's extra round past the hard cap.
// It is also the check that the settlement table gives it its rulings.
// It writes the record each ruling leaves on the run, and the board note of each ruling's follow-up work.

package shedarbiter

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/arbiterstop"
	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// followUpNoteLabel is the type label of a ruling's follow-up note, which names work rather than a defect.
const followUpNoteLabel = "enhancement"

// rulingBy names the arbiter as the one who ruled, in the record and in each ruling's ID.
const rulingBy = "arbiter"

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
	verdict := stopclass.Decide(stopclass.ActionArbiterRuling, stopclass.Reading{Level: level, Read: true})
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
	if verdict := stopclass.Decide(stopclass.ActionArbiterRuling, stopclass.Reading{Level: level, Read: true}); verdict != stopclass.VerdictLym {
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

// SettleRulings records each of rulings in the run's decision record through Deps.RecordRulings, naming the arbiter.
// It returns the board note of each ruling's follow-up work, filed in the task's project with the ruling's module labels.
// A ruling's ID and its note's slug are made from the task's slug, the row, the escalated round and the finding's id,
// so a relaunched arbiter rewrites the same ruling and note, and a later round's finding gets its own.
// No rulings record nothing and leave no note.
// An error is a facts read or a record write that failed.
func (c *Call) SettleRulings(rulings []loomengine.ArbiterRuling) ([]sheddriver.ArbiterNote, error) {
	if c.deps.Brokered != nil || len(rulings) == 0 {
		return nil, nil
	}
	facts, _, err := c.escalationFacts()
	if err != nil {
		return nil, err
	}
	slug, producer := c.deps.Prompt.Slug, c.status.CurrentProducer
	records := make([]discussionparser.Ruling, 0, len(rulings))
	var notes []sheddriver.ArbiterNote
	for _, ruling := range rulings {
		key := fmt.Appendf(nil, "%s\x00%s\x00%d\x00%s", slug, producer, facts.Round, ruling.Finding)
		sum := sha256.Sum256(key)
		record := discussionparser.Ruling{
			ID:      fmt.Sprintf("%s-r%d-%x", rulingBy, facts.Round, sum[:3]),
			By:      rulingBy,
			Date:    c.deps.Now(),
			Finding: ruling.Finding,
			Where:   fmt.Sprintf("round %d at %s of run %s", facts.Round, producer, c.in.RunID),
			Call:    strings.Join(strings.Fields(ruling.Call), " "),
		}
		if followUp := ruling.FollowUp; followUp != nil {
			note := sheddriver.ArbiterNote{
				Slug:  noteSlug(slug, "followup", key),
				Title: strings.Join(strings.Fields(followUp.Title), " "),
				Body: fmt.Sprintf("%s\n\nThe arbiter of run %s left this work outside the run when it ruled finding %s of round %d at %s: %s\n",
					strings.TrimSpace(followUp.Body), c.in.RunID, ruling.Finding, facts.Round, producer, record.Call),
				Label:         followUpNoteLabel,
				Labels:        followUp.Labels,
				InTaskProject: true,
			}
			record.FollowUp = fmt.Sprintf("%s (%s)", note.Slug, note.Title)
			notes = append(notes, note)
		}
		records = append(records, record)
	}
	if err := c.deps.RecordRulings(records); err != nil {
		return nil, fmt.Errorf("arbiter: record the rulings in the decision record: %w", err)
	}
	return notes, nil
}
