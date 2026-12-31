// machinemail.go implements the carriers' verbs over mail to another machine, and creel's hour on that mail.
// A carrier takes the pending messages, reports why it holds one and settles each as delivered or returned.
// Every message still unsettled an hour after its post is returned, whether or not a carrier runs.

package creelengine

import (
	"cmp"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/operatorcommand"
)

// BridgeProgram is the program name of the bridge carrier, which the hub's shortname leads as `<shortname>:SLACK`.
// It is one of the two carriers that take, report on, settle and deliver mail across machines.
const BridgeProgram = "SLACK"

// PeerProgram is the program name of the peer carrier, which the hub's shortname leads as `<shortname>:PEER`.
// It is the other carrier: it takes the mail to a machine a peer link reaches and delivers the mail such a link brings.
const PeerProgram = "PEER"

// The verbs a carrier sends creel about mail to another machine.
const (
	// VerbMachineTake asks for the pending machine-outbound messages, oldest first.
	VerbMachineTake = "machine-take"
	// VerbMachineReport tells creel why the carrier holds a message.
	VerbMachineReport = "machine-report"
	// VerbMachineSettle settles a message as delivered to the other machine or as returned.
	VerbMachineSettle = "machine-settle"
)

// MachineUnsettled is the reason of a message that came back at its hour with no hold reason ever reported.
const MachineUnsettled = "bridge-unsettled"

// MachinePeerRefused leads the reason of a message returned because the receiving machine's creel refused it over a link.
// The refusal that machine gave follows it, after a colon.
const MachinePeerRefused = "peer-refused"

// The hold reasons the bridge carrier reports, whose return notice names what clears them.
const (
	holdPeerUnapproved  = "peer-unapproved"
	holdBridgeNameTaken = "bridge-name-taken"
	holdBridgeArchived  = "bridge-archived"
	holdButtonOff       = "button-off"
)

// machineHourFloor is the shortest timer set before the next check for messages past their hour.
const machineHourFloor = time.Second

// MachineOutbound is a pending message to an orch of another machine.
type MachineOutbound struct {
	ID int64 `json:"id"`
	// From is the local orch and To the full <machine>::<name> address of the receiving orch.
	From             string `json:"from"`
	To               string `json:"to"`
	ReceivingMachine string `json:"receiving_machine"`
	Body             string `json:"body"`
	// ReplyTo is the id the other machine gave the message this one answers, 0 for mail.
	ReplyTo int64 `json:"reply_to,omitempty"`
	// DeliveredTo is the local orch the answered message was delivered to, carried in the envelope.
	// Only a reply from an orch that message was forwarded to sets it.
	DeliveredTo string    `json:"delivered_to,omitempty"`
	ExpectReply bool      `json:"expect_reply,omitempty"`
	Posted      time.Time `json:"posted"`
}

// requireMachineCarrier refuses a sender other than this hub's two carrier programs.
// They are `<shortname>:SLACK` and `<shortname>:PEER`.
// A scoped `<shortname>:<slug>:SLACK` is refused, and so is a scoped PEER.
// verb names what the sender tried to do with mail across machines.
func (s *Store) requireMachineCarrier(sender Sender, verb string) error {
	relay, err := agentname.FormatProgram(s.geom.Shortname, BridgeProgram)
	if err != nil {
		return fmt.Errorf("creel: cannot name the bridge program: %w", err)
	}
	peer, err := agentname.FormatProgram(s.geom.Shortname, PeerProgram)
	if err != nil {
		return fmt.Errorf("creel: cannot name the peer program: %w", err)
	}
	if sender.Kind == KindProgram && (sender.Name == relay || sender.Name == peer) {
		return nil
	}
	return fmt.Errorf("creel: only %s or %s may %s bridge mail, and %s is neither; way forward: post to another machine with lym creel post <machine>::<name> \"<text>\"",
		relay, peer, verb, sender.Name)
}

// machineEntryLocked returns the machine-outbound message id, or a refusal naming the id when creel holds none.
func (s *Store) machineEntryLocked(id int64) (*outboundEntry, error) {
	entry := s.state.outbound[id]
	if entry == nil || entry.ReceivingMachine == "" {
		return nil, fmt.Errorf("creel: no machine-outbound message #%d is held; way forward: take again; creel no longer holds that message", id)
	}
	return entry, nil
}

// pendingMachineLocked returns the machine-outbound messages not yet settled, oldest first.
func (s *Store) pendingMachineLocked() []*outboundEntry {
	var pending []*outboundEntry
	for _, entry := range s.state.outbound {
		if entry.ReceivingMachine != "" && entry.State == outboundPending {
			pending = append(pending, entry)
		}
	}
	sort.Slice(pending, func(i, j int) bool { return pending[i].ID < pending[j].ID })
	return pending
}

// returnDueMachineLocked returns every pending message whose hour has passed.
// The return carries the message's last hold reason, or MachineUnsettled when it has none.
// It answers the messages still pending, oldest first.
func (s *Store) returnDueMachineLocked(listing strandListing) ([]*outboundEntry, error) {
	now := s.clock.Now()
	var remaining []*outboundEntry
	for _, entry := range s.pendingMachineLocked() {
		if now.Before(entry.Posted.Add(outboundDeadline)) {
			remaining = append(remaining, entry)
			continue
		}
		if err := s.returnMachineLocked(entry, cmp.Or(entry.HoldReason, MachineUnsettled), listing); err != nil {
			return nil, err
		}
	}
	return remaining, nil
}

// TakeMachineOutbound returns the pending machine-outbound messages, oldest first.
// A message whose hour has passed is returned first and never handed out.
// The sender must be a carrier's program,
// and every call gets every pending message.
func (s *Store) TakeMachineOutbound(sender Sender) ([]MachineOutbound, error) {
	if err := s.requireMachineCarrier(sender, "take"); err != nil {
		return nil, err
	}
	listing := s.listStrands()
	var taken []MachineOutbound
	err := s.do(func() error {
		remaining, err := s.returnDueMachineLocked(listing)
		if err != nil {
			return err
		}
		for _, entry := range remaining {
			taken = append(taken, MachineOutbound{
				ID: entry.ID, From: entry.From, To: entry.To, ReceivingMachine: entry.ReceivingMachine, Body: entry.Body,
				ReplyTo: entry.ReplyTo, DeliveredTo: entry.DeliveredTo, ExpectReply: entry.ExpectReply, Posted: entry.Posted,
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return taken, nil
}

// ReportMachineHold records why a carrier holds the pending machine-outbound message id.
// It records the reason only when it differs from the last one, and changes nothing for a settled message.
// The id must name a held machine-outbound message,
// and the sender must be a carrier's program.
func (s *Store) ReportMachineHold(sender Sender, id int64, reason string) error {
	if err := s.requireMachineCarrier(sender, "report"); err != nil {
		return err
	}
	return s.do(func() error {
		entry, err := s.machineEntryLocked(id)
		if err != nil {
			return err
		}
		if entry.State != outboundPending || entry.HoldReason == reason {
			return nil
		}
		return s.writer.append(record{Event: eventMachineHeld, ID: id, Reason: reason})
	})
}

// SettleMachineDelivered journals that a carrier delivered the machine-outbound message id.
// slackTS is the timestamp of the post `BridgeProgram` made.
// It is empty when `PeerProgram` delivered the message, which posts nothing.
// A message the store returned because the receiving machine refused it stays returned.
// Any other message the store already returned is settled delivered all the same,
// and its sender is told in a late notice.
// A message already delivered is left alone.
// The id must name a held machine-outbound message,
// and the sender must be a carrier's program.
func (s *Store) SettleMachineDelivered(sender Sender, id int64, slackTS string) error {
	if err := s.requireMachineCarrier(sender, "settle"); err != nil {
		return err
	}
	listing := s.listStrands()
	return s.do(func() error {
		entry, err := s.machineEntryLocked(id)
		if err != nil {
			return err
		}
		if entry.State == outboundDelivered {
			return nil
		}
		wasReturned := entry.State == outboundReturned
		if wasReturned && strings.HasPrefix(entry.Reason, MachinePeerRefused) {
			return nil
		}
		if err := s.writer.append(record{Event: eventMachineDelivered, ID: id, SlackTS: slackTS}); err != nil {
			return err
		}
		if wasReturned {
			body := fmt.Sprintf("Message #%d to %s, which came back at its hour, did reach the other machine; see: lym creel log --id %d", id, entry.To, id)
			if err := s.postNoticeLocked(record{To: entry.From, Body: body}, listing); err != nil {
				logger.Warn("creel machine mail: could not post the notice of a late delivery", "id", id, "sender", entry.From, "error", err)
			}
		}
		return nil
	})
}

// SettleMachineReturned settles the pending machine-outbound message id as returned, with the carrier's reason.
// A message already settled is left alone.
// The id must name a held machine-outbound message,
// and the sender must be a carrier's program.
func (s *Store) SettleMachineReturned(sender Sender, id int64, reason string) error {
	if err := s.requireMachineCarrier(sender, "settle"); err != nil {
		return err
	}
	listing := s.listStrands()
	return s.do(func() error {
		entry, err := s.machineEntryLocked(id)
		if err != nil {
			return err
		}
		if entry.State != outboundPending {
			return nil
		}
		return s.returnMachineLocked(entry, reason, listing)
	})
}

// returnMachineLocked records that the pending machine-outbound message entry came back for reason.
// The message's reply wait is answered as returned,
// and its sender is told in a notice.
// A failed notice is only logged;
// the return stands.
func (s *Store) returnMachineLocked(entry *outboundEntry, reason string, listing strandListing) error {
	if err := s.writer.append(record{Event: eventMachineReturned, ID: entry.ID, Reason: reason}); err != nil {
		return err
	}
	s.answerLocked(waitKey{kind: waitReply, id: entry.ID}, Outcome{Kind: OutcomeReturned, Message: entry.message()})
	if err := s.noticeReturnedLocked(entry.ID, entry.From, entry.To, entry.ReceivingMachine, reason, listing); err != nil {
		logger.Warn("creel machine mail: could not post the notice of a returned message", "id", entry.ID, "sender", entry.From, "error", err)
	}
	return nil
}

// machineHoldWayForward words what clears the reason a message to orchs of machine came back.
// The reason is a hold reason the bridge carrier reported, or MachineUnsettled when it reported none.
// It may also be a refusal the other machine gave over a link, which MachinePeerRefused leads.
// Posting again only holds the message again until a hold is cleared.
func machineHoldWayForward(reason, machine string) string {
	const holdsAgain = ", since posting again only holds the message again until then"
	if strings.HasPrefix(reason, MachinePeerRefused) {
		return fmt.Sprintf("act on the refusal of %s that the reason quotes", machine)
	}
	switch reason {
	case MachineUnsettled:
		return "ask the operator to check that this hub's slack relay runs, that a slack button of this hub is on " +
			"and that no other hub of this machine has this hub's shortname" + holdsAgain + "; " + peerLinkWayForward(machine)
	case holdPeerUnapproved:
		approve := operatorcommand.Command{Verb: operatorcommand.Approve, Machine: machine}
		return fmt.Sprintf("ask the operator to type `%s` in an orch channel of this machine%s", approve, holdsAgain)
	case holdBridgeNameTaken, holdBridgeArchived:
		return "act on the relay notice in your orch's Slack channel" + holdsAgain
	case holdButtonOff:
		return "ask the operator to turn your slack button on" + holdsAgain + "; " + peerLinkWayForward(machine)
	}
	return fmt.Sprintf("act on the relay notice for %s in your orch's Slack channel, or, with no such notice there, "+
		"ask the operator to check this hub's slack relay and its Slack tokens%s; %s", reason, holdsAgain, peerLinkWayForward(machine))
}

// peerLinkWayForward words the peer-link steps that carry mail to orchs of machine without the bridge carrier.
// It is fixed text, since no meeting record is read when a message comes back.
// The steps name what to do for each state the link to machine can be in.
func peerLinkWayForward(machine string) string {
	return fmt.Sprintf("or, over the peer link, which needs no Slack: run `lym peer start` here, "+
		"which starts this machine's peer service unless it runs. "+
		"Then check with `lym peer list` that the link to %[1]s is linked and takes mail. "+
		"When it is not linked, do what `lym peer list` shows; with %[1]s not listed, the operator runs `lym peer join` here and on %[1]s "+
		"from a shell outside any lym session, and has %[1]s on with its peer service started by `lym peer start` there. "+
		"When it is linked but takes no mail, update lym on both machines, "+
		"and the operator stops a peer service whose binary predates peer mail, through its unit or its process, and runs `lym peer start`. "+
		"When it is linked and takes mail, ask the operator of %[1]s to check that the hub the address's shortname names is live there, "+
		"that its creel daemon runs and that no other hub there has the same shortname; "+
		"the log of the peer service there names why a letter is not delivered", machine)
}

// SetMachineHook sets the function called when a message to another machine is recorded.
// The hook runs after the store's mutex is released, so it may call back into the store.
func (s *Store) SetMachineHook(hook func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.machineHook = hook
}

// returnDueMachine returns every pending machine-outbound message whose hour has passed.
// It answers the earliest hour still pending, and false when none is.
func (s *Store) returnDueMachine() (time.Time, bool, error) {
	listing := s.listStrands()
	var (
		next    time.Time
		pending bool
	)
	err := s.do(func() error {
		remaining, err := s.returnDueMachineLocked(listing)
		if err != nil {
			return err
		}
		for _, entry := range remaining {
			if due := entry.Posted.Add(outboundDeadline); !pending || due.Before(next) {
				next, pending = due, true
			}
		}
		return nil
	})
	return next, pending, err
}

// wakeMachineHour wakes the machine hour check once a message to another machine is recorded.
func (s *Scheduler) wakeMachineHour() {
	select {
	case s.machineWake <- struct{}{}:
	default:
	}
}

// machineHourLoop returns each machine-outbound message still unsettled an hour after its post,
// and runs until the scheduler stops.
func (s *Scheduler) machineHourLoop() {
	defer s.wg.Done()
	retry := machineHourFloor
	for {
		var timer <-chan time.Time
		next, pending, err := s.store.returnDueMachine()
		switch {
		case err != nil:
			logger.Warn("creel machine mail: could not return the messages past their hour, so it is tried again", "error", err)
			timer = s.clock.After(retry)
			retry = min(retry*2, outboundRetryCeiling)
		case pending:
			retry = machineHourFloor
			timer = s.clock.After(max(next.Sub(s.clock.Now()), machineHourFloor))
		default:
			retry = machineHourFloor
		}
		select {
		case <-timer:
		case <-s.machineWake:
		case <-s.stop:
			return
		}
	}
}
