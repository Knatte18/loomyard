// relay.go holds the relay record and its two uses:
// relaying the orch's answer to a forwarded question back to its asker, and settling the forwards creel gave up on.

package relayengine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/forwardfile"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// The journal events of a message's log the relay reads to tell where a message stands.
const (
	logEventUnanswered  = "unanswered"
	logEventFellBack    = "fell-back"
	logEventPosted      = "posted"
	logEventCarried     = "carried"
	logEventForwarded   = "forwarded"
	logEventReturned    = "returned"
	logEventUndelivered = "undelivered"
)

const (
	replyStencilName = "autonomy-reply"
	authorMarker     = "author"
)

// relayEntry is what the relay keeps of one forwarded question.
type relayEntry struct {
	// OriginalID is the id of the question the relay holds.
	OriginalID int64 `json:"original_id"`
	// Asker is the strand that asked the original.
	Asker string `json:"asker"`
	// StrandGUID is the identity of that strand, empty when it was unknown at the forward.
	StrandGUID string `json:"strand_guid,omitempty"`
	// SenderEnded reports that the asker had already ended at the forward.
	SenderEnded bool `json:"sender_ended,omitempty"`
	// Run is the slug of the run the original concerns, empty for none.
	Run string `json:"run,omitempty"`
	// Kind is the kind of the original item.
	Kind string `json:"kind"`
	// Path is the forward file that asked the question, removed with the entry; empty in an entry that names none.
	Path string `json:"path,omitempty"`
	// Moved reports that the orch was told creel moved the original to it.
	// The entry then stays only so that a reply to the forward gets the right step.
	Moved bool `json:"moved,omitempty"`
}

// targetAt returns whom a reply to the question's forward was meant for, with the original standing at standing.
func (e relayEntry) targetAt(standing originalState) replyTarget {
	target := replyTarget{Run: e.Run, Strand: e.Asker, GUID: e.StrandGUID, Ended: e.SenderEnded}
	if standing == originalMoved {
		target.OpenQuestion = e.OriginalID
	}
	return target
}

// relayRecord is the relay's tolerant record under its directory.
type relayRecord struct {
	// Forwards maps the id of each question forwarded to the orch to the original it stands for.
	Forwards map[int64]relayEntry `json:"forwards,omitempty"`
	// Posts maps the id of each strand's post forwarded to the orch to the post it stands for.
	// An entry outlives a reply, so each of the orch's replies reaches the sender.
	Posts map[int64]forwardedPost `json:"posts,omitempty"`
	// Sent lists the ids of mailbox messages the relay sent on or settled whose read is not yet acknowledged.
	Sent []int64 `json:"sent,omitempty"`
	// Owed lists the notices of undelivered replies that are still to be sent.
	Owed []owedNotice `json:"owed_notices,omitempty"`
	// Dropped lists the ids of mailbox messages the relay dropped whose read is not yet acknowledged,
	// so a later read of them skips them.
	Dropped []int64 `json:"dropped,omitempty"`
	// FailedReads counts the consecutive mailbox reads that failed,
	// so every message failing on the read that reaches the bound is dropped.
	FailedReads int `json:"failed_reads,omitempty"`
	// Held maps each run's slug and halt key the relay took up to what it holds of it, so one halt is taken up once.
	Held map[string]heldHalt `json:"held,omitempty"`
	// Answerers maps the id of each question an answerer works on to what the relay keeps of it.
	Answerers map[int64]answererEntry `json:"answerers,omitempty"`
	// Waits maps each run agent the relay relayed an answer to, and that has posted nothing since, to its wait.
	Waits map[string]agentWait `json:"waits,omitempty"`
	// Steps maps the slug of each user note filed for a step an agent's question asks of the operator to that step.
	Steps map[string]askedStep `json:"steps,omitempty"`
}

// originalState is where a forwarded question's original stands in creel.
type originalState int

const (
	// originalHeld is an original the relay still holds open.
	originalHeld originalState = iota
	// originalSettled is an original creel or the relay settled unanswered.
	originalSettled
	// originalMoved is an original creel moved to the orch.
	originalMoved
	// originalGone is an original no log line is left of, since retention removed it.
	originalGone
)

// readRecord reads the relay record, empty when none is written.
func (m *Relay) readRecord() (relayRecord, error) {
	record, _, err := state.ReadJSON[relayRecord](m.deps.Paths.RelayPath, m.deps.Paths.RelayLockPath)
	if err != nil {
		return relayRecord{}, fmt.Errorf("read the relay record: %w", err)
	}
	return record, nil
}

// updateRecord applies mutate to the relay record under its lock.
func (m *Relay) updateRecord(mutate func(*relayRecord)) error {
	err := state.UpdateJSON(m.deps.Paths.RelayPath, m.deps.Paths.RelayLockPath, func(current relayRecord, _ bool) (relayRecord, error) {
		mutate(&current)
		return current, nil
	})
	if err != nil {
		return fmt.Errorf("update the relay record: %w", err)
	}
	return nil
}

// addForward records that forwardID stands for entry's original.
// The same write drops an answerer's entry of that original, so a forwarded question has no answerer left to settle.
func (m *Relay) addForward(forwardID int64, entry relayEntry) error {
	return m.updateRecord(func(record *relayRecord) {
		if record.Forwards == nil {
			record.Forwards = map[int64]relayEntry{}
		}
		record.Forwards[forwardID] = entry
		delete(record.Answerers, entry.OriginalID)
	})
}

// removeForward drops the entry of forwardID and removes the forward file the entry names.
// A question whose entry is gone takes no answer through that file.
func (m *Relay) removeForward(forwardID int64) error {
	var path string
	err := m.updateRecord(func(record *relayRecord) {
		path = record.Forwards[forwardID].Path
		delete(record.Forwards, forwardID)
	})
	if err != nil {
		return err
	}
	removeForwardFile(path)
	return nil
}

// settleReply drops the entry of the forward reply answers and lists reply in the sent list, in one write.
// The forward file the entry names goes with it.
// Its error marks the reply as sent.
func (m *Relay) settleReply(reply creelengine.Message) error {
	var path string
	err := m.updateRecord(func(record *relayRecord) {
		path = record.Forwards[reply.ReplyTo].Path
		delete(record.Forwards, reply.ReplyTo)
		record.Sent = append(record.Sent, reply.ID)
	})
	if err != nil {
		return fmt.Errorf("%w: %w", errSentUnrecorded, err)
	}
	removeForwardFile(path)
	return nil
}

// forwardsOriginal reports whether a forward or an answerer of the relay record stands for the question originalID.
func (m *Relay) forwardsOriginal(originalID int64) (bool, error) {
	record, err := m.readRecord()
	if err != nil {
		return false, err
	}
	if _, answering := record.Answerers[originalID]; answering {
		return true, nil
	}
	for _, entry := range record.Forwards {
		if entry.OriginalID == originalID && !entry.Moved {
			return true, nil
		}
	}
	return false, nil
}

// originalStateOf returns where the original id stands.
func (m *Relay) originalStateOf(id int64) (originalState, error) {
	entries, err := m.deps.Creel.Log(creelengine.LogFilter{ID: id})
	if err != nil {
		return originalGone, fmt.Errorf("read the log of #%d: %w", id, err)
	}
	if len(entries) == 0 {
		return originalGone, nil
	}
	for _, entry := range entries {
		switch entry.Event {
		case logEventUnanswered:
			return originalSettled, nil
		case logEventFellBack:
			return originalMoved, nil
		}
	}
	return originalHeld, nil
}

// relay answers entry's original with the orch's reply at now, removes the entry and lists the reply as sent.
// A settled, moved or removed original takes no answer, so the reply is dropped.
// A reply creel refuses is dropped as well, since a refusal repeats on every retry and would block the mailbox.
// The orch is told of each drop.
// A relayed answer starts the asker's wait.
func (m *Relay) relay(ctx context.Context, now time.Time, reply creelengine.Message, entry relayEntry) error {
	standing, err := m.originalStateOf(entry.OriginalID)
	if err != nil {
		return err
	}
	switch standing {
	case originalMoved:
		return m.dropAnswer(ctx, reply, entry, standing, fmt.Sprintf("creel moved question #%d to you", entry.OriginalID))
	case originalSettled, originalGone:
		return m.dropAnswer(ctx, reply, entry, standing, fmt.Sprintf("question #%d is settled or gone", entry.OriginalID))
	}
	text, err := m.answerText(reply)
	if err != nil {
		return err
	}
	if _, err := m.deps.Creel.Reply(entry.OriginalID, text); err != nil {
		if !creelengine.IsDaemonRefusal(err) {
			return fmt.Errorf("reply to #%d for %s: %w", entry.OriginalID, entry.Asker, err)
		}
		return m.dropAnswer(ctx, reply, entry, standing, fmt.Sprintf("creel refused the relay: %v", err))
	}
	m.record(entry.Run, fmt.Sprintf("relayed %s's answer to question #%d to %s", reply.From, entry.OriginalID, entry.Asker),
		"the orch answered the forward of the question")
	m.startWait(entry.Asker, entry.Run, now)
	return m.settleReply(reply)
}

// dropAnswer drops the orch's reply to the forward of entry's question for the reason why.
// It removes the entry and lists the reply as sent.
// standing is where the question's original stands.
// The orch is told first, so a failure to tell it leaves the entry for the retry.
func (m *Relay) dropAnswer(ctx context.Context, reply creelengine.Message, entry relayEntry, standing originalState, why string) error {
	if err := m.tellUndelivered(ctx, reply, entry.targetAt(standing), why); err != nil {
		return err
	}
	m.record(entry.Run, fmt.Sprintf("dropped the orch's reply to the forward of question #%d", entry.OriginalID), why)
	return m.settleReply(reply)
}

// answerText returns the text a relayed reply carries: the instruction naming its author, and the reply quoted as data.
func (m *Relay) answerText(reply creelengine.Message) (string, error) {
	instruction, err := m.replyInstruction(reply.From)
	if err != nil {
		return "", err
	}
	return instruction + "\n\n" + forwardfile.Quote(reply.From, reply.Body), nil
}

// replyInstruction renders the instruction a relayed answer opens with, naming author as the answer's writer.
func (m *Relay) replyInstruction(author string) (string, error) {
	frame, err := stencilstore.Read(m.deps.StencilsDir, replyStencilName)
	if err != nil {
		return "", fmt.Errorf("read the reply instruction: %w", err)
	}
	rendered, err := stencil.Fill(frame, map[string]string{authorMarker: author})
	if err != nil {
		return "", fmt.Errorf("fill the reply instruction: %w", err)
	}
	return strings.TrimSpace(string(rendered)), nil
}

// settleForwards ends the entries of the relay record whose question will take no answer.
// An original settled or removed, or whose run left this dobby, drops its entry.
// An original moved to the orch mails it one information line, and keeps its entry until its run leaves this dobby.
// A forward creel settled unanswered settles its original unanswered and mails the orch one information line.
func (m *Relay) settleForwards(ctx context.Context) error {
	record, err := m.readRecord()
	if err != nil {
		return err
	}
	forwardIDs := make([]int64, 0, len(record.Forwards))
	for forwardID := range record.Forwards {
		forwardIDs = append(forwardIDs, forwardID)
	}
	if len(forwardIDs) == 0 {
		return nil
	}
	sort.Slice(forwardIDs, func(i, j int) bool { return forwardIDs[i] < forwardIDs[j] })

	var runs []string
	runsKnown := false
	if m.deps.Runs != nil {
		runs, runsKnown = m.deps.Runs()
	}
	var failures []error
	for _, forwardID := range forwardIDs {
		if err := m.settleForward(ctx, forwardID, record.Forwards[forwardID], runs, runsKnown); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// settleForward ends the entry of one forward when its question will take no answer, and leaves it otherwise.
// runs is the listing of the runs under this dobby, and runsKnown says whether it is known.
// An unknown listing settles no entry.
func (m *Relay) settleForward(ctx context.Context, forwardID int64, entry relayEntry, runs []string, runsKnown bool) error {
	standing, err := m.originalStateOf(entry.OriginalID)
	if err != nil {
		return err
	}
	switch standing {
	case originalSettled, originalGone:
		logger.Info("relayengine: a forwarded question is settled, so its entry is dropped", "original", entry.OriginalID)
		m.record(entry.Run, fmt.Sprintf("dropped the forward of question #%d", entry.OriginalID), "its original is settled")
		return m.removeForward(forwardID)
	case originalMoved:
		return m.settleMoved(ctx, forwardID, entry, runs, runsKnown)
	}

	if entry.Run != "" && runsKnown && !slices.Contains(runs, entry.Run) {
		return m.settleOriginal(ctx, forwardID, entry, "its run is no longer under this dobby", "")
	}
	forwardLog, err := m.deps.Creel.Log(creelengine.LogFilter{ID: forwardID})
	if err != nil {
		return fmt.Errorf("read the log of forward #%d: %w", forwardID, err)
	}
	for _, line := range forwardLog {
		if line.Event == logEventUnanswered {
			return m.settleOriginal(ctx, forwardID, entry, "the orch left its forward unanswered", fmt.Sprintf(
				"question #%d from %s was left unanswered by the orch and is settled unanswered", entry.OriginalID, entry.Asker))
		}
	}
	return nil
}

// settleMoved tells the orch once that the original of entry now stands with it.
// The entry of a run that left this dobby is dropped.
func (m *Relay) settleMoved(ctx context.Context, forwardID int64, entry relayEntry, runs []string, runsKnown bool) error {
	if entry.Run != "" && runsKnown && !slices.Contains(runs, entry.Run) {
		return m.removeForward(forwardID)
	}
	if entry.Moved {
		return nil
	}
	entry.Moved = true
	if err := m.updateRecord(func(record *relayRecord) { record.Forwards[forwardID] = entry }); err != nil {
		return err
	}
	m.record(entry.Run, fmt.Sprintf("closed the forward of question #%d", entry.OriginalID), "creel moved its original to the orch")
	return m.mailInformation(ctx, entry, fmt.Sprintf(
		"question #%d from %s now stands with you, and the forward that asked it needs no answer of its own", entry.OriginalID, entry.Asker))
}

// settleOriginal settles the held original of entry unanswered and drops the entry.
// A non-empty information is then mailed to the orch.
func (m *Relay) settleOriginal(ctx context.Context, forwardID int64, entry relayEntry, why, information string) error {
	if err := m.deps.Creel.SettleUnanswered(entry.OriginalID); err != nil {
		return fmt.Errorf("settle question #%d unanswered: %w", entry.OriginalID, err)
	}
	if err := m.removeForward(forwardID); err != nil {
		return err
	}
	m.record(entry.Run, fmt.Sprintf("settled question #%d unanswered", entry.OriginalID), why)
	if information == "" {
		return nil
	}
	return m.mailInformation(ctx, entry, information)
}

// mailInformation mails the orch one information line about entry's question.
func (m *Relay) mailInformation(ctx context.Context, entry relayEntry, line string) error {
	orch, recorded := m.deps.Orch()
	if !recorded {
		return fmt.Errorf("mail the information about question #%d: no orch strand is recorded", entry.OriginalID)
	}
	return m.dispatch(ctx, Item{Kind: KindNotice, Slug: entry.Run, Line: line, Sender: m.deps.Sender}, orch)
}
