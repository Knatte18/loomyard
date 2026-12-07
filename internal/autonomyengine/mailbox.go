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
// It reads the mailbox, settles the forwards creel gave up on and marks what the module holds.
// It then releases the draft tasks the settlement table gives lym.
// It drops the held halts of runs gone from the dobby, and retries the holds and held lines still owed.
// It writes the tick record only once the mailbox read succeeded.
// Each step's failure is logged once per episode and the later steps still run.
// Tick returns the failures joined.
func (m *Module) Tick(ctx context.Context, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	readErr := m.noteStep("read the mailbox", m.readMailbox(ctx))
	failures := []error{
		readErr,
		m.noteStep("settle the forwards", m.settleForwards(ctx)),
		m.noteStep("mark the held mail", m.markHeld()),
		m.noteStep("release the draft tasks", m.releaseDrafts(ctx)),
		m.noteStep("prune the held halts", m.pruneHeld()),
		m.noteStep("retry the owed holds", m.retryHeld(ctx)),
	}
	if readErr == nil {
		failures = append(failures, m.noteStep("write the tick record", WriteTick(m.deps.Paths, now)))
	}
	return errors.Join(failures...)
}

// readMailbox hands the module's unread mail to handleMessage in id order.
// A message whose handling fails ends the handler, so the whole read stays unread for the next tick.
// Once the read is acknowledged its ids leave the record's Sent list.
func (m *Module) readMailbox(ctx context.Context) error {
	var handled []int64
	err := m.deps.Creel.ReadAll(func(messages []creelengine.Message) error {
		record, err := m.readRecord()
		if err != nil {
			return err
		}
		ordered := slices.Clone(messages)
		slices.SortFunc(ordered, func(a, b creelengine.Message) int { return int(a.ID - b.ID) })
		for _, message := range ordered {
			if err := m.handleMessage(ctx, message, record.Sent); err != nil {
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

// handleMessage takes one message of the mailbox.
// sent holds the ids of messages an earlier, unacknowledged read already sent on, which are not sent twice.
func (m *Module) handleMessage(ctx context.Context, message creelengine.Message, sent []int64) error {
	switch {
	case isCreelNotice(message.From):
		logger.Info("autonomyengine: creel sent a notice about the module's mail", "id", message.ID, "subject", message.Subject)
		return nil
	case message.ReplyTo != 0:
		return m.handleReply(ctx, message)
	case slices.Contains(sent, message.ID):
		return nil
	}
	return m.forwardPost(ctx, message)
}

// isCreelNotice reports whether from is creel's own program.
func isCreelNotice(from string) bool {
	_, name, err := agentname.ParseProgram(from)
	return err == nil && name == creelengine.ChaserProgram
}

// handleReply relays a reply to a forward in the relay record, and drops any other reply.
func (m *Module) handleReply(ctx context.Context, reply creelengine.Message) error {
	record, err := m.readRecord()
	if err != nil {
		return err
	}
	entry, forwarded := record.Forwards[reply.ReplyTo]
	if forwarded {
		return m.relay(ctx, reply, entry)
	}
	logger.Info("autonomyengine: a reply answers a forward the module no longer holds an entry of, so it is dropped",
		"id", reply.ID, "from", reply.From, "answers", reply.ReplyTo)
	m.record("", fmt.Sprintf("dropped %s's reply #%d", reply.From, reply.ID), "its forward has no entry in the relay record")
	return nil
}

// forwardPost dispatches a post or question that a run sent the module to the orch it names, or to the dobby's orch.
// It records the message in the relay record's Sent list once it went out.
func (m *Module) forwardPost(ctx context.Context, message creelengine.Message) error {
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

	orch := message.Fallback
	if orch == "" {
		strand, recorded := m.deps.Orch()
		if !recorded {
			return fmt.Errorf("forward message #%d: no orch strand is recorded", message.ID)
		}
		orch = strand
	}
	if err := m.dispatch(ctx, item, orch); err != nil {
		return err
	}
	return m.updateRecord(func(record *relayRecord) { record.Sent = append(record.Sent, message.ID) })
}

// markHeld marks every original the relay record holds and every message in its Sent list as tended.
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
	if len(ids) == 0 {
		return nil
	}
	slices.Sort(ids)
	if err := m.deps.Creel.MarkHeld(slices.Compact(ids)); err != nil {
		return fmt.Errorf("mark the held mail: %w", err)
	}
	return nil
}
