// mailbox.go holds the module's tick.
// The tick reads the module's creel mailbox and settles forwards creel gave up on.
// It then marks what it holds as tended and records that the tick's mailbox read succeeded.

package autonomyengine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/logger"
)

// Tick runs one tick of the module at now.
// It reads the mailbox, settles the forwards creel gave up on and the answerers in flight.
// It ends the agents' waits past their bound, mailing the orch each held-turn notice still batched.
// It marks what the module holds.
// It then offers the orch the releasable draft tasks whose release the settlement table gives the orch.
// The waiting drafts fall due together once none has changed for a quiet window.
// Once one has waited three windows, each that has stood a window is due.
// All those due at now go in one offer.
// It drops the held halts of runs gone from the dobby, and retries the holds and held lines still owed.
// It writes the tick record only once the mailbox read succeeded.
// Each step's failure is logged once per episode and the later steps still run.
// Tick returns the failures joined.
func (m *Module) Tick(ctx context.Context, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	readErr := m.noteStep("read the mailbox", m.readMailbox(ctx, now))
	failures := []error{
		readErr,
		m.noteStep("settle the forwards", m.settleForwards(ctx)),
		m.noteStep("settle the answerers", m.settleAnswerers(ctx, now)),
		m.noteStep("release the waits", m.releaseWaits(ctx, now)),
		m.noteStep("mark the held mail", m.markHeld()),
		m.noteStep("offer the draft tasks", m.offerDrafts(now)),
		m.noteStep("prune the held halts", m.pruneHeld()),
		m.noteStep("retry the owed holds", m.retryHeld(ctx)),
	}
	if readErr == nil {
		failures = append(failures, m.noteStep("write the tick record", WriteTick(m.deps.Paths, now)))
	}
	return errors.Join(failures...)
}

// readMailbox hands the module's unread mail, read at now, to handleMessage in id order.
// A message whose handling fails ends the handler, so the whole read stays unread for the next tick.
// Once the read is acknowledged its ids leave the record's Sent list.
func (m *Module) readMailbox(ctx context.Context, now time.Time) error {
	var handled []int64
	err := m.deps.Creel.ReadAll(func(messages []creelengine.Message) error {
		record, err := m.readRecord()
		if err != nil {
			return err
		}
		ordered := slices.Clone(messages)
		slices.SortFunc(ordered, func(a, b creelengine.Message) int { return int(a.ID - b.ID) })
		for _, message := range ordered {
			if err := m.handleMessage(ctx, now, message, record.Sent); err != nil {
				return err
			}
			handled = append(handled, message.ID)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("read the mailbox: %w", err)
	}
	if len(handled) == 0 {
		return nil
	}
	return m.updateRecord(func(record *relayRecord) {
		record.Sent = slices.DeleteFunc(record.Sent, func(id int64) bool { return slices.Contains(handled, id) })
	})
}

// handleMessage takes one message of the mailbox at now.
// sent holds the ids of messages an earlier, unacknowledged read already sent on, which are not sent twice.
func (m *Module) handleMessage(ctx context.Context, now time.Time, message creelengine.Message, sent []int64) error {
	switch {
	case isCreelNotice(message.From):
		logger.Info("autonomyengine: creel sent a notice about the module's mail", "id", message.ID, "subject", message.Subject)
		return nil
	case message.ReplyTo != 0:
		return m.handleReply(ctx, now, message)
	case slices.Contains(sent, message.ID):
		return nil
	}
	return m.forwardPost(ctx, now, message)
}

// isCreelNotice reports whether from is creel's own program.
func isCreelNotice(from string) bool {
	_, name, err := agentname.ParseProgram(from)
	return err == nil && name == creelengine.ChaserProgram
}

// handleReply relays a reply read at now to a forward in the relay record, and drops any other reply.
func (m *Module) handleReply(ctx context.Context, now time.Time, reply creelengine.Message) error {
	record, err := m.readRecord()
	if err != nil {
		return err
	}
	entry, forwarded := record.Forwards[reply.ReplyTo]
	if forwarded {
		return m.relay(ctx, now, reply, entry)
	}
	logger.Info("autonomyengine: a reply answers a forward the module no longer holds an entry of, so it is dropped",
		"id", reply.ID, "from", reply.From, "answers", reply.ReplyTo)
	m.record("", fmt.Sprintf("dropped %s's reply #%d", reply.From, reply.ID), "its forward has no entry in the relay record")
	return nil
}

// forwardPost dispatches a post or question that a run sent the module to the orch it names, or to the dobby's orch.
// A question goes to an answerer instead where the answerer-start row gives lym the start at the run's level read now.
// A post or question ends its sender's wait.
// A held-turn notice of an agent within its wait, or whose question an answerer works on, is batched instead.
// It is batched only where lym takes the item at the run's level.
// It records the message in the relay record's Sent list once it went out or was batched.
func (m *Module) forwardPost(ctx context.Context, now time.Time, message creelengine.Message) error {
	item := Item{
		Kind:   KindRunPost,
		Slug:   message.Run,
		Line:   message.Body,
		Sender: message.From,
		ID:     message.ID,
		Tags:   creelengine.PostTags{Topic: message.Topic, Run: message.Run, Fallback: message.Fallback},
	}
	if message.ExpectReply {
		item.Kind = KindQuestion
	}
	if item.Slug == "" {
		item.Slug = agentname.TaskSlug(message.From)
	}
	markSent := func() error {
		return m.updateRecord(func(record *relayRecord) { record.Sent = append(record.Sent, message.ID) })
	}

	if err := m.endWait(message.From); err != nil {
		return err
	}
	if item.Kind == KindRunPost {
		batched, err := m.batchHeldNotice(item, message.Fallback, now)
		if err != nil {
			return err
		}
		if batched {
			return markSent()
		}
	}

	orch := message.Fallback
	if orch == "" {
		strand, recorded := m.deps.Orch()
		if !recorded {
			return fmt.Errorf("forward message #%d: no orch strand is recorded", message.ID)
		}
		orch = strand
	}
	answered := item.Kind == KindQuestion && m.offerAnswerer(now, item, orch)
	if !answered {
		if err := m.dispatch(ctx, item, orch); err != nil {
			return err
		}
	}
	return markSent()
}

// markHeld marks as tended every original the relay record holds, forwarded or with an answerer.
// It marks every message in the record's Sent list too.
// So creel's fallback sweep leaves them with the module while it ticks.
func (m *Module) markHeld() error {
	record, err := m.readRecord()
	if err != nil {
		return err
	}
	ids := slices.Clone(record.Sent)
	for _, entry := range record.Forwards {
		ids = append(ids, entry.OriginalID)
	}
	for id := range record.Answerers {
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil
	}
	slices.Sort(ids)
	if err := m.deps.Creel.MarkHeld(slices.Compact(ids)); err != nil {
		return fmt.Errorf("mark the held mail: %w", err)
	}
	return nil
}
