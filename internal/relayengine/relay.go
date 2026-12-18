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
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// The journal events of a message's log the relay reads to tell where an original stands.
const (
	logEventUnanswered = "unanswered"
	logEventFellBack   = "fell-back"
)

const (
	replyStencilName = "autonomy-reply"
	authorMarker     = "author"
)

// relayEntry is what the relay keeps of one forwarded question.
type relayEntry struct {
	// OriginalID is the id of the question the relay holds.
	OriginalID int64 `json:"original_id"`
	// TakenOver reports an original held under the old autonomy module's name, which the relay answers under that name.
	TakenOver bool `json:"taken_over,omitempty"`
	// Asker is the strand that asked the original.
	Asker string `json:"asker"`
	// Run is the slug of the run the original concerns, empty for none.
	Run string `json:"run,omitempty"`
	// Kind is the kind of the original item.
	Kind string `json:"kind"`
	// Path is the forward file that asked the question, removed with the entry; empty in an entry that names none.
	Path string `json:"path,omitempty"`
}

// relayRecord is the relay's tolerant record under its directory.
type relayRecord struct {
	// Forwards maps the id of each question forwarded to the orch to the original it stands for.
	Forwards map[int64]relayEntry `json:"forwards,omitempty"`
	// Sent lists the ids of mailbox messages the relay sent on whose read is not yet acknowledged.
	Sent []int64 `json:"sent,omitempty"`
	// Dropped lists the ids of mailbox messages the relay dropped whose read is not yet acknowledged,
	// so a later read of them skips them.
	Dropped []int64 `json:"dropped,omitempty"`
	// FailedReads counts the consecutive mailbox reads that failed,
	// so every message failing on the read that reaches the bound is dropped.
	FailedReads int `json:"failed_reads,omitempty"`
	// TakenOverSent, TakenOverDropped and TakenOverFailedReads keep the same of the old autonomy module's mailbox.
	TakenOverSent        []int64 `json:"taken_over_sent,omitempty"`
	TakenOverDropped     []int64 `json:"taken_over_dropped,omitempty"`
	TakenOverFailedReads int     `json:"taken_over_failed_reads,omitempty"`
	// TookOver reports that a takeover has run, so a worktree with no old relay record has its mailbox read only once.
	TookOver bool `json:"took_over,omitempty"`
	// ReadTakenOver reports a takeover whose read of the old module's mailbox has not yet succeeded.
	ReadTakenOver bool `json:"read_taken_over,omitempty"`
	// Held maps each run's slug and halt key the relay took up to what it holds of it, so one halt is taken up once.
	Held map[string]heldHalt `json:"held,omitempty"`
	// Answerers maps the id of each question an answerer works on to what the relay keeps of it.
	Answerers map[int64]answererEntry `json:"answerers,omitempty"`
	// Waits maps each run agent the relay relayed an answer to, and that has posted nothing since, to its wait.
	Waits map[string]agentWait `json:"waits,omitempty"`
	// Steps maps the slug of each user note filed for a step an agent's question asks of the operator to that step.
	Steps map[string]askedStep `json:"steps,omitempty"`
}

// mailboxLists returns pointers to the lists of the relay's own mailbox, or of the old module's for takenOver.
// A mutation changes them in place.
func (r *relayRecord) mailboxLists(takenOver bool) (sent, dropped *[]int64, failedReads *int) {
	if takenOver {
		return &r.TakenOverSent, &r.TakenOverDropped, &r.TakenOverFailedReads
	}
	return &r.Sent, &r.Dropped, &r.FailedReads
}

// holdsTakenOver reports whether a forward, an answerer or a sent message of the old module's mailbox stands.
// While one does, the relay reads that mailbox each tick.
func (r relayRecord) holdsTakenOver() bool {
	if len(r.TakenOverSent) > 0 {
		return true
	}
	for _, entry := range r.Forwards {
		if entry.TakenOver {
			return true
		}
	}
	for _, entry := range r.Answerers {
		if entry.TakenOver {
			return true
		}
	}
	return false
}

// holder returns the creel client an original is held by: the old module's for one taken over, the relay's otherwise.
// A relay with no client of the old module's answers its own.
func (m *Relay) holder(takenOver bool) Creel {
	if takenOver && m.deps.TakenOverCreel != nil {
		return m.deps.TakenOverCreel
	}
	return m.deps.Creel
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
		if entry.OriginalID == originalID {
			return true, nil
		}
	}
	return false, nil
}

// originalStateOf reads where the original id stands from its log lines.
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

// relay answers entry's original with the orch's reply, signed as the original's holder, at now, and removes the entry.
// It first reads the original's log: a settled, moved or removed original takes no answer, so the reply is dropped.
// A reply creel refuses is dropped as well, since a refusal repeats on every retry and would block the mailbox.
// Any other failure is returned and leaves the reply unread for the next tick.
// A relayed answer starts the asker's wait.
func (m *Relay) relay(_ context.Context, now time.Time, reply creelengine.Message, entry relayEntry) error {
	standing, err := m.originalStateOf(entry.OriginalID)
	if err != nil {
		return err
	}
	if standing != originalHeld {
		logger.Info("relayengine: a reply answers an original the relay no longer holds, so it is dropped",
			"original", entry.OriginalID, "forward", reply.ReplyTo)
		m.record(entry.Run, fmt.Sprintf("dropped the orch's reply to the forward of question #%d", entry.OriginalID),
			"the original is settled, moved to the orch or gone")
		return m.removeForward(reply.ReplyTo)
	}
	instruction, err := m.replyInstruction(reply.From)
	if err != nil {
		return err
	}
	text := instruction + "\n\n" + quote(reply.From, reply.Body)
	if _, err := m.holder(entry.TakenOver).Reply(entry.OriginalID, text); err != nil {
		if !creelengine.IsDaemonRefusal(err) {
			return fmt.Errorf("reply to #%d for %s: %w", entry.OriginalID, entry.Asker, err)
		}
		logger.Warn("relayengine: creel refused the relay of the orch's reply, so it is dropped",
			"original", entry.OriginalID, "forward", reply.ReplyTo, "error", err)
		m.record(entry.Run, fmt.Sprintf("dropped the orch's reply to the forward of question #%d", entry.OriginalID),
			fmt.Sprintf("creel refused the relay: %v", err))
		return m.removeForward(reply.ReplyTo)
	}
	m.record(entry.Run, fmt.Sprintf("relayed %s's answer to question #%d to %s", reply.From, entry.OriginalID, entry.Asker),
		"the orch answered the forward of the question")
	m.startWait(entry.Asker, entry.Run, now)
	return m.removeForward(reply.ReplyTo)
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
// An original settled, removed or moved to the orch, or whose run left this dobby, drops its entry.
// A forward creel settled unanswered settles its original unanswered and mails the orch one information line.
// Each entry's failure is joined into the error and leaves the entry for the next tick.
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
		if err := m.removeForward(forwardID); err != nil {
			return err
		}
		m.record(entry.Run, fmt.Sprintf("dropped the forward of question #%d", entry.OriginalID), "creel moved its original to the orch")
		return m.mailInformation(ctx, entry, fmt.Sprintf(
			"question #%d from %s now stands with you, and the forward that asked it needs no answer of its own", entry.OriginalID, entry.Asker))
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

// settleOriginal settles the held original of entry unanswered and drops the entry.
// A non-empty information is then mailed to the orch.
func (m *Relay) settleOriginal(ctx context.Context, forwardID int64, entry relayEntry, why, information string) error {
	if err := m.holder(entry.TakenOver).SettleUnanswered(entry.OriginalID); err != nil {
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

// mailInformation mails the orch one information line about entry's question through dispatch.
func (m *Relay) mailInformation(ctx context.Context, entry relayEntry, line string) error {
	orch, recorded := m.deps.Orch()
	if !recorded {
		return fmt.Errorf("mail the information about question #%d: no orch strand is recorded", entry.OriginalID)
	}
	return m.dispatch(ctx, Item{Kind: KindNotice, Slug: entry.Run, Line: line, Sender: m.deps.Sender}, orch)
}
