// mailbox.go holds the relay's tick, which takes over an older build's relay files once,
// reads the relay's creel mailbox, settles forwards creel gave up on, marks what it holds as tended
// and records that the tick's mailbox read succeeded.

package relayengine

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

// Tick runs one tick of the relay at now.
// It takes over the relay files an older build's autonomy module left, once.
// It reads its mailbox, and the old module's mailbox while the takeover leaves something there to read.
// It settles the forwards given up on and the answerers in flight.
// It ends the agents' waits past their bound, mailing the orch each held-turn notice still batched.
// It marks what the relay holds.
// It sends the orch each escalated round the takeover left owed to it.
// It drops the held halts of runs gone from the dobby, and retries the holds and user notes still owed.
// It closes the user note of each operator step an agent asked for once the agent's run has moved on.
// It removes the forward files and answerer directories the relay no longer needs.
// It writes the tick record only once the read of its own mailbox succeeded.
// A failure in one part of this work is logged once per episode and does not stop the rest.
// Tick returns the failures joined.
func (m *Relay) Tick(ctx context.Context, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	takeOverErr := m.noteStep("take over the old module's relay files", m.takeOver())
	readErr := m.noteStep("read the mailbox", m.readMailbox(ctx, now, false))
	failures := []error{
		takeOverErr,
		readErr,
		m.noteStep("read the old module's mailbox", m.readTakenOverMailbox(ctx, now)),
		m.noteStep("settle the forwards", m.settleForwards(ctx)),
		m.noteStep("settle the answerers", m.settleAnswerers(ctx, now)),
		m.noteStep("release the waits", m.releaseWaits(ctx, now)),
		m.noteStep("mark the held mail", m.markHeld()),
		m.noteStep("send the escalated rounds", m.sendEscalatedRounds()),
		m.noteStep("prune the held halts", m.pruneHeld()),
		m.noteStep("retry the owed holds and notes", m.retryHeld(ctx)),
		m.noteStep("settle the notes of asked operator steps", m.settleSteps(ctx)),
		m.noteStep("prune the forwards and answerers", m.pruneFiles(now)),
	}
	if readErr == nil {
		failures = append(failures, m.noteStep("write the tick record", WriteTick(m.deps.Paths, now)))
	}
	return errors.Join(failures...)
}

// maxMessageAttempts is how many consecutive mailbox reads may fail before the relay drops what fails on the last.
// A dobby's ticks come at most the longer of its notice probe interval and one minute apart.
// After a wake they may come a second apart.
// So the bound keeps the relay's tick record fresh only while maxMessageAttempts times that gap stays under StaleAfter.
// The count is shared, so a message first read on the last read is dropped on its first failure.
const maxMessageAttempts = 3

// errSentUnrecorded marks a handling failure that came after the message already went out,
// so a drop of the message reports it as sent rather than lost.
var errSentUnrecorded = errors.New("the message went out, but recording that it did failed")

// readTakenOverMailbox reads the old autonomy module's mailbox at now, as readMailbox reads the relay's own.
// It reads it only while the takeover's first read has not succeeded or a taken-over entry stands.
// A relay with no client of the old module reads nothing.
// A read that succeeds while no taken-over entry stands ends the takeover's reads.
func (m *Relay) readTakenOverMailbox(ctx context.Context, now time.Time) error {
	if m.deps.TakenOverCreel == nil {
		return nil
	}
	record, err := m.readRecord()
	if err != nil {
		return err
	}
	if !record.ReadTakenOver && !record.holdsTakenOver() {
		return nil
	}
	if err := m.readMailbox(ctx, now, true); err != nil {
		return err
	}
	record, err = m.readRecord()
	if err != nil || !record.ReadTakenOver || record.holdsTakenOver() {
		return err
	}
	return m.updateRecord(func(record *relayRecord) { record.ReadTakenOver = false })
}

// readMailbox handles the unread mail read at now in id order.
// It reads the relay's own mailbox, or the old module's for takenOver.
// A message whose handling fails either is dropped and the read goes on, or ends the read.
// An ended read stays unread for the next tick.
// A message the record's dropped list holds, dropped by an earlier read that was not acknowledged, is skipped.
// A read that gets past every message clears the record's count of failed reads before it is acknowledged.
// A read that succeeds, of an empty mailbox too, leaves the count clear.
// The record's sent and dropped lists then lose the ids it handed out,
// and those of messages no longer unread in the mailbox.
// An unread message a read leaves out stays listed.
func (m *Relay) readMailbox(ctx context.Context, now time.Time, takenOver bool) error {
	var handed []int64
	err := m.holder(takenOver).ReadAll(func(messages []creelengine.Message) error {
		for _, message := range messages {
			handed = append(handed, message.ID)
		}
		record, err := m.readRecord()
		if err != nil {
			return err
		}
		sent, dropped, failedReads := record.mailboxLists(takenOver)
		attempt := *failedReads + 1
		ordered := slices.Clone(messages)
		slices.SortFunc(ordered, func(a, b creelengine.Message) int { return int(a.ID - b.ID) })
		for _, message := range ordered {
			if slices.Contains(*dropped, message.ID) {
				continue
			}
			if err := m.handleMessage(ctx, now, message, *sent, takenOver); err != nil {
				if err := m.dropFailedMessage(message, attempt, err, takenOver); err != nil {
					return err
				}
			}
		}
		return m.clearFailedReads(*failedReads, takenOver)
	})
	if err != nil {
		return fmt.Errorf("read the mailbox: %w", err)
	}
	return m.forgetGoneMessages(handed, takenOver)
}

// forgetGoneMessages settles the record after a successful read of the mailbox takenOver names.
// It clears that mailbox's count of failed reads.
// Its sent and dropped lists lose the ids in handed and those of messages no longer unread there.
// handed holds the ids of a read that was acknowledged.
// A message log that does not read leaves the record as it was.
func (m *Relay) forgetGoneMessages(handed []int64, takenOver bool) error {
	record, err := m.readRecord()
	if err != nil {
		return err
	}
	sent, dropped, failedReads := record.mailboxLists(takenOver)
	var gone []int64
	for _, id := range slices.Concat(*sent, *dropped) {
		if !slices.Contains(handed, id) {
			left, err := m.leftMailbox(id, takenOver)
			if err != nil {
				return err
			}
			if !left {
				continue
			}
		}
		gone = append(gone, id)
	}
	if len(gone) == 0 && *failedReads == 0 {
		return nil
	}
	return m.updateRecord(func(record *relayRecord) {
		isGone := func(id int64) bool { return slices.Contains(gone, id) }
		sent, dropped, failedReads := record.mailboxLists(takenOver)
		*sent = slices.DeleteFunc(*sent, isGone)
		*dropped = slices.DeleteFunc(*dropped, isGone)
		*failedReads = 0
	})
}

// leftMailbox reports whether the message id has left the unread mail of the mailbox takenOver names.
// The id is of a message that was held there.
// It has left when its log shows it read, returned undelivered or moved to a strand, or holds no entry of it.
// A read message whose log retention cut back to a snapshot counts as still there.
// A message with no log entry left has left.
func (m *Relay) leftMailbox(id int64, takenOver bool) (bool, error) {
	entries, err := m.holder(takenOver).Log(creelengine.LogFilter{ID: id})
	if err != nil {
		return false, fmt.Errorf("read the log of #%d: %w", id, err)
	}
	left := true
	for _, entry := range entries {
		// The filter also returns the reminders that list the id.
		if entry.ID != id {
			continue
		}
		switch {
		case entry.RecordsRead(), entry.Event == logEventUndelivered:
			return true, nil
		case entry.Event == logEventFellBack, entry.Event == logEventForwarded,
			entry.Event == logEventReturned, entry.Event == logEventCarried:
			// Each names the holder from here on, and only a program holds a program's mailbox.
			left = !agentname.IsProgram(entry.To)
		case entry.Event == logEventPosted:
			left = false
		}
	}
	return left, nil
}

// clearFailedReads clears the relay record's count of failed reads of the mailbox takenOver names.
// It writes nothing when failedReads, the count as read, is already zero.
func (m *Relay) clearFailedReads(failedReads int, takenOver bool) error {
	if failedReads == 0 {
		return nil
	}
	return m.updateRecord(func(record *relayRecord) {
		_, _, count := record.mailboxLists(takenOver)
		*count = 0
	})
}

// dropFailedMessage settles a message whose handling failed with handleErr on the attempt'th consecutive failed read.
// Before the last allowed read, it counts the failed read in the relay record and returns handleErr,
// so the read ends and stays unread for the next tick.
// On the last read it drops the message and returns nil, so the read goes on past it.
// A dropped orch reply ends the wait of the question its forward stands for.
// A drop lists the message in the relay record's dropped list and records a hub event.
// A failure of the drop's own steps is returned, so the read ends and nothing is reported dropped.
func (m *Relay) dropFailedMessage(message creelengine.Message, attempt int, handleErr error, takenOver bool) error {
	if attempt < maxMessageAttempts {
		countErr := m.updateRecord(func(record *relayRecord) {
			_, _, count := record.mailboxLists(takenOver)
			*count = attempt
		})
		return errors.Join(handleErr, countErr)
	}
	replyRun, err := m.settleDroppedReply(message)
	if err != nil {
		return errors.Join(handleErr, err)
	}
	if err := m.updateRecord(func(record *relayRecord) {
		_, dropped, _ := record.mailboxLists(takenOver)
		*dropped = append(*dropped, message.ID)
	}); err != nil {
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
	logger.Warn("relayengine: a mailbox message failed to be handled, so it is dropped",
		"id", message.ID, "from", message.From, "attempt", attempt, "error", handleErr)
	m.record(slug, what, fmt.Sprintf("its handling failed on read %d: %v", attempt, handleErr))
	return nil
}

// settleDroppedReply ends the wait a dropped orch reply would otherwise leave standing for good.
// It returns the run of the reply's forward, empty for none.
// A reply to a forward the relay record holds settles the forward's held original unanswered and drops the entry.
// A settle that fails is logged and the entry is still dropped, so the drop never blocks the read.
// Once the entry is gone, an original that still stands open may fall back.
// Any other message is left alone.
func (m *Relay) settleDroppedReply(message creelengine.Message) (string, error) {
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
		if err := m.holder(entry.TakenOver).SettleUnanswered(entry.OriginalID); err != nil {
			logger.Warn("relayengine: the question of a dropped orch reply could not be settled unanswered",
				"original", entry.OriginalID, "reply", message.ID, "error", err)
		} else {
			m.record(entry.Run, fmt.Sprintf("settled question #%d unanswered", entry.OriginalID),
				fmt.Sprintf("the orch's reply #%d to its forward was dropped", message.ID))
		}
	}
	return entry.Run, m.removeForward(message.ReplyTo)
}

// handleMessage takes one message of the relay's mailbox, or of the old module's for takenOver, at now.
// sent holds the ids of messages an earlier, unacknowledged read already sent on, which are not sent twice.
// Of the old module's mail the relay takes only replies and the posts of a run, and logs and drops the rest.
func (m *Relay) handleMessage(ctx context.Context, now time.Time, message creelengine.Message, sent []int64, takenOver bool) error {
	switch {
	case isCreelNotice(message.From):
		logger.Info("relayengine: creel sent a notice about the relay's mail", "id", message.ID, "subject", message.Subject)
		return nil
	case message.ReplyTo != 0:
		return m.handleReply(ctx, now, message)
	case slices.Contains(sent, message.ID):
		return nil
	case takenOver && message.Run == "" && agentname.TaskSlug(message.From) == "":
		logger.Info("relayengine: the old module's mailbox holds a message that is no run's post, so it is dropped",
			"id", message.ID, "from", message.From)
		m.record("", fmt.Sprintf("dropped %s's message #%d to the old module", message.From, message.ID),
			"the relay takes only replies and run posts from the old module's mailbox")
		return nil
	}
	return m.forwardPost(ctx, now, message, takenOver)
}

// isCreelNotice reports whether from is creel's own program.
func isCreelNotice(from string) bool {
	_, name, err := agentname.ParseProgram(from)
	return err == nil && name == creelengine.ChaserProgram
}

// handleReply relays a reply read at now to a forward in the relay record, and drops any other reply.
func (m *Relay) handleReply(ctx context.Context, now time.Time, reply creelengine.Message) error {
	record, err := m.readRecord()
	if err != nil {
		return err
	}
	entry, forwarded := record.Forwards[reply.ReplyTo]
	if forwarded {
		return m.relay(ctx, now, reply, entry)
	}
	logger.Info("relayengine: a reply answers a forward the relay no longer holds an entry of, so it is dropped",
		"id", reply.ID, "from", reply.From, "answers", reply.ReplyTo)
	m.record("", fmt.Sprintf("dropped %s's reply #%d", reply.From, reply.ID), "its forward has no entry in the relay record")
	return nil
}

// forwardPost dispatches a post or question that a run sent the relay to the orch it names, or to the dobby's orch.
// takenOver marks a message read from the old module's mailbox, whose question the relay answers under that name.
// A question goes to an answerer instead, unless none starts.
// A post or question ends its sender's wait.
// A held-turn notice of an agent within its wait, or whose question an answerer works on or hands on, is batched instead.
// It records the message in the relay record's sent list once it went out or was batched.
// A failure of that record after the message went out returns an error that marks the message as sent.
func (m *Relay) forwardPost(ctx context.Context, now time.Time, message creelengine.Message, takenOver bool) error {
	item := Item{
		Kind:      KindRunPost,
		Slug:      message.Run,
		Line:      message.Body,
		Sender:    message.From,
		ID:        message.ID,
		Tags:      creelengine.PostTags{Topic: message.Topic, Run: message.Run, Fallback: message.Fallback},
		takenOver: takenOver,
	}
	if message.ExpectReply {
		item.Kind = KindQuestion
	}
	if item.Slug == "" {
		item.Slug = agentname.TaskSlug(message.From)
	}
	markSent := func() error {
		return m.updateRecord(func(record *relayRecord) {
			sent, _, _ := record.mailboxLists(takenOver)
			*sent = append(*sent, message.ID)
		})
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
// It marks every message in the record's sent lists too.
// Each is marked by the program that holds it, the relay or the old module.
// So they do not fall back while the relay ticks.
func (m *Relay) markHeld() error {
	record, err := m.readRecord()
	if err != nil {
		return err
	}
	own, takenOver := slices.Clone(record.Sent), slices.Clone(record.TakenOverSent)
	for _, entry := range record.Forwards {
		if entry.TakenOver {
			takenOver = append(takenOver, entry.OriginalID)
		} else {
			own = append(own, entry.OriginalID)
		}
	}
	for id, entry := range record.Answerers {
		if entry.TakenOver {
			takenOver = append(takenOver, id)
		} else {
			own = append(own, id)
		}
	}
	var failures []error
	for _, mark := range []struct {
		ids       []int64
		takenOver bool
	}{{own, false}, {takenOver, true}} {
		if len(mark.ids) == 0 {
			continue
		}
		slices.Sort(mark.ids)
		if err := m.holder(mark.takenOver).MarkHeld(slices.Compact(mark.ids)); err != nil {
			failures = append(failures, fmt.Errorf("mark the held mail: %w", err))
		}
	}
	return errors.Join(failures...)
}
