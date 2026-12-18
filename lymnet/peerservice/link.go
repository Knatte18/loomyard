// link.go holds the link between two approved peers.
// An open link carries fresh offers and releases both ways, and the mail of a side that takes it.

package peerservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netlog"
	"github.com/Knatte18/lymnet/peerengine"
)

// sendFloor is the least time between two fresh offer and link frames of one side.
const sendFloor = time.Second

// frameBurst is how many offer or link frames may arrive at once, so that frames the network delayed end no link.
const frameBurst = 2

// heldLink is one open link.
type heldLink struct {
	conn *farmwire.Conn
	// peer is the machine name, and publicKey the key, of the offer the link opened on.
	peer, publicKey string
	// remote is the address the peer is at, and dialled reports that this side dialled it.
	remote  netip.Addr
	dialled bool
	// wake holds one pending signal for the writer to check the link and send again.
	wake chan struct{}
	// done is closed once the reader ends.
	done chan struct{}

	// mu guards theirs.
	mu     sync.Mutex
	theirs farmwire.PeerLink

	// offers and links bound how often the peer sends each frame, and mail its letters and answers together;
	// the reader alone uses them.
	offers, links, mail frameRate
	// sentSerial is the serial of the release sent on this link, 0 for none; the writer alone uses it.
	sentSerial uint64

	// mailWake holds one pending signal for the writer to send the queued answers and look for letters.
	mailWake chan struct{}
	// mailMu guards answers and sentMail.
	mailMu sync.Mutex
	// answers are the answers to the peer's letters that the writer is still to send.
	answers []farmwire.PeerMailAck
	// sentMail holds each letter sent on this link and not yet answered.
	sentMail map[mailKey]sentLetter
}

// frameRate admits perSecond frames a second, after a first burst.
type frameRate struct {
	tokens, burst, perSecond float64
	last                     time.Time
}

// newFrameRate returns the rate of a frame the peer sent once already: one a second after a burst of frameBurst.
func newFrameRate(now time.Time) frameRate {
	return frameRate{tokens: frameBurst - 1, burst: frameBurst, perSecond: 1, last: now}
}

// newMailRate returns the rate of the peer's letters and answers, of which it sent none yet.
func newMailRate(now time.Time) frameRate {
	return frameRate{tokens: mailBurst, burst: mailBurst, perSecond: mailPerSecond, last: now}
}

// admit reports whether a frame arriving at now is within the rate.
func (r *frameRate) admit(now time.Time) bool {
	// Credit above the burst is kept, and nothing refills over it.
	r.tokens = min(max(r.burst, r.tokens), r.tokens+now.Sub(r.last).Seconds()*r.perSecond)
	r.last = now
	if r.tokens < 1 {
		return false
	}
	r.tokens--
	return true
}

// credit admits the frames that queued while this side did not read for blocked.
func (r *frameRate) credit(blocked time.Duration) {
	r.tokens += blocked.Seconds() * r.perSecond
	r.last = r.last.Add(blocked)
}

// creditBlocked credits every rate of the link for blocked, the time its reader spent in a call instead of reading.
func (l *heldLink) creditBlocked(blocked time.Duration) {
	l.offers.credit(blocked)
	l.links.credit(blocked)
	l.mail.credit(blocked)
}

func (l *heldLink) latest() farmwire.PeerLink {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.theirs
}

func (l *heldLink) setLatest(theirs farmwire.PeerLink) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.theirs = theirs
}

// wakeLink gives the link's writer one pending signal.
func (l *heldLink) wakeLink() {
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

// link takes conn, on which the two sides have traded offers, and holds it open when both approve each other.
// peer is the offer the other side sent, remote the address it is at, and dialled reports that this side dialled it.
// It records the meeting and returns once the link runs, or once it closed conn since no link opens.
// An open link runs until ctx ends, either side ends it, or a better connection to the same peer replaces it.
// Of two connections to one peer both sides keep the one dialled by the machine whose name sorts first.
func (d *Discovery) link(
	ctx context.Context, conn *farmwire.Conn, peer peerengine.Offer, remote netip.Addr, dialled bool,
) error {
	opened := false
	defer func() {
		if !opened {
			_ = conn.Close()
		}
	}()

	record, err := peerengine.ReadRecord(d.Dirs)
	if err != nil {
		return err
	}
	own, err := d.ownLinkFrame(approvesPeer(record, peer.Machine, peer.PublicKey))
	if err != nil {
		return err
	}
	if err := sendFrame(conn, farmwire.FramePeerLink, own); err != nil {
		return err
	}
	var theirs farmwire.PeerLink
	if err := receiveFrame(conn, farmwire.FramePeerLink, &theirs); err != nil {
		return err
	}

	d.linkMu.Lock()
	defer d.linkMu.Unlock()
	held := d.links[peer.Machine]
	meeting := Meeting{Machine: peer.Machine, PublicKey: peer.PublicKey, Met: d.nowFunc()(), Approves: theirs.Approves}
	if !own.Approves || !theirs.Approves {
		meeting.Linked = held != nil
		meeting.Mail = held != nil && d.Mail != nil && held.latest().Mail
		return RecordMeeting(d.Dirs, meeting)
	}
	if ctx.Err() != nil {
		return nil
	}
	if held != nil {
		firstDials := d.Machine < peer.Machine
		if held.dialled == firstDials && dialled != firstDials {
			return nil
		}
		_ = held.conn.Close()
	}
	meeting.Linked = true
	meeting.Mail = d.Mail != nil && theirs.Mail
	if err := RecordMeeting(d.Dirs, meeting); err != nil {
		return err
	}
	now := time.Now()
	open := &heldLink{
		conn: conn, peer: peer.Machine, publicKey: peer.PublicKey, remote: remote, dialled: dialled,
		wake: make(chan struct{}, 1), done: make(chan struct{}), theirs: theirs,
		offers: newFrameRate(now), links: newFrameRate(now), mail: newMailRate(now),
		mailWake: make(chan struct{}, 1), sentMail: map[mailKey]sentLetter{},
	}
	if d.links == nil {
		d.links = map[string]*heldLink{}
	}
	d.links[peer.Machine] = open
	opened = true
	d.linkWork.Go(func() { d.serveLink(ctx, open) })
	return nil
}

// serveLink reads the frames of an open link while its writer sends, until the connection ends.
func (d *Discovery) serveLink(ctx context.Context, open *heldLink) {
	stopClosing := context.AfterFunc(ctx, func() { _ = open.conn.Close() })
	defer stopClosing()
	var writer sync.WaitGroup
	writer.Go(func() { d.writeLink(open) })

	for {
		frame, err := open.conn.Receive()
		if err != nil {
			netlog.Debug("peerservice: a link ended", "peer", open.peer, "err", err)
			break
		}
		d.frames.RLock()
		err = d.takeFrame(ctx, open, frame)
		d.frames.RUnlock()
		if err != nil {
			netlog.Warn("peerservice: ending a link", "peer", open.peer, "err", err)
			break
		}
	}
	_ = open.conn.Close()
	close(open.done)
	writer.Wait()
	d.dropLink(open)
}

// dropLink forgets open and records its meeting as closed, unless another link to its peer replaced it.
func (d *Discovery) dropLink(open *heldLink) {
	d.linkMu.Lock()
	defer d.linkMu.Unlock()
	if d.links[open.peer] != open {
		return
	}
	delete(d.links, open.peer)
	err := RecordMeeting(d.Dirs, Meeting{
		Machine: open.peer, PublicKey: open.publicKey, Met: d.nowFunc()(), Approves: open.latest().Approves,
	})
	if err != nil {
		netlog.Warn("peerservice: a closed link is not recorded", "peer", open.peer, "err", err)
	}
}

// takeFrame acts on one frame of an open link; an error ends the link.
func (d *Discovery) takeFrame(ctx context.Context, open *heldLink, frame farmwire.Frame) error {
	switch frame.Type {
	case farmwire.FramePeerOffer:
		if !open.offers.admit(time.Now()) {
			return errors.New("the peer sends offers more often than once a second")
		}
		var received farmwire.PeerOffer
		if err := json.Unmarshal(frame.Body, &received); err != nil {
			return fmt.Errorf("decode the peer's offer: %w", err)
		}
		offer, err := readPeerOffer(received, open.peer, open.remote, open.dialled)
		if err != nil {
			return err
		}
		return d.recordWhenNeeded(open.remote, offer)
	case farmwire.FramePeerLink:
		if !open.links.admit(time.Now()) {
			return errors.New("the peer sends link frames more often than once a second")
		}
		var theirs farmwire.PeerLink
		if err := json.Unmarshal(frame.Body, &theirs); err != nil {
			return fmt.Errorf("decode the peer's link frame: %w", err)
		}
		open.setLatest(theirs)
		return nil
	case farmwire.FrameReleasePush:
		var push farmwire.ReleasePush
		if err := json.Unmarshal(frame.Body, &push); err != nil {
			return fmt.Errorf("decode the peer's release push: %w", err)
		}
		began := time.Now()
		if err := d.receiveRelease(ctx, open.conn, push); err != nil {
			return err
		}
		open.creditBlocked(time.Since(began))
		return nil
	case farmwire.FramePeerMail:
		return d.takeLetter(open, frame.Body)
	case farmwire.FramePeerMailAck:
		return d.takeAnswer(open, frame.Body)
	}
	return fmt.Errorf("the peer sent a frame of type %d on a link", frame.Type)
}

// writeLink sends this side's part of an open link.
// At its start it sends the release the peer is to take.
// At each wake it checks the peer is still approved, then sends a fresh offer, a fresh link frame and any release.
// Two such rounds are at least sendFloor apart, so wakes within that time count as one.
// Between them it carries mail: the answers to the peer's letters, and the letters the host holds for the peer.
// Every frame of a side goes through its writer, so no letter falls between the parts of a release.
func (d *Discovery) writeLink(open *heldLink) {
	// The link step's frames count as the first round.
	sent := time.Now()
	send := d.pushRelease
	mail := newMailPoll(d.Mail != nil)
	for {
		d.frames.RLock()
		err := send(open)
		d.frames.RUnlock()
		if err != nil {
			netlog.Warn("peerservice: ending a link that takes no more frames", "peer", open.peer, "err", err)
			_ = open.conn.Close()
			return
		}
		if !d.carryMailUntilWoken(open, mail) {
			return
		}
		if !d.stillApproves(open) {
			_ = open.conn.Close()
			return
		}
		if wait := sendFloor - time.Since(sent); wait > 0 {
			select {
			case <-open.done:
				return
			case <-time.After(wait):
			}
			select {
			case <-open.wake:
			default:
			}
			if !d.stillApproves(open) {
				_ = open.conn.Close()
				return
			}
		}
		sent = time.Now()
		send = d.sendRound
	}
}

// carryMailUntilWoken runs the rounds of mail on open until a wake asks for a fresh offer round, and then reports true.
// It reports false once the link ended, and closes the link when a mail send fails.
func (d *Discovery) carryMailUntilWoken(open *heldLink, mail *mailPoll) bool {
	for {
		select {
		case <-open.done:
			return false
		case <-open.wake:
			return true
		case <-open.mailWake:
			mail.wake()
		case <-mail.timer:
			d.frames.RLock()
			progressed, err := d.sendMail(open)
			d.frames.RUnlock()
			if err != nil {
				netlog.Warn("peerservice: ending a link that takes no more letters", "peer", open.peer, "err", err)
				_ = open.conn.Close()
				return false
			}
			mail.ran(progressed)
		}
	}
}

// stillApproves reports whether the record approves the link's peer under the link's public key.
// A record that cannot be read approves no one.
func (d *Discovery) stillApproves(open *heldLink) bool {
	record, err := peerengine.ReadRecord(d.Dirs)
	if err != nil {
		netlog.Warn("peerservice: the peer record is not read, so a link ends", "peer", open.peer, "err", err)
		return false
	}
	return approvesPeer(record, open.peer, open.publicKey)
}

// sendRound sends a fresh offer and link frame on open, and then any release the peer is to take.
func (d *Discovery) sendRound(open *heldLink) error {
	offer, err := d.ownOffer(open.peer, d.hostAddress())
	if err != nil {
		return fmt.Errorf("build this machine's offer for peer %s: %w", open.peer, err)
	}
	token, err := peerengine.EncodeOffer(offer)
	if err != nil {
		return err
	}
	own, err := d.ownLinkFrame(true)
	if err != nil {
		return err
	}
	if err := sendFrame(open.conn, farmwire.FramePeerOffer, farmwire.PeerOffer{Token: token}); err != nil {
		return err
	}
	if err := sendFrame(open.conn, farmwire.FramePeerLink, own); err != nil {
		return err
	}
	return d.pushRelease(open)
}

// ownLinkFrame returns what this side says about itself to a peer it approves or not.
func (d *Discovery) ownLinkFrame(approves bool) (farmwire.PeerLink, error) {
	own := farmwire.PeerLink{Approves: approves, Mail: d.Mail != nil}
	running, _, err := lymrelease.ReleaseSerial(d.Dirs.Release.ReleaseDir())
	if err != nil {
		return own, fmt.Errorf("read the release this machine holds: %w", err)
	}
	refusal, _, err := lymrelease.ReadRefused(d.Dirs.Release)
	if err != nil {
		return own, err
	}
	own.ReleaseRunning, own.ReleaseRefused = running, refusal.Serial
	if !d.Release.Production {
		return own, nil
	}
	trust, trusted, err := lymrelease.Trusted(d.Dirs.Release)
	if err != nil {
		return own, fmt.Errorf("read the release key this machine trusts: %w", err)
	}
	if trusted && !trust.Own {
		own.ReleaseKey = lymrelease.EncodeKey(trust.Key)
	}
	return own, nil
}

// approvesPeer reports whether record approves machine under publicKey.
func approvesPeer(record peerengine.Record, machine, publicKey string) bool {
	return slices.ContainsFunc(record.Peers, func(peer peerengine.Peer) bool {
		return peer.Name == machine && peer.PublicKey == publicKey
	})
}

// wakeLinks signals the writer of every open link.
func (d *Discovery) wakeLinks() {
	d.linkMu.Lock()
	defer d.linkMu.Unlock()
	for _, open := range d.links {
		open.wakeLink()
	}
}

// closeLinksNotAdmitted closes every open link whose remote address admits does not hold.
// Each closed link ends its own loops and records its meeting as closed.
func (d *Discovery) closeLinksNotAdmitted(admits func(netip.Addr) bool) {
	d.linkMu.Lock()
	defer d.linkMu.Unlock()
	for _, open := range d.links {
		if !admits(open.remote) {
			_ = open.conn.Close()
		}
	}
}

// linkedAt reports whether a link to a peer at address is open.
func (d *Discovery) linkedAt(address netip.Addr) bool {
	d.linkMu.Lock()
	defer d.linkMu.Unlock()
	for _, open := range d.links {
		if open.remote == address {
			return true
		}
	}
	return false
}
