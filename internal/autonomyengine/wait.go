// wait.go holds the module's batching of the held-turn notices of a run agent that waits on purpose.
// Such an agent has a question an answerer works on, or its last question was answered and it has posted nothing since.

package autonomyengine

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// heldWaitBound is how long after the answer to an agent's last question its held-turn notices stay batched.
// A notice still batched then goes to the orch, since a wait that long may be a stall.
const heldWaitBound = time.Hour

// agentWait is what the module keeps of one run agent after it relayed the answer to the agent's last question.
type agentWait struct {
	// Run is the slug of the run the question concerned, empty for none.
	Run string `json:"run,omitempty"`
	// AnsweredAt is when the module relayed the answer.
	AnsweredAt time.Time `json:"answered_at"`
	// Held is the newest held-turn notice of the agent batched during the wait, nil while none is.
	Held *batchedNotice `json:"held,omitempty"`
}

// batchedNotice is a held-turn notice the module batched in place of mailing it to the orch.
type batchedNotice struct {
	// ID is the notice's creel id, and Sender the program that signed it.
	ID     int64  `json:"id"`
	Sender string `json:"sender"`
	// Line is the notice's text, and Topic its creel topic.
	Line  string `json:"line"`
	Topic string `json:"topic,omitempty"`
	// Orch is the orch the notice named as its fallback, empty for the dobby's orch.
	Orch string `json:"orch,omitempty"`
}

// startWait records that the module relayed, at now, the answer to the last question asker asked about run.
// A failure is logged and changes nothing else, since the answer already reached the asker:
// the agent's held turns then reach the orch as any run post does.
func (m *Module) startWait(asker, run string, now time.Time) {
	err := m.updateRecord(func(record *relayRecord) {
		if record.Waits == nil {
			record.Waits = map[string]agentWait{}
		}
		record.Waits[asker] = agentWait{Run: run, AnsweredAt: now}
	})
	if err != nil {
		logger.Warn("autonomyengine: the wait after an answer was not recorded, so the agent's held turns reach the orch",
			"asker", asker, "run", run, "error", err)
	}
}

// endWait drops the wait of sender, if it has one, and every held-turn notice of sender the module batched.
// It is called where newer mail carries the agent's state, so a batched notice is not mailed.
func (m *Module) endWait(sender string) error {
	record, err := m.readRecord()
	if err != nil {
		return err
	}
	_, waiting := record.Waits[sender]
	batchedOnAnswerer := slices.ContainsFunc(slices.Collect(maps.Values(record.Answerers)), func(entry answererEntry) bool {
		return entry.Asker == sender && entry.Held != nil
	})
	if !waiting && !batchedOnAnswerer {
		return nil
	}
	return m.updateRecord(func(record *relayRecord) {
		delete(record.Waits, sender)
		for id, entry := range record.Answerers {
			if entry.Asker == sender {
				entry.Held = nil
				record.Answerers[id] = entry
			}
		}
	})
}

// batchHeldNotice batches the run post item, which names orch as its fallback, in place of mailing it.
// It does so when item is a held-turn notice and the autonomy-route row gives lym the item at the run's level.
// The notice is batched on the answerer working on the agent's question, where one is.
// Otherwise it is batched on the agent's wait, where that began less than heldWaitBound before now.
// A held-turn notice it does not batch supersedes every notice of the agent batched before, which it drops.
// It reports whether it batched the notice, so the caller mails nothing.
// Only a notice a program signed counts, since a run agent's own post ends its wait.
// The batch is recorded as a hub event delivered to the batched report.
func (m *Module) batchHeldNotice(item Item, orch string, now time.Time) (bool, error) {
	if _, _, err := agentname.ParseProgram(item.Sender); err != nil {
		return false, nil
	}
	agent, held := shuttleengine.HeldNoticeAgent(item.Line)
	if !held {
		return false, nil
	}
	record, err := m.readRecord()
	if err != nil {
		return false, err
	}
	questionID, answering := answeredQuestionOf(record, agent)
	wait, waiting := record.Waits[agent]
	level, read := m.deps.Level(item.Slug)
	routed := stopclass.Decide(stopclass.ActionAutonomyRoute, level, read) == stopclass.VerdictLym
	if !routed || !(answering || waiting && now.Sub(wait.AnsweredAt) < heldWaitBound) {
		// The caller mails this newer notice, so an older one must not follow it.
		return false, m.endWait(agent)
	}
	notice := &batchedNotice{ID: item.ID, Sender: item.Sender, Line: item.Line, Topic: item.Tags.Topic, Orch: orch}
	why := fmt.Sprintf("its last question was answered at %s and it has posted nothing since", wait.AnsweredAt.UTC().Format(time.RFC3339))
	err = m.updateRecord(func(record *relayRecord) {
		if answering {
			entry := record.Answerers[questionID]
			entry.Held = notice
			record.Answerers[questionID] = entry
			return
		}
		wait.Held = notice
		record.Waits[agent] = wait
	})
	if err != nil {
		return false, err
	}
	if answering {
		why = fmt.Sprintf("an answerer works on its question #%d", questionID)
	}
	m.recordDelivered(item.Slug, fmt.Sprintf("batched the held-turn notice #%d of %s", item.ID, agent), why, hubevents.DeliveryBatched)
	return true, nil
}

// answeredQuestionOf returns the id of agent's question that an answerer of record works on.
// It reports whether an answerer works on one.
// A question whose hand-on to the orch has begun has no answerer working on it.
func answeredQuestionOf(record relayRecord, agent string) (int64, bool) {
	for _, id := range slices.Sorted(maps.Keys(record.Answerers)) {
		if entry := record.Answerers[id]; entry.Asker == agent && entry.HandOn == "" {
			return id, true
		}
	}
	return 0, false
}

// releaseWaits ends every wait that began heldWaitBound or more before now, and every wait whose run left this dobby.
// An ended wait that holds a batched notice mails it to the orch as a run post, unless its run left.
// A notice that does not reach the orch keeps its wait for the next tick.
func (m *Module) releaseWaits(ctx context.Context, now time.Time) error {
	record, err := m.readRecord()
	if err != nil || len(record.Waits) == 0 {
		return err
	}
	var runs []string
	runsKnown := false
	if m.deps.Runs != nil {
		runs, runsKnown = m.deps.Runs()
	}
	var failures []error
	for _, agent := range slices.Sorted(maps.Keys(record.Waits)) {
		wait := record.Waits[agent]
		gone := wait.Run != "" && runsKnown && !slices.Contains(runs, wait.Run)
		if !gone && now.Sub(wait.AnsweredAt) < heldWaitBound {
			continue
		}
		if !gone && wait.Held != nil {
			if err := m.mailBatched(ctx, wait.Run, *wait.Held); err != nil {
				failures = append(failures, err)
				continue
			}
		}
		failures = append(failures, m.updateRecord(func(record *relayRecord) { delete(record.Waits, agent) }))
	}
	return errors.Join(failures...)
}

// mailBatched mails the orch the batched notice held, as a run post of run.
func (m *Module) mailBatched(ctx context.Context, run string, held batchedNotice) error {
	orch := held.Orch
	if orch == "" {
		strand, recorded := m.deps.Orch()
		if !recorded {
			return fmt.Errorf("mail the batched notice #%d: %w", held.ID, dobbyengine.ErrNoOrchStrand)
		}
		orch = strand
	}
	item := Item{
		Kind:   KindRunPost,
		Slug:   run,
		Line:   held.Line,
		Sender: held.Sender,
		ID:     held.ID,
		Tags:   creelengine.PostTags{Run: run, Topic: held.Topic, Fallback: held.Orch},
	}
	return m.dispatch(ctx, item, orch)
}
