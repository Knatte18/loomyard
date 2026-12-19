// tenting.go judges whether a sender or a receiver of mail runs inside a tent.
// It refuses mail from a tented sender to an untented strand other than an orch of the hub.
// It holds the body bytes a hub's tented senders post to Slack to a daily budget.

package creelengine

import (
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/creelconfig"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/state"
)

// Tenting is the seam through which the daemon learns what it cannot read itself about tenting.
// A nil Tenting reads the hub's switch off and every launch untented, and spends no Slack budget.
type Tenting interface {
	// HubTenting reports whether tenting is on for this hub, under which each strand it launches runs in a tent:
	// the switch on, on a kernel that enforces tenter.
	// While it is on, the identity records place a strand sender and a program or EXTERNAL sender in no strand pane.
	HubTenting() (bool, error)
	// StrandTented reports whether the record of the last launch of strand's session says it ran inside tenter.
	// An orch is read from the run directory its orch state names.
	// A strand whose launch left no record reads untented.
	StrandTented(strand Strand) (bool, error)
	// SlackDailyBytes reads how many body bytes the hub's tented senders may post to Slack in one UTC day.
	SlackDailyBytes() (int64, error)
	// SlackBudgetPath is the state file, outside every tent, that counts those bytes.
	SlackBudgetPath() string
	// RelaunchWayForward names what brings receiver under tenter: the hub's switch and a relaunch of its session.
	RelaunchWayForward(receiver string) string
	// PlacedPanes lists the live panes of the hub's reed server that a strand identity record binds, by pane id and pid.
	// The records lie under the per-user state directory, where no tent writes.
	PlacedPanes() ([]PlacedPane, error)
}

// ErrTentedSlackBudget marks the refusal of a tented sender's post to Slack that would pass the day's byte budget.
// errors.Is matches the refusal against it.
// The Go client returns it for that refusal, with the daemon's message as its text.
var ErrTentedSlackBudget = errors.New("creel: the tented senders' Slack budget of the day is spent")

// ErrTentedSlackBudgetRepeat marks such a refusal after the first of its UTC day; it matches ErrTentedSlackBudget too.
var ErrTentedSlackBudgetRepeat = fmt.Errorf("%w, and a post was refused on it before", ErrTentedSlackBudget)

// codeTentedReceiver is the reason a receiving hub answers for mail a tented strand sent to an untented one.
// The sending daemon reads it and tells its sender the way forward.
const codeTentedReceiver = "tented-receiver"

// tentedDropReason is the journaled reason of mail from another hub or machine dropped by the tented-mail rule.
// A tented sender sent it to an untented strand.
const tentedDropReason = "the sender ran inside a tent and the receiver does not, and creel carries no mail from a tented sender to an untented strand"

// slackBudget is the state file's count of the body bytes the hub's tented senders posted to Slack on Day, a UTC day.
type slackBudget struct {
	Day   string `json:"day"`
	Bytes int64  `json:"bytes"`
	// Refused reports whether a post was refused on Day.
	Refused bool `json:"refused,omitempty"`
}

// SetTenting sets the seam to what the daemon learns about tenting.
// It is called once, before the scheduler starts, and a nil seam judges every launch untented.
func (s *Store) SetTenting(tenting Tenting) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tenting = tenting
}

// senderTentRead names the read the judgement of a sender needs next.
type senderTentRead int

const (
	// senderTentReadNothing says the judgement is made.
	senderTentReadNothing senderTentRead = iota
	// senderTentReadNamespace asks for the network namespace of the sender's process.
	senderTentReadNamespace
	// senderTentReadPane asks for the strand pane the sender's process runs in.
	senderTentReadPane
	// senderTentReadRecord asks for the launch record of that pane.
	senderTentReadRecord
)

// senderTentFacts are what is read so far about whether a sender runs inside a tent.
type senderTentFacts struct {
	// linux says the daemon runs on Linux; tentingSeam says it has a seam that reads launch records.
	linux       bool
	tentingSeam bool

	namespaceRead       bool
	namespaceUnreadable bool
	otherNamespace      bool

	paneRead  bool
	paneFound bool
	// unreadable says why no pane could be told, and is empty when the sender is in none.
	unreadable string

	recordRead       bool
	recordUnreadable bool
	recordTented     bool
}

// judgeSenderTented names the read due next, or answers whether the sender is tented once nothing is due.
func judgeSenderTented(facts senderTentFacts) (next senderTentRead, tented bool) {
	switch {
	case !facts.linux:
		return senderTentReadNothing, false
	case !facts.namespaceRead:
		return senderTentReadNamespace, false
	case facts.namespaceUnreadable || facts.otherNamespace:
		return senderTentReadNothing, true
	case !facts.paneRead:
		return senderTentReadPane, false
	case !facts.paneFound:
		return senderTentReadNothing, facts.unreadable != ""
	case !facts.tentingSeam:
		return senderTentReadNothing, false
	case !facts.recordRead:
		return senderTentReadRecord, false
	}
	return senderTentReadNothing, facts.recordUnreadable || facts.recordTented
}

// senderTented judges whether sender, resolved from peer, runs inside a tent.
// Off Linux no sender is tented.
// A sender whose process lives in another network namespace than the daemon is tented.
// A sender in a strand's pane is tented when that strand's last launch was.
// That holds for the strand itself and for a program or EXTERNAL sender in its pane.
// So a session the hub starts outside tenter, such as its orch, posts untented while the hub's tenting is on.
// A sender in no pane is judged by its namespace alone.
// strands and strandsErr are the hub's strand listing and the error that came with it.
// A namespace or launch record that cannot be read counts as tented.
func (d *daemon) senderTented(peer peerProcess, sender Sender, strands []Strand, strandsErr error) bool {
	facts := senderTentFacts{linux: d.opts.GOOS == "linux", tentingSeam: d.opts.Tenting != nil}
	var pane *Strand
	for {
		next, tented := judgeSenderTented(facts)
		switch next {
		case senderTentReadNothing:
			return tented
		case senderTentReadNamespace:
			other, err := peer.otherNetNamespace()
			if err != nil {
				logger.Warn("creel daemon: the network namespace of a caller cannot be read, so it counts as tented", "pid", peer.pid, "sender", sender.Name, "error", err)
			}
			facts.namespaceRead, facts.namespaceUnreadable, facts.otherNamespace = true, err != nil, other
		case senderTentReadPane:
			pane, facts.unreadable = paneOfPeer(peer.pid, strands, strandsErr, d.opts.ParentPID)
			facts.paneRead, facts.paneFound = true, pane != nil
		case senderTentReadRecord:
			recordTented, err := d.opts.Tenting.StrandTented(*pane)
			if err != nil {
				logger.Warn("creel daemon: the launch record of the pane a caller runs in cannot be read, so it counts as tented", "pane", pane.Name, "sender", sender.Name, "error", err)
			}
			facts.recordRead, facts.recordUnreadable, facts.recordTented = true, err != nil, recordTented
		}
	}
}

// judgeReceiver reports whether receiver is a strand of this hub, and whether the record of its last launch says tented.
// A listed strand is one, and so is an orch of this hub that no strand lists; a program's name is none.
// A record that cannot be read reads untented.
func (s *Store) judgeReceiver(strands []Strand, receiver string) (isStrand, tented bool) {
	strand, listed := findStrand(strands, receiver)
	if !listed {
		if !s.isHubOrchName(receiver) {
			return false, false
		}
		strand = Strand{Name: receiver}
	}
	if s.tenting == nil {
		return true, false
	}
	tented, err := s.tenting.StrandTented(strand)
	if err != nil {
		logger.Warn("creel: the launch record of a receiver cannot be read, so it counts as untented", "receiver", receiver, "error", err)
		return true, false
	}
	return true, tented
}

// relaunchWayForward names what brings receiver under tenter.
func (s *Store) relaunchWayForward(receiver string) string {
	if s.tenting == nil {
		return fmt.Sprintf("relaunch %s under tenter, with tenter on its PATH", receiver)
	}
	return s.tenting.RelaunchWayForward(receiver)
}

// tentedReceiverWayForward names what carries mail from sender, inside a tent, to receiver, an untented strand.
// receiver belongs to another hub or machine, and shortname is the hub of sender.
// No orch starts under tenter, so mail for an orch goes through the orch of sender's hub, which takes tented mail;
// when sender is that orch, the way forward is its relaunch outside tenter.
// Any other receiver is relaunched under tenter by its hub.
func (s *Store) tentedReceiverWayForward(shortname, sender, receiver string) string {
	if !isOrchName(receiver) {
		return fmt.Sprintf("the receiving hub's operator or orch must %s, then post it again", s.relaunchWayForward(receiver))
	}
	hubOrch := agentname.Name{Shortname: shortname, Role: agentname.RoleOrch}.String()
	if sender == hubOrch {
		return fmt.Sprintf("no orch starts under tenter, so relaunch %s outside tenter, then post it again", sender)
	}
	return fmt.Sprintf("post the text to %s, the orch of your hub, which takes a tented sender's mail, and ask it to carry the text to %s: lym creel post %s \"<text>\"",
		hubOrch, receiver, hubOrch)
}

// tentedSendFacts are what is read so far about a send and the tented-mail rule.
type tentedSendFacts struct {
	senderTented bool
	// receiverRead says isStrand and tented hold the receiver's answers.
	receiverRead bool
	isStrand     bool
	tented       bool
}

// judgeTentedSend asks for the receiver to be read, or refuses a tented sender's mail to an untented strand.
// wayForward is called only to word a refusal.
func judgeTentedSend(facts tentedSendFacts, sender, receiver string, wayForward func(receiver string) string) (readReceiver bool, err error) {
	switch {
	case !facts.senderTented:
		return false, nil
	case !facts.receiverRead:
		return true, nil
	case !facts.isStrand || facts.tented:
		return false, nil
	}
	return false, fmt.Errorf("creel: %s runs inside a tent and %s does not, and creel carries no mail from a tented sender to an untented strand; nothing was posted; way forward: %s",
		sender, receiver, wayForward(receiver))
}

// refuseTentedReceiver refuses mail from a tented sender to receiver when receiver is an untented strand of this hub.
// A program of the hub is no strand, so mail to it passes.
// wayForward words what the refusal tells the sender to do about receiver.
func (s *Store) refuseTentedReceiver(sender Sender, receiver string, wayForward func(receiver string) string) error {
	facts := tentedSendFacts{senderTented: sender.Tented}
	readReceiver, err := judgeTentedSend(facts, sender.Name, receiver, wayForward)
	if !readReceiver {
		return err
	}
	strands, err := s.readStrands()
	if err != nil {
		return err
	}
	facts.receiverRead = true
	facts.isStrand, facts.tented = s.judgeReceiver(strands, receiver)
	_, err = judgeTentedSend(facts, sender.Name, receiver, wayForward)
	return err
}

// takesTentedMail reports whether receiver is an orch of this hub, a numbered one included.
// Such an orch takes a tented sender's mail: it runs unconfined by design, and a tented run agent asks and answers it.
func (s *Store) takesTentedMail(receiver string) bool {
	name, err := agentname.Parse(receiver)
	return err == nil && name.Shortname == s.geom.Shortname && isOrchName(receiver)
}

// postAsMailWayForward names the post that carries a tented sender's text, or its ask for a command, to receiver.
// receiver is an orch of the hub.
func postAsMailWayForward(receiver string) string {
	return fmt.Sprintf("send it as mail, which creel carries to an orch of the hub: lym creel post %s \"<text>\"", receiver)
}

// refuseTentedInject refuses a tented sender's inject into receiver when receiver is an untented strand of this hub.
// No orch starts under tenter, so the refusal of an inject into an orch of the hub names a post to it as the way forward.
func (s *Store) refuseTentedInject(sender Sender, receiver string) error {
	wayForward := s.relaunchWayForward
	if s.takesTentedMail(receiver) {
		wayForward = postAsMailWayForward
	}
	return s.refuseTentedReceiver(sender, receiver, wayForward)
}

// refuseTentedMail refuses a tented sender's post, reply or forward to receiver, an untented strand of this hub.
// Mail to an orch of this hub passes.
func (s *Store) refuseTentedMail(sender Sender, receiver string) error {
	if s.takesTentedMail(receiver) {
		return nil
	}
	return s.refuseTentedReceiver(sender, receiver, s.relaunchWayForward)
}

// checkLocalSend runs the checks of a post or reply from sender to receiver, a name of this hub.
// They run before anything is stored.
// It refuses a tented sender's mail to an untented strand other than an orch of this hub.
// It runs the Slack relay check.
// Last it counts a tented sender's mail to the relay's program against the hub's daily Slack budget;
// a caller whose mail is then not stored gives the count back.
// It answers the relay's state as the relay check does.
func (s *Store) checkLocalSend(sender Sender, receiver, body string) (*bool, error) {
	if err := s.refuseTentedMail(sender, receiver); err != nil {
		return nil, err
	}
	relayLive, err := s.slackRelayCheck(sender, receiver)
	if err != nil {
		return nil, err
	}
	if s.isSlackRelay(receiver) {
		if err := s.spendSlackBudget(sender, body); err != nil {
			return nil, err
		}
	}
	return relayLive, nil
}

// isSlackRelay reports whether receiver is the program of this hub's Slack relay.
func (s *Store) isSlackRelay(receiver string) bool {
	relay, err := agentname.FormatProgram(s.geom.Shortname, BridgeProgram)
	return err == nil && receiver == relay
}

// refundRelayPost gives back what was counted for body, a send to receiver that was refused or failed unstored.
// Only a send to this hub's Slack relay program was counted.
func (s *Store) refundRelayPost(sender Sender, receiver, body string) {
	if s.isSlackRelay(receiver) {
		s.refundSlackBudget(sender, body)
	}
}

// refundSlackBudget takes body, which was counted and then not stored, off the budget's count of the current UTC day.
// A count of an earlier day stays as it is.
// A refund that cannot be written is logged at Warn and leaves the bytes counted.
func (s *Store) refundSlackBudget(sender Sender, body string) {
	if !sender.Tented || s.tenting == nil {
		return
	}
	path := s.tenting.SlackBudgetPath()
	day := journalDay(s.clock.Now())
	err := state.UpdateJSON(path, path+".lock", func(budget slackBudget, _ bool) (slackBudget, error) {
		if budget.Day == day {
			budget.Bytes = max(budget.Bytes-int64(len(body)), 0)
		}
		return budget, nil
	})
	if err != nil {
		logger.Warn("creel: the bytes of a post that was not stored could not be taken off the tented senders' Slack budget", "sender", sender.Name, "path", path, "error", err)
	}
}

// judgeSlackBudget counts a post of size bytes against budget for day, and answers the count to store.
// A count of another day starts afresh.
// A post that would pass limit is counted by nothing, marks the day refused and is refused, naming key.
func judgeSlackBudget(budget slackBudget, day string, size, limit int64, key string) (slackBudget, error) {
	if budget.Day != day {
		budget = slackBudget{Day: day}
	}
	if budget.Bytes+size <= limit {
		budget.Bytes += size
		return budget, nil
	}
	sentinel := ErrTentedSlackBudget
	if budget.Refused {
		sentinel = ErrTentedSlackBudgetRepeat
	}
	budget.Refused = true
	return budget, &codedRefusal{
		message: fmt.Sprintf("creel: this post's %d bytes would bring the hub's tented senders past the %d bytes %s lets them post to Slack on %s, of which %d are spent; nothing was posted; way forward: the operator raises %s, or the hub waits for the next UTC day",
			size, limit, key, day, budget.Bytes, key),
		sentinel: sentinel,
	}
}

// spendSlackBudget counts body, which a tented sender posts to Slack, against the hub's budget of the UTC day.
// It refuses a post that would pass the budget, counting none of it.
// The first refusal of a day matches ErrTentedSlackBudget, and each later one ErrTentedSlackBudgetRepeat.
// An untented sender, and a store without the tenting seam, count nothing.
func (s *Store) spendSlackBudget(sender Sender, body string) error {
	if !sender.Tented || s.tenting == nil {
		return nil
	}
	key := creelconfig.KeyName(creelconfig.TentedSlackDailyBytesKey)
	limit, err := s.tenting.SlackDailyBytes()
	if err != nil {
		return fmt.Errorf("creel: read %s: %w; nothing was posted", key, err)
	}
	path := s.tenting.SlackBudgetPath()
	day := journalDay(s.clock.Now())
	size := int64(len(body))
	var refusal error
	err = state.UpdateJSON(path, path+".lock", func(budget slackBudget, _ bool) (slackBudget, error) {
		var next slackBudget
		next, refusal = judgeSlackBudget(budget, day, size, limit, key)
		return next, nil
	})
	if err != nil {
		return fmt.Errorf("creel: count the post against the tented senders' Slack budget in %s: %w; nothing was posted", path, err)
	}
	return refusal
}
