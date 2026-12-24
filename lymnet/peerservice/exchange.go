// exchange.go speaks the opening of one connection between two peer services over farmwire.
// It proves both keys, learns the peer, trades verdicts and then what each machine says of itself.

package peerservice

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/peerengine"
)

// exchangeBound bounds the whole opening of a connection.
const exchangeBound = 30 * time.Second

// exchangeSilence bounds the wait for each frame of an opening.
const exchangeSilence = 10 * time.Second

// exchangeHeartbeat is the heartbeat period of an opening's connection.
const exchangeHeartbeat = 5 * time.Second

// linkSilence bounds the wait for each frame of an open link.
// A link sends nothing for up to two heartbeat periods when a frame skips a tick, so the bound spans many of them.
const linkSilence = time.Minute

// The words a verdict refuses a peer with.
// A proven blocked key is told of its block, and every other refusal is one of the rest.
const (
	refusalBlocked   = "blocked"
	refusalUnlearned = "unlearned"
	refusalNameHeld  = "name held by another key"
	refusalFull      = "full"
)

// provedPeer is the far end of a connection after its proofs.
type provedPeer struct {
	// hello is the machine name the far end stated.
	hello string
	// publicKey is the key it proved, in the record's text form.
	publicKey string
}

// connectionRoute is how a connection came to be; the zero value is one this side answers over the tailnet.
type connectionRoute struct {
	// address is the tailnet address this side dialled.
	address netip.Addr
	// ssh says the connection runs over an SSH login.
	ssh bool
	// peer is the name of the entry this side logged in to over SSH.
	peer string
	// relay is the name of the peer that relays the connection, empty for one that passes no relay.
	relay string
	// introduced is what relay said of the machine at the far end.
	introduced farmwire.PeerIntroduction
	// dialled says this side asked relay for the connection.
	dialled bool
}

// dialling reports whether this side opened the connection.
func (r connectionRoute) dialling() bool {
	return r.address.IsValid() || r.peer != "" || r.dialled
}

// admitsProved returns an error when the connection is relayed and peer is not the machine the relay introduced.
func (r connectionRoute) admitsProved(peer provedPeer) error {
	if r.relay == "" || peer.hello == r.introduced.Machine && peer.publicKey == r.introduced.PublicKey {
		return nil
	}
	return fmt.Errorf("the relay %s introduced %s, and machine %s proved another key or name", r.relay, r.introduced.Machine, peer.hello)
}

// exchange proves both ends of conn and learns the peer.
// It trades verdicts and what each machine says of itself, and then hands the connection to link.
// The side that opened the connection sends first.
// Over SSH it learns nothing, and links only a peer the record already holds for that login.
// Through a relay the far side must be the machine the relay introduced.
// A connection the far side opened as a farm connection or a relay's is carried as one instead.
// It learns nothing from such a connection either.
// It closes conn unless a link holds it open, and ctx bounds that link's life.
func (d *Discovery) exchange(ctx context.Context, conn net.Conn, way connectionRoute) error {
	d.frames.RLock()
	defer d.frames.RUnlock()
	bounded, cancel := context.WithTimeout(ctx, exchangeBound)
	defer cancel()
	stopClosing := context.AfterFunc(bounded, func() { _ = conn.Close() })
	defer stopClosing()

	dialling := way.dialling()
	remote, _ := remoteAddress(conn)
	link, peer, err := d.provePeer(bounded, conn, dialling)
	if err != nil {
		return err
	}
	// A peer that only asked for this machine's keys leaves no link.
	if link == nil {
		_ = conn.Close()
		return nil
	}
	handedOn := false
	defer func() {
		if !handedOn {
			_ = link.Close()
		}
	}()

	if err := way.admitsProved(peer); err != nil {
		return err
	}

	// The dialling side sends its verdict first, which also says what the connection is.
	var opening farmwire.PeerVerdict
	if !dialling {
		if err := receiveFrame(link, farmwire.FramePeerVerdict, &opening); err != nil {
			return err
		}
		switch {
		case opening.Farm != nil:
			handedOn = true
			return d.answerFarm(ctx, bounded, link, peer, remote, *opening.Farm, way)
		case opening.Relay != nil:
			handedOn = true
			return d.answerRelay(ctx, link, peer, remote, *opening.Relay, way)
		}
	}

	var name string
	host := d.hostAddress()
	if way.ssh || way.relay != "" {
		// A destination formed of a tailnet address says nothing of a link that does not run over the tailnet.
		host = ""
	}
	if way.ssh {
		name, err = d.agreeOverSSH(link, peer, way.peer, opening)
	} else {
		name, err = d.learnAndAgree(link, peer, remote, way, opening)
	}
	if err != nil {
		return err
	}
	own, err := d.ownOffer(name, host)
	if err != nil {
		return fmt.Errorf("build what this machine says of itself to peer %s: %w", name, err)
	}
	ownToken, err := peerengine.EncodeOffer(own)
	if err != nil {
		return err
	}
	if dialling {
		if err := sendFrame(link, farmwire.FramePeerOffer, farmwire.PeerOffer{Token: ownToken}); err != nil {
			return err
		}
	}
	var received farmwire.PeerOffer
	if err := receiveFrame(link, farmwire.FramePeerOffer, &received); err != nil {
		return err
	}
	word, err := readPeerOffer(received, peer.hello, peer.publicKey, remote, way.address.IsValid())
	if err != nil {
		return err
	}
	if err := d.recordWord(name, word); err != nil {
		return err
	}
	if !dialling {
		if err := sendFrame(link, farmwire.FramePeerOffer, farmwire.PeerOffer{Token: ownToken}); err != nil {
			return err
		}
	}
	handedOn = true
	link.SetSilence(linkSilence)
	return d.link(ctx, link, linkedPeer{
		name: name, hello: peer.hello, publicKey: peer.publicKey, remote: remote, dialled: dialling, ssh: way.ssh, relay: way.relay,
	})
}

// agreeOverSSH trades verdicts with the proven peer of a connection over SSH and returns the name of the peer's entry.
// dialled names the entry this side logged in to, and is empty on the answering side, which holds the peer's opening.
// The answering side admits a key only of an entry that logs in here, and the other side only the key of that entry.
// A refusal of a connection this side opened is recorded as a meeting with its cause.
func (d *Discovery) agreeOverSSH(
	link *farmwire.Conn, peer provedPeer, dialled string, opening farmwire.PeerVerdict,
) (string, error) {
	record, err := peerengine.ReadRecord(d.Dirs)
	if err != nil {
		return "", err
	}
	name, ours, cause := "", refusalUnlearned, CauseUnlearnedOverSSH
	at := slices.IndexFunc(record.Peers, func(held peerengine.Peer) bool { return held.PublicKey == peer.publicKey })
	switch {
	case slices.ContainsFunc(record.Blocked, func(held peerengine.BlockedPeer) bool { return held.PublicKey == peer.publicKey }):
		ours, cause = refusalBlocked, CauseBlocked
	case !record.Joined || at < 0:
	case dialled == "" && record.Peers[at].SSHLink.Admitted:
		name, ours = record.Peers[at].Name, ""
	case dialled != "" && record.Peers[at].Name == dialled && record.Peers[at].SSHLink.Destination != "":
		name, ours = dialled, ""
	}
	theirs, err := swapVerdicts(link, dialled != "", ours, opening)
	if err != nil {
		return "", err
	}
	if theirs == refusalBlocked && name != "" {
		if err := peerengine.RecordBlockedBy(d.Dirs, name); err != nil {
			return "", err
		}
	}
	if ours == "" && theirs == "" {
		return name, nil
	}
	if ours == "" {
		cause = causeOfTheirs(theirs)
	}
	if dialled != "" {
		if err := d.recordRefusal(dialled, peer.publicKey, cause); err != nil {
			return "", err
		}
	}
	return "", fmt.Errorf("no link over SSH with peer %s: %s", peer.hello, cause)
}

// learnAndAgree learns the proven peer at remote, which the connection reached by way, and trades verdicts with it.
// opening is the verdict a peer that opened the connection sent already.
// It returns the name of the peer's entry, or the error that ends the connection, a refusal of either side among them.
// A refused connection is recorded as a meeting with its cause.
func (d *Discovery) learnAndAgree(
	link *farmwire.Conn, peer provedPeer, remote netip.Addr, way connectionRoute, opening farmwire.PeerVerdict,
) (string, error) {
	dialling := way.dialling()
	node, vouched := d.currentStatus().NodeAt(remote)
	// The address of a connection accepted behind a port proxy says nothing of its caller.
	hidden := d.HiddenSource && !dialling && way.relay == ""
	vouched = vouched && !hidden
	sighting := peerengine.Sighting{Name: peer.hello, PublicKey: peer.publicKey, Vouched: vouched, Relay: way.relay}
	if vouched {
		sighting.NodeID = node.ID
	}
	learned, err := peerengine.LearnPeer(d.Dirs, sighting, d.FarmUser)
	if err != nil {
		return "", fmt.Errorf("learn peer %s: %w", peer.hello, err)
	}
	ours := refusalOf(learned.Verdict)
	// Such a caller is told of a block alone, and nothing more is recorded of it.
	unplaced := hidden && ours != "" && ours != refusalBlocked
	if unplaced {
		ours = refusalUnlearned
	}
	theirs, err := swapVerdicts(link, dialling, ours, opening)
	if err != nil {
		return "", err
	}
	if theirs == refusalBlocked && learned.Name != "" {
		if err := peerengine.RecordBlockedBy(d.Dirs, learned.Name); err != nil {
			return "", err
		}
	}
	if ours == "" && theirs == "" {
		return learned.Name, nil
	}
	if unplaced {
		return "", fmt.Errorf("no link with a caller behind the port proxy that names itself %s: %s", peer.hello, causeOfOurs(learned.Verdict))
	}

	name, cause := learned.Name, causeOfTheirs(theirs)
	if name == "" {
		name = peer.hello
	}
	if ours != "" {
		cause = causeOfOurs(learned.Verdict)
	}
	if err := d.recordRefusal(name, peer.publicKey, cause); err != nil {
		return "", err
	}
	return "", fmt.Errorf("no link with peer %s: %s", name, cause)
}

// refusalOf returns the word a verdict refuses a peer with, empty for one that is admitted.
func refusalOf(verdict peerengine.LearnVerdict) string {
	switch verdict {
	case peerengine.LearnAdmitted:
		return ""
	case peerengine.LearnBlockedKey:
		return refusalBlocked
	case peerengine.LearnNameHeld:
		return refusalNameHeld
	case peerengine.LearnFull:
		return refusalFull
	case peerengine.LearnBlocked, peerengine.LearnUnlearned:
		return refusalUnlearned
	}
	panic(fmt.Sprintf("peerservice: unknown verdict %d", verdict))
}

// provePeer runs the handshake on conn.
// It returns the encrypted connection and the proven peer.
// It returns a nil connection and no error for a peer that only asked for this machine's keys.
func (d *Discovery) provePeer(ctx context.Context, conn net.Conn, dialling bool) (*farmwire.Conn, provedPeer, error) {
	// The exchange's timing never uses the After seam, which a test fires by hand.
	timing := farmwire.Timing{Heartbeat: exchangeHeartbeat, Silence: exchangeSilence, After: time.After}
	var handshake *farmwire.PeerHandshake
	var err error
	if dialling {
		handshake, err = farmwire.DialPeer(ctx, conn, farmwire.PeerHello{Machine: d.Machine}, rand.Reader, timing)
	} else {
		handshake, err = farmwire.AcceptPeer(ctx, conn, d.answerPeer, rand.Reader, timing)
	}
	if err != nil {
		return nil, provedPeer{}, fmt.Errorf("handshake with the peer: %w", err)
	}
	if handshake.Theirs.Asking {
		return nil, provedPeer{}, nil
	}
	peer := provedPeer{hello: handshake.Theirs.Machine}
	link, key, err := handshake.Prove(func(claimed ed25519.PublicKey) (ed25519.PrivateKey, error) {
		return d.keyToward(peer.hello, claimed)
	})
	if err != nil {
		return nil, provedPeer{}, fmt.Errorf("prove the keys of the connection to peer %s: %w", peer.hello, err)
	}
	if peer.publicKey, err = peerengine.PeerKeyText(key); err != nil {
		_ = link.Close()
		return nil, provedPeer{}, err
	}
	return link, peer, nil
}

// answerPeer returns the hello this machine answers theirs with.
func (d *Discovery) answerPeer(theirs farmwire.PeerHello) (farmwire.PeerHello, error) {
	key, err := d.peerKey(theirs.Machine)
	if err != nil {
		return farmwire.PeerHello{}, err
	}
	hello := farmwire.PeerHello{Machine: d.Machine, PublicKey: key.Public().(ed25519.PublicKey)}
	trust, trusting, err := lymrelease.Trusted(d.Dirs.Release)
	if err != nil {
		return farmwire.PeerHello{}, fmt.Errorf("read the release key this machine trusts: %w", err)
	}
	if trusting {
		hello.ReleaseKey = lymrelease.EncodeKey(trust.Key)
	}
	return hello, nil
}

// keyToward returns this machine's private key for a peer that states hello and claims the public key claimed.
// The key of the entry or the block that holds claimed comes before the key of the name.
func (d *Discovery) keyToward(hello string, claimed ed25519.PublicKey) (ed25519.PrivateKey, error) {
	text, err := peerengine.PeerKeyText(claimed)
	if err != nil {
		return nil, err
	}
	record, err := peerengine.ReadRecord(d.Dirs)
	if err != nil {
		return nil, err
	}
	return d.peerKey(record.KeyName(text, hello))
}

// peerKey returns this machine's private key for the machine called peer, making it when there is none.
func (d *Discovery) peerKey(peer string) (ed25519.PrivateKey, error) {
	if peer == d.Machine {
		return nil, fmt.Errorf("the peer's hello names this machine's own name %q", peer)
	}
	if _, err := peerengine.DiscoveryKey(d.Dirs, peer, d.nowFunc()()); err != nil {
		return nil, fmt.Errorf("make this machine's key for peer %s: %w", peer, err)
	}
	return peerengine.PeerPrivateKey(d.Dirs, peer)
}

// swapVerdicts sends this machine's verdict on the peer of link, whose refusal is ours.
// The dialling side sends first and then reads the peer's verdict; the answering side holds that one as opening.
// It returns the peer's refusal, empty when the peer admits this machine.
func swapVerdicts(link *farmwire.Conn, dialling bool, ours string, opening farmwire.PeerVerdict) (string, error) {
	if err := sendFrame(link, farmwire.FramePeerVerdict, farmwire.PeerVerdict{Refusal: ours}); err != nil {
		return "", err
	}
	if !dialling {
		return opening.Refusal, nil
	}
	var theirs farmwire.PeerVerdict
	if err := receiveFrame(link, farmwire.FramePeerVerdict, &theirs); err != nil {
		return "", err
	}
	return theirs.Refusal, nil
}

// readPeerOffer decodes what the peer called name says of itself.
// It must name that machine and the public key proved on the connection.
// What a peer this side dialled at remote says takes remote as the host its destination lacks.
func readPeerOffer(received farmwire.PeerOffer, name, proved string, remote netip.Addr, dialled bool) (peerengine.Offer, error) {
	word, err := peerengine.ReadOffer(received.Token)
	if err != nil {
		return peerengine.Offer{}, fmt.Errorf("read what peer %s says of itself: %w", name, err)
	}
	if word.Machine != name {
		return peerengine.Offer{}, fmt.Errorf("the peer names machine %q, while the hello named %q", word.Machine, name)
	}
	if word.PublicKey != proved {
		return peerengine.Offer{}, fmt.Errorf("peer %s names another public key than the connection proved", name)
	}
	if dialled {
		word = word.WithHost(remote.String())
	}
	return word, nil
}

// recordWord records what the peer whose entry is name says of itself and brings its relay key line in step.
func (d *Discovery) recordWord(name string, word peerengine.Offer) error {
	if _, err := peerengine.RecordPeerWord(d.Dirs, name, word, d.FarmUser); err != nil {
		return fmt.Errorf("record what peer %s says of itself: %w", name, err)
	}
	if err := peerengine.SyncLinkLine(d.Dirs, name); err != nil {
		return fmt.Errorf("bring the relay key line of peer %s in step: %w", name, err)
	}
	return nil
}

// ownOffer builds what this machine says of itself to peer, naming the hubs that admit the peer.
// A non-empty host forms this machine's SSH destination; with none, it names its login and port apart.
// It writes no peer record.
func (d *Discovery) ownOffer(peer string, host string) (peerengine.Offer, error) {
	record, err := peerengine.ReadRecord(d.Dirs)
	if err != nil {
		return peerengine.Offer{}, err
	}
	mode := record.ServingMode(d.FarmUser)
	hubs, err := d.Facts.Hubs()
	if err != nil {
		return peerengine.Offer{}, fmt.Errorf("read this machine's hubs: %w", err)
	}
	request := peerengine.OfferRequest{
		Machine: d.Machine, Peer: peer, Mode: mode, Send: record.Joined && record.Send, Farms: record.FarmsFor(peer),
	}
	for _, hub := range hubs {
		if hub.Origin == "" || !slices.Contains(hub.Peers, peer) {
			continue
		}
		// One hub's bad package name must not keep the other hubs from the peer.
		if !peerengine.ValidPackageNames(hub.Packages) {
			d.warnOnce("hub-packages:"+hub.Origin,
				"peerservice: a hub is not named to the peer; its farm packages hold no Debian package name", nil)
			continue
		}
		d.clearWarning("hub-packages:" + hub.Origin)
		request.Hubs = append(request.Hubs, peerengine.OfferHub{Origin: hub.Origin, Packages: hub.Packages})
	}
	if mode != peerengine.ModeNone {
		recorded, held := record.SetupPort()
		answers := held && mode != peerengine.ModeFarmUser && peerengine.SSHDAnswers(recorded)
		user, port, err := peerengine.OfferLogin(record, mode, d.Operator, answers)
		if err != nil {
			return peerengine.Offer{}, err
		}
		switch {
		case user == "":
		case host != "":
			request.SSH = "ssh://" + user + "@" + net.JoinHostPort(host, port)
		default:
			request.SSHUser, request.SSHPort = user, port
		}
	}
	return peerengine.BuildOffer(d.Dirs, request)
}

// hostAddress returns the first IPv4 tailnet address of the last status that gave this machine one.
// It returns an empty string when none did.
// Behind a port proxy that is the host's address.
func (d *Discovery) hostAddress() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.host
}

// sendFrame sends message as a frame of kind.
func sendFrame(link *farmwire.Conn, kind farmwire.FrameType, message any) error {
	body, err := json.Marshal(message)
	if err != nil {
		return fmt.Errorf("encode a frame of type %d: %w", kind, err)
	}
	if err := link.Send(farmwire.Frame{Type: kind, Body: body}); err != nil {
		return fmt.Errorf("send a frame of type %d: %w", kind, err)
	}
	return nil
}

// receiveFrame reads the peer's next frame, which must be of kind, into message.
func receiveFrame(link *farmwire.Conn, kind farmwire.FrameType, message any) error {
	frame, err := link.Receive()
	if err != nil {
		return fmt.Errorf("receive a frame of type %d: %w", kind, err)
	}
	if frame.Type != kind {
		return errors.New("the peer sent a frame of another type than was due")
	}
	if err := json.Unmarshal(frame.Body, message); err != nil {
		return fmt.Errorf("decode a frame of type %d: %w", kind, err)
	}
	return nil
}
