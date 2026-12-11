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
	"github.com/Knatte18/loomyard/internal/dobbyengine"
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
// It removes the forward files and answerer directories the module no longer needs.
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
		m.noteStep("prune the forwards and answerers", m.pruneFiles(now)),
	}
	if readErr == nil {
		failures = append(failures, m.noteStep("write the tick record", WriteTick(m.deps.Paths, now)))
	}
	return errors.Join(failures...)
}

// maxMessageAttempts is how many consecutive mailbox reads may fail before the module drops what fails on the last.
// A dobby's ticks come at most the longer of its notice probe interval and one minute apart.
// After a wake they may come a second apart.
// So the bound keeps the module's tick record fresh only while maxMessageAttempts times that gap stays under StaleAfter.
// The count is shared, so a message first read on the last read is dropped on its first failure.
const maxMessageAttempts = 3

// errSentUnrecorded marks a handling failure that came after the message already went out,
// so a drop of the message reports it as sent rather than lost.
var errSentUnrecorded = errors.New("the message went out, but recording that it did failed")

// readMailbox hands the module's unread mail, read at now, to handleMessage in id order.
// A message whose handling fails either is dropped and the read goes on, or ends the read, as dropFailedMessage decides.
// An ended read stays unread for the next tick.
// A message the record's Dropped list holds, dropped by an earlier read that was not acknowledged, is skipped.
// A read that gets past every message clears the record's count of failed reads before it is acknowledged.
// A read of an empty mailbox clears it too.
// Once the read is acknowledged its ids leave the record's Sent and Dropped lists.
func (m *Module) readMailbox(ctx context.Context, now time.Time) error {
	var handled []int64
	err := m.deps.Creel.ReadAll(func(messages []creelengine.Message) error {
		record, err := m.readRecord()
		if err != nil {
			return err
		}
		attempt := record.FailedReads + 1
		ordered := slices.Clone(messages)
		slices.SortFunc(ordered, func(a, b creelengine.Message) int { return int(a.ID - b.ID) })
		for _, message := range ordered {
			if !slices.Contains(record.Dropped, message.ID) {
				if err := m.handleMessage(ctx, now, message, record.Sent); err != nil {
					if err := m.dropFailedMessage(message, attempt, err); err != nil {
						return err
					}
				}
			}
			handled = append(handled, message.ID)
		}
		return m.clearFailedReads(record)
	})
	if err != nil {
		return fmt.Errorf("read the mailbox: %w", err)
	}
	if len(handled) == 0 {
		record, err := m.readRecord()
		if err != nil {
			return err
		}
		return m.clearFailedReads(record)
	}
	return m.updateRecord(func(record *relayRecord) {
		inRead := func(id int64) bool { return slices.Contains(handled, id) }
		record.Sent = slices.DeleteFunc(record.Sent, inRead)
		record.Dropped = slices.DeleteFunc(record.Dropped, inRead)
	})
}

// clearFailedReads clears the relay record's count of failed reads, and writes nothing when record already counts none.
func (m *Module) clearFailedReads(record relayRecord) error {
	if record.FailedReads == 0 {
		return nil
	}
	return m.updateRecord(func(record *relayRecord) { record.FailedReads = 0 })
}

// dropFailedMessage settles a message whose handling failed with handleErr on the attempt'th consecutive failed read.
// Before the last read maxMessageAttempts allows, it counts the failed read in the relay record and returns handleErr,
// so the read ends and stays unread for the next tick.
// On the last read it drops the message and returns nil, so the read goes on past it.
// A dropped orch reply ends the wait of the question its forward stands for.
// A drop lists the message in the relay record's Dropped list and records a hub event.
// A failure of the drop's own steps is returned, so the read ends and nothing is reported dropped.
func (m *Module) dropFailedMessage(message creelengine.Message, attempt int, handleErr error) error {
	if attempt < maxMessageAttempts {
		countErr := m.updateRecord(func(record *relayRecord) { record.FailedReads = attempt })
		return errors.Join(handleErr, countErr)
	}
	replyRun, err := m.settleDroppedReply(message)
	if err != nil {
		return errors.Join(handleErr, err)
	}
	if err := m.updateRecord(func(record *relayRecord) { record.Dropped = append(record.Dropped, message.ID) }); err != nil {
		return errors.Join(handleErr, err)
	}
	slug := message.Run
	if slug == "" {
		slug = replyRun
	}
	if slug == "" {
		slug = agentname.TaskSlug(message.From)
	}
	what := fmt.Sprintf("dropped %s's message #%d", message.From, message.ID)
	if errors.Is(handleErr, errSentUnrecorded) {
		what = fmt.Sprintf("sent on %s's message #%d but could not record it", message.From, message.ID)
	}
	logger.Warn("autonomyengine: a mailbox message failed to be handled, so it is dropped",
		"id", message.ID, "from", message.From, "attempt", attempt, "error", handleErr)
	m.record(slug, what, fmt.Sprintf("its handling failed on read %d: %v", attempt, handleErr))
	return nil
}

// settleDroppedReply ends the wait a dropped orch reply would otherwise leave standing for good.
// It returns the run of the reply's forward, empty for none.
// A reply to a forward the relay record holds settles the forward's held original unanswered and drops the entry.
// A settle that fails is logged and the entry is still dropped, so the drop never blocks the read.
// Creel refuses a settle only for an original no asker waits on, such as one already answered or with no fallback.
// Once the entry is gone, creel's fallback sweep may move an original that still stands open.
// Any other message is left alone.
func (m *Module) settleDroppedReply(message creelengine.Message) (string, error) {
	if message.ReplyTo == 0 {
		return "", nil
	}
	record, err := m.readRecord()
	if err != nil {
		return "", err
	}
	entry, forwarded := record.Forwards[message.ReplyTo]
	if !forwarded {
		return "", nil
	}
	standing, err := m.originalStateOf(entry.OriginalID)
	if err != nil {
		return "", err
	}
	if standing == originalHeld {
		if err := m.deps.Creel.SettleUnanswered(entry.OriginalID); err != nil {
			logger.Warn("autonomyengine: the question of a dropped orch reply could not be settled unanswered",
				"original", entry.OriginalID, "reply", message.ID, "error", err)
		} else {
			m.record(entry.Run, fmt.Sprintf("settled question #%d unanswered", entry.OriginalID),
				fmt.Sprintf("the orch's reply #%d to its forward was dropped", message.ID))
		}
	}
	return entry.Run, m.removeForward(message.ReplyTo)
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
// A failure of that record after the message went out wraps errSentUnrecorded.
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
			return fmt.Errorf("forward message #%d: %w", message.ID, dobbyengine.ErrNoOrchStrand)
		}
		orch = strand
	}
	answered := item.Kind == KindQuestion && m.offerAnswerer(now, item, orch)
	if !answered {
		if err := m.dispatch(ctx, item, orch); err != nil {
			return err
		}
	}
	if err := markSent(); err != nil {
		return fmt.Errorf("%w: %w", errSentUnrecorded, err)
	}
	return nil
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
