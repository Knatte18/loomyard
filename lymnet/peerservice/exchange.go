// exchange.go speaks one offer exchange over farmwire.
// It builds this machine's offer and decides which offers wait for approval.

package peerservice

import (
	"context"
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

// exchangeBound bounds a whole offer exchange.
const exchangeBound = 30 * time.Second

// exchangeSilence bounds the wait for each frame of an exchange.
const exchangeSilence = 10 * time.Second

// exchangeHeartbeat is the heartbeat period of an exchange's connection.
const exchangeHeartbeat = 5 * time.Second

// linkSilence bounds the wait for each frame of an open link.
// A link sends nothing for up to two heartbeat periods when a frame skips a tick, so the bound spans many of them.
const linkSilence = time.Minute

// discoveryToken keys the frames of an exchange.
// Two machines that have not approved each other share no secret, so the token is public:
// it frames and sequences the exchange, and what admits a peer is the tailnet status, never this token.
var discoveryToken = []byte("lym-peer-discovery-1")

// exchange trades hellos and then offers with the peer on conn, and then hands the connection to link.
// It records the peer's offer as pending when it needs approval.
// A valid dialled names the address this side dialled, and this side then sends first;
// the zero address marks the answering side.
// It closes conn unless a link holds it open, and ctx bounds that link's life.
func (d *Discovery) exchange(ctx context.Context, conn net.Conn, dialled netip.Addr) error {
	d.frames.RLock()
	defer d.frames.RUnlock()
	bounded, cancel := context.WithTimeout(ctx, exchangeBound)
	defer cancel()
	stopClosing := context.AfterFunc(bounded, func() { _ = conn.Close() })
	defer stopClosing()

	dialling := dialled.IsValid()
	role := farmwire.RoleFarm
	if dialling {
		role = farmwire.RoleCaller
	}
	// The exchange's timing never uses the After seam, which a test fires by hand.
	timing := farmwire.Timing{Heartbeat: exchangeHeartbeat, Silence: exchangeSilence, After: time.After}
	remote, _ := remoteAddress(conn)
	link, err := farmwire.Handshake(bounded, conn, role, discoveryToken, rand.Reader, timing)
	if err != nil {
		return fmt.Errorf("handshake with the peer: %w", err)
	}
	handedOn := false
	defer func() {
		if !handedOn {
			_ = link.Close()
		}
	}()

	if dialling {
		if err := sendFrame(link, farmwire.FramePeerHello, farmwire.PeerHello{Machine: d.Machine}); err != nil {
			return err
		}
	}
	var hello farmwire.PeerHello
	if err := receiveFrame(link, farmwire.FramePeerHello, &hello); err != nil {
		return err
	}
	peer := hello.Machine
	if peer == d.Machine {
		return fmt.Errorf("the peer's hello names this machine's own name %q", peer)
	}
	if !dialling {
		if err := sendFrame(link, farmwire.FramePeerHello, farmwire.PeerHello{Machine: d.Machine}); err != nil {
			return err
		}
	}

	if _, err := peerengine.DiscoveryKey(d.Dirs, peer, d.nowFunc()()); err != nil {
		return fmt.Errorf("make this machine's key for peer %s: %w", peer, err)
	}
	own, err := d.ownOffer(peer, d.hostAddress())
	if err != nil {
		return fmt.Errorf("build this machine's offer for peer %s: %w", peer, err)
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
	offer, err := readPeerOffer(received, peer, remote, dialling)
	if err != nil {
		return err
	}
	if err := d.recordWhenNeeded(remote, offer); err != nil {
		return err
	}
	if !dialling {
		if err := sendFrame(link, farmwire.FramePeerOffer, farmwire.PeerOffer{Token: ownToken}); err != nil {
			return err
		}
	}
	handedOn = true
	link.SetSilence(linkSilence)
	return d.link(ctx, link, offer, remote, dialling)
}

// readPeerOffer decodes the offer of the peer called name, which must be the machine the offer names.
// The offer of a peer this side dialled at remote takes remote as the host its destination lacks.
func readPeerOffer(received farmwire.PeerOffer, name string, remote netip.Addr, dialled bool) (peerengine.Offer, error) {
	offer, err := peerengine.ReadOffer(received.Token)
	if err != nil {
		return peerengine.Offer{}, fmt.Errorf("read the offer of peer %s: %w", name, err)
	}
	if offer.Machine != name {
		return peerengine.Offer{}, fmt.Errorf("the offer names machine %q, while the hello named %q", offer.Machine, name)
	}
	if dialled {
		offer = offer.WithHost(remote.String())
	}
	return offer, nil
}

// recordWhenNeeded records offer as pending when it needs an approval, with the address it came from as its source.
// A full store is logged once per episode and is no failure.
func (d *Discovery) recordWhenNeeded(remote netip.Addr, offer peerengine.Offer) error {
	record, err := peerengine.ReadRecord(d.Dirs)
	if err != nil {
		return err
	}
	_, trusting, err := lymrelease.Trusted(d.Dirs.Release)
	if err != nil {
		return fmt.Errorf("read the release key this machine trusts: %w", err)
	}
	if !needsApproval(record, offer, !trusting) {
		return nil
	}
	err = peerengine.RecordPending(d.Dirs, offer, peerengine.PendingSource{Address: remote.String(), Shared: d.WSL}, d.nowFunc()())
	if errors.Is(err, peerengine.ErrPendingFull) {
		d.warnOnce("pending-full", "peerservice: an offer was not recorded", err)
		return nil
	}
	if err != nil {
		return fmt.Errorf("record the offer of peer %s as pending: %w", offer.Machine, err)
	}
	d.clearWarning("pending-full")
	return nil
}

// ownOffer builds this machine's offer for peer, naming the hubs that admit the peer.
// A non-empty host forms the offer's SSH destination; with none, the offer names its login and port apart.
// It writes no peer record: the destination it names is stored only by an offer the operator asks for.
func (d *Discovery) ownOffer(peer string, host string) (peerengine.Offer, error) {
	record, err := peerengine.ReadRecord(d.Dirs)
	if err != nil {
		return peerengine.Offer{}, err
	}
	mode := peerengine.ModeNone
	switch {
	case record.Mode == peerengine.ModeOwnUser:
		mode = peerengine.ModeOwnUser
	case d.FarmUser:
		mode = peerengine.ModeFarmUser
	}
	hubs, err := d.Facts.Hubs()
	if err != nil {
		return peerengine.Offer{}, fmt.Errorf("read this machine's hubs: %w", err)
	}
	request := peerengine.OfferRequest{Machine: d.Machine, Peer: peer, Mode: mode}
	for _, hub := range hubs {
		if hub.Origin == "" || !slices.Contains(hub.Peers, peer) {
			continue
		}
		// One hub's bad package name must not keep the other hubs from the peer.
		if !peerengine.ValidPackageNames(hub.Packages) {
			d.warnOnce("hub-packages:"+hub.Origin, "peerservice: a hub is left out of the offer; its farm packages hold no Debian package name", nil)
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

// hostAddress returns the first IPv4 tailnet address of this machine, empty in WSL and when it has none.
func (d *Discovery) hostAddress() string {
	if d.WSL {
		return ""
	}
	for _, address := range d.currentStatus().Self.Addresses {
		if address.Is4() {
			return address.String()
		}
	}
	return ""
}

// needsApproval reports whether offer asks for an approval the record has not given.
// It does not when three things hold.
// The record approves the offer's machine under the offer's public key.
// Every hub the offer names is answered.
// Either this machine trusts a release key or the offer names none.
// A hub is answered when the record accepts it with every offered package.
// It is also answered when the record lists it as declined with the packages unchanged.
func needsApproval(record peerengine.Record, offer peerengine.Offer, trustsNoKey bool) bool {
	index := slices.IndexFunc(record.Peers, func(peer peerengine.Peer) bool {
		return peer.Name == offer.Machine && peer.PublicKey == offer.PublicKey
	})
	if index < 0 {
		return true
	}
	if trustsNoKey && offer.ReleaseKey != "" {
		return true
	}
	peer := record.Peers[index]
	return slices.ContainsFunc(offer.Hubs, func(hub peerengine.OfferHub) bool { return !hubAnswered(peer, hub) })
}

// hubAnswered reports whether peer's accepted or declined hubs answer the offered hub.
func hubAnswered(peer peerengine.Peer, hub peerengine.OfferHub) bool {
	for _, accepted := range peer.Hubs {
		if accepted.Origin == hub.Origin && containsAll(accepted.Packages, hub.Packages) {
			return true
		}
	}
	for _, declined := range peer.Declined {
		if declined.Origin == hub.Origin && slices.Equal(slices.Sorted(slices.Values(declined.Packages)), slices.Sorted(slices.Values(hub.Packages))) {
			return true
		}
	}
	return false
}

// containsAll reports whether have holds every package of want.
func containsAll(have, want []string) bool {
	for _, name := range want {
		if !slices.Contains(have, name) {
			return false
		}
	}
	return true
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
		return fmt.Errorf("the peer sent a frame of type %d where type %d was due", frame.Type, kind)
	}
	if err := json.Unmarshal(frame.Body, message); err != nil {
		return fmt.Errorf("decode a frame of type %d: %w", kind, err)
	}
	return nil
}
