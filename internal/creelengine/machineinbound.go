// machineinbound.go implements the receiving half of mail across machines: the carriers' deliver verb.
// It checks the sender and the receiver.
// It answers a repeated delivery with the id it already gave, and refuses a different message under a held id.
// It stores the mail as unread, stamped with its sending machine.

package creelengine

import (
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/machinename"
)

// VerbMachineDeliver offers creel one message from an orch of another machine; only a carrier's program sends it.
const VerbMachineDeliver = "machine-deliver"

// MachineInboundRetention is how long creel recognizes a delivery it already stored.
// It is the journal's retention.
// Within that window no carrier stores a message twice, whichever of the two brought it first.
const MachineInboundRetention = journalRetention

// repeatPostTimeBound is how far apart the post times of two deliveries of one message may lie.
// Two carriers report different times for one message, each within the outbound deadline of its post,
// and the rest of the bound allows for the difference between their clocks.
// A sender whose ids restart reuses an id outside it, and that new message is refused rather than dropped as a repeat.
const repeatPostTimeBound = 2 * outboundDeadline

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
	// Tented marks a message whose envelope says its sender ran inside a tent.
	Tented bool `json:"tented,omitempty"`
}

// DeliverMachine stores one message from an orch of another machine as unread mail for an orch of this hub.
// It answers the id the message has here.
// A message the sender and sending id already delivered is answered with its id and stored again never.
// That holds whichever carrier delivered it before.
// One that differs from the held message in receiver, reply-to id or body is refused as an id clash.
// So is one whose post time is more than two hours from the held one.
// It refuses a sender other than a carrier's program.
// It refuses a sender address that does not parse or names this machine.
// It refuses a receiver that is no orch of this hub, an empty body and a line over the cap.
// A reply-to must name a message this hub sent from the receiver to the orch the message was delivered to:
// the delivered-to orch on the sender's machine when the mail names one, and the sender address otherwise.
// So an orch the other machine forwarded the message to may answer it.
// A reply then ends the wait on that message.
// The mail is stamped trusted when the sender is an orch.
// Mail a tented sender sent to an orch whose last launch was untented is dropped:
// the drop is journaled and the refusal names the orch of the sender's hub as the route that carries it.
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
		return 0, err
	}
	if !s.isHubOrchName(mail.Receiver) {
		return 0, fmt.Errorf("creel: %s is no orch of this hub, and only an orch takes mail from another machine; way forward: post anew with lym creel post %s \"<text>\"",
			mail.Receiver, agentname.FormatMachineAddress(current, s.geom.Shortname+":orch"))
	}
	if err := validateMachineLine(address.Name.String(), mail.Receiver, mail.DeliveredTo, mail.Body); err != nil {
		return 0, err
	}
	refuseTented := false
	if mail.Tented {
		strands, err := s.readStrands()
		if err != nil {
			return 0, err
		}
		isStrand, tented := s.judgeReceiver(strands, mail.Receiver)
		refuseTented = isStrand && !tented
	}
	var (
		id      int64
		dropped bool
	)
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
				return fmt.Errorf("creel: id clash: this hub holds message #%d from %s under the sending id %d with another receiver, reply-to, body or a post time over two hours away, within its %d-day retention; way forward: the sender posts the text anew until its sending id passes %d, the highest this hub holds from it",
					held.ID, mail.Sender, mail.SendingID, int(MachineInboundRetention/(24*time.Hour)), highest)
			}
			id = held.ID
			return nil
		}
		if refuseTented {
			dropped = true
			return s.writer.append(record{
				Event: eventDropped, ID: s.state.newID(), From: mail.Sender, To: mail.Receiver, SendingMachine: address.Machine, Reason: tentedDropReason,
			})
		}
		kind := kindMail
		if mail.ReplyTo != 0 {
			kind = kindReply
			holder := mail.Sender
			if mail.DeliveredTo != "" {
				holder = agentname.FormatMachineAddress(address.Machine, mail.DeliveredTo)
			}
			if sent := s.state.machineOutbound[mail.ReplyTo]; sent == nil || sent.To != holder || sent.From != mail.Receiver {
				return fmt.Errorf("creel: the reply names message #%d, which %s never sent to %s or which is no longer kept; way forward: post anew with lym creel post %s \"<text>\"",
					mail.ReplyTo, mail.Receiver, holder, agentname.FormatMachineAddress(current, mail.Receiver))
			}
		}
		id = s.state.newID()
		if err := s.writer.append(record{
			Event: eventMachineInbound, ID: id, From: mail.Sender, To: mail.Receiver, Kind: kind, Body: mail.Body, ReplyTo: mail.ReplyTo,
			SendingMachine: address.Machine, SendingID: mail.SendingID, Trusted: agentname.MatchesRole(address.Name.Role, agentname.RoleOrch),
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
	if dropped {
		return 0, fmt.Errorf("creel: %s sent this message from inside a tent and %s runs outside one, so creel dropped it and journaled the drop; way forward: %s",
			mail.Sender, mail.Receiver, s.tentedReceiverWayForward(address.Name.Shortname, address.Name.String(), mail.Receiver))
	}
	return id, nil
}
