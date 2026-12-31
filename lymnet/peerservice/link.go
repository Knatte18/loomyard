// link.go holds the link between two linked peers.
// An open link carries what each says of itself and releases both ways, and the mail of a side that takes it.

package peerservice

import (
	"cmp"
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

// sendFloor is the least time between two fresh rounds of one side.
const sendFloor = time.Second

// frameBurst is how many round frames may arrive at once, so that frames the network delayed end no link.
const frameBurst = 2

// linkedPeer is the far end of a link.
type linkedPeer struct {
	// name is the name of the peer's entry, and hello the name the peer stated on the connection.
	name, hello string
	// publicKey is the key the peer proved.
	publicKey string
	// remote is the address the peer is at, and dialled reports that this side dialled it.
	remote  netip.Addr
	dialled bool
	// ssh reports that the link runs over an SSH login, and then remote is the zero address.
	ssh bool
	// relay is the name of the peer the link passes through, and then remote is the zero address; empty for none.
	relay string
}

// rank returns the rank of the link's way, of which the higher replaces the lower; from the lowest:
// a relay, SSH and the tailnet.
func (p linkedPeer) rank() int {
	switch {
	case p.relay != "":
		return 0
	case p.ssh:
		return 1
	}
	return 2
}

// heldLink is one open link.
type heldLink struct {
	conn *farmwire.Conn
	// peer is the name of the peer's entry, hello the name it stated and publicKey the key it proved.
	peer, hello, publicKey string
	// remote is the address the peer is at, and dialled reports that this side dialled it.
	remote  netip.Addr
	dialled bool
	// ssh reports that the link runs over an SSH login.
	ssh bool
	// relay is the name of the peer the link passes through, empty for none.
	relay string
	// rank is the rank of the link's way.
	rank int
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
	// sentMail holds each letter sent on this link that the host may still list.
	sentMail map[mailKey]sentLetter

	// farms bounds how often the peer sends farm requests; the reader alone uses it.
	farms frameRate
	// requestWake holds one pending signal for the writer to send the waiting requests.
	requestWake chan struct{}
	// requestMu guards requests, the requests that wait for the writer.
	requestMu sync.Mutex
	requests  []waitingRequest

	// relayFrames bounds how often the peer sends introductions, keys and relay requests; the reader alone uses it.
	relayFrames frameRate
	// introduceWake holds one pending signal for the writer to send the introductions and keys that changed.
	introduceWake chan struct{}
	// introduceMu guards introduced and keys.
	// The first are the machines the peer introduces as a relay.
	// The second are the peer's own keys toward the machines this one introduced to it.
	introduceMu sync.Mutex
	introduced  []farmwire.PeerIntroduction
	keys        map[string]string
	// sentIntroductions and sentKeys are what this side last sent of the two; the writer alone uses them.
	sentIntroductions, sentKeys []farmwire.PeerIntroduction
}

// overTailnet reports whether the link runs over the tailnet, so that its address is one of the tailnet's.
func (l *heldLink) overTailnet() bool {
	return !l.ssh && l.relay == ""
}

// frameRate admits perSecond frames a second, after a first burst.
type frameRate struct {
	tokens, burst, perSecond float64
	last                     time.Time
}

// newFrameRate returns the rate of a frame the peer sent once already: one a second after a first burst.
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
	l.farms.credit(blocked)
	l.relayFrames.credit(blocked)
}

// latest returns the last link frame the peer sent.
func (l *heldLink) latest() farmwire.PeerLink {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.theirs
}

// setLatest records theirs as the last link frame the peer sent.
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

// link takes conn, on which the two sides have said what they are, and holds it open as the link to peer.
// It records the meeting and returns once the link runs, or once it closed conn since no link opens.
// An open link runs until ctx ends, either side ends it, or a better connection to the same peer replaces it.
// A connection over the tailnet replaces one over SSH, and either replaces one through a relay.
// Of two connections of one way to one peer both sides keep the one dialled by the machine whose name sorts first.
func (d *Discovery) link(ctx context.Context, conn *farmwire.Conn, peer linkedPeer) error {
	opened := false
	defer func() {
		if !opened {
			_ = conn.Close()
			return
		}
		d.wakeIntroductions()
	}()

	own, err := d.ownLinkFrame()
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
	held := d.links[peer.name]
	meeting := Meeting{Machine: peer.name, PublicKey: peer.publicKey, Met: d.nowFunc()()}
	if ctx.Err() != nil {
		return nil
	}
	if held != nil {
		firstDials := d.Machine < peer.hello
		switch {
		case peer.rank() > held.rank:
		case peer.rank() < held.rank:
			return nil
		case held.dialled == firstDials && peer.dialled != firstDials:
			return nil
		}
		// The close can wait for an ssh session to end, which the lock on the links must not wait out.
		d.linkWork.Go(func() { _ = held.conn.Close() })
	}
	meeting.Linked = true
	meeting.SSH, meeting.Relay = peer.ssh, peer.relay
	meeting.Mail = d.Mail != nil && theirs.Mail
	if err := RecordMeeting(d.Dirs, meeting); err != nil {
		return err
	}
	now := time.Now()
	open := &heldLink{
		conn: conn, peer: peer.name, hello: peer.hello, publicKey: peer.publicKey, remote: peer.remote, dialled: peer.dialled,
		ssh: peer.ssh, relay: peer.relay, rank: peer.rank(),
		wake: make(chan struct{}, 1), done: make(chan struct{}), theirs: theirs,
		offers: newFrameRate(now), links: newFrameRate(now), mail: newMailRate(now),
		mailWake: make(chan struct{}, 1), sentMail: map[mailKey]sentLetter{},
		farms: newFarmRequestRate(now), requestWake: make(chan struct{}, 1),
		relayFrames: newFarmRequestRate(now), introduceWake: make(chan struct{}, 1),
	}
	if d.links == nil {
		d.links = map[string]*heldLink{}
	}
	d.links[peer.name] = open
	opened = true
	d.linkWork.Go(func() { d.serveLink(ctx, open) })
	d.wakeFarms()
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
	// The peer is introduced to no one now, and a relay may reach it.
	d.wakeIntroductions()
	d.wakeFarms()
}

// dropLink forgets open and records its meeting as closed, unless another link to its peer replaced it.
func (d *Discovery) dropLink(open *heldLink) {
	d.linkMu.Lock()
	defer d.linkMu.Unlock()
	if d.links[open.peer] != open {
		return
	}
	delete(d.links, open.peer)
	d.forgetPairings(open.peer)
	if err := d.recordClosed(open); err != nil {
		netlog.Warn("peerservice: a closed link is not recorded", "peer", open.peer, "err", err)
	}
}

// recordClosed records the meeting of a link that closed, with the block that ended it as its cause.
func (d *Discovery) recordClosed(open *heldLink) error {
	record, err := peerengine.ReadRecord(d.Dirs)
	if err != nil {
		return err
	}
	meeting := Meeting{Machine: open.peer, PublicKey: open.publicKey, Met: d.nowFunc()()}
	switch {
	case blocks(record, open):
		meeting.Cause = CauseBlocked
	case slices.ContainsFunc(record.Peers, func(peer peerengine.Peer) bool { return peer.Name == open.peer && peer.BlockedBy }):
		meeting.Cause = CauseBlockedBy
	}
	return RecordMeeting(d.Dirs, meeting)
}

// recordRefusal records a connection that opened no link, and keeps a link already open to the machine in its record.
func (d *Discovery) recordRefusal(name, publicKey, cause string) error {
	d.linkMu.Lock()
	defer d.linkMu.Unlock()
	meeting := Meeting{Machine: name, PublicKey: publicKey, Met: d.nowFunc()(), Cause: cause}
	if held := d.links[name]; held != nil {
		meeting.Linked, meeting.SSH, meeting.Relay = true, held.ssh, held.relay
		meeting.Mail = d.Mail != nil && held.latest().Mail
	}
	return RecordMeeting(d.Dirs, meeting)
}

// takeFrame acts on one frame of an open link; an error ends the link.
func (d *Discovery) takeFrame(ctx context.Context, open *heldLink, frame farmwire.Frame) error {
	switch frame.Type {
	case farmwire.FramePeerOffer:
		if !open.offers.admit(time.Now()) {
			return errors.New("the peer says what it is more often than once a second")
		}
		var received farmwire.PeerOffer
		if err := json.Unmarshal(frame.Body, &received); err != nil {
			return fmt.Errorf("decode what the peer says of itself: %w", err)
		}
		word, err := readPeerOffer(received, open.hello, open.publicKey, open.remote, open.dialled && open.overTailnet())
		if err != nil {
			return err
		}
		// The peer may have begun to farm for this machine.
		defer d.wakeFarms()
		return d.recordWord(open.peer, word)
	case farmwire.FramePeerVerdict:
		var theirs farmwire.PeerVerdict
		if err := json.Unmarshal(frame.Body, &theirs); err != nil {
			return fmt.Errorf("decode the peer's verdict: %w", err)
		}
		if theirs.Refusal == refusalBlocked {
			if err := peerengine.RecordBlockedBy(d.Dirs, open.peer); err != nil {
				return err
			}
		}
		return fmt.Errorf("the peer ends the link: %s", causeOfTheirs(theirs.Refusal))
	case farmwire.FramePeerLink:
		if !open.links.admit(time.Now()) {
			return errors.New("the peer sends link frames more often than once a second")
		}
		var theirs farmwire.PeerLink
		if err := json.Unmarshal(frame.Body, &theirs); err != nil {
			return fmt.Errorf("decode the peer's link frame: %w", err)
		}
		open.setLatest(theirs)
		// The frame may be the first to say the peer farms.
		d.wakeFarms()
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
	case farmwire.FramePeerFarmRequest:
		return d.takeFarmRequest(ctx, open, frame.Body)
	case farmwire.FramePeerIntroductions:
		return d.takeIntroductions(open, frame.Body)
	case farmwire.FramePeerIntroductionKeys:
		return d.takeIntroductionKeys(open, frame.Body)
	case farmwire.FramePeerRelayRequest:
		return d.takeRelayRequest(ctx, open, frame.Body)
	}
	return fmt.Errorf("the peer sent a frame of type %d on a link", frame.Type)
}

// writeLink sends this side's part of an open link until the link ends.
// At its start that is the release the peer is to take.
// After a wake it is what this machine says of itself, a fresh link frame and any release,
// and it ends the link instead when the peer is no longer linked.
// Two such rounds are at least a second apart, so wakes within that time count as one.
// Between them it carries mail: the answers to the peer's letters, and the letters the host holds for the peer.
// It also sends the waiting requests and the introductions that changed then.
// Every frame of a side goes through its writer, so no letter falls between the parts of a release.
func (d *Discovery) writeLink(open *heldLink) {
	// The link step's frames count as the first round.
	sent := time.Now()
	send := d.pushRelease
	mail := newMailPoll(d.Mail != nil, cmp.Or(d.mailFloor, mailRoundFloor), d.mailAfterFunc())
	for {
		d.frames.RLock()
		err := send(open)
		d.frames.RUnlock()
		if err != nil {
			netlog.Warn("peerservice: ending a link that takes no more frames", "peer", open.peer, "err", err)
			_ = open.conn.Close()
			return
		}
		if !d.carryUntilWoken(open, mail) {
			return
		}
		if !d.stillLinked(open) {
			d.endLink(open)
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
			if !d.stillLinked(open) {
				d.endLink(open)
				return
			}
		}
		sent = time.Now()
		send = d.sendRound
	}
}

// carryUntilWoken carries mail, requests and introductions on open until a wake asks for a fresh offer round.
// It then reports true.
// It reports false once the link ended, and closes the link when a send fails.
func (d *Discovery) carryUntilWoken(open *heldLink, mail *mailPoll) bool {
	for {
		select {
		case <-open.done:
			return false
		case <-open.wake:
			return true
		case <-open.mailWake:
			mail.wake()
		case <-open.requestWake:
			if err := d.sendRequests(open); err != nil {
				netlog.Warn("peerservice: ending a link that takes no more requests", "peer", open.peer, "err", err)
				_ = open.conn.Close()
				return false
			}
		case <-open.introduceWake:
			d.frames.RLock()
			err := d.sendIntroductions(open)
			d.frames.RUnlock()
			if err != nil {
				netlog.Warn("peerservice: ending a link that takes no more introductions", "peer", open.peer, "err", err)
				_ = open.conn.Close()
				return false
			}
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

// stillLinked reports whether this machine is joined and its record holds the link's peer under the link's public key.
// A record that cannot be read holds no one.
func (d *Discovery) stillLinked(open *heldLink) bool {
	record, err := peerengine.ReadRecord(d.Dirs)
	if err != nil {
		netlog.Warn("peerservice: the peer record is not read, so a link ends", "peer", open.peer, "err", err)
		return false
	}
	_, held := heldPeer(record, open.peer, open.publicKey)
	return held
}

// endLink closes a link the record no longer holds, after telling a blocked peer of the block.
func (d *Discovery) endLink(open *heldLink) {
	record, err := peerengine.ReadRecord(d.Dirs)
	if err == nil && blocks(record, open) {
		d.frames.RLock()
		err = sendFrame(open.conn, farmwire.FramePeerVerdict, farmwire.PeerVerdict{Refusal: refusalBlocked})
		d.frames.RUnlock()
	}
	if err != nil {
		netlog.Warn("peerservice: a peer is not told why its link ends", "peer", open.peer, "err", err)
	}
	_ = open.conn.Close()
}

// blocks reports whether record blocks the peer of open, by its name or its key.
func blocks(record peerengine.Record, open *heldLink) bool {
	return slices.ContainsFunc(record.Blocked, func(blocked peerengine.BlockedPeer) bool {
		return blocked.Name == open.peer || blocked.PublicKey == open.publicKey
	})
}

// sendRound sends what this machine says of itself and a fresh link frame on open.
// It then sends any release the peer is to take.
func (d *Discovery) sendRound(open *heldLink) error {
	host := d.hostAddress()
	if !open.overTailnet() {
		host = ""
	}
	offer, err := d.ownOffer(open.peer, host)
	if err != nil {
		return fmt.Errorf("build what this machine says of itself to peer %s: %w", open.peer, err)
	}
	token, err := peerengine.EncodeOffer(offer)
	if err != nil {
		return err
	}
	own, err := d.ownLinkFrame()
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

// ownLinkFrame returns what this side says about itself to a linked peer.
func (d *Discovery) ownLinkFrame() (farmwire.PeerLink, error) {
	own := farmwire.PeerLink{Mail: d.Mail != nil, Farms: d.FarmServer != nil, Relayed: true}
	running, _, err := lymrelease.InstalledSerial(d.Dirs.Release.ReleaseDir())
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

// wakeLinks signals the writer of every open link.
// It ends the farm connections and relayed connections the record no longer holds.
// It has lacking ones looked for, and each writer send the introductions that changed.
func (d *Discovery) wakeLinks() {
	d.endConnectionsNotHeld()
	d.rereadFarmHubs()
	d.wakeIntroductions()
	d.linkMu.Lock()
	defer d.linkMu.Unlock()
	for _, open := range d.links {
		open.wakeLink()
	}
}

// closeLinksNotAdmitted closes every open link over the tailnet whose remote address admits does not hold.
// Behind a port proxy it spares the links this side accepted, whose remote address is the proxy's.
// Each closed link records its meeting as closed.
// It also ends the farm connections and the legs of relayed connections to such addresses.
func (d *Discovery) closeLinksNotAdmitted(admits func(netip.Addr) bool) {
	d.endFarmsNotAdmitted(admits)
	d.endLegsWhere(func(leg *relayLeg) bool { return leg.remote.IsValid() && !leg.sourceHidden && !admits(leg.remote) })
	d.linkMu.Lock()
	defer d.linkMu.Unlock()
	for _, open := range d.links {
		if open.overTailnet() && (open.dialled || !d.HiddenSource) && !admits(open.remote) {
			_ = open.conn.Close()
		}
	}
}

// linkedTo reports whether a link to the peer whose entry is name is open.
func (d *Discovery) linkedTo(name string) bool {
	return d.openLink(name) != nil
}

// linkedDirectly reports whether a link that passes no relay is open to the peer whose entry is name.
func (d *Discovery) linkedDirectly(name string) bool {
	open := d.openLink(name)
	return open != nil && open.relay == ""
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
