// `receive.go` implements the receiving half of mail across hubs: the deliver and confirm verbs.
// It serves the overdue and ended verbs too.
// It also asks the sending hub to confirm mail, stamps trust, and drops unconfirmed mail.

package creelengine

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/logger"
)

// The verbs that carry mail between hubs.
// Neither verb resolves a sender, since no pane is involved.
// The confirmation alone settles who sent.
const (
	// VerbDeliver offers a receiving hub one message from a strand of another hub.
	VerbDeliver = "deliver"
	// VerbConfirm asks a sending hub whether it posted the message the tuple names.
	VerbConfirm = "confirm"
)

// The answers a deliver gives, and the words a confirm, an overdue or an ended answers with.
const (
	deliveryAccepted = "accepted"
	deliveryRefused  = "refused"
	confirmedYes     = "yes"
	confirmedNo      = "no"
)

const (
	// confirmTimeout bounds one confirm, overdue or ended call to the sending hub, on the store's clock.
	confirmTimeout = 10 * time.Second
	// dropWindowLength is how long a hub's drops share one window of notices.
	dropWindowLength = time.Hour
	// dropNoticesPerWindow is how many drops from one hub post a notice to the orch in one window.
	dropNoticesPerWindow = 5
	// dropReason is the journaled reason of a message the sending hub did not confirm.
	dropReason = "the sending hub's daemon did not confirm that its strand posted it"
)

// HubMail is the mail of one deliver, confirm, overdue or ended request.
// Only a deliver carries the body, and the others only the body hash.
type HubMail struct {
	// SendingID is the id the sending hub gave the message.
	SendingID int64 `json:"sending_id"`
	// Sender and Receiver are the full names of the strand that posted the message and the strand it is for.
	Sender   string `json:"sender"`
	Receiver string `json:"receiver"`
	// ReplyTo is the id on the receiving hub the message answers, 0 for mail.
	ReplyTo int64 `json:"reply_to,omitempty"`
	// DeliveredTo is the strand the answered message was delivered to on the sending hub.
	// Only a reply from a strand that message was forwarded to sets it,
	// so a hub that does not know the field confirms every other mail unchanged.
	DeliveredTo string `json:"delivered_to,omitempty"`
	ExpectReply bool   `json:"expect_reply,omitempty"`
	// Posted is when the sending hub posted the message.
	Posted time.Time `json:"posted"`
	Body   string    `json:"body,omitempty"`
	// BodyHash is the SHA-256 of the body in hex.
	BodyHash string `json:"body_hash,omitempty"`
}

// DeliverAnswer is the answer a receiving hub gives to a deliver.
// It is accepted with the id the hub gave the message, or refused with the reason.
type DeliverAnswer struct {
	Delivery string
	Reason   string
	ID       int64
	// WaitReason is why an accepted message waits undelivered, empty when nothing known keeps it back.
	WaitReason WaitReason
}

// bodyHash returns the SHA-256 of body in hex.
func bodyHash(body string) string {
	sum := sha256.Sum256([]byte(body))
	return hex.EncodeToString(sum[:])
}

// dropWindow is the notices posted for the drops of one sending hub in the current hour.
type dropWindow struct {
	start time.Time
	// notices counts the notices this window posted.
	// undisclosed counts the drops journaled since the last notice.
	notices     int
	undisclosed int
}

// isHubVerb reports whether verb is one that the daemons of two hubs call on each other.
func isHubVerb(verb string) bool {
	switch verb {
	case VerbDeliver, VerbConfirm, VerbOverdue, VerbEnded:
		return true
	}
	return false
}

// serveHubCall answers a verb between hubs before any sender is resolved.
// A request with no mail, and a daemon told no HubDirectory, are refused.
func (d *daemon) serveHubCall(conn net.Conn, req Request) error {
	if req.Mail == nil {
		return fmt.Errorf("creel: a %s request carries no mail", req.Verb)
	}
	if d.opts.Hubs == nil {
		return fmt.Errorf("creel: this daemon serves no other hub, so it cannot take a %s", req.Verb)
	}
	if req.Verb == VerbDeliver {
		answer, err := d.store.Deliver(*req.Mail)
		if err != nil {
			return err
		}
		return d.write(conn, Response{OK: true, Delivery: answer.Delivery, Reason: answer.Reason, ID: answer.ID, WaitReason: answer.WaitReason})
	}
	var (
		confirmed bool
		err       error
	)
	switch req.Verb {
	case VerbConfirm:
		confirmed = d.store.Confirm(*req.Mail)
	case VerbOverdue:
		confirmed, err = d.store.NoticeOverdue(*req.Mail, parseWaitReason(req.Reason))
	case VerbEnded:
		var end RemoteEnd
		if end, err = parseRemoteEnd(req.Reason); err == nil {
			confirmed, err = d.store.NoticeEnded(*req.Mail, end)
		}
	}
	if err != nil {
		return err
	}
	answer := confirmedNo
	if confirmed {
		answer = confirmedYes
	}
	return d.write(conn, Response{OK: true, Confirmed: answer})
}

// matches reports whether mail names this message to another hub.
// It compares every field of the tuple but the strand an answered message was delivered to.
func (o *outboundEntry) matches(mail HubMail) bool {
	return o.ReceivingHub != "" && o.From == mail.Sender && o.To == mail.Receiver && o.ReplyTo == mail.ReplyTo &&
		o.ExpectReply == mail.ExpectReply && o.Posted.Equal(mail.Posted) && bodyHash(o.Body) == mail.BodyHash
}

// Confirm reports whether this hub's journal holds a pending message to another hub that the whole tuple of mail names.
func (s *Store) Confirm(mail HubMail) bool {
	confirmed := false
	_ = s.do(func() error {
		sent := s.state.outbound[mail.SendingID]
		confirmed = sent != nil && sent.State == outboundPending && sent.matches(mail) && sent.DeliveredTo == mail.DeliveredTo
		return nil
	})
	return confirmed
}

// Deliver takes one message from a strand of another hub and returns the answer for it.
// Mail reaches no agent until the sending hub confirms the whole mail as a post of its strand,
// and mail the sending hub does not confirm is journaled as a drop.
// A reply is refused unless this hub sent the message it answers from the reply's receiver to the holder.
// The holder is the strand the answered message was delivered to, or the reply's sender when the reply names none.
// So a strand the replying hub forwarded the message to may answer it,
// and the sending hub checks the holder against its journal.
// A refusal is an answer, not an error.
// An accepted answer also names what keeps the message from its receiver now, when that is known.
func (s *Store) Deliver(mail HubMail) (DeliverAnswer, error) {
	answer, err := s.takeInbound(mail)
	if err == nil && answer.Delivery == deliveryAccepted {
		// A failed read leaves the reason empty, so the post carries no warning.
		answer.WaitReason, _, _ = s.waitReason(answer.ID)
	}
	return answer, err
}

// takeInbound judges and stores one message from a strand of another hub, and returns the answer for it.
// The answer names no reason an accepted message waits.
func (s *Store) takeInbound(mail HubMail) (DeliverAnswer, error) {
	mail.BodyHash = bodyHash(mail.Body)
	senderName, reason := s.refuseDeliveredNames(mail)
	if reason != "" {
		return DeliverAnswer{Delivery: deliveryRefused, Reason: reason}, nil
	}
	sendingHub, err := s.hubs.Lookup(senderName.Shortname)
	if errors.Is(err, ErrHubUnresolved) {
		return DeliverAnswer{Delivery: deliveryRefused, Reason: err.Error()}, nil
	}
	if err != nil {
		return DeliverAnswer{}, err
	}
	strands, strandsErr := s.readStrands()

	var answer *DeliverAnswer
	err = s.do(func() error {
		held, clash := s.heldLocked(sendingHub, mail)
		switch {
		case held != nil:
			answer = &DeliverAnswer{Delivery: deliveryAccepted, ID: held.ID}
		case clash != "":
			answer = &DeliverAnswer{Delivery: deliveryRefused, Reason: clash}
		case strandsErr != nil:
			return strandsErr
		default:
			if err := s.checkReceiverLocked(strands, mail.Receiver); err != nil {
				answer = &DeliverAnswer{Delivery: deliveryRefused, Reason: err.Error()}
			} else if mail.ReplyTo != 0 {
				holder := cmp.Or(mail.DeliveredTo, mail.Sender)
				if sent := s.state.outbound[mail.ReplyTo]; sent == nil || hubOf(holder) != senderName.Shortname || sent.From != mail.Receiver || sent.To != holder {
					answer = &DeliverAnswer{Delivery: deliveryRefused, Reason: fmt.Sprintf("creel: the reply names message #%d, which %s never sent to %s or which is no longer kept; way forward: post anew with lym creel post %s \"<text>\"", mail.ReplyTo, mail.Receiver, holder, mail.Receiver)}
				}
			}
		}
		return nil
	})
	if err != nil {
		return DeliverAnswer{}, err
	}
	if answer != nil {
		return *answer, nil
	}

	confirmed, err := s.confirmWithSender(sendingHub, mail)
	if err != nil {
		return DeliverAnswer{}, err
	}
	var repository string
	if confirmed {
		repository = s.sendingRepository(sendingHub)
	}
	trusted := confirmed && s.trustedSender(mail.Sender, repository)
	err = s.do(func() error {
		held, clash := s.heldLocked(sendingHub, mail)
		switch {
		case confirmed && clash != "":
			answer = &DeliverAnswer{Delivery: deliveryRefused, Reason: clash}
		case held != nil:
			answer = &DeliverAnswer{Delivery: deliveryAccepted, ID: held.ID}
		case confirmed:
			id, err := s.storeInboundLocked(sendingHub, repository, mail, trusted)
			if err != nil {
				return err
			}
			answer = &DeliverAnswer{Delivery: deliveryAccepted, ID: id}
		default:
			if err := s.dropLocked(senderName.Shortname, sendingHub, mail, dropReason); err != nil {
				return err
			}
			answer = &DeliverAnswer{Delivery: deliveryRefused, Reason: dropReason}
		}
		return nil
	})
	if err != nil {
		return DeliverAnswer{}, err
	}
	return *answer, nil
}

// refuseDeliveredNames checks the names and the line of a deliver.
// It answers the sender's parsed name, or the reason for a refusal.
func (s *Store) refuseDeliveredNames(mail HubMail) (agentname.Name, string) {
	senderName, err := agentname.Parse(mail.Sender)
	if err != nil {
		return agentname.Name{}, fmt.Sprintf("creel: the sender %q is no strand name; way forward: post from a strand of another hub", mail.Sender)
	}
	if senderName.Shortname == s.geom.Shortname {
		return agentname.Name{}, fmt.Sprintf("creel: the sender %q is a strand of this hub, and only a strand of another hub delivers mail across hubs", mail.Sender)
	}
	if _, err := agentname.Parse(mail.Receiver); err != nil {
		return agentname.Name{}, fmt.Sprintf("creel: the receiver %q is no strand name; way forward: post to a strand by its full name", mail.Receiver)
	}
	if err := validateStampedLine(mail.Sender, mail.Body); err != nil {
		return agentname.Name{}, err.Error()
	}
	return senderName, ""
}

// isDeliveryOf reports whether this message is the one from another hub that mail carries.
// The two share their sending id, sender, receiver, reply-to id, expect-reply flag and body hash.
// Their post times are equal to the nanosecond.
func (m *Message) isDeliveryOf(mail HubMail) bool {
	return m.SendingHub != "" && m.SendingID == mail.SendingID && m.From == mail.Sender && m.DeliveredTo == mail.Receiver &&
		m.ReplyTo == mail.ReplyTo && m.ExpectReply == mail.ExpectReply && m.RemotePosted.Equal(mail.Posted) && bodyHash(m.Body) == mail.BodyHash
}

// heldLocked returns the message this hub already holds for mail, whatever path its sending hub had when it came.
// A clash, and the ids its reason names, count only messages from a hub with the sender's shortname at sendingHub.
// When it holds none for mail but one of those has the sending id, mail cannot be stored, and clash is the reason.
// Another path does not count: a new hub that takes over a shortname there starts its ids anew.
func (s *Store) heldLocked(sendingHub string, mail HubMail) (held *Message, clash string) {
	var (
		taken    bool
		low, top int64
	)
	for _, msg := range s.state.messages {
		if msg.isDeliveryOf(mail) {
			return msg, ""
		}
		if msg.SendingHub != sendingHub || hubOf(msg.From) != hubOf(mail.Sender) {
			continue
		}
		taken = taken || msg.SendingID == mail.SendingID
		if low == 0 || msg.SendingID < low {
			low = msg.SendingID
		}
		top = max(top, msg.SendingID)
	}
	if !taken {
		return nil, ""
	}
	return nil, fmt.Sprintf("creel: id clash: this hub holds ids %d-%d from that hub; a post succeeds once its ids pass %d or those messages pass the seven-day retention", low, top, top)
}

// confirmWithSender reports whether the sending hub confirms that its strand posted the message.
// It does not start that hub.
func (s *Store) confirmWithSender(sendingHub string, mail HubMail) (bool, error) {
	geometry, err := s.hubs.Geometry(sendingHub)
	if err != nil {
		return false, fmt.Errorf("creel: cannot reach the sending hub to confirm the message: %w", err)
	}
	asked := mail
	asked.Body = ""
	resp, err := NewClient(geometry, Claim{}, nil, s.clock).Call(Request{Verb: VerbConfirm, Mail: &asked}, confirmTimeout, nil)
	if err != nil {
		return false, fmt.Errorf("creel: the sending hub's daemon did not answer the confirm: %w", err)
	}
	switch resp.Confirmed {
	case confirmedYes:
		return true, nil
	case confirmedNo:
		return false, nil
	}
	return false, fmt.Errorf("creel: the sending hub's daemon answered the confirm with %q, neither yes nor no", resp.Confirmed)
}

// sendingRepository returns the repository name of the hub at sendingHub, or "" when it has none.
func (s *Store) sendingRepository(sendingHub string) string {
	repository, err := s.hubs.RepositoryName(sendingHub)
	if err != nil {
		logger.Debug("creel: the sending hub has no repository name, so its mail is stored untrusted", "hub", sendingHub, "error", err)
		return ""
	}
	return repository
}

// trustedSender reports whether sender is the orch of a hub whose repository this hub's `creel.yaml` lists.
// repository is the sending hub's repository name.
// An empty repository is never trusted.
// It reports false on any system other than Linux, where the sending hub's identity rests on the kernel.
// A failed read of the trusted hubs is only logged, and the sender counts as untrusted.
func (s *Store) trustedSender(sender, repository string) bool {
	name, err := agentname.Parse(sender)
	if err != nil || name.Role != agentname.RoleOrch || s.goos != "linux" || repository == "" {
		return false
	}
	listed, err := s.hubs.TrustedHubs()
	if err != nil {
		logger.Warn("creel: could not read the trusted hubs, so mail from another hub is stored untrusted", "error", err)
		return false
	}
	return ListsRepository(listed, repository)
}

// storeInboundLocked journals mail from the hub at sendingHub as unread, stamped with its trust and its repository name.
// It delivers the mail to its receiver.
// A reply also ends a wait on the outbound message it answers, and still reaches the receiver as mail.
func (s *Store) storeInboundLocked(sendingHub, sendingRepository string, mail HubMail, trusted bool) (int64, error) {
	kind := kindMail
	if mail.ReplyTo != 0 {
		kind = kindReply
	}
	id := s.state.newID()
	if err := s.writer.append(record{
		Event: eventInbound, ID: id, From: mail.Sender, To: mail.Receiver, Kind: kind, Body: mail.Body, ReplyTo: mail.ReplyTo, ExpectReply: mail.ExpectReply,
		SendingHub: sendingHub, SendingRepository: sendingRepository, SendingID: mail.SendingID, Trusted: trusted, RemotePosted: mail.Posted, DeliveredTo: mail.Receiver,
	}); err != nil {
		return 0, err
	}
	if mail.ReplyTo != 0 {
		s.answerLocked(waitKey{kind: waitReply, id: mail.ReplyTo}, Outcome{Kind: OutcomeReply, Message: *s.state.messages[id]})
	}
	return id, s.deliverMailLocked(id, mail.Receiver)
}

// dropLocked journals mail that was never delivered to any agent.
// It tells this hub's orch of the drop within the hub's notice window.
func (s *Store) dropLocked(shortname, sendingHub string, mail HubMail, reason string) error {
	if err := s.writer.append(record{
		Event: eventDropped, ID: s.state.newID(), From: mail.Sender, To: mail.Receiver,
		SendingHub: sendingHub, SendingShortname: shortname, Reason: reason,
	}); err != nil {
		return err
	}
	s.noticeDropLocked(shortname, sendingHub, mail, reason)
	return nil
}

// noticeDropLocked posts the notice of a drop to this hub's orch while the hub's window holds notices.
// A failed notice is only logged, and its drops count toward the next notice.
func (s *Store) noticeDropLocked(shortname, sendingHub string, mail HubMail, reason string) {
	now := s.clock.Now()
	window := s.dropWindows[sendingHub]
	if window == nil || now.Sub(window.start) >= dropWindowLength {
		carried := 0
		if window != nil {
			carried = window.undisclosed
		}
		window = &dropWindow{start: now, undisclosed: carried}
		s.dropWindows[sendingHub] = window
	}
	window.undisclosed++
	if window.notices >= dropNoticesPerWindow {
		return
	}
	noticesBefore := window.notices
	window.notices++
	counted := window.undisclosed
	window.undisclosed = 0
	body := fmt.Sprintf("Mail from another hub was dropped and reached no agent: the hub %s (%s) claimed the strand %s and addressed %s; reason: %s; see: lym creel log --from %s",
		shortname, sendingHub, mail.Sender, mail.Receiver, reason, mail.Sender)
	if counted > 1 {
		body += fmt.Sprintf("; %d drops from that hub were journaled since the last notice", counted)
	}
	if window.notices == dropNoticesPerWindow {
		body += "; further drops from that hub this hour are journaled without a notice, listed by lym creel log --since 1h"
	}
	if err := s.postDropNoticeLocked(body); err != nil {
		// A failed notice spends no notice slot.
		window.notices = noticesBefore
		window.undisclosed = counted
		logger.Warn("creel: could not post the notice of a dropped message", "error", err)
	}
}

// postDropNoticeLocked posts body as a notice to this hub's orch.
func (s *Store) postDropNoticeLocked(body string) error {
	orch, err := agentname.Format(s.geom.Shortname, "", agentname.RoleOrch)
	if err != nil {
		return err
	}
	sender, err := s.chaserSender()
	if err != nil {
		return err
	}
	id, err := s.appendPostedLocked(sender, record{To: orch, Kind: kindMail, Body: body})
	if err != nil {
		return err
	}
	return s.deliverMailLocked(id, orch)
}
