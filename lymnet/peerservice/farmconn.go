// farmconn.go opens and answers the farm connections between two peer services.
// Each carries the bytes between one hub's farm listener and the farm server of a linked peer.

package peerservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netlog"
	"github.com/Knatte18/lymnet/peerengine"
)

// maxPeerPairings is the most hubs of one peer this side holds a pairing of at once.
const maxPeerPairings = 64

// farmRequestBurst is how many farm requests a peer may send at once.
// It holds the tries each of its hubs makes while the wait after a failed try doubles to its ceiling once;
// a farm listener that starts on the peer begins that anew.
const farmRequestBurst = 5 * maxPeerPairings

// farmRequestsPerSecond is how many farm requests a second a peer may send past the burst.
const farmRequestsPerSecond = 4

// FarmEnd is a local end of farm connections: a hub's farm listener, or this machine's farm server.
type FarmEnd interface {
	// ConnectFarm connects to the end for one farm connection of the hub that pairing names.
	// An error says why the end takes none.
	ConnectFarm(ctx context.Context, pairing farmwire.Pairing) (net.Conn, error)
}

// farmKey names a farm connection.
type farmKey struct {
	// peer is the name of the far machine's entry, origin the hub's origin repository and hub its short name.
	peer, origin, hub string
	// serves says this machine holds the farm server, and otherwise it holds the hub's listener.
	serves bool
}

// farmConnection is one farm connection this machine carries.
type farmConnection struct {
	// link leads to the far machine, and local to this machine's end.
	link  *farmwire.Conn
	local net.Conn
	// publicKey is the key the far machine proved.
	publicKey string
	// remote is the tailnet address the far machine is at, and the zero address over SSH.
	remote netip.Addr
	// sourceHidden says a port proxy stands in for the far machine's address.
	sourceHidden bool
	// relayed says the connection passes a relay.
	relayed bool
	// done is closed once both ends of the connection are closed.
	done chan struct{}
}

// waitingRequest is a request that waits for a link's writer, sent as a frame of kind.
type waitingRequest struct {
	kind    farmwire.FrameType
	request any
	// sent is closed once the request is on the link.
	sent chan struct{}
}

// newFarmRequestRate returns the rate of the peer's farm requests, of which it sent none yet.
func newFarmRequestRate(now time.Time) frameRate {
	return frameRate{tokens: farmRequestBurst, burst: farmRequestBurst, perSecond: farmRequestsPerSecond, last: now}
}

// sendThroughWriter sends request as a frame of kind, and returns once it is on the link.
func (l *heldLink) sendThroughWriter(ctx context.Context, kind farmwire.FrameType, request any) error {
	waiting := waitingRequest{kind: kind, request: request, sent: make(chan struct{})}
	l.requestMu.Lock()
	l.requests = append(l.requests, waiting)
	l.requestMu.Unlock()
	select {
	case l.requestWake <- struct{}{}:
	default:
	}
	select {
	case <-waiting.sent:
		return nil
	case <-l.done:
		return errors.New("the link to the peer ended")
	case <-ctx.Done():
		return fmt.Errorf("send the peer a request over the link: %w", ctx.Err())
	}
}

// sendRequests sends every waiting request on open, after the introductions and keys that changed;
// an error is a failed send, which ends the link.
func (d *Discovery) sendRequests(open *heldLink) error {
	open.requestMu.Lock()
	requests := open.requests
	open.requests = nil
	open.requestMu.Unlock()
	d.frames.RLock()
	defer d.frames.RUnlock()
	// The peer refuses a relayed connection of a machine it does not yet know from an introduction,
	// and its refusal of a request reaches no one.
	if err := d.sendIntroductions(open); err != nil {
		return err
	}
	for _, waiting := range requests {
		if err := sendFrame(open.conn, waiting.kind, waiting.request); err != nil {
			return err
		}
		close(waiting.sent)
	}
	return nil
}

// takeFarmRequest keeps the pairing the peer of open sent and opens the farm connection when it asks for that.
// An error ends the link.
func (d *Discovery) takeFarmRequest(ctx context.Context, open *heldLink, body []byte) error {
	if d.FarmServer == nil {
		return errors.New("the peer asks for a farm connection of a side that has no farm server")
	}
	if !open.farms.admit(time.Now()) {
		return errors.New("the peer sends farm requests faster than the bound")
	}
	var request farmwire.PeerFarmRequest
	if err := json.Unmarshal(body, &request); err != nil {
		return fmt.Errorf("decode the peer's farm request: %w", err)
	}
	pairing := request.Pairing
	if pairing.Origin == "" {
		return errors.New("the peer's farm request names no hub origin")
	}
	// The peer is who the link proved it to be, whatever name it gives itself.
	pairing.Peer = open.peer
	key := farmKey{peer: open.peer, origin: pairing.Origin, hub: pairing.Hub, serves: true}
	if !d.keepPairing(key, pairing) {
		return errors.New("the peer names more hubs than a link holds")
	}
	if request.Dial && !d.draining.Load() {
		d.linkWork.Go(func() { d.dialAsFarm(ctx, open, key, pairing) })
	}
	return nil
}

// keepPairing holds pairing under key, and reports false when the peer has too many already.
func (d *Discovery) keepPairing(key farmKey, pairing farmwire.Pairing) bool {
	d.farmMu.Lock()
	defer d.farmMu.Unlock()
	if _, held := d.pairings[key]; !held {
		count := 0
		for other := range d.pairings {
			if other.peer == key.peer {
				count++
			}
		}
		if count == maxPeerPairings {
			return false
		}
	}
	if d.pairings == nil {
		d.pairings = map[farmKey]farmwire.Pairing{}
	}
	d.pairings[key] = pairing
	return true
}

// forgetPairings drops every pairing held of peer.
func (d *Discovery) forgetPairings(peer string) {
	d.farmMu.Lock()
	defer d.farmMu.Unlock()
	for key := range d.pairings {
		if key.peer == peer {
			delete(d.pairings, key)
		}
	}
}

// dialAsFarm opens an SSH session to the peer of open and carries the farm connection of key over it.
// It does nothing while an earlier request of key still opens one.
func (d *Discovery) dialAsFarm(ctx context.Context, open *heldLink, key farmKey, pairing farmwire.Pairing) {
	d.farmMu.Lock()
	if d.farmsOpening[key] {
		d.farmMu.Unlock()
		return
	}
	if d.farmsOpening == nil {
		d.farmsOpening = map[farmKey]bool{}
	}
	d.farmsOpening[key] = true
	d.farmMu.Unlock()
	defer func() {
		d.farmMu.Lock()
		delete(d.farmsOpening, key)
		d.farmMu.Unlock()
	}()

	warning := key.warning()
	// The peer asks only while it holds no such connection, so one held here is dead.
	d.endFarm(key)
	bounded, cancel := context.WithTimeout(ctx, exchangeBound)
	defer cancel()
	local, err := d.FarmServer.ConnectFarm(bounded, pairing)
	if err != nil {
		d.warnOnce(warning, "peerservice: the farm server takes no connection of a peer", err)
		return
	}
	if err := d.dialFarm(ctx, open, key, local); err != nil {
		_ = local.Close()
		d.warnOnce(warning, "peerservice: a farm connection to a peer does not open", err)
		return
	}
	d.clearWarning(warning)
}

// warning returns the key of the log episode of the farm connection k names.
func (k farmKey) warning() string {
	return "farm " + k.peer + " " + k.origin + " " + k.hub + " " + strconv.FormatBool(k.serves)
}

// dialFarm opens a connection to the peer of open the way its link runs and carries the farm connection of key over it.
// local is this machine's end, which the farm connection closes once it is carried and dialFarm otherwise leaves open.
func (d *Discovery) dialFarm(ctx context.Context, open *heldLink, key farmKey, local net.Conn) error {
	bounded, cancel := context.WithTimeout(ctx, exchangeBound)
	defer cancel()
	peer, err := d.peerOf(open)
	if err != nil {
		return err
	}
	conn, remote, err := d.dialPeer(ctx, bounded, open, peer)
	if err != nil {
		return err
	}
	farm := farmwire.PeerFarm{Origin: key.origin, Hub: key.hub, FromFarm: key.serves}
	link, err := d.nameConnection(bounded, conn, open.publicKey, farmwire.PeerVerdict{Farm: &farm})
	if err != nil {
		_ = conn.Close()
		return err
	}
	d.carryFarm(ctx, key, &farmConnection{
		link: link, local: local, publicKey: open.publicKey, remote: remote, relayed: open.relay != "",
	})
	return nil
}

// dialPeer connects to peer the way open, its link, runs.
// It returns the tailnet address it dialled, the zero address on any other way.
// opening bounds the connect, and ctx the life of what the connection runs in.
func (d *Discovery) dialPeer(ctx, opening context.Context, open *heldLink, peer peerengine.Peer) (net.Conn, netip.Addr, error) {
	var conn net.Conn
	var remote netip.Addr
	var err error
	switch {
	case open.relay != "":
		relay := d.openLink(open.relay)
		if relay == nil {
			return nil, remote, fmt.Errorf("the relay %s, which reaches peer %s, is away", open.relay, open.peer)
		}
		conn, err = d.dialRelay(ctx, relay, open.hello)
	case open.ssh && peer.SSHLink.Destination == "":
		return nil, remote, errors.New("this machine holds no login to the peer")
	case open.ssh:
		// The session outlives its opening, so only the service's own end bounds it.
		conn, err = d.dialSSHFunc()(ctx, d.Dirs, peer)
	default:
		if remote, err = d.farmAddress(open, peer); err != nil {
			return nil, remote, err
		}
		conn, err = d.dialFunc()(opening, net.JoinHostPort(remote.String(), strconv.Itoa(d.portNumber())))
	}
	if err != nil {
		return nil, remote, fmt.Errorf("connect to peer %s: %w", open.peer, err)
	}
	return conn, remote, nil
}

// peerOf returns the entry the record holds of the peer of open under its key.
func (d *Discovery) peerOf(open *heldLink) (peerengine.Peer, error) {
	record, err := peerengine.ReadRecord(d.Dirs)
	if err != nil {
		return peerengine.Peer{}, err
	}
	peer, held := heldPeer(record, open.peer, open.publicKey)
	if !held {
		return peerengine.Peer{}, fmt.Errorf("the peer record holds peer %s no more", open.peer)
	}
	return peer, nil
}

// heldPeer returns the entry of record called name whose key is publicKey, and false on a machine that has not joined.
func heldPeer(record peerengine.Record, name, publicKey string) (peerengine.Peer, bool) {
	at := slices.IndexFunc(record.Peers, func(peer peerengine.Peer) bool {
		return peer.Name == name && peer.PublicKey == publicKey
	})
	if !record.Joined || at < 0 {
		return peerengine.Peer{}, false
	}
	return record.Peers[at], true
}

// farmAddress returns the tailnet address of the peer of open, whose link runs over the tailnet.
// Behind a port proxy a link this side answered names the proxy, so the address is that of the peer's node.
func (d *Discovery) farmAddress(open *heldLink, peer peerengine.Peer) (netip.Addr, error) {
	if open.dialled || !d.HiddenSource {
		return open.remote, nil
	}
	for _, node := range d.currentStatus().Peers {
		if peer.Node == "" || node.ID != peer.Node {
			continue
		}
		for _, address := range node.Addresses {
			if address.Is4() {
				return address, nil
			}
		}
	}
	return netip.Addr{}, fmt.Errorf("no tailnet address of peer %s is known behind this machine's port proxy", open.peer)
}

// nameConnection proves both ends of conn, which this side opened, and has the far side take it as what names says.
// That is a farm connection or a relay's, and the far side must prove publicKey.
func (d *Discovery) nameConnection(
	ctx context.Context, conn net.Conn, publicKey string, names farmwire.PeerVerdict,
) (*farmwire.Conn, error) {
	d.frames.RLock()
	defer d.frames.RUnlock()
	stopClosing := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stopClosing()
	link, peer, err := d.provePeer(ctx, conn, true)
	if err != nil {
		return nil, err
	}
	if link == nil {
		return nil, errors.New("the peer asked for this machine's keys on a connection it answered")
	}
	taken := false
	defer func() {
		if !taken {
			_ = link.Close()
		}
	}()
	if peer.publicKey != publicKey {
		return nil, fmt.Errorf("machine %s proved another key than the linked peer's", peer.hello)
	}
	if err := sendFrame(link, farmwire.FramePeerVerdict, names); err != nil {
		return nil, err
	}
	var theirs farmwire.PeerVerdict
	if err := receiveFrame(link, farmwire.FramePeerVerdict, &theirs); err != nil {
		return nil, err
	}
	switch {
	case theirs.Refusal != "":
		return nil, fmt.Errorf("peer %s does not take the connection: %s", peer.hello, theirs.Refusal)
	case !samePart(theirs.Farm, names.Farm) || !samePart(theirs.Relay, names.Relay):
		return nil, fmt.Errorf("peer %s runs a build that takes no such connection", peer.hello)
	}
	taken = true
	return link, nil
}

// samePart reports whether two optional parts of a verdict are both absent or say the same.
func samePart[T comparable](a, b *T) bool {
	return a == b || a != nil && b != nil && *a == *b
}

// answerFarm takes the farm connection farm names, which the proven peer opened by way, and carries it.
// It answers with a refusal, and closes link, when this machine has no end for it.
// opening bounds the answer, and ctx the connection's life.
func (d *Discovery) answerFarm(
	ctx, opening context.Context, link *farmwire.Conn, peer provedPeer, remote netip.Addr, farm farmwire.PeerFarm, way connectionRoute,
) error {
	key, local, err := d.localEnd(opening, peer, farm, way)
	if err != nil {
		refused := sendFrame(link, farmwire.FramePeerVerdict, farmwire.PeerVerdict{Refusal: err.Error()})
		_ = link.Close()
		return errors.Join(fmt.Errorf("no farm connection with peer %s: %w", peer.hello, err), refused)
	}
	if err := sendFrame(link, farmwire.FramePeerVerdict, farmwire.PeerVerdict{Farm: &farm}); err != nil {
		_, _ = local.Close(), link.Close()
		return err
	}
	d.carryFarm(ctx, key, &farmConnection{
		link: link, local: local, publicKey: peer.publicKey, remote: remote, sourceHidden: d.HiddenSource && !way.ssh,
		relayed: way.relay != "",
	})
	return nil
}

// localEnd connects this machine's end of the farm connection farm, which the proven peer asks for by way.
// An earlier connection of the same key is ended first.
// An error is why the peer gets none, in words it may read.
func (d *Discovery) localEnd(ctx context.Context, peer provedPeer, farm farmwire.PeerFarm, way connectionRoute) (farmKey, net.Conn, error) {
	record, err := peerengine.ReadRecord(d.Dirs)
	if err != nil {
		netlog.Warn("peerservice: the peer record is not read, so a farm connection is refused", "err", err)
		return farmKey{}, nil, errors.New("the peer record does not read")
	}
	caller, admitted := callerOf(record, peer, way)
	if !admitted {
		return farmKey{}, nil, errors.New(refusalUnlearned)
	}
	name := caller.Name
	key := farmKey{peer: name, origin: farm.Origin, hub: farm.Hub, serves: !farm.FromFarm}
	if d.draining.Load() {
		return key, nil, errors.New("this machine's peer service restarts as another lym once its active runs end")
	}

	end, pairing := d.FarmServer, farmwire.Pairing{}
	if key.serves {
		d.farmMu.Lock()
		held, paired := d.pairings[key]
		d.farmMu.Unlock()
		if d.FarmServer == nil || !paired {
			return key, nil, errors.New("this machine holds no pairing of the hub")
		}
		pairing = held
	} else {
		hub, found := d.sendingHub(record, caller, key)
		if !found {
			return key, nil, errors.New("this machine sends no runs of the hub to the peer")
		}
		end, pairing = hub.Listener, hub.pairing(name)
	}
	d.endFarm(key)
	local, err := end.ConnectFarm(ctx, pairing)
	return key, local, err
}

// callerOf returns the entry of the proven peer that opened a connection by way.
// It reports false for a key record holds no entry of, and for an SSH login of an entry that was admitted to none.
func callerOf(record peerengine.Record, peer provedPeer, way connectionRoute) (peerengine.Peer, bool) {
	at := slices.IndexFunc(record.Peers, func(held peerengine.Peer) bool { return held.PublicKey == peer.publicKey })
	if !record.Joined || at < 0 || way.ssh && !record.Peers[at].SSHLink.Admitted {
		return peerengine.Peer{}, false
	}
	return record.Peers[at], true
}

// sendingHub returns the hub that key names whose runs this machine sends to peer, and false when it sends it none.
func (d *Discovery) sendingHub(record peerengine.Record, peer peerengine.Peer, key farmKey) (Hub, bool) {
	hubs, err := d.Facts.Hubs()
	if err != nil {
		netlog.Warn("peerservice: this machine's hubs are not read, so a farm connection is refused", "err", err)
		return Hub{}, false
	}
	at := slices.IndexFunc(hubs, func(hub Hub) bool {
		return hub.Origin == key.origin && hub.Name == key.hub && sendsTo(record, hub, peer)
	})
	if at < 0 {
		return Hub{}, false
	}
	return hubs[at], true
}

// sendsTo reports whether this machine, whose record is given, sends runs of hub to peer over farm connections.
func sendsTo(record peerengine.Record, hub Hub, peer peerengine.Peer) bool {
	return record.Joined && record.Send && peer.Farms && !peer.BlockedBy &&
		hub.Origin != "" && hub.Token != "" && hub.Listener != nil
}

// carryFarm holds carried as the farm connection of key, in place of any other, and relays it until it ends.
// It does not wait for that end, and closes both ends of carried once the relay ends.
// A connection whose peer the record no longer holds ends at once.
func (d *Discovery) carryFarm(ctx context.Context, key farmKey, carried *farmConnection) {
	carried.done = make(chan struct{})
	d.farmMu.Lock()
	replaced := d.farms[key]
	if d.farms == nil {
		d.farms = map[farmKey]*farmConnection{}
	}
	d.farms[key] = carried
	d.farmMu.Unlock()
	if replaced != nil {
		d.linkWork.Go(replaced.end)
	}
	netlog.Info("peerservice: a farm connection opened", "peer", key.peer, "origin", key.origin, "hub", key.hub, "serves", key.serves)
	began := time.Now()
	d.linkWork.Go(func() {
		stopClosing := context.AfterFunc(ctx, carried.end)
		defer stopClosing()
		err := passBytes(carried.link, carried.local, farmwire.FramePeerFarmData)
		netlog.Info("peerservice: a farm connection ended",
			"peer", key.peer, "origin", key.origin, "hub", key.hub, "serves", key.serves, "err", err)
		d.farmMu.Lock()
		if d.farms[key] == carried {
			delete(d.farms, key)
		}
		d.farmMu.Unlock()
		close(carried.done)
		d.settleFarm(key, time.Since(began))
	})
	// A peer dropped while the connection opened had its connections ended before this one was held.
	// Only this one is checked, so a record that fails to read now ends no other.
	if _, held := heldPeer(d.readRecordForRecheck(), key.peer, carried.publicKey); !held {
		d.linkWork.Go(carried.end)
	}
}

// readRecordForRecheck returns the peer record for the check of a connection just opened.
// A record that does not read is logged and returned as the zero record, which holds no peer and relays nothing.
func (d *Discovery) readRecordForRecheck() peerengine.Record {
	record, err := peerengine.ReadRecord(d.Dirs)
	if err != nil {
		netlog.Warn("peerservice: the peer record is not read, so a connection just opened ends", "err", err)
	}
	return record
}

// end closes both ends of the connection, which frees a read or write blocked on either.
func (c *farmConnection) end() {
	// The local end goes first, since closing an SSH session can wait for its end.
	_ = c.local.Close()
	_ = c.link.Close()
}

// passBytes passes the bytes of local and the frames of kind on link to each other until either ends.
// It closes both, and returns why the link ended.
func passBytes(link *farmwire.Conn, local net.Conn, kind farmwire.FrameType) error {
	link.SetSilence(linkSilence)
	end := func() { _, _ = local.Close(), link.Close() }
	var sending sync.WaitGroup
	sending.Go(func() {
		defer end()
		chunk := make([]byte, farmwire.MaxChunkBytes)
		for {
			n, err := local.Read(chunk)
			if n > 0 && link.Send(farmwire.Frame{Type: kind, Body: chunk[:n]}) != nil {
				return
			}
			if err != nil {
				return
			}
		}
	})
	defer sending.Wait()
	defer end()
	for {
		frame, err := link.Receive()
		if err != nil {
			return err
		}
		if frame.Type != kind {
			return fmt.Errorf("the peer sent a frame of type %d where type %d was due", frame.Type, kind)
		}
		if _, err := local.Write(frame.Body); err != nil {
			return fmt.Errorf("pass the peer's bytes on: %w", err)
		}
	}
}

// endFarm ends the farm connection of key and returns once both its ends are closed; with none it does nothing.
func (d *Discovery) endFarm(key farmKey) {
	d.farmMu.Lock()
	held := d.farms[key]
	d.farmMu.Unlock()
	if held == nil {
		return
	}
	held.end()
	<-held.done
}

// endConnectionsNotHeld ends the farm connections and the legs of relayed ones to each peer the record no longer holds.
// A peer is held under the key it proved.
// It ends every one on a machine that left, and on one whose record does not read.
func (d *Discovery) endConnectionsNotHeld() {
	record, err := peerengine.ReadRecord(d.Dirs)
	if err != nil {
		netlog.Warn("peerservice: the peer record is not read, so the farm connections and relayed connections end", "err", err)
	}
	d.endLegsNotHeld(record)
	d.endFarmsWhere(func(key farmKey, carried *farmConnection) bool {
		_, held := heldPeer(record, key.peer, carried.publicKey)
		return !held
	})
}

// endFarmsNotAdmitted ends each farm connection over the tailnet whose address admits does not hold.
// It spares those whose source a port proxy hides.
func (d *Discovery) endFarmsNotAdmitted(admits func(netip.Addr) bool) {
	d.endFarmsWhere(func(_ farmKey, carried *farmConnection) bool {
		return carried.remote.IsValid() && !carried.sourceHidden && !admits(carried.remote)
	})
}

// endFarmsWhere closes each farm connection that ends holds for; each then ends by itself.
func (d *Discovery) endFarmsWhere(ends func(farmKey, *farmConnection) bool) {
	d.farmMu.Lock()
	defer d.farmMu.Unlock()
	for key, carried := range d.farms {
		if ends(key, carried) {
			// Closing an SSH session can wait for its end, which the lock must not wait out.
			d.linkWork.Go(carried.end)
		}
	}
}
