// reply.go implements the reply verb: the answer to a held or read message, routed back to its sender,
// and the checks a reply runs before it takes the store's lock.

package creelengine

import "fmt"

// ReplyWith posts text as an answer to message id, addressed to the original sender, and answers what the reply did.
// The caller must hold or have read the message.
// A reply to an EXTERNAL sender is handed to the wait registered on id, and journaled undelivered when none is.
// A reply to a chase answers the message the chase chases, and only from that message's holder.
// A reply to a message from another hub posts nothing here;
// it is journaled as an outbound message to the sending strand.
// A reply from a strand the message was forwarded to also names the strand the message was delivered to.
// A reply to a message from another machine runs the checks of a post to another machine first.
// It is journaled as a machine-outbound message to the sending orch.
// The line is validated with the longer stamped length, and the original message is marked replied.
// A sender notice from creel takes no reply, since creel holds no mailbox.
// A reply to mail from this hub's Slack relay program runs the check of a post to that program,
// so it is refused with nothing stored when the relay would drop it, and its result carries the relay's state.
func (s *Store) ReplyWith(sender Sender, id int64, text string) (PostResult, error) {
	repliedTo, relayLive, err := s.relayReplyCheck(sender, id, text)
	if err != nil {
		return PostResult{}, err
	}
	var replyID int64
	err = s.do(func() error {
		original, err := s.repliedMessageLocked(sender, id)
		if err != nil {
			return err
		}
		id := original.ID
		if original.SendingHub != "" {
			var err error
			replyID, err = s.replyOtherHubLocked(sender, original, id, text)
			return err
		}
		if original.SendingMachine != "" {
			var err error
			replyID, err = s.replyAcrossMachinesLocked(sender, original, id, text)
			return err
		}
		validate := validateBody
		if !isExternalName(original.From) {
			validate = func(text string) error { return validateLine(sender.Name, text) }
		}
		if err := validate(text); err != nil {
			return err
		}
		if replyID, err = s.appendPostedLocked(sender, record{To: original.From, Kind: kindReply, Body: text, ReplyTo: id}); err != nil {
			return err
		}
		reply := *s.state.messages[replyID]
		if !isExternalName(original.From) {
			// A strand's or program's wait ends with the reply, which still reaches it as mail.
			s.answerLocked(waitKey{kind: waitReply, id: id}, Outcome{Kind: OutcomeReply, Message: reply})
			return s.deliverMailLocked(replyID, original.From)
		}
		if s.answerLocked(waitKey{kind: waitReply, id: id}, Outcome{Kind: OutcomeReply, Message: reply}) > 0 {
			return s.writer.append(record{Event: eventDelivered, ID: replyID})
		}
		return s.writer.append(record{Event: eventUndelivered, ID: replyID})
	})
	if err != nil {
		s.refundRelayPost(sender, repliedTo, text)
	}
	replied := PostResult{ID: replyID}
	if err == nil && relayLive != nil {
		replied.noteRelay(repliedTo, *relayLive)
	}
	return replied, err
}

// repliedMessageLocked returns the message a reply by sender to message id answers.
// That is the message itself, or for a chase the message the chase chases.
// It refuses a message that is gone, one sender does not hold, and a creel notice.
func (s *Store) repliedMessageLocked(sender Sender, id int64) (*Message, error) {
	original := s.state.messages[id]
	if original == nil {
		return nil, fmt.Errorf("creel: message #%d is no longer in the pool", id)
	}
	if original.Holder != sender.Name {
		return nil, fmt.Errorf("creel: message #%d is not yours to reply to: you neither hold nor have read it", id)
	}
	if original.ChaseOf != 0 {
		chased := s.state.messages[original.ChaseOf]
		if chased == nil {
			return nil, fmt.Errorf("creel: message #%d chases #%d, which is no longer in the pool", id, original.ChaseOf)
		}
		if chased.Holder != sender.Name {
			return nil, fmt.Errorf("creel: message #%d chases #%d, which %s holds now; way forward: the strand that holds #%d answers it, as lym creel log --id %d shows", id, chased.ID, chased.Holder, chased.ID, chased.ID)
		}
		return chased, nil
	}
	if isChaserName(original.From) {
		return nil, fmt.Errorf("creel: message #%d is a creel notice and takes no reply; way forward: post to the strand it names with lym creel post <strand> \"<text>\"", id)
	}
	return original, nil
}

// relayReplyCheck runs the checks of a post to the receiver for a reply by sender to message id, whose text is text.
// It runs before the reply takes the store's lock.
// The checks read files, so they run with no lock held.
// It answers the receiver the reply goes to and the relay's state, nil unless that receiver is this hub's relay program.
// The receiver is the original sender, or for a chase the sender of the message the chase chases.
// A reply to a message that takes none from sender is refused here, before anything is counted for it.
// A message from another hub or machine answers nil, and the reply itself routes it.
func (s *Store) relayReplyCheck(sender Sender, id int64, text string) (string, *bool, error) {
	s.mu.Lock()
	original, err := s.repliedMessageLocked(sender, id)
	receiver := ""
	if err == nil && original.SendingHub == "" && original.SendingMachine == "" {
		receiver = original.From
	}
	s.mu.Unlock()
	if err != nil {
		return "", nil, err
	}
	live, err := s.checkLocalSend(sender, receiver, text)
	return receiver, live, err
}
