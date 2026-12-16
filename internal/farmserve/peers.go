// peers.go holds how a server admits a peer's pairing: the peer's share of the slots, its refusals and its queue report.

package farmserve

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/farmcore"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/peerengine"
)

// peerShare is the slots one approved peer's runs may take at once, inside the farm's slot count.
// The zero peerShare names no peer and has no cap.
type peerShare struct {
	// name is the peer's machine name.
	name string
	// slots is the most slots the peer's granted runs hold together.
	slots int
}

// pairingKey returns the key that names pairing to the server's dialers and scheduler: `<peer>/<hub>`.
// Both names are plain base names, so no two pairings share a key.
func pairingKey(pairing farmwire.Pairing) string {
	return pairing.Peer + "/" + pairing.Hub
}

// admit reads the policy and decides whether this connection's pairing may take a lease now.
// It returns the peer's share when the pairing is admitted, and otherwise a refusal naming the cause and its way forward.
// A policy that is missing or unreadable approves no peer.
func (c *connection) admit() (peerShare, string) {
	pairing, _ := c.dialer.current()
	policy, err := peerengine.ReadPolicy(c.dialer.opts.PolicyFile)
	if err != nil {
		logger.Warn("farmserve: the policy file approves no peer", "path", c.dialer.opts.PolicyFile, "err", err)
	}
	entry, approved := policy.Accepts(pairing.Peer)
	origins := make([]string, 0, len(entry.Hubs))
	for _, hub := range entry.Hubs {
		origins = append(origins, hub.Origin)
	}
	machine := c.dialer.opts.Machine
	switch farmcore.Admit(farmcore.AdmitFacts{
		ServingOff:     policy.ServingOff,
		PeerApproved:   approved,
		OriginAccepted: slices.Contains(origins, pairing.Origin),
	}) {
	case farmcore.AdmitServingOff:
		return peerShare{}, fmt.Sprintf("%s takes no new lease from any peer, since its serving is off; "+
			"way forward: the operator runs `lym peer serve on` on %s from a shell outside any lym session", machine, machine)
	case farmcore.AdmitPeerUnapproved:
		// Only a farm user's machine has a setup script, which an own-user one's record stands in for.
		setup := ""
		if c.dialer.opts.OwnUser == nil {
			setup = fmt.Sprintf("then the peer setup script on %s, ", machine)
		}
		return peerShare{}, fmt.Sprintf("%s does not approve peer %s; "+
			"way forward: the operator runs `lym peer offer %s` on %s, then `lym peer approve %s --offer <token>` on %s, "+
			"%seach from a shell outside any lym session",
			machine, pairing.Peer, machine, pairing.Peer, pairing.Peer, machine, setup)
	case farmcore.AdmitOriginUnaccepted:
		accepted := strings.Join(append(slices.Clone(origins), pairing.Origin), ",")
		return peerShare{}, fmt.Sprintf("%s accepts no work for hub %s from peer %s; "+
			"way forward: the operator runs `lym peer approve %s --hubs %s --slots %d` on %s from a shell outside any lym session",
			machine, pairing.Origin, pairing.Peer, pairing.Peer, accepted, max(entry.Slots, 1), machine)
	}
	return peerShare{name: pairing.Peer, slots: max(entry.Slots, 1)}, ""
}

// queueReport returns the scheduler's report reduced to this connection's peer, with the peer's cap and refusal.
// Its slot count is what the peer can take: the farm's slots less those other peers hold, within the peer's cap.
// Its refusal is empty while the pairing is admitted, and a refused peer can take no slot.
func (c *connection) queueReport() farmwire.QueueReport {
	pairing, _ := c.dialer.current()
	share, refusal := c.admit()
	report := c.dialer.sched.report(pairing.Peer)
	switch {
	case refusal != "":
		report.Slots = 0
	case share.slots > 0:
		report.Slots = min(report.Slots, share.slots)
	}
	report.Refusal = refusal
	return report
}

// sameAdmission reports whether two queue reports agree on the refusal and the slots a peer can take.
func sameAdmission(a, b farmwire.QueueReport) bool {
	return a.Refusal == b.Refusal && a.Slots == b.Slots
}
