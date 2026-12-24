// peers.go decides which linked peer a hub's farm paths go to and whether a server admits a peer's lease.

package farmcore

import "github.com/Knatte18/lymnet/sshdest"

// PeerEntry is a peer the sender's record holds.
type PeerEntry struct {
	// Name is the peer's machine name.
	Name string
	// Destination is the peer's SSH destination, empty for a peer that names none.
	Destination string
	// OwnUser says the peer serves as its own user.
	OwnUser bool
	// Farms says the peer runs tier runs for this machine.
	Farms bool
	// BlockedBy says the peer blocks this machine.
	BlockedBy bool
}

// PeerFacts are the facts ChoosePeer reads.
type PeerFacts struct {
	// Joined says the operator opted this machine in.
	Joined bool
	// Send says this machine's hubs may send tier runs to farms.
	Send bool
	// Machine is this machine's own name.
	Machine string
	// FarmUser is the login name a farm-user server runs under.
	FarmUser string
	// Peers is the hub's gate.farm.peers list in preference order.
	Peers []string
	// Entries are the peers the sender's record holds.
	Entries []PeerEntry
}

// PeerBar names why a hub has no peer to send a run to.
type PeerBar int

const (
	// PeerChosen says a peer was chosen.
	PeerChosen PeerBar = iota
	// PeerNoneLinked says the record holds no peer.
	PeerNoneLinked
	// PeerUnnamed says gate.farm.peers names no peer.
	PeerUnnamed
	// PeerUnlisted says no candidate of the hub is a peer the record holds.
	PeerUnlisted
	// PeerNotJoined says this machine has not joined.
	PeerNotJoined
	// PeerNotSending says this machine joined with no leave to send tier runs.
	PeerNotSending
	// PeerNotFarming says no linked candidate is live and at least one runs no tier run for this machine.
	PeerNotFarming
	// PeerBlocksUs says every linked candidate blocks this machine.
	PeerBlocksUs
)

// PeerChoice is the outcome of ChoosePeer.
type PeerChoice struct {
	// Name is the chosen peer's machine name, empty unless Bar is PeerChosen.
	Name string
	// Destination is the SSH destination at which the farm user of the chosen peer takes a login.
	// It is empty unless Bar is PeerChosen, and for a peer that takes no such login.
	Destination string
	// OwnUser says the chosen peer serves as its own user.
	OwnUser bool
	// Live are the live candidates in order, the chosen peer first.
	// Only a live peer that takes a login as the farm user has a destination.
	Live []PeerEntry
	// Bar is PeerChosen when a peer was chosen, otherwise why none was.
	Bar PeerBar
	// Unlinked are the names in gate.farm.peers that no entry holds.
	Unlinked []string
	// NotFarming are the linked candidates passed over because they run no tier run for this machine.
	NotFarming []string
	// Blocking are the linked candidates passed over because they block this machine.
	Blocking []string
	// Machine is this machine's own name, set with Bar PeerNotFarming or PeerBlocksUs and empty otherwise.
	Machine string
	// RecordError is why the caller could not read the sender's record, empty when it read one.
	// ChoosePeer leaves it empty; a caller that read no record sets it with Bar PeerNoneLinked.
	RecordError string
}

// ChoosePeer picks the linked peer a hub's farm paths go to, and lists every live candidate.
// A machine that has not joined, or that may not send, has no peer, whatever its entries say.
// The candidates are the peers facts.Peers names, in its order.
// This machine's own name is skipped, so one list serves every machine.
// A candidate that blocks this machine or that runs no tier run for it is never live, and any other linked one is.
// The first live candidate is chosen.
// A live peer that serves as its own user, or takes no login as the farm user, has an empty destination.
func ChoosePeer(facts PeerFacts) PeerChoice {
	var choice PeerChoice
	switch {
	case !facts.Joined:
		choice.Bar = PeerNotJoined
		return choice
	case !facts.Send:
		choice.Bar = PeerNotSending
		return choice
	}
	if len(facts.Entries) == 0 {
		choice.Bar = PeerNoneLinked
		return choice
	}

	if len(facts.Peers) == 0 {
		choice.Bar = PeerUnnamed
		return choice
	}

	entries := make(map[string]PeerEntry, len(facts.Entries))
	for _, entry := range facts.Entries {
		entries[entry.Name] = entry
	}

	seen := map[string]bool{facts.Machine: true}
	linked := 0
	for _, name := range facts.Peers {
		if seen[name] {
			continue
		}
		seen[name] = true
		entry, ok := entries[name]
		if !ok {
			choice.Unlinked = append(choice.Unlinked, name)
			continue
		}
		linked++
		if entry.BlockedBy {
			choice.Blocking = append(choice.Blocking, name)
			continue
		}
		if !entry.Farms {
			choice.NotFarming = append(choice.NotFarming, name)
			continue
		}
		if endpoint, parsed := sshdest.Parse(entry.Destination); entry.OwnUser || !parsed || endpoint.User != facts.FarmUser {
			entry.Destination = ""
		}
		choice.Live = append(choice.Live, entry)
	}
	if len(choice.Live) > 0 {
		first := choice.Live[0]
		choice.Name, choice.Destination, choice.OwnUser = first.Name, first.Destination, first.OwnUser
	}

	switch {
	case choice.Name != "":
		choice.Bar = PeerChosen
	case linked == 0:
		choice.Bar = PeerUnlisted
	case len(choice.Blocking) == linked:
		choice.Bar, choice.Machine = PeerBlocksUs, facts.Machine
	default:
		choice.Bar, choice.Machine = PeerNotFarming, facts.Machine
	}
	return choice
}

// AdmitFacts are the facts Admit reads about one lease.
type AdmitFacts struct {
	// PeerBlocked says this machine keeps the pairing's peer out.
	PeerBlocked bool
	// ServingOff says this machine has no farm role, so it takes no new lease from any peer.
	ServingOff bool
	// PeerCovered says this machine's farm role covers the pairing's peer.
	PeerCovered bool
	// OriginAccepted says the hubs the peer named hold the pairing's origin.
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
	// AdmitServingOff refuses the lease since this machine has no farm role.
	AdmitServingOff
	// AdmitPeerUncovered refuses the lease since this machine's farm role does not cover the peer.
	AdmitPeerUncovered
	// AdmitOriginUnaccepted refuses the lease since the hubs the peer named do not hold the pairing's origin.
	AdmitOriginUnaccepted
	// AdmitRowUnnamed refuses the lease since this machine keeps a row off itself and the pairing names no row.
	AdmitRowUnnamed
	// AdmitRowKeptOff refuses the lease since this machine keeps the pairing's row off itself.
	AdmitRowKeptOff
	// AdmitPeerBlocked refuses the lease since this machine blocks the peer.
	AdmitPeerBlocked
)

// Admit decides whether the server takes one lease.
// A blocked peer is refused before anything else.
// Then a missing farm role refuses, then an uncovered peer, then an origin the peer's named hubs do not hold.
// Then, while this machine keeps any row off, a pairing that names no row is refused.
// Last comes a pairing whose row this machine keeps off.
func Admit(facts AdmitFacts) Admission {
	switch {
	case facts.PeerBlocked:
		return AdmitPeerBlocked
	case facts.ServingOff:
		return AdmitServingOff
	case !facts.PeerCovered:
		return AdmitPeerUncovered
	case !facts.OriginAccepted:
		return AdmitOriginUnaccepted
	case len(facts.KeptOff) > 0 && facts.Row == "":
		return AdmitRowUnnamed
	case KeptOff(facts.KeptOff, facts.Row):
		return AdmitRowKeptOff
	}
	return Admitted
}
