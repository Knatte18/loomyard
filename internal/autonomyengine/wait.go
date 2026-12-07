// wait.go holds the module's batching of the held-turn notices of a run agent that waits on purpose:
// an agent whose last question its parent answered, and that has posted nothing since.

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

// endWait drops the wait of sender, if it has one, with any notice batched during it.
// It is called where newer mail carries the agent's state, so the batched notice is not mailed.
func (m *Module) endWait(sender string) error {
	record, err := m.readRecord()
	if err != nil {
		return err
	}
	if _, waiting := record.Waits[sender]; !waiting {
		return nil
	}
	return m.updateRecord(func(record *relayRecord) { delete(record.Waits, sender) })
}

// batchHeldNotice batches the run post item, which names orch as its fallback.
// It does so when item is a held-turn notice of an agent whose wait began less than heldWaitBound before now,
// and the autonomy-route row gives lym the item at the run's level.
// A held-turn notice of a waiting agent that fails either condition ends the wait and supersedes the notice batched.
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
	wait, waiting := record.Waits[agent]
	if !waiting {
		return false, nil
	}
	level, read := m.deps.Level(item.Slug)
	if now.Sub(wait.AnsweredAt) >= heldWaitBound || stopclass.Decide(stopclass.ActionAutonomyRoute, level, read) != stopclass.VerdictLym {
		// The caller mails this newer notice, so the older one must not follow it.
		return false, m.endWait(agent)
	}
	wait.Held = &batchedNotice{ID: item.ID, Sender: item.Sender, Line: item.Line, Topic: item.Tags.Topic, Orch: orch}
	if err := m.updateRecord(func(record *relayRecord) { record.Waits[agent] = wait }); err != nil {
		return false, err
	}
	m.recordDelivered(item.Slug, fmt.Sprintf("batched the held-turn notice #%d of %s", item.ID, agent),
		fmt.Sprintf("its last question was answered at %s and it has posted nothing since", wait.AnsweredAt.UTC().Format(time.RFC3339)),
		hubevents.DeliveryBatched)
	return true, nil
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
			if err := m.mailBatched(ctx, wait); err != nil {
				failures = append(failures, err)
				continue
			}
		}
		failures = append(failures, m.updateRecord(func(record *relayRecord) { delete(record.Waits, agent) }))
	}
	return errors.Join(failures...)
}

// mailBatched mails the orch the notice wait batched, as a run post of the wait's run.
func (m *Module) mailBatched(ctx context.Context, wait agentWait) error {
	held := wait.Held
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
		Slug:   wait.Run,
		Line:   held.Line,
		Sender: held.Sender,
		ID:     held.ID,
		Tags:   creelengine.PostTags{Run: wait.Run, Topic: held.Topic, Fallback: held.Orch},
	}
	return m.dispatch(ctx, item, orch)
}
