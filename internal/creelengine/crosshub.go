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
// It needs no lookup of other hubs, so it holds for a daemon that serves no other hub too.
func (s *Store) refuseOtherHub(receiver, verb string) error {
	if err := refuseMachineAddress(receiver, verb); err != nil {
		return err
	}
	if _, other := s.otherHub(receiver); !other {
		return nil
	}
	return fmt.Errorf("creel: %s is a name of another hub, and %s stays inside one hub; way forward: lym creel post %s \"<text>\"", receiver, verb, receiver)
}

// longestRepositoryName is the longest owner/repo GitHub allows: a 39-character owner and a 100-character repository.
var longestRepositoryName = strings.Repeat("o", 39) + "/" + strings.Repeat("r", 100)

// widestStampedLine renders the longest line a message from sender from with body can take.
// It uses the marked form with the longer, untrusted stamp, led by the longest repository name.
func widestStampedLine(from, body string) string {
	return MessageLine(Message{
		ID: math.MaxInt64, From: from, Body: body, ExpectReply: true,
		SendingHub: "hub", SendingRepository: longestRepositoryName, Trusted: false,
	})
}

// validateStampedLine refuses an empty body and one whose stamped line does not fit one hook delivery.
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
// The message carries whether the sender runs inside a tent, which the receiving hub judges.
// It answers the id of that message.
// It refuses a non-strand sender or receiver, a shortname that does not resolve to one hub, and a line over the cap.
// Nothing is delivered here.
func (s *Store) postOtherHub(sender Sender, receiver, shortname, body string, opts PostOptions) (int64, *Waiter, error) {
	if sender.Kind != KindStrand {
		return 0, nil, fmt.Errorf("creel: only a strand posts to another hub, and %s is none; way forward: post from a strand pane, or run lym creel post from the receiving hub's directory", sender.Name)
	}
	if _, err := agentname.Parse(receiver); err != nil {
		return 0, nil, fmt.Errorf("creel: %s is a program or EXTERNAL name of another hub, and only a strand of another hub takes mail; way forward: post to a strand of that hub, such as %s:orch", receiver, shortname)
	}
	hubPath, err := s.hubs.Lookup(shortname)
	if err != nil {
		return 0, nil, err
	}
	if err := validateStampedLine(sender.Name, body); err != nil {
		return 0, nil, err
	}
	var (
		id     int64
		waiter *Waiter
	)
	err = s.do(func() error {
		id = s.state.newID()
		if err := s.writer.append(record{
			Event: eventOutbound, ID: id, From: sender.Name, To: receiver, ReceivingHub: hubPath,
			Kind: kindMail, Body: body, ExpectReply: opts.ExpectReply || opts.Wait, Tented: sender.Tented,
		}); err != nil {
			return err
		}
		s.wakeOutboundLocked(hubPath)
		if opts.Wait {
			var err error
			waiter, err = s.addWaiterLocked(waitKey{kind: waitReply, id: id})
			return err
		}
		return nil
	})
	return id, waiter, err
}

// replyOtherHubLocked journals sender's reply to original as an outbound message to the strand that sent it.
// original is a message from another hub, and answers is the local id the reply answers.
// A reply from a strand the message was forwarded to names the strand the message was delivered to;
// the delivered-to strand's own reply leaves it empty, so an asking hub that does not know the field confirms it.
// It refuses a line over the cap, wakes the delivery to the sending hub, and answers the id of the new message.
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
		Kind: kindReply, Body: text, ReplyTo: original.SendingID, Answers: answers, DeliveredTo: deliveredTo, Tented: sender.Tented,
	}); err != nil {
		return 0, err
	}
	s.wakeOutboundLocked(original.SendingHub)
	return id, nil
}
