// peers.go holds how a server admits a peer's pairing: its refusals and its queue report.
// It also sizes the farm's pool from the policy.

package farmserve

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Knatte18/lymnet/farmcore"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netlog"
	"github.com/Knatte18/lymnet/peerengine"
)

// pairingKey returns the key that names pairing's hub to the server and its scheduler: `<peer>/<hub>/<origin>`.
// The first two are plain base names, so no two hubs of a peer share a key unless they share short name and origin.
func pairingKey(pairing farmwire.Pairing) string {
	return pairing.Peer + "/" + pairing.Hub + "/" + pairing.Origin
}

// hubDirDigits is how many hex digits of the origin's SHA-256 the name of a hub's directories holds.
const hubDirDigits = 12

// hubDirName returns the name that pairing's hub has among its peer's hubs in each root.
// It is one path element, and two hubs of one short name and different origins have different ones.
func hubDirName(pairing farmwire.Pairing) string {
	origin := sha256.Sum256([]byte(pairing.Origin))
	return pairing.Hub + "-" + hex.EncodeToString(origin[:])[:hubDirDigits]
}

// connectionCaller names the connection numbered count of the pairing with key to the scheduler.
func connectionCaller(key string, count int) string {
	return fmt.Sprintf("%s#%d", key, count)
}

// callerNames returns the peer and the hub's short name that caller, the scheduler's name of a connection, names.
func callerNames(caller string) (peer, hub string) {
	peer, rest, _ := strings.Cut(caller, "/")
	hub, _, _ = strings.Cut(rest, "/")
	return peer, hub
}

// policy returns the policy the server serves under, read anew.
// In own-user mode it is the one the peer record at PolicyFile states, and otherwise the policy file's.
func (opts Options) policy() (peerengine.Policy, error) {
	if opts.OwnUser != nil {
		return peerengine.ReadRecordPolicy(opts.PolicyFile)
	}
	return peerengine.ReadPolicy(opts.PolicyFile)
}

// readPolicy reads the policy of opts;
// a policy that is missing or unreadable covers no peer.
func readPolicy(opts Options) peerengine.Policy {
	policy, err := opts.policy()
	if err != nil {
		netlog.Warn("farmserve: the policy covers no peer", "path", opts.PolicyFile, "err", err)
	}
	return policy
}

// noFarmRoleRefusal returns the refusal of peer by machine, which has no farm role, with its way forward.
func noFarmRoleRefusal(machine, peer string) string {
	return fmt.Sprintf("%s has no farm role, so it runs no tier run for any peer; "+
		"way forward: the operator runs `%s` on %s from a shell outside any lym session",
		machine, peerengine.FarmForCommand(nil, peer), machine)
}

// uncoveredRefusal returns the refusal of peer by machine, whose farm role covers the peers of policy alone,
// with its way forward.
func uncoveredRefusal(policy peerengine.Policy, machine, peer string) string {
	// A role that covers every linked sender leaves out only a machine with no link,
	// and a list would narrow it.
	if policy.FarmAll {
		return fmt.Sprintf("%s runs no tier run for %s, which it holds no link with; way forward: two joined machines "+
			"of one tailnet link by themselves, so see that `lym peer list` on %s lists %s; "+
			"with no shared tailnet the operator runs `lym peer join <machine>` on one local network, "+
			"or `lym peer join --ssh <destination>`, from a shell outside any lym session",
			machine, peer, machine, peer)
	}
	covered := make([]string, len(policy.Peers))
	for i, held := range policy.Peers {
		covered[i] = held.Name
	}
	return fmt.Sprintf("%s runs no tier run for %s; way forward: the operator runs `%s` on %s "+
		"from a shell outside any lym session",
		machine, peer, peerengine.FarmForCommand(covered, peer), machine)
}

// blockedRefusal returns the refusal of peer by machine, which blocks it, with its way forward.
// The farm role of policy covers the peers beside it.
func blockedRefusal(policy peerengine.Policy, machine, peer string) string {
	steps := fmt.Sprintf("`lym peer block %s --remove` on %s", peer, machine)
	if !policy.FarmAll {
		covered := make([]string, len(policy.Peers))
		for i, held := range policy.Peers {
			covered[i] = held.Name
		}
		steps += " and then `" + peerengine.FarmForCommand(covered, peer) + "` there"
	}
	return fmt.Sprintf("%s blocks %s, so it runs no tier run for it; way forward: the operator runs %s, "+
		"from a shell outside any lym session; "+
		"a machine with no shared tailnet is then linked again with `lym peer join <machine>` on one local network, "+
		"or with `lym peer join --ssh <destination>`",
		machine, peer, steps)
}

// unnamedHubWayForward returns the step on peer that names a hub to machine.
func unnamedHubWayForward(machine, peer string) string {
	return fmt.Sprintf("way forward: on %s, gate.farm.enabled of that hub must be true and `lym peer list` must show an open link to %s, "+
		"since %s names its hubs over that link; then run the same command again", peer, machine, peer)
}

// livePolicy returns the current policy and resizes the farm's pool to it, so a change of the pool takes effect live.
// A policy that is missing or unreadable covers no peer.
func (c *connection) livePolicy() peerengine.Policy {
	policy := readPolicy(c.served.opts)
	c.served.sched.resize(policy.Pool(c.served.opts.Now()))
	return policy
}

// admitLease returns why request may not be granted now, with its way forward, or "" when it may.
// A request that names no language row, as an earlier build's does, is one of the pairing's Row.
func (c *connection) admitLease(request farmwire.LeaseRequest) string {
	_, refusal := c.admitRow(c.livePolicy(), cmp.Or(request.Row, c.served.current().Row))
	return refusal
}

// admitHub decides whether this connection's pairing may take a lease of any of its language rows now.
// It returns the verdict, and a refusal naming the cause and its way forward, empty when a row is admitted.
// A caller can tell a refusal for a kept-off row from any other by the verdict.
// When no row is admitted, both are those of the hub's first row.
// rowRefusals holds the refusal of each refused row while another is admitted.
// It also holds that of each row when none is admitted and the first is kept off.
func (c *connection) admitHub() (admission farmcore.Admission, refusal string, rowRefusals map[string]string) {
	policy := c.livePolicy()
	rows := c.served.current().Rows()
	refused := map[string]string{}
	for i, row := range rows {
		rowAdmission, rowRefusal := c.admitRow(policy, row)
		if i == 0 {
			admission, refusal = rowAdmission, rowRefusal
		}
		if rowRefusal != "" {
			refused[row] = rowRefusal
		} else {
			admission, refusal = rowAdmission, ""
		}
	}
	// A refusal that is no row's own holds for every row alike.
	if len(refused) == 0 || (refusal != "" && admission != farmcore.AdmitRowKeptOff) {
		return admission, refusal, nil
	}
	return admission, refusal, refused
}

// admitRow decides whether this connection's pairing may take a lease of the language row row under policy.
// It returns the verdict, and a refusal naming the cause and its way forward, empty when the row is admitted.
func (c *connection) admitRow(policy peerengine.Policy, row string) (farmcore.Admission, string) {
	pairing := c.served.current()
	entry, covered := policy.Accepts(pairing.Peer)
	origins := make([]string, 0, len(entry.Hubs))
	for _, hub := range entry.Hubs {
		origins = append(origins, hub.Origin)
	}
	machine := c.served.opts.Machine
	admission := farmcore.Admit(farmcore.AdmitFacts{
		PeerBlocked:    slices.Contains(policy.Blocked, pairing.Peer),
		ServingOff:     policy.ServingOff,
		PeerCovered:    covered,
		OriginAccepted: slices.Contains(origins, pairing.Origin),
		KeptOff:        policy.KeptOff,
		Row:            row,
	})
	switch admission {
	case farmcore.AdmitPeerBlocked:
		return admission, blockedRefusal(policy, machine, pairing.Peer)
	case farmcore.AdmitServingOff:
		return admission, noFarmRoleRefusal(machine, pairing.Peer)
	case farmcore.AdmitPeerUncovered:
		return admission, uncoveredRefusal(policy, machine, pairing.Peer)
	case farmcore.AdmitOriginUnaccepted:
		return admission, fmt.Sprintf("%s takes no run of hub %s from %s, since the sender has not named that hub yet; %s",
			machine, pairing.Origin, pairing.Peer, unnamedHubWayForward(machine, pairing.Peer))
	case farmcore.AdmitRowUnnamed:
		return admission, fmt.Sprintf("%s keeps language rows off itself and the pairing of hub %s from peer %s "+
			"names no row; way forward: list that hub's languages in its gate.languages on %s, "+
			"or the operator runs `lym peer keep-off --remove <entry>` on %s for each of %s "+
			"from a shell outside any lym session",
			machine, pairing.Origin, pairing.Peer, pairing.Peer, machine, strings.Join(policy.KeptOff, ", "))
	case farmcore.AdmitRowKeptOff:
		// Each entry that keeps the row off is named, since removing one leaves the row kept off by the other.
		var removals []string
		for _, entry := range policy.KeptOff {
			if entry == row || entry == farmcore.KeepOffAll {
				removals = append(removals, "`lym peer keep-off --remove "+entry+"`")
			}
		}
		rows := "the " + row + " language row"
		if slices.Contains(policy.KeptOff, farmcore.KeepOffAll) {
			rows = "every language row"
		}
		return admission, fmt.Sprintf("%s keeps %s off itself, so it takes no such run of hub %s; "+
			"way forward: the operator runs %s on %s from a shell outside any lym session",
			machine, rows, pairing.Origin, strings.Join(removals, " and "), machine)
	}
	return admission, ""
}

// queueReport returns the scheduler's report reduced to this connection's peer, with the peer's refusal.
// Its slot count is what the peer can take: the farm's slots less those other peers hold.
// Its pool is the farm's whole slot count.
// Its refusal is empty while the pairing is admitted,
// and a refused peer can take no slot.
// It names the refusal of each language row that is refused while another is admitted,
// and of each row of a hub whose every row is refused with its own kept off.
// It holds the space of the disk root while the machine allows disk.
// It also returns the verdict that report rests on.
func (c *connection) queueReport() (farmwire.QueueReport, farmcore.Admission) {
	pairing := c.served.current()
	admission, refusal, rowRefusals := c.admitHub()
	report := c.served.sched.report(pairing.Peer)
	if c.served.ram != nil {
		report.RAMRootBoundMB = c.served.ram.root.boundMB
	}
	if disk := c.served.diskRoot; disk != nil && !disk.settings().Off {
		if space, err := disk.space(); err == nil {
			report.DiskRoot = &space
		}
	}
	if refusal != "" {
		report.Slots = 0
	}
	report.Refusal, report.RowRefusals = refusal, rowRefusals
	return report, admission
}

// sameAdmission reports whether two queue reports agree on the refusals, the slots a peer can take and the farm's pool.
func sameAdmission(a, b farmwire.QueueReport) bool {
	return a.Refusal == b.Refusal && maps.Equal(a.RowRefusals, b.RowRefusals) && a.Slots == b.Slots && a.Pool == b.Pool
}
