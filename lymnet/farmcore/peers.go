// peers.go decides which approved peer a hub's farm paths go to and whether a server admits a peer's lease.

package farmcore

import (
	"net/url"
	"slices"
	"strings"
)

const defaultSSHPort = "22"

// Endpoint is the user, host and port an SSH destination names.
type Endpoint struct {
	// User is the login name.
	User string
	// Host is the machine's host name or address.
	Host string
	// Port is the TCP port, 22 when the destination names none.
	Port string
}

// ParseDestination reads an SSH destination of the form ssh://user@host[:port] or user@host.
// The port is 22 when the destination names none.
// It reports false for a destination that names no user or no host.
func ParseDestination(destination string) (Endpoint, bool) {
	rest := strings.TrimPrefix(destination, "ssh://")
	if rest == "" {
		return Endpoint{}, false
	}
	parsed, err := url.Parse("ssh://" + rest)
	if err != nil || parsed.User == nil || parsed.User.Username() == "" || parsed.Hostname() == "" {
		return Endpoint{}, false
	}
	port := parsed.Port()
	if port == "" {
		port = defaultSSHPort
	}
	return Endpoint{User: parsed.User.Username(), Host: parsed.Hostname(), Port: port}, true
}

// PeerEntry is a peer the sender's record approves.
type PeerEntry struct {
	// Name is the peer's machine name.
	Name string
	// Destination is the peer's SSH destination, empty for a peer that takes no inbound connection.
	Destination string
	// OwnUser says the peer serves as its own user, so it dials this machine and nothing logs in to it.
	OwnUser bool
}

// PeerLink is a live peer's name with the SSH destination whose session carries its link to the listener.
// The destination is empty for a peer that dials the listener's address, and for one that dials in by itself.
type PeerLink struct {
	// Peer is the peer's machine name.
	Peer string
	// Destination is the SSH destination of the session that carries the link, empty for none.
	Destination string
}

// PeerFacts are the facts ChoosePeer reads.
type PeerFacts struct {
	// Machine is this machine's own name.
	Machine string
	// FarmUser is the login name a farm-user server runs under.
	FarmUser string
	// Peers is the hub's gate.farm.peers list in preference order.
	Peers []string
	// SSH is the hub's gate.farm.ssh destination, empty when unset.
	SSH string
	// Entries are the peers the sender's record approves.
	Entries []PeerEntry
}

// PeerBar names why a hub has no peer to send a run to.
type PeerBar int

const (
	// PeerChosen says a peer was chosen.
	PeerChosen PeerBar = iota
	// PeerNoneApproved says the record approves no peer.
	PeerNoneApproved
	// PeerSSHUnmatched says gate.farm.ssh matches no entry or several while gate.farm.peers is unset.
	PeerSSHUnmatched
	// PeerUnlisted says no candidate of the hub is a peer the record approves.
	PeerUnlisted
	// PeerUnreachable says no approved candidate is live.
	// None logs in as the farm user, and none that serves as its own user is named by gate.farm.peers.
	PeerUnreachable
)

// PeerChoice is the outcome of ChoosePeer.
type PeerChoice struct {
	// Name is the chosen peer's machine name, empty unless Bar is PeerChosen.
	Name string
	// Destination is the chosen peer's SSH destination, empty unless Bar is PeerChosen.
	// It is empty for a peer that serves as its own user, whatever its offer names, since nothing logs in to it.
	Destination string
	// OwnUser says the chosen peer serves as its own user.
	OwnUser bool
	// Live are the live candidates in order, the chosen peer first.
	// A live peer that serves as its own user has no destination.
	Live []PeerEntry
	// Bar is PeerChosen when a peer was chosen, otherwise why none was.
	Bar PeerBar
	// SSHMatches is the number of entries whose destination matches gate.farm.ssh.
	SSHMatches int
	// Unapproved are the names in gate.farm.peers that no entry approves.
	Unapproved []string
	// Skipped are the approved candidates passed over because they are not live.
	Skipped []string
	// RecordError is why the caller could not read the sender's record, empty when it read one.
	// ChoosePeer leaves it empty; a caller that read no record sets it with Bar PeerNoneApproved.
	RecordError string
}

// ChoosePeer picks the approved peer a hub's farm paths start and forward to, and lists every live candidate.
// An entry whose destination matches gate.farm.ssh counts as the hub's first peer when exactly one does.
// gate.farm.peers orders the rest.
// This machine's own name is skipped, so one list serves every machine.
// A candidate is live when its destination logs in as the farm user.
// It is live too when it serves as its own user and gate.farm.peers names it.
// That list alone admits a peer that dials in.
// The first live candidate is chosen.
func ChoosePeer(facts PeerFacts) PeerChoice {
	var choice PeerChoice
	if len(facts.Entries) == 0 {
		choice.Bar = PeerNoneApproved
		return choice
	}

	entries := make(map[string]PeerEntry, len(facts.Entries))
	for _, entry := range facts.Entries {
		entries[entry.Name] = entry
	}

	var matched []string
	if hubSSH, ok := ParseDestination(facts.SSH); ok {
		for _, entry := range facts.Entries {
			if endpoint, ok := ParseDestination(entry.Destination); ok && endpoint == hubSSH {
				matched = append(matched, entry.Name)
			}
		}
	}
	choice.SSHMatches = len(matched)
	if len(facts.Peers) == 0 && len(matched) != 1 {
		choice.Bar = PeerSSHUnmatched
		return choice
	}

	var candidates []string
	if len(matched) == 1 {
		candidates = append(candidates, matched[0])
	}
	candidates = append(candidates, facts.Peers...)

	seen := map[string]bool{facts.Machine: true}
	approved := false
	for _, name := range candidates {
		if seen[name] {
			continue
		}
		seen[name] = true
		entry, ok := entries[name]
		if !ok {
			choice.Unapproved = append(choice.Unapproved, name)
			continue
		}
		approved = true
		if entry.OwnUser {
			if !slices.Contains(facts.Peers, name) {
				choice.Skipped = append(choice.Skipped, name)
				continue
			}
			choice.Live = append(choice.Live, PeerEntry{Name: name, OwnUser: true})
			continue
		}
		endpoint, parsed := ParseDestination(entry.Destination)
		if !parsed || endpoint.User != facts.FarmUser {
			choice.Skipped = append(choice.Skipped, name)
			continue
		}
		choice.Live = append(choice.Live, PeerEntry{Name: name, Destination: entry.Destination})
	}
	if len(choice.Live) > 0 {
		first := choice.Live[0]
		choice.Name, choice.Destination, choice.OwnUser = first.Name, first.Destination, first.OwnUser
	}

	switch {
	case choice.Name != "":
		choice.Bar = PeerChosen
	case approved:
		choice.Bar = PeerUnreachable
	default:
		choice.Bar = PeerUnlisted
	}
	return choice
}

// AdmitFacts are the facts Admit reads about one lease.
type AdmitFacts struct {
	// ServingOff says this machine takes no new lease from any peer.
	ServingOff bool
	// PeerApproved says the policy approves the pairing's peer.
	PeerApproved bool
	// OriginAccepted says the peer's accepted hubs hold the pairing's origin.
	OriginAccepted bool
	// KeptOff are the language rows this machine keeps off itself, KeepOffAll among them for every row.
	KeptOff []string
	// Row is the language row the pairing names, the hub's gate.scoper; empty for a pairing that names none.
	Row string
}

// Admission is the server's verdict on one lease.
type Admission int

const (
	// Admitted lets the lease start.
	Admitted Admission = iota
	// AdmitServingOff refuses the lease since this machine serves no peer.
	AdmitServingOff
	// AdmitPeerUnapproved refuses the lease since the policy does not approve the peer.
	AdmitPeerUnapproved
	// AdmitOriginUnaccepted refuses the lease since the peer's accepted hubs do not hold the pairing's origin.
	AdmitOriginUnaccepted
	// AdmitRowUnnamed refuses the lease since this machine keeps a row off itself and the pairing names no row.
	AdmitRowUnnamed
	// AdmitRowKeptOff refuses the lease since this machine keeps the pairing's row off itself.
	AdmitRowKeptOff
)

// Admit decides whether the server takes one lease.
// Serving off refuses first, then an unapproved peer, then an origin the peer's accepted hubs do not hold.
// Then, while this machine keeps any row off, a pairing that names no row is refused.
// Last comes a pairing whose row this machine keeps off.
func Admit(facts AdmitFacts) Admission {
	switch {
	case facts.ServingOff:
		return AdmitServingOff
	case !facts.PeerApproved:
		return AdmitPeerUnapproved
	case !facts.OriginAccepted:
		return AdmitOriginUnaccepted
	case len(facts.KeptOff) > 0 && facts.Row == "":
		return AdmitRowUnnamed
	case KeptOff(facts.KeptOff, facts.Row):
		return AdmitRowKeptOff
	}
	return Admitted
}
