// decision.go has lym record the decision an answerer's verdict settles from the run's records.
// The relay then answers the asker with it and lists it for the orch.

package relayengine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/hubevents"
)

// decisionBy is the label the decision verb records an answerer's decision under, which it takes from the relay alone.
const decisionBy = agentname.RoleAnswerer

// decisionWhy is the why of the hub event that lists a recorded decision in the orch's batched report.
const decisionWhy = "the run's records settle the call, so lym recorded it and the orch reads it in the batched report"

// recordDecision has lym record the decision verdict settles on entry's run, then answers the asker with it at now.
// The relay records it with `lym loom decision add --by answerer` under its own name, so the answerer only reads.
// The entry keeps that the decision is recorded before the answer goes out,
// so a settle retried after a failed reply records it no second time.
// The decision is listed in the orch's batched report and wakes no orch.
// A call that fails or is refused hands the question on to the orch with the decision and the cause.
// A call that ended without an answer may have recorded the decision, and the orch is told to expect that.
func (m *Relay) recordDecision(ctx context.Context, now time.Time, entry answererEntry, verdict answererVerdict) error {
	if !entry.Recorded {
		if unanswered, err := m.addDecision(ctx, entry.Run, verdict); err != nil {
			// A refusal can follow the append, so this wording claims nothing about what the record holds.
			handOn := "lym's decision add refused the answerer's decision (%v), which was %q: %s"
			if unanswered {
				handOn = "lym's decision add ended without an answer (%v), so the record may already hold the answerer's decision %q: %s"
			}
			return m.startHandOn(ctx, entry, fmt.Sprintf(handOn, err, verdict.Title, verdict.Decision))
		}
		entry.Recorded = true
		if err := m.putAnswerer(entry); err != nil {
			return err
		}
		m.recordDelivered(entry.Run, fmt.Sprintf("recorded the answerer's decision %q on question #%d from %s", verdict.Title, entry.OriginalID, entry.Asker),
			decisionWhy+"; it rests on: "+verdict.RestsOn, hubevents.DeliveryBatched)
	}
	return m.relayAnswer(ctx, now, entry, decisionAnswer(verdict))
}

// addDecision records verdict's decision in the decision record of run with `lym loom decision add`.
// The rationale closes with the lines the decision rests on, so the record names them.
// It reports unanswered when the call gave no answer.
// The record may then hold the decision or not.
func (m *Relay) addDecision(ctx context.Context, run string, verdict answererVerdict) (unanswered bool, err error) {
	if m.deps.Verb == nil {
		return false, errors.New("this relay runs no lym verb")
	}
	rationale := strings.TrimSpace(verdict.Rationale) + " It rests on: " + strings.TrimSpace(verdict.RestsOn)
	var added verbEnvelope
	err = m.deps.Verb(ctx, &added, "loom", "decision", "add", run, "--by", decisionBy,
		"--title", strings.TrimSpace(verdict.Title), "--decision", strings.TrimSpace(verdict.Decision), "--rationale", rationale)
	if err != nil {
		return true, err
	}
	if !added.OK {
		return false, errors.New(cmp.Or(added.Error, "the verb refused with no cause"))
	}
	return false, nil
}

// decisionAnswer is the answer the asker gets once lym recorded verdict's decision.
func decisionAnswer(verdict answererVerdict) string {
	return fmt.Sprintf("lym recorded this decision in your run's decision record, as the entry by %s titled %q: %s\nIt rests on: %s",
		decisionBy, strings.TrimSpace(verdict.Title), strings.TrimSpace(verdict.Decision), strings.TrimSpace(verdict.RestsOn))
}
