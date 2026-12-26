// learn.go records what a connection or an SSH login between two machines taught this one:
// a peer's name, proven key and node, what the peer says of itself, and a block it put on this machine.

package peerengine

import (
	"errors"
	"fmt"
	"slices"

	"github.com/Knatte18/lymnet/internal/records"
)

// peerCap is the most peers a machine holds.
const peerCap = 64

// Sighting is what one connection showed of the machine at its far end.
type Sighting struct {
	// Name is the machine name the far end stated.
	Name string
	// PublicKey is the key the connection proved, in the record's text form.
	PublicKey string
	// NodeID is the tailnet node at the far address, empty when this machine knows none.
	NodeID string
	// Vouched says this machine's own tailnet status lists the far address.
	Vouched bool
	// Relay is the name of the peer that relayed the connection and introduced the machine, empty for any other connection.
	Relay string
}

// LearnVerdict is what the record makes of a sighting.
type LearnVerdict int

const (
	// LearnAdmitted takes the machine as a peer.
	LearnAdmitted LearnVerdict = iota
	// LearnBlockedKey refuses a machine whose proven key is blocked.
	LearnBlockedKey
	// LearnBlocked refuses a machine whose name or node is blocked.
	LearnBlocked
	// LearnNameHeld refuses a name that another key holds.
	LearnNameHeld
	// LearnUnlearned refuses to add a machine the tailnet status does not vouch for.
	LearnUnlearned
	// LearnFull refuses to add a peer to a record that holds all it can.
	LearnFull
)

// Learned is what the record made of a sighting.
type Learned struct {
	Verdict LearnVerdict
	// Name is the name of the peer's entry when Verdict is LearnAdmitted.
	// It differs from the sighted name when another entry holds that name.
	// It is the block's name for a blocked verdict on a machine that came over SSH, and otherwise empty.
	Name string
}

// LearnPeer takes sighting into the peer record in one update and rewrites the policy in the same step.
// This machine's key for an admitted machine, or for one a block names, is never removed to make room for another.
// The key for any other refused machine is kept only while few enough such machines have proved theirs since.
// A blocked machine is refused, whatever else holds.
// A proven key an entry holds is that peer, which becomes proven, takes a missing node id and takes its new name.
// A name an entry holds under another key is refused when that entry is proven.
// An entry not yet proven takes the new key from the same node alone, and drops the flags of its join.
// Any other machine is added when vouched for, while the record holds fewer than 64 peers.
// A held relay vouches for the machine it introduced, is noted in that machine's entry and changes no name.
// An error from a step after the record changed comes with the result.
func LearnPeer(dirs Dirs, sighting Sighting, farmUser bool) (Learned, error) {
	if err := validateMachineName(sighting.Name); err != nil {
		return Learned{}, err
	}
	var learned Learned
	var renamedFrom string
	err := records.UpdateJSON(dirs.RecordPath(), dirs.recordLockPath(), func(current Record, _ bool) (Record, error) {
		next := current
		next.Peers = slices.Clone(next.Peers)
		var verdict LearnVerdict
		var index int
		var err error
		verdict, index, renamedFrom, err = next.learn(dirs, sighting)
		if err != nil {
			return Record{}, err
		}
		learned = Learned{Verdict: verdict}
		if verdict != LearnAdmitted {
			if err := settleRefusedKey(dirs, current, sighting); err != nil {
				return Record{}, err
			}
			return Record{}, errRecordUnchanged
		}
		learned.Name = next.Peers[index].Name
		if err := unmarkKey(dirs, learned.Name); err != nil {
			return Record{}, err
		}
		if index < len(current.Peers) && samePeerLearned(current.Peers[index], next.Peers[index]) {
			return Record{}, errRecordUnchanged
		}
		// With its mark gone, no other machine's key can push this one out any more.
		if _, _, err := ensurePeerKey(dirs, learned.Name); err != nil {
			return Record{}, err
		}
		if _, err := writePolicy(dirs, next, farmUser); err != nil {
			return Record{}, err
		}
		return next, nil
	})
	if errors.Is(err, errRecordUnchanged) {
		err = nil
	}
	if err != nil {
		return Learned{}, err
	}
	if renamedFrom == "" {
		return learned, nil
	}
	return learned, errors.Join(removeRenamedPeerKey(dirs, renamedFrom),
		SyncLinkLine(dirs, renamedFrom), SyncLinkLine(dirs, learned.Name))
}

// settleRefusedKey settles the mark on this machine's key that the refused machine of sighting proved.
// The mark goes when an entry or a block of record holds the key's name, and otherwise notes the proof.
func settleRefusedKey(dirs Dirs, record Record, sighting Sighting) error {
	name := record.KeyName(sighting.PublicKey, sighting.Name)
	if slices.ContainsFunc(record.Peers, func(peer Peer) bool { return peer.Name == name }) ||
		slices.ContainsFunc(record.Blocked, func(blocked BlockedPeer) bool { return blocked.Name == name }) {
		return unmarkKey(dirs, name)
	}
	return markProved(dirs, name)
}

// KeyName returns the name under which this machine holds its key for a machine that claims publicKey and states name.
// That is the name of the entry or the block that holds publicKey, and name itself when neither does.
func (r Record) KeyName(publicKey, name string) string {
	for _, peer := range r.Peers {
		if peer.PublicKey == publicKey {
			return peer.Name
		}
	}
	for _, blocked := range r.Blocked {
		if publicKey != "" && blocked.PublicKey == publicKey {
			return blocked.Name
		}
	}
	return name
}

// learn applies sighting to the record, whose Peers the caller has cloned.
// It returns the verdict, the index of the admitted entry and the name that entry gave up, empty when it kept its name.
func (r *Record) learn(dirs Dirs, sighting Sighting) (LearnVerdict, int, string, error) {
	for _, blocked := range r.Blocked {
		if !blocked.holds(sighting) {
			continue
		}
		if blocked.PublicKey != "" && blocked.PublicKey == sighting.PublicKey {
			return LearnBlockedKey, 0, "", nil
		}
		return LearnBlocked, 0, "", nil
	}
	relayed := sighting.Relay != ""
	// The operator may have dropped the relay while the connection opened.
	if relayed && !slices.ContainsFunc(r.Peers, func(peer Peer) bool { return peer.Name == sighting.Relay }) {
		return LearnUnlearned, 0, "", nil
	}

	named := slices.IndexFunc(r.Peers, func(peer Peer) bool { return peer.Name == sighting.Name })
	if index := slices.IndexFunc(r.Peers, func(peer Peer) bool { return peer.PublicKey == sighting.PublicKey }); index >= 0 {
		entry := &r.Peers[index]
		entry.Proven = true
		if entry.Node == "" && sighting.Vouched {
			entry.Node = sighting.NodeID
		}
		if relayed && !slices.Contains(entry.Via, sighting.Relay) {
			entry.Via = append(slices.Clone(entry.Via), sighting.Relay)
		}
		if named >= 0 || relayed {
			return LearnAdmitted, index, "", nil
		}
		from := entry.Name
		if err := copyPeerKey(dirs, from, sighting.Name); err != nil {
			return 0, 0, "", err
		}
		r.rename(index, sighting.Name)
		return LearnAdmitted, index, from, nil
	}

	if named >= 0 {
		entry := &r.Peers[named]
		if entry.Proven || sighting.NodeID == "" || entry.Node != sighting.NodeID {
			return LearnNameHeld, 0, "", nil
		}
		entry.PublicKey, entry.Proven = sighting.PublicKey, true
		entry.unbind()
		return LearnAdmitted, named, "", nil
	}

	switch {
	case !sighting.Vouched && !relayed:
		return LearnUnlearned, 0, "", nil
	case len(r.Peers) >= peerCap:
		return LearnFull, 0, "", nil
	}
	added := Peer{
		Name: sighting.Name, PublicKey: sighting.PublicKey, KeyFile: peerKeyFileName(sighting.Name), Hubs: []AcceptedHub{},
		Node: sighting.NodeID, Proven: true,
	}
	if relayed {
		added.Via = []string{sighting.Relay}
	}
	r.Peers = append(r.Peers, added)
	return LearnAdmitted, len(r.Peers) - 1, "", nil
}

// rename gives the entry at index the name name, also where another entry names it as its relay.
// The caller has cloned Peers.
func (r *Record) rename(index int, name string) {
	from := r.Peers[index].Name
	r.Peers[index].Name, r.Peers[index].KeyFile = name, peerKeyFileName(name)
	for i := range r.Peers {
		if at := slices.Index(r.Peers[i].Via, from); at >= 0 {
			r.Peers[i].Via = slices.Clone(r.Peers[i].Via)
			r.Peers[i].Via[at] = name
		}
	}
}

// admit applies word, which the operator's SSH login carried, to the record, whose Peers the caller has cloned.
// It returns what it makes of word, the index of the admitted entry and the name that entry gave up.
// That name is empty when the entry kept its name.
// For a blocked verdict the returned name is the block's.
func (r *Record) admit(word Offer, link SSHLink) (Learned, int, string) {
	sighting := Sighting{Name: word.Machine, PublicKey: word.PublicKey}
	for _, blocked := range r.Blocked {
		if !blocked.holds(sighting) {
			continue
		}
		verdict := LearnBlocked
		if blocked.PublicKey != "" && blocked.PublicKey == word.PublicKey {
			verdict = LearnBlockedKey
		}
		return Learned{Verdict: verdict, Name: blocked.Name}, 0, ""
	}

	named := slices.IndexFunc(r.Peers, func(peer Peer) bool { return peer.Name == word.Machine })
	index := slices.IndexFunc(r.Peers, func(peer Peer) bool { return peer.PublicKey == word.PublicKey })
	renamedFrom := ""
	switch {
	case index >= 0:
		if named < 0 {
			renamedFrom = r.Peers[index].Name
			r.rename(index, word.Machine)
		}
	case named >= 0:
		// The operator's login vouches for a new key, which drops what the join bound to the old one.
		index = named
		entry := &r.Peers[index]
		entry.PublicKey, entry.Node, entry.Via = word.PublicKey, "", nil
		entry.unbind()
	case len(r.Peers) >= peerCap:
		return Learned{Verdict: LearnFull}, 0, ""
	default:
		r.Peers = append(r.Peers, Peer{
			Name: word.Machine, PublicKey: word.PublicKey, KeyFile: peerKeyFileName(word.Machine), Hubs: []AcceptedHub{},
		})
		index = len(r.Peers) - 1
	}

	entry := &r.Peers[index]
	entry.Proven = true
	entry.Mode, entry.Sends, entry.Farms, entry.BlockedBy = word.Mode, word.Send, word.Farms, false
	if link.Destination != "" {
		entry.SSHLink.Destination, entry.SSHLink.HostKey = link.Destination, link.HostKey
	}
	entry.SSHLink.Admitted = entry.SSHLink.Admitted || link.Admitted
	return Learned{Verdict: LearnAdmitted, Name: entry.Name}, index, renamedFrom
}

// RecordSSHDestination records destination as where this machine logs in to the peer called name.
// It changes nothing unless the record holds name under publicKey with an SSH destination.
func RecordSSHDestination(dirs Dirs, name, publicKey, destination string) error {
	return records.UpdateJSON(dirs.RecordPath(), dirs.recordLockPath(), func(current Record, _ bool) (Record, error) {
		next := current
		next.Peers = slices.Clone(next.Peers)
		at := slices.IndexFunc(next.Peers, func(peer Peer) bool {
			return peer.Name == name && peer.PublicKey == publicKey && peer.SSHLink.Destination != ""
		})
		if at >= 0 {
			next.Peers[at].SSHLink.Destination = destination
		}
		return next, nil
	})
}

// Admitting returns the record as admitting word with link leaves it, and what that admission makes of word.
// It changes nothing stored.
func (r Record) Admitting(word Offer, link SSHLink) (Record, Learned) {
	next := r
	next.Peers = slices.Clone(r.Peers)
	learned, _, _ := next.admit(word, link)
	return next, learned
}

// AdmitPeer takes the machine that says word of itself over the operator's SSH login as a proven peer.
// It records the peer in one update, rewrites the policy in the same step and brings the key lines in step.
// word holds the key the other machine keeps for this one.
// An entry that holds that key is that peer and takes its new name, unless another entry holds the name.
// An entry under the name with another key takes the key and drops the flags of its join.
// Any other machine is added while the record holds fewer than 64 peers.
// The entry gains the parts of link that are set.
// A blocked machine and a full record change nothing; for a blocked one the returned name is the block's.
// An error from a step after the record changed comes with the result.
func AdmitPeer(dirs Dirs, word Offer, link SSHLink, farmUser bool) (Learned, error) {
	if err := validateMachineName(word.Machine); err != nil {
		return Learned{}, err
	}
	record, err := ReadRecord(dirs)
	if err != nil {
		return Learned{}, err
	}
	if err := unmarkKey(dirs, record.KeyName(word.PublicKey, word.Machine)); err != nil {
		return Learned{}, err
	}

	var learned Learned
	var renamedFrom string
	err = records.UpdateJSON(dirs.RecordPath(), dirs.recordLockPath(), func(current Record, _ bool) (Record, error) {
		next := current
		next.Peers = slices.Clone(next.Peers)
		learned, _, renamedFrom = next.admit(word, link)
		if learned.Verdict != LearnAdmitted {
			return Record{}, errRecordUnchanged
		}
		if renamedFrom != "" {
			if err := copyPeerKey(dirs, renamedFrom, learned.Name); err != nil {
				return Record{}, err
			}
		}
		if _, _, err := ensurePeerKey(dirs, learned.Name); err != nil {
			return Record{}, err
		}
		if _, err := writePolicy(dirs, next, farmUser); err != nil {
			return Record{}, err
		}
		return next, nil
	})
	if errors.Is(err, errRecordUnchanged) {
		return learned, nil
	}
	if err != nil {
		return Learned{}, err
	}
	var failures []error
	if renamedFrom != "" {
		failures = append(failures, removeRenamedPeerKey(dirs, renamedFrom), SyncLinkLine(dirs, renamedFrom))
	}
	failures = append(failures, SyncLinkLine(dirs, learned.Name))
	return learned, errors.Join(failures...)
}

// unbind drops the flags of the join from the entry and notes in Unbound which ones it dropped.
func (p *Peer) unbind() {
	p.Unbound = slices.Clone(p.Unbound)
	for _, flag := range []struct {
		name  string
		bound *bool
	}{{farmForFlag, &p.Farmed}, {trustOrchFlag, &p.TrustOrch}} {
		if *flag.bound && !slices.Contains(p.Unbound, flag.name) {
			p.Unbound = append(p.Unbound, flag.name)
		}
		*flag.bound = false
	}
}

// samePeerLearned reports whether two states of an entry agree in all that a sighting can change.
func samePeerLearned(a, b Peer) bool {
	return a.Name == b.Name && a.PublicKey == b.PublicKey && a.Node == b.Node && a.Proven == b.Proven && slices.Equal(a.Via, b.Via)
}

// RecordPeerWord records what the linked machine called peer says of itself, when that differs from the record.
// It records the peer's mode, SSH destination, hubs with their packages and role halves, and clears a block it put here.
// The policy is rewritten in the same step,
// and PolicyNone is returned when nothing changed.
func RecordPeerWord(dirs Dirs, peer string, word Offer, farmUser bool) (PolicyWrite, error) {
	if err := checkPackages(word.Hubs); err != nil {
		return PolicyNone, fmt.Errorf("what machine %s says of itself is refused: %w; "+
			"way forward: the operator of %s corrects that hub's farm packages there", peer, err, peer)
	}
	hubs, err := acceptedHubs(word.Hubs)
	if err != nil {
		return PolicyNone, err
	}

	written := PolicyNone
	err = records.UpdateJSON(dirs.RecordPath(), dirs.recordLockPath(), func(current Record, _ bool) (Record, error) {
		next := current
		index := slices.IndexFunc(next.Peers, func(held Peer) bool { return held.Name == peer })
		if index < 0 {
			return Record{}, fmt.Errorf("machine %s is not linked with this machine: `lym peer list` names the linked machines", peer)
		}
		held := next.Peers[index]
		entry := held
		entry.Mode, entry.SSH, entry.Hubs = word.Mode, word.SSH, hubs
		entry.Sends, entry.Farms, entry.BlockedBy = word.Send, word.Farms, false
		if samePeerWord(held, entry) {
			return Record{}, errRecordUnchanged
		}

		next.Peers = slices.Clone(next.Peers)
		next.Peers[index] = entry
		if written, err = writePolicy(dirs, next, farmUser); err != nil {
			return Record{}, err
		}
		return next, nil
	})
	if errors.Is(err, errRecordUnchanged) {
		return PolicyNone, nil
	}
	if err != nil {
		return PolicyNone, err
	}
	return written, nil
}

// samePeerWord reports whether two states of an entry agree in all that a peer says of itself.
func samePeerWord(a, b Peer) bool {
	return a.Mode == b.Mode && a.SSH == b.SSH && a.Sends == b.Sends && a.Farms == b.Farms && a.BlockedBy == b.BlockedBy &&
		slices.EqualFunc(a.Hubs, b.Hubs, func(x, y AcceptedHub) bool {
			return x.Origin == y.Origin && slices.Equal(x.Packages, y.Packages)
		})
}

// RecordBlockedBy records that the linked machine called peer blocks this machine.
// A machine the record holds no entry for changes nothing.
func RecordBlockedBy(dirs Dirs, peer string) error {
	err := records.UpdateJSON(dirs.RecordPath(), dirs.recordLockPath(), func(current Record, _ bool) (Record, error) {
		next := current
		index := slices.IndexFunc(next.Peers, func(held Peer) bool { return held.Name == peer })
		if index < 0 || next.Peers[index].BlockedBy {
			return Record{}, errRecordUnchanged
		}
		next.Peers = slices.Clone(next.Peers)
		next.Peers[index].BlockedBy = true
		return next, nil
	})
	if errors.Is(err, errRecordUnchanged) {
		return nil
	}
	return err
}
