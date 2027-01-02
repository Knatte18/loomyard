// undelivered.go tells the sender of mail to another hub that the mail is stored there and waits undelivered.
// The receiving half reads why a message waits and reports one that has waited past the limit.
// The sending half shows the reason to the post or posts the sender one notice.

package creelengine

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

// VerbOverdue tells a sending hub that a message its strand sent has waited undelivered past the limit.
// Like the other verbs between hubs, it resolves no sender: the sending hub's own journal settles what it concerns.
const VerbOverdue = "overdue"

const (
	// overdueAfter is how long mail from another hub waits unread before its sending hub is told.
	overdueAfter = 10 * time.Minute
	// deliveryWait bounds how long a post that awaits its delivery is held for the receiving hub's answer.
	deliveryWait = 5 * time.Second
)

// eventOverdueTold records that the sending hub took word that the inbound message in ID waits past the limit.
const eventOverdueTold = "overdue-told"

// WaitReason names why a stored message is not yet delivered to its receiver.
// A Stall is a WaitReason too, and the empty WaitReason means nothing known keeps the message back.
type WaitReason string

const (
	// WaitNotLive means the receiver has no live pane.
	WaitNotLive WaitReason = "not-live"
	// WaitUnread means the receiver is live, no stall is known, and it has not taken the message.
	WaitUnread WaitReason = "unread"
	// WaitUnknown stands for a reason this build cannot name: none could be read, or another build named it.
	WaitUnknown WaitReason = "unknown"
)

// parseWaitReason returns the reason another hub's daemon named.
// Text that names no known reason becomes WaitUnknown, so none of it reaches an agent.
func parseWaitReason(text string) WaitReason {
	switch reason := WaitReason(text); reason {
	case "", WaitNotLive, WaitUnread, WaitReason(StallTooShort), WaitReason(StallDraft), WaitReason(StallNoInputBox):
		return reason
	default:
		return WaitUnknown
	}
}

// explain renders the reason for the sender of the message.
func (r WaitReason) explain() string {
	switch r {
	case WaitNotLive:
		return "it is not live, and the message waits until it runs again"
	case WaitUnread:
		return "it is live and has not taken the message yet"
	case WaitUnknown:
		return "why is not known here"
	default:
		return Stall(r).Reason()
	}
}

// waitingText says that the stored message id to the receiver to waits undelivered, and why.
// state says how long it has waited.
func waitingText(id int64, to, state string, reason WaitReason) string {
	return fmt.Sprintf("Message #%d to %s %s: %s; it is stored on that hub and still delivered later, so do not post it again; lym creel log --id %d shows its path",
		id, to, state, reason.explain(), id)
}

// unreadHolder returns who holds message id, and whether the message is still unread.
func (s *Store) unreadHolder(id int64) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	msg := s.state.messages[id]
	if msg == nil || msg.Status != StatusUnread {
		return "", false
	}
	return msg.Holder, true
}

// waitReason returns what keeps message id from its holder now, and whether the message is still unread.
// The reason is empty when nothing known keeps it back.
// An error means the holder's state could not be read, and comes with an empty reason.
// A stall keeps back a strand with hook delivery only while nothing else is handing it the mail.
// A running turn, an idle waiter and a recent unanswered ring for the message each do so, whatever its input box holds.
func (s *Store) waitReason(id int64) (reason WaitReason, unread bool, err error) {
	holder, unread := s.unreadHolder(id)
	if !unread {
		return "", false, nil
	}
	strands, err := s.delivery.Strands()
	if err != nil {
		return "", true, err
	}
	strand, listed := findStrand(strands, holder)
	if !listed || !strand.Live {
		return WaitNotLive, true, nil
	}
	// Held so that a line creel is typing is never read as a draft.
	lock := s.paneLock(holder)
	lock.Lock()
	idleness, err := s.delivery.Idle(strand)
	lock.Unlock()
	if _, unread = s.unreadHolder(id); !unread {
		return "", false, nil
	}
	if err != nil {
		return "", true, err
	}
	if strand.CreelHooks {
		_, mark, waiting := s.hookWakeState(holder)
		ringing := !mark.answered && slices.Contains(mark.ids, id) && s.clock.Now().Sub(mark.at) < ringAnswerWindow
		if waiting || ringing || !idleness.NoTurn {
			return "", true, nil
		}
	}
	return WaitReason(idleness.Stall), true, nil
}

// tellWaitingLocked tells the sender of a message its hub just delivered why the message waits there.
// A post that awaits the delivery is answered, with an empty warning when reason is empty,
// and a post that waits for the reply hears the warning as progress.
// With neither, the sender gets a notice.
// A failed notice is only logged, and the delivery stands.
func (s *Store) tellWaitingLocked(sent *outboundEntry, reason WaitReason, listing strandListing) {
	warning := ""
	if reason != "" {
		warning = waitingText(sent.ID, sent.To, "waits undelivered", reason)
	}
	told := s.answerLocked(waitKey{kind: waitDelivery, id: sent.ID}, Outcome{Kind: OutcomeStored, Warning: warning}) > 0
	if warning == "" {
		return
	}
	if s.warnReplyWaitersLocked(sent.ID, warning) || told {
		return
	}
	if err := s.postNoticeLocked(record{To: sent.From, Body: warning, NoticeOf: sent.ID}, listing); err != nil {
		logger.Warn("creel outbound: could not post the notice of a message that waits on another hub", "id", sent.ID, "sender", sent.From, "error", err)
	}
}

// warnReplyWaitersLocked hands warning to each wait for the reply to message id, and reports whether there was one.
func (s *Store) warnReplyWaitersLocked(id int64, warning string) bool {
	waiters := s.waiters[waitKey{kind: waitReply, id: id}]
	for _, waiter := range waiters {
		waiter.notify(StallNote{Warning: warning})
	}
	return len(waiters) > 0
}

// NoticeOverdue takes word from a receiving hub that the message mail names waits there past the limit, for reason.
// It posts the sender one notice, and none when a notice already told of the wait or a reply came.
// It reports whether this hub's journal holds the message as delivered.
// A message whose delivery is not journaled yet is an error, so the receiving hub tells of it again.
func (s *Store) NoticeOverdue(mail HubMail, reason WaitReason) (bool, error) {
	listing := s.listStrands()
	known := false
	err := s.do(func() error {
		sent, err := s.deliveredOutboundLocked(mail)
		if sent == nil || err != nil {
			return err
		}
		known = true
		if sent.WaitNoticed || sent.Replied {
			return nil
		}
		if reason == "" {
			reason = WaitUnknown
		}
		text := waitingText(sent.ID, sent.To, fmt.Sprintf("has waited undelivered for over %d minutes", int(overdueAfter/time.Minute)), reason)
		if err := s.postNoticeLocked(record{To: sent.From, Body: text, NoticeOf: sent.ID}, listing); err != nil {
			return err
		}
		s.warnReplyWaitersLocked(sent.ID, text)
		return nil
	})
	return known, err
}

// deliveredOutboundLocked returns the message mail names when this hub's journal holds it as delivered to another hub.
// It returns nil for a message the journal does not hold and for one that came back.
// A message whose delivery is not journaled yet is an error.
func (s *Store) deliveredOutboundLocked(mail HubMail) (*outboundEntry, error) {
	sent := s.state.outbound[mail.SendingID]
	if sent == nil || !sent.matches(mail) || sent.State == outboundReturned {
		return nil, nil
	}
	if sent.State == outboundPending {
		return nil, errors.New("creel: the delivery of the message is not journaled here yet; way forward: tell of it again later")
	}
	return sent, nil
}

// overdueInbound returns the messages from other hubs that have waited unread past the limit at now, oldest first.
// It leaves out a message whose sending hub was told and one a read is handing out.
func (s *Store) overdueInbound(now time.Time) []Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	var overdue []Message
	for id, msg := range s.state.messages {
		if msg.SendingHub != "" && msg.Status == StatusUnread && !msg.OverdueTold && s.reserved[id] == "" && now.Sub(msg.Posted) >= overdueAfter {
			overdue = append(overdue, *msg)
		}
	}
	sort.Slice(overdue, func(i, j int) bool { return overdue[i].ID < overdue[j].ID })
	return overdue
}

// overduePending reports whether some message from another hub waits unread and its sending hub is not yet told.
// It reports false when the store has no directory to reach another hub with.
func (s *Store) overduePending() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hubs == nil {
		return false
	}
	for _, msg := range s.state.messages {
		if msg.SendingHub != "" && msg.Status == StatusUnread && !msg.OverdueTold {
			return true
		}
	}
	return false
}

// tellOfWait tells the hub that sent msg that msg waits past the limit, and journals that it was told.
// It does nothing for a message read meanwhile.
func (s *Store) tellOfWait(msg Message) error {
	reason, unread, readErr := s.waitReason(msg.ID)
	if !unread {
		return nil
	}
	switch {
	case readErr != nil:
		reason = WaitUnknown
	case reason == "":
		reason = WaitUnread
	}
	return s.tellSendingHub(msg, hubWord{verb: VerbOverdue, toldEvent: eventOverdueTold}, string(reason))
}

// hubWord is one kind of word a receiving hub gives the hub that sent a message:
// the verb that carries it, and the journal event that records it as taken.
type hubWord struct {
	verb      string
	toldEvent string
}

// tellSendingHub gives the hub that sent msg the word about it, with reason as a code.
// It journals the word's event once that hub took it, and starts no daemon.
func (s *Store) tellSendingHub(msg Message, word hubWord, reason string) error {
	geometry, err := presentGeometry(s.hubDirectory(), hubOf(msg.From))
	if err != nil {
		return fmt.Errorf("creel: cannot reach the sending hub: %w", err)
	}
	mail := HubMail{
		SendingID: msg.SendingID, Sender: msg.From, Receiver: msg.DeliveredTo, ReplyTo: msg.ReplyTo,
		ExpectReply: msg.ExpectReply, Posted: msg.RemotePosted, BodyHash: bodyHash(msg.Body),
	}
	resp, err := NewClient(geometry, Claim{}, nil, s.clock).Call(Request{Verb: word.verb, Mail: &mail, Reason: reason}, confirmTimeout, nil)
	if err != nil {
		return err
	}
	if resp.Confirmed != confirmedYes && resp.Confirmed != confirmedNo {
		return fmt.Errorf("creel: the sending hub's daemon answered %q, neither yes nor no", resp.Confirmed)
	}
	return s.do(func() error {
		return s.writer.append(record{Event: word.toldEvent, ID: msg.ID, Reason: reason})
	})
}

// tellSendingHubs gives tell each of messages, all from other hubs.
// It returns the last error of each sending hub, by shortname.
// A hub that takes no word is left until the next sweep.
// Its failure is logged with what the word is about, unless lastErrors holds the same error for that hub.
// Without a directory of the other hubs it tells nothing.
func (s *Scheduler) tellSendingHubs(messages []Message, tell func(Message) error, about string, lastErrors map[string]string) map[string]string {
	failed := map[string]string{}
	if s.store.hubDirectory() == nil {
		return failed
	}
	for _, msg := range messages {
		select {
		case <-s.stop:
			return failed
		default:
		}
		shortname := hubOf(msg.From)
		if failed[shortname] != "" {
			continue
		}
		if err := tell(msg); err != nil {
			failed[shortname] = err.Error()
			if lastErrors[shortname] != err.Error() {
				logger.Warn("creel sweep: could not tell a sending hub about its mail here, so it is told again later",
					"about", about, "id", msg.ID, "hub", shortname, "error", err)
			}
		}
	}
	return failed
}

// awaitDelivery returns the warning about the message waiter awaits the delivery of, empty when there is none.
// It waits at most deliveryWait, and a delivery that ends later warns the sender with a notice.
func (d *daemon) awaitDelivery(waiter *Waiter) string {
	select {
	case outcome := <-waiter.C:
		return outcome.Warning
	case <-d.opts.Clock.After(deliveryWait):
	case <-d.done:
	}
	waiter.Cancel()
	// The delivery may have answered between the end of the wait and the cancel.
	select {
	case outcome := <-waiter.C:
		return outcome.Warning
	default:
		return ""
	}
}
