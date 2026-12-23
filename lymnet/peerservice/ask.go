// ask.go asks each machine of the tailnet status who it is, with no link and no record of the answer.

package peerservice

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netlog"
	"github.com/Knatte18/lymnet/peerengine"
)

// askBound bounds a whole round of asking.
const askBound = 10 * time.Second

// Found is what one machine answered when it was asked who it is.
type Found struct {
	// Machine is the name it stated.
	Machine string
	// PublicKey is its key for this machine, in the record's text form.
	PublicKey string
	// ReleaseKey is the release key it trusts, in standard base64, empty when it trusts none.
	ReleaseKey string
	// Node is the id this machine's own tailnet status gives the node at the address it answered at.
	Node string
}

// AskRound reads the tailnet status once and asks every peer the status dials for its name and keys, all at once.
// It returns, in address order, those that answered within ten seconds.
// No link opens and neither side records a peer.
// It reads the Dirs, Machine, Status, Dial and Port of discovery, and needs Status.
func AskRound(ctx context.Context, discovery *Discovery) ([]Found, error) {
	bounded, cancel := context.WithTimeout(ctx, askBound)
	defer cancel()
	status, err := discovery.Status(bounded)
	if err != nil {
		return nil, fmt.Errorf("read the tailnet status: %w", err)
	}
	if !status.Discovers() {
		return nil, nil
	}

	addresses := status.Dials()
	answers := make([]*Found, len(addresses))
	var work sync.WaitGroup
	for i, address := range addresses {
		work.Add(1)
		go func() {
			defer work.Done()
			answer, err := discovery.ask(bounded, address)
			if err != nil {
				netlog.Debug("peerservice: a peer does not say who it is", "address", address.String(), "err", err)
				return
			}
			node, _ := status.NodeAt(address)
			answer.Node = node.ID
			answers[i] = &answer
		}()
	}
	work.Wait()

	var found []Found
	for _, answer := range answers {
		if answer != nil {
			found = append(found, *answer)
		}
	}
	return found, nil
}

// ask asks the machine at address who it is, and closes the connection after its answer.
// The answer holds no node.
func (d *Discovery) ask(ctx context.Context, address netip.Addr) (Found, error) {
	conn, err := d.dialFunc()(ctx, net.JoinHostPort(address.String(), strconv.Itoa(d.portNumber())))
	if err != nil {
		return Found{}, err
	}
	defer func() { _ = conn.Close() }()
	timing := farmwire.Timing{Heartbeat: exchangeHeartbeat, Silence: exchangeSilence, After: time.After}
	handshake, err := farmwire.DialPeer(ctx, conn, farmwire.PeerHello{Machine: d.Machine, Asking: true}, rand.Reader, timing)
	if err != nil {
		return Found{}, err
	}
	return d.foundOf(handshake.Theirs)
}

// foundOf checks the answering hello theirs, which another machine wrote, and returns what it says.
func (d *Discovery) foundOf(theirs farmwire.PeerHello) (Found, error) {
	if !peerengine.ValidMachineName(theirs.Machine) || theirs.Machine == d.Machine {
		return Found{}, fmt.Errorf("the answer names the machine %q, which no peer of this machine can be called", theirs.Machine)
	}
	if len(theirs.PublicKey) != ed25519.PublicKeySize {
		return Found{}, errors.New("the answer holds no ed25519 public key")
	}
	key, err := peerengine.PeerKeyText(theirs.PublicKey)
	if err != nil {
		return Found{}, err
	}
	found := Found{Machine: theirs.Machine, PublicKey: key}
	if theirs.ReleaseKey != "" {
		release, err := lymrelease.ParseKey(theirs.ReleaseKey)
		if err != nil {
			return Found{}, fmt.Errorf("read the release key of the answer: %w", err)
		}
		found.ReleaseKey = lymrelease.EncodeKey(release)
	}
	return found, nil
}
