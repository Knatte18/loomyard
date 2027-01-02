// crosshub.go implements the sending half of mail across hubs.
// It names other hubs, refuses verbs that stay inside one hub, and posts a strand's mail to another hub's strand.
// It also journals a strand's reply to mail from another hub.

package creelengine

import (
	"fmt"
	"math"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentname"
)

// otherHub answers the shortname of the hub name belongs to when that is not this hub's.
// A name that is neither a strand's nor a program's is no name of another hub.
func (s *Store) otherHub(name string) (string, bool) {
	if parsed, err := agentname.Parse(name); err == nil {
		return parsed.Shortname, parsed.Shortname != s.geom.Shortname
	}
	if shortname, _, err := agentname.ParseProgram(name); err == nil {
		return shortname, shortname != s.geom.Shortname
	}
	return "", false
}

// refuseOtherHub refuses verb for a receiver that names another hub or another machine.
// It answers nil for every other name.
// It looks up no other hub, so it holds for a daemon that serves no other hub too.
func (s *Store) refuseOtherHub(receiver, verb string) error {
	if err := refuseMachineAddress(receiver, verb); err != nil {
		return err
	}
	if _, other := s.otherHub(receiver); !other {
		return nil
	}
	return fmt.Errorf("creel: %s is a name of another hub, and %s stays inside one hub; way forward: lym creel post %s \"<text>\"", receiver, verb, receiver)
}

// longestRepositoryName is the longest GitHub owner/repo name: a 39-character owner and a 100-character repository.
var longestRepositoryName = strings.Repeat("o", 39) + "/" + strings.Repeat("r", 100)

// widestStampedLine renders the longest line a message from sender from with body can take.
// It measures an untrusted message.
func widestStampedLine(from, body string) string {
	return MessageLine(Message{
		ID: math.MaxInt64, From: from, Body: body, ExpectReply: true,
		SendingHub: "hub", SendingRepository: longestRepositoryName, Trusted: false,
	})
}

// validateStampedLine returns nil when body is not empty and its stamped line fits the cap.
func validateStampedLine(from, body string) error {
	if err := validateBodyPresent(body); err != nil {
		return err
	}
	if widest := widestStampedLine(from, body); len(widest) > boundaryClaimBudget {
		return lineOverBudget(widest)
	}
	return nil
}

// postOtherHub journals a strand's post to a strand of the hub shortname as an outbound message in this hub's journal.
// It answers the id of that message and the wait opts ask for.
// The sender and the receiver must be strands, shortname must resolve to one hub,
// the body must not be blank, and its stamped line must fit the cap.
// Nothing is delivered here.
func (s *Store) postOtherHub(sender Sender, receiver, shortname, body string, opts PostOptions) (PostResult, error) {
	if sender.Kind != KindStrand {
		return PostResult{}, fmt.Errorf("creel: only a strand posts to another hub, and %s is none; way forward: post from a strand pane, or run lym creel post from the receiving hub's directory", sender.Name)
	}
	if _, err := agentname.Parse(receiver); err != nil {
		return PostResult{}, fmt.Errorf("creel: %s is a program or EXTERNAL name of another hub, and only a strand of another hub takes mail; way forward: post to a strand of that hub, such as %s:orch", receiver, shortname)
	}
	hubPath, err := s.hubs.Lookup(shortname)
	if err != nil {
		return PostResult{}, err
	}
	if err := validateStampedLine(sender.Name, body); err != nil {
		return PostResult{}, err
	}
	var posted PostResult
	err = s.do(func() error {
		posted.ID = s.state.newID()
		if err := s.writer.append(record{
			Event: eventOutbound, ID: posted.ID, From: sender.Name, To: receiver, ReceivingHub: hubPath,
			Kind: kindMail, Body: body, ExpectReply: opts.ExpectReply || opts.Wait,
		}); err != nil {
			return err
		}
		s.wakeOutboundLocked(shortname)
		var err error
		switch {
		case opts.Wait:
			posted.Waiter, err = s.addWaiterLocked(waitKey{kind: waitReply, id: posted.ID})
		case opts.AwaitDelivery:
			posted.Waiter, err = s.addWaiterLocked(waitKey{kind: waitDelivery, id: posted.ID})
		}
		return err
	})
	return posted, err
}

// replyOtherHubLocked journals sender's reply to original as an outbound message to the strand that sent it.
// original is a message from another hub, and answers is the local id the reply answers.
// The reply names the strand original was delivered to,
// except when sender is that strand: the field is then left empty,
// so an asking hub that does not know the field still confirms the reply.
// text must not be blank, and its stamped line must fit the cap.
// It wakes delivery to the sending hub and answers the id of the new message.
func (s *Store) replyOtherHubLocked(sender Sender, original *Message, answers int64, text string) (int64, error) {
	if err := validateStampedLine(sender.Name, text); err != nil {
		return 0, err
	}
	deliveredTo := ""
	if original.DeliveredTo != sender.Name {
		deliveredTo = original.DeliveredTo
	}
	id := s.state.newID()
	if err := s.writer.append(record{
		Event: eventOutbound, ID: id, From: sender.Name, To: original.From, ReceivingHub: original.SendingHub,
		Kind: kindReply, Body: text, ReplyTo: original.SendingID, Answers: answers, DeliveredTo: deliveredTo,
	}); err != nil {
		return 0, err
	}
	s.wakeOutboundLocked(hubOf(original.From))
	return id, nil
}
