// peers.go holds how a server admits a peer's pairing: the peer's share of the slots, its refusals and its queue report.
// It also sizes the farm's pool from the policy.

package farmserve

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/lymnet/farmcore"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netlog"
	"github.com/Knatte18/lymnet/peerengine"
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

// connectionCaller names the connection numbered count of the pairing with key to the scheduler.
func connectionCaller(key string, count int) string {
	return fmt.Sprintf("%s#%d", key, count)
}

// callerNames returns the peer and the hub that caller, the scheduler's name of a connection, names.
func callerNames(caller string) (peer, hub string) {
	if at := strings.LastIndexByte(caller, '#'); at >= 0 {
		caller = caller[:at]
	}
	peer, hub, _ = strings.Cut(caller, "/")
	return peer, hub
}

// readPolicy reads the policy at path; a policy that is missing or unreadable approves no peer.
func readPolicy(path string) peerengine.Policy {
	policy, err := peerengine.ReadPolicy(path)
	if err != nil {
		netlog.Warn("farmserve: the policy file approves no peer", "path", path, "err", err)
	}
	return policy
}

// admit reads the policy and decides whether this connection's pairing may take a lease now.
// It returns the peer's share when the pairing is admitted, and otherwise a refusal naming the cause and its way forward.
// It also returns the verdict, so a caller can tell a refusal for a kept-off row from any other.
// It resizes the farm's pool to the policy's, the sum of the approved peers' caps.
// It also gives the peer's queued requests its current cap, so an approval takes effect live.
// A policy that is missing or unreadable approves no peer.
func (c *connection) admit() (peerShare, farmcore.Admission, string) {
	pairing, _ := c.dialer.current()
	policy := readPolicy(c.dialer.opts.PolicyFile)
	entry, approved := policy.Accepts(pairing.Peer)
	var current peerShare
	if approved {
		current = peerShare{name: pairing.Peer, slots: max(entry.Slots, 1)}
	}
	c.dialer.sched.resize(policy.Pool(), current)
	origins := make([]string, 0, len(entry.Hubs))
	for _, hub := range entry.Hubs {
		origins = append(origins, hub.Origin)
	}
	machine := c.dialer.opts.Machine
	admission := farmcore.Admit(farmcore.AdmitFacts{
		ServingOff:     policy.ServingOff,
		PeerApproved:   approved,
		OriginAccepted: slices.Contains(origins, pairing.Origin),
		KeptOff:        policy.KeptOff,
		Row:            pairing.Row,
	})
	switch admission {
	case farmcore.AdmitServingOff:
		return peerShare{}, admission, fmt.Sprintf("%s takes no new lease from any peer, since its serving is off; "+
			"way forward: the operator runs `lym peer serve on` on %s from a shell outside any lym session", machine, machine)
	case farmcore.AdmitPeerUnapproved:
		// Only a farm user's machine has a setup script, which an own-user one's record stands in for.
		setup := ""
		if c.dialer.opts.OwnUser == nil {
			setup = fmt.Sprintf("then the peer setup script on %s, ", machine)
		}
		return peerShare{}, admission, fmt.Sprintf("%s does not approve peer %s; "+
			"way forward: the operator runs `lym peer offer %s` on %s, then `lym peer approve %s --offer <token>` on %s, "+
			"%seach from a shell outside any lym session",
			machine, pairing.Peer, machine, pairing.Peer, pairing.Peer, machine, setup)
	case farmcore.AdmitOriginUnaccepted:
		accepted := strings.Join(append(slices.Clone(origins), pairing.Origin), ",")
		return peerShare{}, admission, fmt.Sprintf("%s accepts no work for hub %s from peer %s; "+
			"way forward: the operator runs `lym peer approve %s --hubs %s --slots %d` on %s from a shell outside any lym session",
			machine, pairing.Origin, pairing.Peer, pairing.Peer, accepted, max(entry.Slots, 1), machine)
	case farmcore.AdmitRowUnnamed:
		return peerShare{}, admission, fmt.Sprintf("%s keeps language rows off itself and the pairing of hub %s from peer %s "+
			"names no row, as one of an earlier build does; "+
			"way forward: install this build's lym on %s, whose next `lym gate farm pair` hands the farm a pairing that names its row, "+
			"or the operator runs `lym peer keep-off --remove <entry>` on %s for each of %s "+
			"from a shell outside any lym session",
			machine, pairing.Origin, pairing.Peer, pairing.Peer, machine, strings.Join(policy.KeptOff, ", "))
	case farmcore.AdmitRowKeptOff:
		// Each entry that keeps the row off is named, since removing one leaves the row kept off by the other.
		var removals []string
		for _, entry := range policy.KeptOff {
			if entry == pairing.Row || entry == farmcore.KeepOffAll {
				removals = append(removals, "`lym peer keep-off --remove "+entry+"`")
			}
		}
		rows := "the " + pairing.Row + " language row"
		if slices.Contains(policy.KeptOff, farmcore.KeepOffAll) {
			rows = "every language row"
		}
		return peerShare{}, admission, fmt.Sprintf("%s keeps %s off itself, so it takes no run of hub %s; "+
			"way forward: the operator runs %s on %s from a shell outside any lym session",
			machine, rows, pairing.Origin, strings.Join(removals, " and "), machine)
	}
	return peerShare{name: pairing.Peer, slots: max(entry.Slots, 1)}, admission, ""
}

// queueReport returns the scheduler's report reduced to this connection's peer, with the peer's cap and refusal.
// Its slot count is what the peer can take: the farm's slots less those other peers hold, within the peer's cap.
// Its pool is the farm's whole slot count.
// Its refusal is empty while the pairing is admitted, and a refused peer can take no slot.
// It also returns the verdict that report rests on.
func (c *connection) queueReport() (farmwire.QueueReport, farmcore.Admission) {
	pairing, _ := c.dialer.current()
	share, admission, refusal := c.admit()
	report := c.dialer.sched.report(pairing.Peer)
	switch {
	case refusal != "":
		report.Slots = 0
	case share.slots > 0:
		report.Slots = min(report.Slots, share.slots)
	}
	report.Refusal = refusal
	return report, admission
}

// sameAdmission reports whether two queue reports agree on the refusal, the slots a peer can take and the farm's pool.
func sameAdmission(a, b farmwire.QueueReport) bool {
	return a.Refusal == b.Refusal && a.Slots == b.Slots && a.Pool == b.Pool
}
