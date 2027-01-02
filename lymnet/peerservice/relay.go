// relay.go connects two machines through a third.
// The one in the middle introduces them and passes their bytes on,
// and each end opens and answers such connections.

package peerservice

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netlog"
	"github.com/Knatte18/lymnet/peerengine"
)

// maxIntroductions is the most machines one relay may introduce to this one.
const maxIntroductions = 64

// maxRelayedPerPeer is the most relayed connections one peer holds open through this machine.
// It leaves room for a link and the farm connections of several far machines.
const maxRelayedPerPeer = 4 * maxPeerPairings

// relayLeg is a connection between a relay and one of its two ends, which carries one relayed connection.
type relayLeg struct {
	conn *farmwire.Conn
	// peer is the name of the far machine's entry, and publicKey the key it proved.
	peer, publicKey string
	// remote is the tailnet address the far machine is at, and the zero address over SSH.
	remote netip.Addr
	// sourceHidden says a port proxy stands in for the far machine's address.
	sourceHidden bool
	// carries says this machine is the relay of the leg.
	carries bool
}

// awaitedLeg is a leg this machine asked a peer to open.
type awaitedLeg struct {
	peer string
	// leg takes the opened leg.
	leg chan *relayLeg
}

// relayedKey names a machine as one relay reaches it.
type relayedKey struct{ relay, machine string }

// introducible reports whether the far end of the link may be brought together with another peer of this machine.
// A peer reached through a relay may not, so no connection passes two relays.
func (l *heldLink) introducible() bool {
	return l.relay == "" && l.hello == l.peer && l.latest().Relayed
}

// introductions returns the machines the far end last introduced.
func (l *heldLink) introductions() []farmwire.PeerIntroduction {
	l.introduceMu.Lock()
	defer l.introduceMu.Unlock()
	return l.introduced
}

// keyToward returns the key the far end uses toward machine, empty until it has said.
func (l *heldLink) keyToward(machine string) string {
	l.introduceMu.Lock()
	defer l.introduceMu.Unlock()
	return l.keys[machine]
}

// wakeIntroductions has every open link send the introductions and keys that changed.
func (d *Discovery) wakeIntroductions() {
	d.linkMu.Lock()
	defer d.linkMu.Unlock()
	for _, open := range d.links {
		select {
		case open.introduceWake <- struct{}{}:
		default:
		}
	}
}

// sendIntroductions sends the peer of open the machines this one introduces to it,
// and this machine's keys toward those the peer introduced, each only when it changed.
func (d *Discovery) sendIntroductions(open *heldLink) error {
	if !open.latest().Relayed || open.relay != "" {
		return nil
	}
	record, err := peerengine.ReadRecord(d.Dirs)
	if err != nil {
		d.warnOnce("record", "peerservice: the peer record is not read", err)
		return nil
	}
	for _, part := range []struct {
		kind farmwire.FrameType
		says []farmwire.PeerIntroduction
		sent *[]farmwire.PeerIntroduction
	}{
		{farmwire.FramePeerIntroductions, d.introductionsFor(record, open), &open.sentIntroductions},
		{farmwire.FramePeerIntroductionKeys, d.keysFor(record, open), &open.sentKeys},
	} {
		if slices.Equal(part.says, *part.sent) {
			continue
		}
		if err := sendFrame(open.conn, part.kind, farmwire.PeerIntroductions{Machines: part.says}); err != nil {
			return err
		}
		*part.sent = part.says
	}
	return nil
}

// introductionsFor returns the machines this one introduces to the peer of open, none on a machine that is no relay.
// Each comes without its key until both it and the peer have said which key they use toward the other.
// Only the writer of open may call it.
func (d *Discovery) introductionsFor(record peerengine.Record, open *heldLink) []farmwire.PeerIntroduction {
	if !record.Relay || !open.introducible() {
		return nil
	}
	d.linkMu.Lock()
	defer d.linkMu.Unlock()
	var machines []farmwire.PeerIntroduction
	for _, other := range d.links {
		entry, held := heldPeer(record, other.peer, other.publicKey)
		if other.peer == open.peer || !held || !other.introducible() || len(machines) == maxIntroductions {
			continue
		}
		key := other.keyToward(open.peer)
		// A key once sent stays: a peer that refuses it takes its own back,
		// and would say its own again if the introduction then came without one.
		sent := slices.ContainsFunc(open.sentIntroductions, func(sent farmwire.PeerIntroduction) bool {
			return sent.Machine == other.peer && sent.PublicKey != ""
		})
		if !sent && open.keyToward(other.peer) == "" {
			key = ""
		}
		machines = append(machines, farmwire.PeerIntroduction{
			Machine: other.peer, PublicKey: key, Sends: entry.Sends, Farms: entry.Farms,
		})
	}
	slices.SortFunc(machines, func(a, b farmwire.PeerIntroduction) int { return cmp.Compare(a.Machine, b.Machine) })
	return machines
}

// keysFor returns this machine's key toward each machine the peer of open introduced and this one does not refuse.
func (d *Discovery) keysFor(record peerengine.Record, open *heldLink) []farmwire.PeerIntroduction {
	var keys []farmwire.PeerIntroduction
	for _, machine := range open.introductions() {
		if introductionBar(record, machine) != "" {
			continue
		}
		key, err := peerengine.DiscoveryKey(d.Dirs, record.KeyName(machine.PublicKey, machine.Machine), d.nowFunc()())
		if err != nil {
			d.warnOnce("introduced "+machine.Machine, "peerservice: this machine has no key for a machine a relay introduced", err)
			continue
		}
		d.clearWarning("introduced " + machine.Machine)
		keys = append(keys, farmwire.PeerIntroduction{Machine: machine.Machine, PublicKey: key})
	}
	return keys
}

// introductionBar returns the cause for which this machine refuses the machine a relay introduced, empty for none.
// An introduction never replaces a recorded key or name,
// and a block holds whichever relay introduces the machine.
func introductionBar(record peerengine.Record, machine farmwire.PeerIntroduction) string {
	if slices.ContainsFunc(record.Blocked, func(blocked peerengine.BlockedPeer) bool {
		return blocked.Name == machine.Machine || machine.PublicKey != "" && blocked.PublicKey == machine.PublicKey
	}) {
		return CauseBlocked
	}
	named := slices.ContainsFunc(record.Peers, func(peer peerengine.Peer) bool { return peer.Name == machine.Machine })
	keyed := slices.ContainsFunc(record.Peers, func(peer peerengine.Peer) bool { return peer.PublicKey == machine.PublicKey })
	if machine.PublicKey != "" && named && !keyed {
		return CauseNameHeld
	}
	return ""
}

// readIntroductions decodes body, a frame of introductions or keys on open;
// an error ends the link.
func (d *Discovery) readIntroductions(open *heldLink, body []byte) ([]farmwire.PeerIntroduction, error) {
	if open.relay != "" {
		return nil, errors.New("a peer reached through a relay introduces a machine")
	}
	if !open.relayFrames.admit(time.Now()) {
		return nil, errors.New("the peer sends introductions faster than the bound")
	}
	var received farmwire.PeerIntroductions
	if err := json.Unmarshal(body, &received); err != nil {
		return nil, fmt.Errorf("decode the peer's introductions: %w", err)
	}
	if len(received.Machines) > maxIntroductions {
		return nil, fmt.Errorf("the peer introduces %d machines, over the bound of %d", len(received.Machines), maxIntroductions)
	}
	return slices.DeleteFunc(received.Machines, func(machine farmwire.PeerIntroduction) bool {
		return machine.Machine == d.Machine || !peerengine.ValidMachineName(machine.Machine)
	}), nil
}

// takeIntroductions keeps the machines the peer of open introduces, and records why each refused one gets no link.
// Nothing enters the peer record before a connection has proved the machine's key.
func (d *Discovery) takeIntroductions(open *heldLink, body []byte) error {
	machines, err := d.readIntroductions(open, body)
	if err != nil {
		return err
	}
	open.introduceMu.Lock()
	open.introduced = machines
	open.introduceMu.Unlock()
	record, err := peerengine.ReadRecord(d.Dirs)
	if err != nil {
		return err
	}
	for _, machine := range machines {
		if introductionBar(record, machine) != CauseNameHeld {
			continue
		}
		netlog.Warn("peerservice: a relay's introduction is refused", "relay", open.peer, "machine", machine.Machine, "cause", CauseNameHeld)
		if err := d.recordRefusal(machine.Machine, "", CauseNameHeld); err != nil {
			return err
		}
	}
	d.wakeIntroductions()
	d.wakeFarms()
	return nil
}

// takeIntroductionKeys keeps the keys the peer of open uses toward the machines this relay introduced to it.
func (d *Discovery) takeIntroductionKeys(open *heldLink, body []byte) error {
	machines, err := d.readIntroductions(open, body)
	if err != nil {
		return err
	}
	keys := map[string]string{}
	for _, machine := range machines {
		keys[machine.Machine] = machine.PublicKey
	}
	open.introduceMu.Lock()
	open.keys = keys
	open.introduceMu.Unlock()
	d.wakeIntroductions()
	return nil
}

// openRelayed starts a try for each machine a relay introduced that this machine dials and holds no link to.
// It returns when the next try is due, and the zero time when none waits.
// Of two introduced machines the one whose name sorts first dials.
// It tries one relay at a time for each machine.
func (l *loop) openRelayed() time.Time {
	d := l.discovery
	relays := d.directLinks()
	if len(relays) == 0 || d.draining.Load() {
		return time.Time{}
	}
	record, err := peerengine.ReadRecord(d.Dirs)
	if err != nil {
		d.warnOnce("record", "peerservice: the peer record is not read", err)
		return time.Time{}
	}
	type wantedLink struct {
		relay   *heldLink
		machine farmwire.PeerIntroduction
	}
	// Read before the links are, so that a try that ends meanwhile still counts or has its link seen.
	trying := d.machinesTried()
	wanted := map[relayedKey]wantedLink{}
	for _, relay := range relays {
		for _, machine := range relay.introductions() {
			if machine.PublicKey == "" || machine.Machine < d.Machine || introductionBar(record, machine) != "" ||
				d.linkedTo(record.KeyName(machine.PublicKey, machine.Machine)) {
				continue
			}
			wanted[relayedKey{relay.peer, machine.Machine}] = wantedLink{relay, machine}
		}
	}

	var next time.Time
	d.relayMu.Lock()
	defer d.relayMu.Unlock()
	maps.DeleteFunc(d.relayTries, func(key relayedKey, try *farmTry) bool {
		_, still := wanted[key]
		return !still && !try.opening
	})
	for key, link := range wanted {
		if trying[key.machine] {
			continue
		}
		try := d.relayTries[key]
		if try == nil {
			try = &farmTry{}
			if d.relayTries == nil {
				d.relayTries = map[relayedKey]*farmTry{}
			}
			d.relayTries[key] = try
		}
		if due, at := try.start(); due {
			trying[key.machine] = true
			l.work.Go(func() { l.tryRelayed(link.relay, link.machine, try) })
		} else {
			next = earlier(next, at)
		}
	}
	return next
}

// machinesTried returns the far machines that a try through some relay runs for.
func (d *Discovery) machinesTried() map[string]bool {
	d.relayMu.Lock()
	defer d.relayMu.Unlock()
	machines := map[string]bool{}
	for key, try := range d.relayTries {
		if try.opening {
			machines[key.machine] = true
		}
	}
	return machines
}

// tryRelayed tries once to link with machine through relay and paces the next try.
func (l *loop) tryRelayed(relay *heldLink, machine farmwire.PeerIntroduction, try *farmTry) {
	d := l.discovery
	warning := "relayed " + relay.peer + " " + machine.Machine
	conn, err := d.dialRelay(l.ctx, relay, machine.Machine)
	if err == nil {
		err = d.exchange(l.ctx, conn, connectionRoute{relay: relay.peer, introduced: machine, dialled: true})
	}
	if err != nil {
		d.warnOnce(warning, "peerservice: a connection through a relay opened no link", err)
	} else {
		d.clearWarning(warning)
	}
	d.relayMu.Lock()
	try.opening = false
	if err == nil {
		try.wait = 0
	}
	try.failed()
	d.relayMu.Unlock()
	d.wakeFarms()
}

// dialRelay has the peer of relay carry a connection to machine, and returns this machine's end of it.
func (d *Discovery) dialRelay(ctx context.Context, relay *heldLink, machine string) (net.Conn, error) {
	leg, err := d.openLeg(ctx, relay, farmwire.PeerRelay{Machine: machine})
	if err != nil {
		return nil, fmt.Errorf("reach %s through the relay %s: %w", machine, relay.peer, err)
	}
	return d.endOf(ctx, leg), nil
}

// openLeg opens the connection to the peer of open that carries what names says.
// A side that holds no login to the peer gets the connection too.
func (d *Discovery) openLeg(ctx context.Context, open *heldLink, names farmwire.PeerRelay) (*relayLeg, error) {
	peer, err := d.peerOf(open)
	if err != nil {
		return nil, err
	}
	if open.ssh && peer.SSHLink.Destination == "" {
		return d.askForLeg(ctx, open, names)
	}
	return d.dialLeg(ctx, open, peer, names)
}

// dialLeg dials peer, which open is the link to, and has it take the connection as what names says.
func (d *Discovery) dialLeg(ctx context.Context, open *heldLink, peer peerengine.Peer, names farmwire.PeerRelay) (*relayLeg, error) {
	bounded, cancel := context.WithTimeout(ctx, exchangeBound)
	defer cancel()
	conn, remote, err := d.dialPeer(ctx, bounded, open, peer)
	if err != nil {
		return nil, err
	}
	link, err := d.nameConnection(bounded, conn, open.publicKey, farmwire.PeerVerdict{Relay: &names})
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	leg := &relayLeg{conn: link, peer: open.peer, publicKey: open.publicKey, remote: remote}
	d.holdLeg(leg)
	return leg, nil
}

// askForLeg asks the peer of open to open the connection names says, and returns it once it has come.
func (d *Discovery) askForLeg(ctx context.Context, open *heldLink, names farmwire.PeerRelay) (*relayLeg, error) {
	bounded, cancel := context.WithTimeout(ctx, exchangeBound)
	defer cancel()
	names.Request = rand.Text()
	waiting := &awaitedLeg{peer: open.peer, leg: make(chan *relayLeg, 1)}
	d.relayMu.Lock()
	if d.legsAwaited == nil {
		d.legsAwaited = map[string]*awaitedLeg{}
	}
	d.legsAwaited[names.Request] = waiting
	d.relayMu.Unlock()

	err := open.sendThroughWriter(bounded, farmwire.FramePeerRelayRequest, names)
	if err == nil {
		select {
		case leg := <-waiting.leg:
			return leg, nil
		case <-open.done:
			err = errors.New("the link to the peer ended")
		case <-bounded.Done():
			err = fmt.Errorf("the peer opened no connection: %w", bounded.Err())
		}
	}
	d.relayMu.Lock()
	delete(d.legsAwaited, names.Request)
	d.relayMu.Unlock()
	select {
	case leg := <-waiting.leg:
		d.endLeg(leg)
	default:
	}
	return nil, err
}

// awaits reports whether this machine asked the peer called name for the leg request names.
func (d *Discovery) awaits(request, name string) bool {
	d.relayMu.Lock()
	defer d.relayMu.Unlock()
	waiting := d.legsAwaited[request]
	return waiting != nil && waiting.peer == name
}

// deliverLeg hands leg to the side of this machine that asked for it under request, and ends a leg none waits for.
func (d *Discovery) deliverLeg(request string, leg *relayLeg) {
	d.relayMu.Lock()
	waiting := d.legsAwaited[request]
	delete(d.legsAwaited, request)
	if waiting != nil {
		waiting.leg <- leg
	}
	d.relayMu.Unlock()
	if waiting == nil {
		d.endLeg(leg)
	}
}

// answerRelay takes the connection link, which the proven peer opened by way as what names says.
// ctx bounds the connection's life.
func (d *Discovery) answerRelay(
	ctx context.Context, link *farmwire.Conn, peer provedPeer, remote netip.Addr, names farmwire.PeerRelay, way connectionRoute,
) error {
	record, err := peerengine.ReadRecord(d.Dirs)
	if err != nil {
		_ = link.Close()
		return err
	}
	leg := &relayLeg{conn: link, publicKey: peer.publicKey, remote: remote, sourceHidden: d.HiddenSource && !way.ssh}
	caller, admitted := callerOf(record, peer, way)
	if !admitted || way.relay != "" {
		return d.refuseLeg(leg, errors.New(refusalUnlearned))
	}
	leg.peer = caller.Name
	d.holdLeg(leg)
	switch {
	case names.Request != "":
		if !d.awaits(names.Request, caller.Name) {
			return d.refuseLeg(leg, errors.New("this machine asked for no such connection"))
		}
		if err := d.takeLeg(leg, names); err != nil {
			return err
		}
		d.deliverLeg(names.Request, leg)
	case names.FromRelay:
		machine, err := d.introducedBy(record, caller.Name, names.Machine)
		if err != nil {
			return d.refuseLeg(leg, err)
		}
		if err := d.takeLeg(leg, names); err != nil {
			return err
		}
		d.linkWork.Go(func() { d.answerRelayed(ctx, leg, machine) })
	default:
		d.linkWork.Go(func() {
			onward, err := d.openOnward(ctx, caller.Name, names.Machine)
			d.frames.RLock()
			defer d.frames.RUnlock()
			if err != nil {
				d.warnRefusedRelay(caller.Name, names.Machine, d.refuseLeg(leg, err))
				return
			}
			if err := d.takeLeg(leg, names); err != nil {
				d.endLeg(onward)
				d.giveRelayed(caller.Name)
				return
			}
			d.clearWarning(refusedRelayKey(caller.Name))
			d.joinLegs(ctx, leg, onward)
		})
	}
	return nil
}

// refuseLeg tells the far side of leg why this machine does not take it, closes it and returns the refusal.
func (d *Discovery) refuseLeg(leg *relayLeg, cause error) error {
	refused := sendFrame(leg.conn, farmwire.FramePeerVerdict, farmwire.PeerVerdict{Refusal: cause.Error()})
	d.endLeg(leg)
	return errors.Join(fmt.Errorf("a relayed connection is refused: %w", cause), refused)
}

// takeLeg tells the far side of leg that this machine takes it as what names says, and ends leg when that fails.
func (d *Discovery) takeLeg(leg *relayLeg, names farmwire.PeerRelay) error {
	err := sendFrame(leg.conn, farmwire.FramePeerVerdict, farmwire.PeerVerdict{Relay: &names})
	if err != nil {
		d.endLeg(leg)
	}
	return err
}

// takeRelayRequest opens to the peer of open the connection the peer asks for;
// an error ends the link.
func (d *Discovery) takeRelayRequest(ctx context.Context, open *heldLink, body []byte) error {
	if open.relay != "" {
		return errors.New("a peer reached through a relay asks for a relayed connection")
	}
	if !open.relayFrames.admit(time.Now()) {
		return errors.New("the peer asks for relayed connections faster than the bound")
	}
	var names farmwire.PeerRelay
	if err := json.Unmarshal(body, &names); err != nil {
		return fmt.Errorf("decode the peer's relay request: %w", err)
	}
	d.linkWork.Go(func() {
		if err := d.answerRelayRequest(ctx, open, names); err != nil {
			d.warnRefusedRelay(open.peer, names.Machine, err)
			return
		}
		// A request from a relay brings another machine's connection, so it says nothing of what this peer asks for.
		if !names.FromRelay {
			d.clearWarning(refusedRelayKey(open.peer))
		}
	})
	return nil
}

// answerRelayRequest opens to the peer of open the connection names asks for, as the relay or as an end of it.
func (d *Discovery) answerRelayRequest(ctx context.Context, open *heldLink, names farmwire.PeerRelay) error {
	peer, err := d.peerOf(open)
	if err != nil {
		return err
	}
	if peer.SSHLink.Destination == "" && open.ssh {
		return errors.New("this machine holds no login to the peer")
	}
	if names.FromRelay {
		record, err := peerengine.ReadRecord(d.Dirs)
		if err != nil {
			return err
		}
		machine, err := d.introducedBy(record, open.peer, names.Machine)
		if err != nil {
			return err
		}
		leg, err := d.dialLeg(ctx, open, peer, names)
		if err != nil {
			return err
		}
		d.answerRelayed(ctx, leg, machine)
		return nil
	}
	onward, err := d.openOnward(ctx, open.peer, names.Machine)
	if err != nil {
		return err
	}
	leg, err := d.dialLeg(ctx, open, peer, names)
	if err != nil {
		d.endLeg(onward)
		d.giveRelayed(open.peer)
		return err
	}
	d.joinLegs(ctx, leg, onward)
	return nil
}

// refusedRelayKey returns the key of the warning that a relayed connection of the peer called from did not open.
func refusedRelayKey(from string) string { return "relay " + from }

// warnRefusedRelay logs, once per episode of the peer called from, that its relayed connection to machine did not open.
func (d *Discovery) warnRefusedRelay(from, machine string, err error) {
	d.warnOnce(refusedRelayKey(from), "peerservice: a relayed connection does not open", fmt.Errorf("to %q: %w", machine, err))
}

// takeRelayed reports whether the peer called from may hold one more relayed connection,
// and counts it when it may.
func (d *Discovery) takeRelayed(from string) bool {
	d.relayMu.Lock()
	defer d.relayMu.Unlock()
	if d.relayedBy[from] >= maxRelayedPerPeer {
		return false
	}
	if d.relayedBy == nil {
		d.relayedBy = map[string]int{}
	}
	d.relayedBy[from]++
	return true
}

// giveRelayed stops counting one relayed connection of the peer called from.
func (d *Discovery) giveRelayed(from string) {
	d.relayMu.Lock()
	defer d.relayMu.Unlock()
	d.relayedBy[from]--
	if d.relayedBy[from] == 0 {
		delete(d.relayedBy, from)
	}
}

// introducedBy returns what the peer called relay last said of machine.
func (d *Discovery) introducedBy(record peerengine.Record, relay, machine string) (farmwire.PeerIntroduction, error) {
	if open := d.openLink(relay); open != nil {
		for _, introduced := range open.introductions() {
			if introduced.Machine == machine && introduced.PublicKey != "" && introductionBar(record, introduced) == "" {
				return introduced, nil
			}
		}
	}
	return farmwire.PeerIntroduction{}, errors.New("the relay has not introduced the machine, or this machine refuses it")
}

// answerRelayed answers the connection of machine that leg carries.
func (d *Discovery) answerRelayed(ctx context.Context, leg *relayLeg, machine farmwire.PeerIntroduction) {
	key := "answer relayed " + leg.peer + " " + machine.Machine
	if err := d.exchange(ctx, d.endOf(ctx, leg), connectionRoute{relay: leg.peer, introduced: machine}); err != nil {
		d.warnOnce(key, "peerservice: a connection through a relay opened no link", err)
		return
	}
	d.clearWarning(key)
}

// openOnward opens the leg from this relay to the peer called to, for a connection of the peer called from.
// This machine relays only between two peers it has introduced to each other.
// A leg it returns counts against the bound of from until the caller gives it back or joins it.
func (d *Discovery) openOnward(ctx context.Context, from, to string) (*relayLeg, error) {
	record, err := peerengine.ReadRecord(d.Dirs)
	if err != nil {
		return nil, err
	}
	if !record.Joined || !record.Relay {
		return nil, errors.New("this machine is no relay")
	}
	asking, target := d.openLink(from), d.openLink(to)
	switch {
	case target == nil:
		return nil, fmt.Errorf("the relay has no link to %s", to)
	case asking == nil || !asking.introducible() || !target.introducible(),
		asking.keyToward(to) == "", target.keyToward(from) == "":
		return nil, fmt.Errorf("the relay does not bring %s and %s together", from, to)
	}
	if !d.takeRelayed(from) {
		return nil, fmt.Errorf("%s holds %d relayed connections, the most one peer may", from, maxRelayedPerPeer)
	}
	leg, err := d.openLeg(ctx, target, farmwire.PeerRelay{Machine: from, FromRelay: true})
	if err != nil {
		d.giveRelayed(from)
	}
	return leg, err
}

// joinLegs passes the bytes of two legs to each other until either ends, and then ends both.
// Once both have ended it gives back the connection counted for the peer of a.
// Legs joined on a machine that no longer relays end at once.
// It returns at once.
func (d *Discovery) joinLegs(ctx context.Context, a, b *relayLeg) {
	d.relayMu.Lock()
	a.carries, b.carries = true, true
	d.relayMu.Unlock()
	end := func() {
		d.endLeg(a)
		d.endLeg(b)
	}
	// A relay role withdrawn while the legs opened missed them, since they carried nothing yet.
	if !d.readRecordForRecheck().Relay {
		// Closing an SSH session can wait for its end.
		d.linkWork.Go(end)
	}
	netlog.Info("peerservice: a relayed connection opened", "from", a.peer, "to", b.peer)
	d.linkWork.Go(func() {
		stopClosing := context.AfterFunc(ctx, end)
		defer stopClosing()
		var back sync.WaitGroup
		back.Go(func() {
			defer end()
			_ = d.passOn(b, a)
		})
		err := d.passOn(a, b)
		end()
		back.Wait()
		d.giveRelayed(a.peer)
		netlog.Info("peerservice: a relayed connection ended", "from", a.peer, "to", b.peer, "err", err)
	})
}

// passOn sends every piece from brings on over to, until either ends.
func (d *Discovery) passOn(from, to *relayLeg) error {
	from.conn.SetSilence(linkSilence)
	for {
		frame, err := from.conn.Receive()
		if err != nil {
			return err
		}
		if frame.Type != farmwire.FramePeerRelayData {
			return fmt.Errorf("the peer sent a frame of type %d on a relayed connection", frame.Type)
		}
		if d.relaying != nil {
			d.relaying(frame.Body)
		}
		if err := to.conn.Send(farmwire.Frame{Type: farmwire.FramePeerRelayData, Body: frame.Body}); err != nil {
			return err
		}
	}
}

// endOf returns this machine's end of the relayed connection that leg carries.
// Closing it ends leg,
// and a leg that ends closes it.
func (d *Discovery) endOf(ctx context.Context, leg *relayLeg) net.Conn {
	near, far := net.Pipe()
	d.linkWork.Go(func() {
		stopClosing := context.AfterFunc(ctx, func() { d.endLeg(leg) })
		defer stopClosing()
		err := passBytes(leg.conn, far, farmwire.FramePeerRelayData)
		d.endLeg(leg)
		netlog.Debug("peerservice: a relayed connection ended", "relay", leg.peer, "err", err)
	})
	return near
}

// holdLeg counts leg as one this machine holds, so that it ends once its peer is dropped.
// A leg whose peer the record no longer holds ends at once.
func (d *Discovery) holdLeg(leg *relayLeg) {
	d.relayMu.Lock()
	if d.legs == nil {
		d.legs = map[*relayLeg]bool{}
	}
	d.legs[leg] = true
	d.relayMu.Unlock()
	// A peer dropped while the leg opened had its legs ended before this one was held.
	// Only this one is checked, so a record that fails to read now ends no other.
	if _, held := heldPeer(d.readRecordForRecheck(), leg.peer, leg.publicKey); !held {
		// Closing an SSH session can wait for its end.
		d.linkWork.Go(func() { _ = leg.conn.Close() })
	}
}

// endLeg closes leg and stops counting it.
func (d *Discovery) endLeg(leg *relayLeg) {
	d.relayMu.Lock()
	delete(d.legs, leg)
	d.relayMu.Unlock()
	_ = leg.conn.Close()
}

// endLegsNotHeld ends each leg whose peer record no longer holds, and each leg this machine relays once it is no relay.
func (d *Discovery) endLegsNotHeld(record peerengine.Record) {
	d.endLegsWhere(func(leg *relayLeg) bool {
		_, held := heldPeer(record, leg.peer, leg.publicKey)
		return !held || leg.carries && !record.Relay
	})
}

// endLegsWhere closes each leg that ends holds for;
// what the leg carries then ends by itself.
func (d *Discovery) endLegsWhere(ends func(*relayLeg) bool) {
	d.relayMu.Lock()
	defer d.relayMu.Unlock()
	for leg := range d.legs {
		if ends(leg) {
			// Closing an SSH session can wait for its end, which the lock must not wait out.
			d.linkWork.Go(func() { _ = leg.conn.Close() })
		}
	}
}

// directLinks returns the open links that pass no relay.
func (d *Discovery) directLinks() []*heldLink {
	d.linkMu.Lock()
	defer d.linkMu.Unlock()
	var links []*heldLink
	for _, open := range d.links {
		if open.relay == "" {
			links = append(links, open)
		}
	}
	return links
}

// openLink returns the open link to the peer whose entry is name, nil while there is none.
func (d *Discovery) openLink(name string) *heldLink {
	d.linkMu.Lock()
	defer d.linkMu.Unlock()
	return d.links[name]
}

// earlier returns the earlier of two times, of which the zero time is none.
func earlier(a, b time.Time) time.Time {
	if a.IsZero() || !b.IsZero() && b.Before(a) {
		return b
	}
	return a
}
