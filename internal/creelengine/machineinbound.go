// `machineinbound.go` holds the receiving side of mail from another machine: `MachineMail` and `DeliverMachine`.

package creelengine

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/machinename"
)

// VerbMachineDeliver is the verb `machine-deliver`, which offers one message from an orch of another machine.
const VerbMachineDeliver = "machine-deliver"

// MachineInboundRetention is how long a delivery already stored is recognized.
// It is the journal's retention.
// Within that window no carrier stores a message twice, whichever of the two brought it first.
const MachineInboundRetention = journalRetention

// repeatPostTimeBound is how far apart the post times of two deliveries of one message may lie.
// Two carriers report different times for one message, each within the outbound deadline of its post,
// and the rest of the bound allows for the difference between their clocks.
// A sender whose ids restart reuses an id outside the bound,
// and that new message is refused rather than dropped as a repeat.
const repeatPostTimeBound = 2 * outboundDeadline

// ErrMailRefused marks a refusal of mail from another machine for a fault of the mail itself.
// The same mail offered again is refused again.
// Any other failure of a delivery may pass.
var ErrMailRefused = errors.New("creel: the mail itself is refused")

// refuseMail returns a refusal with the text of cause that matches ErrMailRefused under errors.Is.
func refuseMail(cause error) error {
	return &codedRefusal{message: cause.Error(), sentinel: ErrMailRefused}
}

// MachineMail is the mail of one machine-deliver request.
type MachineMail struct {
	// Sender is the full <machine>::<name> address of the orch that posted the message, as the envelope names it.
	Sender string `json:"sender"`
	// Receiver is the full name of the orch of this hub the message is for.
	Receiver string `json:"receiver"`
	// SendingID is the id the sending machine gave the message.
	SendingID int64 `json:"sending_id"`
	// ReplyTo is the id of the message of this hub the message answers, 0 for mail.
	ReplyTo int64 `json:"reply_to,omitempty"`
	// DeliveredTo is the name, on the sending machine, of the orch the answered message was delivered to.
	// Only a reply from an orch that message was forwarded to sets it.
	DeliveredTo string `json:"delivered_to,omitempty"`
	Body        string `json:"body"`
	// Posted is when the sending machine posted the message.
	Posted time.Time `json:"posted"`
	// TrustOrch says this machine trusts the orch of the sending machine.
	// Only the peer program's delivery is judged by it.
	TrustOrch bool `json:"trust_orch,omitempty"`
}

// DeliverMachine stores one message from an orch of another machine as unread mail for an orch of this hub.
// It answers the id the message has here.
// The caller must be a machine carrier, and the mail's sender a full address on another machine.
// The mail's receiver must be an orch of this hub, and its body non-empty and within the line cap.
// A repeat of a message already held under the same sender and sending id,
// whichever carrier delivered it first, returns that id and stores nothing new.
// Such a repeat must match the held message in receiver, reply-to id and body, with post times within two hours.
// A reply-to must name a message this hub sent from the receiver to the orch in `DeliveredTo` on the sender's machine,
// or, when `DeliveredTo` is empty, to the mail's sender.
// A reply ends the wait on the message it answers.
// The mail is trusted when its sender is an orch, and a delivery by the peer carrier also needs `TrustOrch`.
// A message already held keeps the trust its first delivery gave it.
func (s *Store) DeliverMachine(sender Sender, mail MachineMail) (int64, error) {
	if err := s.requireMachineCarrier(sender, "deliver"); err != nil {
		return 0, err
	}
	bridge := s.bridge
	if bridge == nil {
		return 0, errNoBridge()
	}
	current, former, err := bridge.Names()
	if err != nil {
		return 0, err
	}
	address, err := agentname.ParseMachineAddress(mail.Sender, append([]string{current}, former...), machinename.CheckName)
	if err != nil {
		return 0, refuseMail(err)
	}
	if !s.isHubOrchName(mail.Receiver) {
		return 0, refuseMail(fmt.Errorf("creel: %s is no orch of this hub, and only an orch takes mail from another machine; way forward: post anew with lym creel post %s \"<text>\"",
			mail.Receiver, agentname.FormatMachineAddress(current, s.geom.Shortname+":orch")))
	}
	if err := validateMachineLine(address.Name.String(), mail.Receiver, mail.DeliveredTo, mail.Body); err != nil {
		return 0, refuseMail(err)
	}
	// Of the two carriers, a link alone gives the sending orch no authority.
	overLink := strings.HasSuffix(sender.Name, ":"+PeerProgram)
	trusted := agentname.MatchesRole(address.Name.Role, agentname.RoleOrch) && (!overLink || mail.TrustOrch)
	var id int64
	err = s.do(func() error {
		for _, held := range s.state.messages {
			if held.SendingMachine == "" || held.From != mail.Sender || held.SendingID != mail.SendingID {
				continue
			}
			apart := held.RemotePosted.Sub(mail.Posted).Abs()
			if held.DeliveredTo != mail.Receiver || held.ReplyTo != mail.ReplyTo || held.Body != mail.Body || apart > repeatPostTimeBound {
				highest := mail.SendingID
				for _, other := range s.state.messages {
					if other.SendingMachine != "" && other.From == mail.Sender {
						highest = max(highest, other.SendingID)
					}
				}
				return refuseMail(fmt.Errorf("creel: id clash: this hub holds message #%d from %s under the sending id %d with another receiver, reply-to, body or a post time over two hours away, within its %d-day retention; way forward: the sender posts the text anew until its sending id passes %d, the highest this hub holds from it",
					held.ID, mail.Sender, mail.SendingID, int(MachineInboundRetention/(24*time.Hour)), highest))
			}
			id = held.ID
			return nil
		}
		kind := kindMail
		if mail.ReplyTo != 0 {
			kind = kindReply
			holder := mail.Sender
			if mail.DeliveredTo != "" {
				holder = agentname.FormatMachineAddress(address.Machine, mail.DeliveredTo)
			}
			if sent := s.state.outbound[mail.ReplyTo]; sent == nil || sent.To != holder || sent.From != mail.Receiver {
				return refuseMail(fmt.Errorf("creel: the reply names message #%d, which %s never sent to %s or which is no longer kept; way forward: post anew with lym creel post %s \"<text>\"",
					mail.ReplyTo, mail.Receiver, holder, agentname.FormatMachineAddress(current, mail.Receiver)))
			}
		}
		id = s.state.newID()
		if err := s.writer.append(record{
			Event: eventMachineInbound, ID: id, From: mail.Sender, To: mail.Receiver, Kind: kind, Body: mail.Body, ReplyTo: mail.ReplyTo,
			SendingMachine: address.Machine, SendingID: mail.SendingID, Trusted: trusted,
			RemotePosted: mail.Posted, DeliveredTo: mail.Receiver,
		}); err != nil {
			return err
		}
		if mail.ReplyTo != 0 {
			s.answerLocked(waitKey{kind: waitReply, id: mail.ReplyTo}, Outcome{Kind: OutcomeReply, Message: *s.state.messages[id]})
		}
		return s.deliverMailLocked(id, mail.Receiver)
	})
	if err != nil {
		return 0, err
	}
	return id, nil
}
