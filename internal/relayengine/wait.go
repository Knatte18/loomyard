// wait.go holds the relay's batching of the held-turn notices of a run agent that waits on purpose.
// Such an agent has a question an answerer works on or hands on,
// or its last question was answered and it has posted nothing since.

package relayengine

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
)

// heldWaitBound is how long after the answer to an agent's last question its held-turn notices stay batched.
// A notice still batched then goes to the orch, since a wait that long may be a stall.
const heldWaitBound = time.Hour

// agentWait is what the relay keeps of one run agent after it relayed the answer to the agent's last question.
type agentWait struct {
	// Run is the slug of the run the question concerned, empty for none.
	Run string `json:"run,omitempty"`
	// StrandGUID is the identity of the agent's strand, empty when it was unknown at the answer.
	StrandGUID string `json:"strand_guid,omitempty"`
	// AnsweredAt is when the relay relayed the answer.
	AnsweredAt time.Time `json:"answered_at"`
	// Held is the newest held-turn notice of the agent batched during the wait, nil while none is.
	Held *batchedNotice `json:"held,omitempty"`
	// Missed reports that the last known strand listing held no strand of the agent's name.
	Missed bool `json:"missed,omitempty"`
}

// isTakenOver reports whether holder, the identity of the strand that holds the agent's name, is another than the wait's.
// An empty identity on either side is unknown and counts as the same.
func (w agentWait) isTakenOver(holder string) bool {
	return holder != "" && w.StrandGUID != "" && holder != w.StrandGUID
}

// batchedNotice is a held-turn notice the relay batched in place of mailing it to the orch.
type batchedNotice struct {
	// ID is the notice's creel id, and Sender the program that signed it.
	ID     int64  `json:"id"`
	Sender string `json:"sender"`
	// Line is the notice's text, and Topic its creel topic.
	Line  string `json:"line"`
	Topic string `json:"topic,omitempty"`
	// Orch is the orch the notice named as its fallback, empty for the dobby's orch.
	Orch string `json:"orch,omitempty"`
	// HolderUnknown reports that the strand holding the agent's name was unknown when the notice was batched.
	HolderUnknown bool `json:"holder_unknown,omitempty"`
}

// startWait records that the relay relayed, at now, the answer to the last question asker asked about run.
// A failure is logged and changes nothing else, since the answer already reached the asker:
// the agent's held turns then reach the orch as any run post does.
func (m *Relay) startWait(asker, run string, now time.Time) {
	guid, _ := m.strandGUID(asker)
	wait := agentWait{Run: run, StrandGUID: guid, AnsweredAt: now}
	err := m.updateRecord(func(record *relayRecord) {
		if record.Waits == nil {
			record.Waits = map[string]agentWait{}
		}
		record.Waits[asker] = wait
	})
	if err != nil {
		logger.Warn("relayengine: the wait after an answer was not recorded, so the agent's held turns reach the orch",
			"asker", asker, "run", run, "error", err)
	}
}

// endWait drops the wait of sender, if it has one, with the held-turn notice batched during it.
// It is for a sender whose newer mail carries its state, so a batched notice is not mailed.
func (m *Relay) endWait(sender string) error {
	record, err := m.readRecord()
	if err != nil {
		return err
	}
	if _, waiting := record.Waits[sender]; !waiting {
		return nil
	}
	return m.updateRecord(func(record *relayRecord) { delete(record.Waits, sender) })
}

// batchHeldNotice batches the run post item, which names orch as its fallback, in place of mailing it,
// when item is a held-turn notice of an agent that waits on purpose, and reports whether it did.
// While an answerer works on the agent's question,
// or the question is still being handed on, the notice is never mailed, since the question tells what it waits for.
// Otherwise it is kept on the agent's wait, where that began less than the held-wait bound before now.
// A notice of a new agent that took the waiting one's name is not batched, since that agent waits for nothing.
// While the holder of the name is unknown the notice is batched and marked so.
// A held-turn notice it does not batch supersedes the one kept on the agent's wait, which it drops.
// Only a notice a program signed counts, since a run agent's own post ends its wait.
// The batch is recorded as a hub event delivered to the batched report.
func (m *Relay) batchHeldNotice(item Item, orch string, now time.Time) (bool, error) {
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
	recordBatched := func(why string) {
		m.recordDelivered(item.Slug, fmt.Sprintf("batched the held-turn notice #%d of %s", item.ID, agent), why, hubevents.DeliveryBatched)
	}
	if questionID, answering := answeredQuestionOf(record, agent); answering {
		recordBatched(fmt.Sprintf("its question #%d is with an answerer or on its way to the orch", questionID))
		return true, nil
	}
	wait, waiting := record.Waits[agent]
	if !waiting || now.Sub(wait.AnsweredAt) >= heldWaitBound {
		// This newer notice is left to go out as mail, so an older one must not follow it.
		return false, m.endWait(agent)
	}
	holder, known := m.strandGUID(agent)
	if wait.isTakenOver(holder) {
		return false, m.endWait(agent)
	}
	wait.Held = &batchedNotice{
		ID: item.ID, Sender: item.Sender, Line: item.Line, Topic: item.Tags.Topic, Orch: orch, HolderUnknown: !known,
	}
	if err := m.putWait(agent, wait); err != nil {
		return false, err
	}
	recordBatched(fmt.Sprintf("its last question was answered at %s and it has posted nothing since", wait.AnsweredAt.UTC().Format(time.RFC3339)))
	return true, nil
}

// noteHolder records on the wait that a listing shows the strand holder under the agent's name.
// It reports whether that changed the wait.
// An empty holder is no sighting of the agent and changes nothing.
func (w *agentWait) noteHolder(holder string) bool {
	if holder == "" {
		return false
	}
	changed := w.Missed
	w.Missed = false
	// The wait's own strand still holds the name, so a notice batched earlier was its own.
	if holder == w.StrandGUID && w.Held != nil && w.Held.HolderUnknown {
		w.Held.HolderUnknown = false
		changed = true
	}
	return changed
}

// putWait records wait as the wait of agent.
func (m *Relay) putWait(agent string, wait agentWait) error {
	return m.updateRecord(func(record *relayRecord) { record.Waits[agent] = wait })
}

// answeredQuestionOf returns the id of agent's question that record holds an answerer entry for.
// It reports whether there is one.
// A question still being handed on counts too.
func answeredQuestionOf(record relayRecord, agent string) (int64, bool) {
	for _, id := range slices.Sorted(maps.Keys(record.Answerers)) {
		if record.Answerers[id].Asker == agent {
			return id, true
		}
	}
	return 0, false
}

// hubListing is what one tick knows of the runs under this dobby and of the hub's strands.
type hubListing struct {
	runs         []string
	runsKnown    bool
	strands      []creelengine.Strand
	strandsKnown bool
}

// releaseWaits ends every wait that began heldWaitBound or more before now,
// and every wait whose run left this dobby or whose agent ended.
// An agent has ended once another strand holds its name, or once two ticks in a row list no strand of the name.
// After the first of those two ticks its wait stands, also past the bound.
// An ended wait that holds a batched notice mails it to the orch as a run post, unless its run left or its agent ended.
// A notice batched while the holder of the name was unknown is mailed also when another strand holds the name.
// A notice that does not reach the orch keeps its wait for the next tick.
func (m *Relay) releaseWaits(ctx context.Context, now time.Time) error {
	record, err := m.readRecord()
	if err != nil || len(record.Waits) == 0 {
		return err
	}
	var listing hubListing
	if m.deps.Runs != nil {
		listing.runs, listing.runsKnown = m.deps.Runs()
	}
	listing.strands, listing.strandsKnown = m.listStrands()
	var failures []error
	for _, agent := range slices.Sorted(maps.Keys(record.Waits)) {
		failures = append(failures, m.releaseWait(ctx, now, agent, record.Waits[agent], listing))
	}
	return errors.Join(failures...)
}

// releaseWait ends the wait of agent when listing or the time now ends it, and keeps it otherwise.
// A kept wait notes whether listing holds the agent's name.
func (m *Relay) releaseWait(ctx context.Context, now time.Time, agent string, wait agentWait, listing hubListing) error {
	runLeft := wait.Run != "" && listing.runsKnown && !slices.Contains(listing.runs, wait.Run)
	holder := guidOf(listing.strands, agent)
	missing := listing.strandsKnown && holder == ""
	if missing && !wait.Missed && !runLeft {
		wait.Missed = true
		return m.putWait(agent, wait)
	}
	if wait.noteHolder(holder) {
		if err := m.putWait(agent, wait); err != nil {
			return err
		}
	}

	takenOver := wait.isTakenOver(holder)
	ended := missing || takenOver
	overdue := now.Sub(wait.AnsweredAt) >= heldWaitBound
	if !runLeft && !ended && !overdue {
		return nil
	}
	if !runLeft && wait.Held != nil && (!ended || takenOver && wait.Held.HolderUnknown) {
		if err := m.mailBatched(ctx, wait.Run, *wait.Held); err != nil {
			return err
		}
	}
	return m.updateRecord(func(record *relayRecord) { delete(record.Waits, agent) })
}

// mailBatched mails the orch the batched notice held, as a run post of run.
func (m *Relay) mailBatched(ctx context.Context, run string, held batchedNotice) error {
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
