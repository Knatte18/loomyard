// forward.go implements the forward verb, which moves an unread message its holder has not read to another receiver.

package creelengine

import "fmt"

// Forward moves an unread message the caller holds to receiver.
// The holder changes, From stays, and the caller joins the message's path.
// A message from another hub or machine is forwarded only to a strand of this hub.
// A receiver that is a name of another machine is refused.
// So is a tented caller's forward to an untented strand other than an orch of this hub, whoever wrote the message.
func (s *Store) Forward(sender Sender, id int64, receiver string) error {
	if err := refuseMachineAddress(receiver, "forward"); err != nil {
		return err
	}
	if err := s.refuseTentedMail(sender, receiver); err != nil {
		return err
	}
	strands, err := s.readStrands()
	if err != nil {
		return err
	}
	return s.do(func() error {
		msg := s.state.messages[id]
		switch {
		case msg == nil:
			return fmt.Errorf("creel: message #%d is no longer in the pool", id)
		case msg.Holder != sender.Name:
			return fmt.Errorf("creel: message #%d is not yours to forward: you do not hold it", id)
		case msg.ChaseOf != 0:
			return fmt.Errorf("creel: message #%d is a chase and cannot be forwarded; way forward: answer it with lym creel post --reply %d \"<text>\", which answers #%d", id, id, msg.ChaseOf)
		case msg.Status != StatusUnread:
			return fmt.Errorf("creel: message #%d is already read and cannot be forwarded", id)
		case receiver == sender.Name:
			return fmt.Errorf("creel: message #%d cannot be forwarded to yourself", id)
		}
		if msg.SendingHub != "" || msg.SendingMachine != "" {
			if _, other := s.otherHub(receiver); other || !isStrandName(receiver) {
				origin := "another hub"
				if msg.SendingMachine != "" {
					origin = "another machine"
				}
				return fmt.Errorf("creel: message #%d came from %s and is forwarded only to a strand of this hub; way forward: post it anew with lym creel post %s \"<text>\"", id, origin, receiver)
			}
		}
		if err := s.checkReceiverLocked(strands, receiver); err != nil {
			return err
		}
		if err := s.writer.append(record{Event: eventForwarded, ID: id, By: sender.Name, To: receiver}); err != nil {
			return err
		}
		return s.deliverMailLocked(id, receiver)
	})
}
