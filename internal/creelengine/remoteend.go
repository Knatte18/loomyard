// remoteend.go tells the sender of mail to another hub that the mail ended there unread or unanswered.
// The receiving half reports each such end to the sending hub.
// The sending half ends the wait on the reply and posts the sender one notice.

package creelengine

import (
	"fmt"
	"sort"

	"github.com/Knatte18/loomyard/internal/logger"
)

// VerbEnded tells a sending hub that a message its strand sent ended on the receiving hub, unread or unanswered.
// Like the other verbs between hubs, it resolves no sender: the sending hub's own journal settles what it concerns.
const VerbEnded = "ended"

// Journal events of a message that ended on another hub.
const (
	// eventEndTold records that the sending hub took word of how the inbound message in ID ended.
	eventEndTold = "end-told"
	// eventRemoteEnded records that the outbound message in ID ended on the receiving hub, as the RemoteEnd in Reason.
	eventRemoteEnded = "remote-ended"
)

// RemoteEnd names how a message ended on the hub that received it, and is empty while it has not ended there.
// It crosses between hubs as this code, so no text of another hub reaches an agent.
type RemoteEnd string

const (
	// RemoteEndUndelivered means the message's holder was removed before reading it.
	RemoteEndUndelivered RemoteEnd = "undelivered"
	// RemoteEndUnanswered means the message was read and settled without a reply.
	RemoteEndUnanswered RemoteEnd = "unanswered"
)

// parseRemoteEnd returns the end another hub's daemon named, or an error for text that names none.
func parseRemoteEnd(text string) (RemoteEnd, error) {
	switch end := RemoteEnd(text); end {
	case RemoteEndUndelivered, RemoteEndUnanswered:
		return end, nil
	}
	return "", fmt.Errorf("creel: %q names no end of a message that this daemon knows", text)
}

// explain renders the end for the sender of the message.
func (e RemoteEnd) explain() string {
	if e == RemoteEndUndelivered {
		return "ended undelivered on that hub: its receiver is gone and never read it"
	}
	return "was read on that hub and got no reply"
}

// remoteEndOf returns how msg ended here, and the empty RemoteEnd for a message that is answered or still stands.
func remoteEndOf(msg *Message) RemoteEnd {
	switch {
	case msg.Replied:
		return ""
	case msg.Unanswered != "":
		return RemoteEndUnanswered
	case msg.Status == StatusUndelivered:
		return RemoteEndUndelivered
	}
	return ""
}

// remoteEndOutcome returns the outcome of a wait on the reply to o, a message that ended on the receiving hub.
func (o *outboundEntry) remoteEndOutcome() Outcome {
	kind := OutcomeUnanswered
	if o.RemoteEnd == RemoteEndUndelivered {
		kind = OutcomeReturned
	}
	return Outcome{Kind: kind, Message: o.message()}
}

// NoticeEnded takes word from a receiving hub that the message mail names ended there as end.
// It ends the waits on the message's reply and posts the sender one notice.
// It does neither when the end is known already or a reply came.
// It reports whether this hub's journal holds the message as delivered.
// A message whose delivery is not journaled yet is an error, so the receiving hub tells of it again.
// A failed notice is only logged, and the end stands.
func (s *Store) NoticeEnded(mail HubMail, end RemoteEnd) (bool, error) {
	listing := s.listStrands()
	known := false
	err := s.do(func() error {
		sent, err := s.deliveredOutboundLocked(mail)
		if sent == nil || err != nil {
			return err
		}
		known = true
		if sent.RemoteEnd != "" || sent.Replied {
			return nil
		}
		// Refused before the record, since the receiving hub then tells of the end again and the notice is not lost.
		if listing.err != nil {
			return listing.err
		}
		if err := s.writer.append(record{Event: eventRemoteEnded, ID: sent.ID, Reason: string(end)}); err != nil {
			return err
		}
		s.answerLocked(waitKey{kind: waitReply, id: sent.ID}, sent.remoteEndOutcome())
		body := fmt.Sprintf("Message #%d to %s %s; way forward: lym creel log --id %d shows its path, then post it again or decide without the answer",
			sent.ID, sent.To, end.explain(), sent.ID)
		if err := s.postNoticeLocked(record{To: sent.From, Body: body}, listing); err != nil {
			logger.Warn("creel outbound: could not post the notice of a message that ended on another hub", "id", sent.ID, "sender", sent.From, "error", err)
		}
		return nil
	})
	return known, err
}

// untoldEnd reports whether msg came from another hub and ended here without that hub being told.
func untoldEnd(msg *Message) bool {
	return msg.SendingHub != "" && !msg.EndTold && remoteEndOf(msg) != ""
}

// untoldEnds returns the messages from other hubs that ended here without their sending hub being told, oldest first.
func (s *Store) untoldEnds() []Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	var ended []Message
	for _, msg := range s.state.messages {
		if untoldEnd(msg) {
			ended = append(ended, *msg)
		}
	}
	sort.Slice(ended, func(i, j int) bool { return ended[i].ID < ended[j].ID })
	return ended
}

// endsPending reports whether some message from another hub ended here and its sending hub is not yet told.
// It reports false when the store has no directory to reach another hub with.
func (s *Store) endsPending() bool {
	return s.hubDirectory() != nil && len(s.untoldEnds()) > 0
}

// tellOfEnd tells the hub that sent msg how msg ended here, and journals that it was told.
func (s *Store) tellOfEnd(msg Message) error {
	return s.tellSendingHub(msg, hubWord{verb: VerbEnded, toldEvent: eventEndTold}, string(remoteEndOf(&msg)))
}
