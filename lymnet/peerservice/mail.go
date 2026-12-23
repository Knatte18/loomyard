// mail.go carries the host's letters between the orchs of two machines over an open link, and their answers.

package peerservice

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netlog"
	"github.com/Knatte18/lymnet/peerengine"
)

// mailPollBase is the wait before a link looks for letters again after a round that sent or answered one.
const mailPollBase = 2 * time.Second

// mailPollCeiling is the longest wait between two looks for letters, which an idle link doubles up to.
const mailPollCeiling = 30 * time.Second

// mailResend is how long a letter the peer has not answered waits before the link sends it again.
const mailResend = time.Minute

// mailRoundFloor is the least time between the starts of two rounds of mail on a link.
const mailRoundFloor = time.Second

// mailPerRound is the most letters a link sends in one round.
const mailPerRound = 8

// mailBurst is how many letters and answers the peer may send at once.
const mailBurst = 64

// mailPerSecond is how many letters and answers a second the peer may send past the burst.
// A side sends at most mailPerRound letters a round, in rounds a mailRoundFloor apart.
// It sends one answer per letter the other side sent, so a side that keeps those bounds stays within it.
const mailPerSecond = 2 * mailPerRound

// MachineMail is the host's mail between the orchs of this machine and those of its peers.
// The host implements it, and the peer service carries its letters over each link whose peer takes mail.
// A letter is named by its sending orch and the id the sending hub gave it.
type MachineMail interface {
	// Outbound returns the letters this machine's hubs hold unsettled for orchs of the machine peer, oldest first.
	Outbound(peer string) ([]farmwire.PeerMail, error)
	// Settle tells the hub that sent letter how the machine peer answered it:
	// it took the letter when refusal is empty, and refused it for good with refusal otherwise.
	Settle(peer string, letter farmwire.PeerMail, refusal string) error
	// Deliver hands letter, from the machine peer, to the hub of this machine whose orch it names.
	// trustOrch says this machine takes mail from the orch of peer with an orch's authority.
	// It answers the hub's refusal when the hub never takes the letter, and empty when the hub took it, now or before.
	// An error says the hub gave no answer, so the letter is offered again later.
	Deliver(peer string, trustOrch bool, letter farmwire.PeerMail) (refusal string, err error)
}

// mailKey names a letter on a link.
type mailKey struct {
	from string
	id   int64
}

// sentLetter is a letter sent on a link and not yet answered.
type sentLetter struct {
	letter farmwire.PeerMail
	sent   time.Time
}

// mailPoll paces the rounds of mail on one link; the link's writer alone uses it.
type mailPoll struct {
	// timer fires at the next round, and is nil when the link carries no mail.
	timer <-chan time.Time
	// delay is the wait after the last round, which an idle round doubles.
	delay time.Duration
	// last is when the last round ran.
	last time.Time
}

// newMailPoll returns the pace of a link whose first round runs at once.
// When carries is false it returns the pace of a link that carries no mail.
func newMailPoll(carries bool) *mailPoll {
	poll := &mailPoll{delay: mailPollBase}
	if carries {
		poll.timer = time.After(0)
	}
	return poll
}

// wake brings the next round forward to mailRoundFloor after the last one.
func (p *mailPoll) wake() {
	if p.timer != nil {
		p.timer = time.After(max(0, mailRoundFloor-time.Since(p.last)))
	}
}

// ran sets the wait after a round: mailPollBase when it sent anything.
// Otherwise it is the last wait doubled, up to mailPollCeiling.
func (p *mailPoll) ran(progressed bool) {
	p.last = time.Now()
	if progressed {
		p.delay = mailPollBase
	} else {
		p.delay = min(2*p.delay, mailPollCeiling)
	}
	p.timer = time.After(p.delay)
}

// keyOf returns the name of letter on a link.
func keyOf(letter farmwire.PeerMail) mailKey {
	return mailKey{from: letter.From, id: letter.ID}
}

// queueAnswer queues answer for the link's writer and wakes it.
func (l *heldLink) queueAnswer(answer farmwire.PeerMailAck) {
	l.mailMu.Lock()
	l.answers = append(l.answers, answer)
	l.mailMu.Unlock()
	l.wakeMail()
}

// takeAnswers returns the queued answers and empties the queue.
func (l *heldLink) takeAnswers() []farmwire.PeerMailAck {
	l.mailMu.Lock()
	defer l.mailMu.Unlock()
	answers := l.answers
	l.answers = nil
	return answers
}

// dueLetters returns the letters of outbound to send now, at most mailPerRound, and marks each sent at now.
// A letter is due when it was never sent on this link or its last send passed mailResend unanswered.
// It forgets every sent letter outbound no longer holds, since its hub settled it by another route.
func (l *heldLink) dueLetters(outbound []farmwire.PeerMail, now time.Time) []farmwire.PeerMail {
	l.mailMu.Lock()
	defer l.mailMu.Unlock()
	held := make(map[mailKey]bool, len(outbound))
	var due []farmwire.PeerMail
	for _, letter := range outbound {
		key := keyOf(letter)
		held[key] = true
		if len(due) == mailPerRound {
			continue
		}
		if sent, inFlight := l.sentMail[key]; inFlight && now.Sub(sent.sent) < mailResend {
			continue
		}
		l.sentMail[key] = sentLetter{letter: letter, sent: now}
		due = append(due, letter)
	}
	for key := range l.sentMail {
		if !held[key] {
			delete(l.sentMail, key)
		}
	}
	return due
}

// answered returns the sent letter answer names and forgets it, and false for a letter this link holds no send of.
func (l *heldLink) answered(answer farmwire.PeerMailAck) (farmwire.PeerMail, bool) {
	l.mailMu.Lock()
	defer l.mailMu.Unlock()
	key := mailKey{from: answer.From, id: answer.ID}
	sent, held := l.sentMail[key]
	delete(l.sentMail, key)
	return sent.letter, held
}

// wakeMail gives the link's writer one pending signal to send its answers and look for letters.
func (l *heldLink) wakeMail() {
	select {
	case l.mailWake <- struct{}{}:
	default:
	}
}

// takeLetter hands a letter the peer sent on open to the host and queues the hub's answer.
// A host that gives no answer queues none, so the peer sends the letter again.
// An error ends the link.
// It is a letter past the bound, one that does not decode, or one sent though this side takes no mail.
// A slow host delays the link's reader by the length of its call, which the link's rates are credited for.
func (d *Discovery) takeLetter(open *heldLink, body []byte) error {
	if d.Mail == nil {
		return errors.New("the peer sends a letter to a side that takes no mail")
	}
	if !open.mail.admit(time.Now()) {
		return errors.New("the peer sends letters and answers faster than the mail bound")
	}
	var letter farmwire.PeerMail
	if err := json.Unmarshal(body, &letter); err != nil {
		return fmt.Errorf("decode the peer's letter: %w", err)
	}
	began := time.Now()
	refusal, err := d.Mail.Deliver(open.peer, d.trustsOrch(open), letter)
	open.creditBlocked(time.Since(began))
	if err != nil {
		netlog.Warn("peerservice: a letter is not delivered; the peer sends it again", "peer", open.peer, "from", letter.From, "id", letter.ID, "err", err)
		return nil
	}
	open.queueAnswer(farmwire.PeerMailAck{From: letter.From, ID: letter.ID, Refusal: refusal})
	return nil
}

// trustsOrch reports whether the peer record trusts the orch of the machine whose key open proved.
// A record that does not read trusts none.
func (d *Discovery) trustsOrch(open *heldLink) bool {
	record, err := peerengine.ReadRecord(d.Dirs)
	if err != nil {
		netlog.Warn("peerservice: the peer record is not read, so a letter is delivered untrusted", "peer", open.peer, "err", err)
		return false
	}
	return slices.ContainsFunc(record.Peers, func(peer peerengine.Peer) bool {
		return peer.PublicKey == open.publicKey && peer.TrustOrch
	})
}

// takeAnswer settles with the host the letter an answer the peer sent on open names.
// An answer to a letter this link holds no send of changes nothing.
// A settle that fails leaves the letter with its hub, which offers it again.
// An error ends the link: the peer answers faster than the bound or sends an answer undecodable.
// A slow host delays the link's reader by the length of its call, which the link's rates are credited for.
func (d *Discovery) takeAnswer(open *heldLink, body []byte) error {
	if !open.mail.admit(time.Now()) {
		return errors.New("the peer sends letters and answers faster than the mail bound")
	}
	var answer farmwire.PeerMailAck
	if err := json.Unmarshal(body, &answer); err != nil {
		return fmt.Errorf("decode the peer's answer to a letter: %w", err)
	}
	letter, held := open.answered(answer)
	if !held || d.Mail == nil {
		netlog.Debug("peerservice: an answer names no letter in flight", "peer", open.peer, "from", answer.From, "id", answer.ID)
		return nil
	}
	began := time.Now()
	err := d.Mail.Settle(open.peer, letter, answer.Refusal)
	open.creditBlocked(time.Since(began))
	if err != nil {
		netlog.Warn("peerservice: an answered letter is not settled", "peer", open.peer, "from", letter.From, "id", letter.ID, "err", err)
	}
	return nil
}

// sendMail sends the answers queued on open, then the letters the host holds for the peer that are due.
// It sends letters only to a peer whose link frame says it takes mail.
// It reports whether it sent anything; an error is a failed send, which ends the link.
// A host whose letters do not read sends none this round.
func (d *Discovery) sendMail(open *heldLink) (bool, error) {
	if d.Mail == nil {
		return false, nil
	}
	answers := open.takeAnswers()
	for _, answer := range answers {
		if err := sendFrame(open.conn, farmwire.FramePeerMailAck, answer); err != nil {
			return true, err
		}
	}
	if !open.latest().Mail {
		return len(answers) > 0, nil
	}
	outbound, err := d.Mail.Outbound(open.peer)
	if err != nil {
		netlog.Warn("peerservice: the letters for a peer are not read", "peer", open.peer, "err", err)
		return len(answers) > 0, nil
	}
	due := open.dueLetters(outbound, d.nowFunc()())
	for _, letter := range due {
		if err := sendFrame(open.conn, farmwire.FramePeerMail, letter); err != nil {
			return true, err
		}
	}
	return len(answers) > 0 || len(due) > 0, nil
}
