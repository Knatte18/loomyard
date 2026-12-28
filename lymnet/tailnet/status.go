// status.go reads `tailscale status --json`, parses it into a Status and holds the decisions discovery takes over it.

package tailnet

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"os/exec"
	"slices"
	"time"

	"github.com/Knatte18/lymnet/spawn"
)

// ErrNoTailscale reports that the `tailscale` program is not installed.
var ErrNoTailscale = errors.New("tailnet: the tailscale program is not installed")

// readBound is the longest one run of `tailscale status --json` may take.
const readBound = 10 * time.Second

// readOutputDelay bounds how long the output of `tailscale status --json` is still read once the program has ended.
const readOutputDelay = time.Second

// Node is what discovery reads of one node of a tailnet.
type Node struct {
	// ID is the node's stable id, which stays when its name or addresses change; empty when the status names none.
	ID string
	// Addresses are the node's tailnet addresses.
	Addresses []netip.Addr
	// UserID names the tailnet user who owns the node, or who created it when the node is tagged.
	UserID int64
	// Tags are the node's ACL tags; a node with none is untagged.
	Tags []string
	// Online reports whether the node is connected to the tailnet.
	Online bool
}

// Status is a machine's view of its tailnet: the machine itself and the peers it lists.
type Status struct {
	Self  Node
	Peers []Node
}

// statusJSON holds the fields read from the output of `tailscale status --json`.
type statusJSON struct {
	Self nodeJSON            `json:"Self"`
	Peer map[string]nodeJSON `json:"Peer"`
}

// nodeJSON holds the fields read from one node in the output of `tailscale status --json`.
type nodeJSON struct {
	ID           string   `json:"ID"`
	TailscaleIPs []string `json:"TailscaleIPs"`
	UserID       int64    `json:"UserID"`
	Tags         []string `json:"Tags"`
	Online       bool     `json:"Online"`
}

// Read runs `tailscale status --json` and parses its output.
// It returns ErrNoTailscale when the program is not installed.
func Read(ctx context.Context) (Status, error) {
	ctx, cancel := context.WithTimeout(ctx, readBound)
	defer cancel()
	cmd := spawn.Command(ctx, "tailscale", "status", "--json")
	// The kill at the bound reaches the program alone, and one it started may go on holding the output.
	cmd.WaitDelay = readOutputDelay
	// The read is repeated over and over, so its start and end go to the quiet log.
	out, err := spawn.OutputQuiet(cmd, "tailscale status")
	// ErrWaitDelay means the program exited 0 and only one it left behind still held the output.
	if err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
			return Status{}, ErrNoTailscale
		}
		return Status{}, fmt.Errorf("tailnet: run tailscale status --json: %w", err)
	}
	return Parse(out)
}

// Parse decodes the output of `tailscale status --json` into a Status, peers ordered by address.
// A field a later tailscale adds is ignored.
func Parse(data []byte) (Status, error) {
	var raw statusJSON
	if err := json.Unmarshal(data, &raw); err != nil {
		return Status{}, fmt.Errorf("tailnet: the output of tailscale status --json is no JSON object: %w", err)
	}
	self, err := raw.Self.node()
	if err != nil {
		return Status{}, fmt.Errorf("tailnet: self in the output of tailscale status --json: %w", err)
	}
	status := Status{Self: self}
	for key, peer := range raw.Peer {
		node, err := peer.node()
		if err != nil {
			return Status{}, fmt.Errorf("tailnet: peer %s in the output of tailscale status --json: %w", key, err)
		}
		status.Peers = append(status.Peers, node)
	}
	slices.SortFunc(status.Peers, func(a, b Node) int {
		return slices.CompareFunc(a.Addresses, b.Addresses, netip.Addr.Compare)
	})
	return status, nil
}

// node converts the decoded fields into a Node.
func (n nodeJSON) node() (Node, error) {
	node := Node{ID: n.ID, UserID: n.UserID, Tags: n.Tags, Online: n.Online}
	for _, text := range n.TailscaleIPs {
		address, err := netip.ParseAddr(text)
		if err != nil {
			return Node{}, err
		}
		node.Addresses = append(node.Addresses, address)
	}
	return node, nil
}

// Discovers reports whether this machine runs discovery: it holds a tailnet address and carries no tag.
// A machine whose status names no user runs none either, since no peer can then be told apart as its own.
func (s Status) Discovers() bool {
	return len(s.Self.Addresses) > 0 && len(s.Self.Tags) == 0 && s.Self.UserID != 0
}

// Dials returns the first IPv4 address of each online, untagged peer of this machine's own user, in address order.
func (s Status) Dials() []netip.Addr {
	var addresses []netip.Addr
	for _, peer := range s.Peers {
		if !peer.Online || !s.ownUntagged(peer) {
			continue
		}
		for _, address := range peer.Addresses {
			if address.Is4() {
				addresses = append(addresses, address)
				break
			}
		}
	}
	slices.SortFunc(addresses, netip.Addr.Compare)
	return addresses
}

// Admits reports whether address belongs to an untagged peer of this machine's own user, online or not.
// A tagged peer is refused whatever its user, since a tagged node's user names whoever created it.
func (s Status) Admits(address netip.Addr) bool {
	_, admitted := s.NodeAt(address)
	return admitted
}

// NodeAt returns the untagged peer of this machine's own user that holds address, online or not.
// It reports false when no such peer holds it.
func (s Status) NodeAt(address netip.Addr) (Node, bool) {
	for _, peer := range s.Peers {
		if s.ownUntagged(peer) && slices.Contains(peer.Addresses, address) {
			return peer, true
		}
	}
	return Node{}, false
}

// ownUntagged reports whether peer is untagged and belongs to this machine's own user.
// A status that names no user for this machine matches no peer, since an absent field reads as 0 on both sides.
func (s Status) ownUntagged(peer Node) bool {
	return s.Self.UserID != 0 && len(peer.Tags) == 0 && peer.UserID == s.Self.UserID
}
