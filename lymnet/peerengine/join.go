// join.go records a machine's join: that the operator opted it in, and the role it has.

package peerengine

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/lymnet/internal/records"
	"github.com/Knatte18/lymnet/lymrelease"
)

// The join flags that bind a named machine.
const (
	farmForFlag   = "--farm-for"
	trustOrchFlag = "--trust-orch"
)

// FarmFor names the senders a machine runs tier runs for: every linked one, or the machines named.
// The zero FarmFor names none.
type FarmFor struct {
	All      bool
	Machines []string
}

// JoinRequest states what a join changes.
// A nil part, and a false OwnUser, stays as the record holds it.
type JoinRequest struct {
	// Send says whether this machine's hubs may send tier runs to farms.
	Send *bool
	// FarmFor replaces the senders this machine runs tier runs for.
	FarmFor *FarmFor
	// TrustOrch replaces the linked machines whose orch this machine trusts.
	TrustOrch *[]string
	// Found are the machines the two lists name that answered and that no entry is called.
	// Each takes an unproven entry, or binds to the entry that holds its key.
	Found []Sighting
	// Slots sets the machine's pool of run slots when above 0.
	Slots int
	// Capacity is the pool taken when Slots is 0 and the record holds none.
	Capacity int
	// OwnUser has the machine serve under the operator's own user.
	OwnUser bool
	// FarmUser reports that this machine serves under a farm user.
	FarmUser bool
}

// JoinResult is what a join recorded.
type JoinResult struct {
	Record Record
	Policy PolicyWrite
	// Dropped are the peers of a record that had not joined, which the join removed.
	Dropped []string
}

// Farms reports whether the machine runs tier runs for any sender.
func (r Record) Farms() bool {
	return r.Joined && (r.FarmAll || slices.ContainsFunc(r.Peers, func(peer Peer) bool { return peer.Farmed }))
}

// FarmsFor reports whether the machine runs tier runs for the sender called peer.
func (r Record) FarmsFor(peer string) bool {
	return r.Joined && (r.FarmAll || slices.ContainsFunc(r.Peers, func(held Peer) bool { return held.Name == peer && held.Farmed }))
}

// FarmForCommand returns the command that has a machine run tier runs for machine beside the senders of covered.
// The list a join names replaces the recorded one, so the command names them all.
func FarmForCommand(covered []string, machine string) string {
	names := slices.Clone(covered)
	if !slices.Contains(names, machine) {
		names = append(names, machine)
	}
	return "lym peer join --farm-for " + strings.Join(names, ",")
}

// Joining returns the record as a join of request leaves it, and the names of the peers that join removes.
// It changes nothing stored.
// A record that has not joined loses every peer.
// A found machine takes an unproven entry, unless an entry holds its key, which then stands for it.
// A found machine that a block holds, whose name an entry holds under another key,
// or that would be the 65th peer is refused.
// A name in request that then stands for no peer is refused.
func (r Record) Joining(request JoinRequest) (Record, []string, error) {
	next := r
	next.Peers = slices.Clone(r.Peers)
	var dropped []string
	if !r.Joined {
		for _, peer := range r.Peers {
			dropped = append(dropped, peer.Name)
		}
		next.Peers = nil
	}
	heldAs, err := next.addFound(request.Found)
	if err != nil {
		return Record{}, nil, err
	}
	if farm := request.FarmFor; farm != nil {
		machines := entryNames(farm.Machines, heldAs)
		if err := checkHeld(next, farmForFlag, machines); err != nil {
			return Record{}, nil, err
		}
		next.FarmAll = farm.All
		for i := range next.Peers {
			next.Peers[i].Farmed = slices.Contains(machines, next.Peers[i].Name)
			next.Peers[i].Unbound = withoutFlag(next.Peers[i].Unbound, farmForFlag)
		}
	}
	if request.TrustOrch != nil {
		trusted := entryNames(*request.TrustOrch, heldAs)
		if err := checkHeld(next, trustOrchFlag, trusted); err != nil {
			return Record{}, nil, err
		}
		for i := range next.Peers {
			next.Peers[i].TrustOrch = slices.Contains(trusted, next.Peers[i].Name)
			next.Peers[i].Unbound = withoutFlag(next.Peers[i].Unbound, trustOrchFlag)
		}
	}
	if request.Send != nil {
		next.Send = *request.Send
	}
	next.Joined = true
	next.Slots = cmp.Or(request.Slots, r.Slots, request.Capacity)
	if request.OwnUser {
		next.Mode = ModeOwnUser
	}
	return next, dropped, nil
}

// withoutFlag returns flags without flag, nil when none is left.
func withoutFlag(flags []string, flag string) []string {
	kept := slices.DeleteFunc(slices.Clone(flags), func(held string) bool { return held == flag })
	if len(kept) == 0 {
		return nil
	}
	return kept
}

// addFound adds an unproven entry for each of found whose key no entry holds, to a record whose Peers the caller owns.
// It returns, under the name of each found machine whose key an entry holds, the name of that entry.
func (r *Record) addFound(found []Sighting) (map[string]string, error) {
	heldAs := map[string]string{}
	for _, machine := range found {
		if at := slices.IndexFunc(r.Blocked, func(blocked BlockedPeer) bool { return blocked.holds(machine) }); at >= 0 {
			return nil, fmt.Errorf("machine %s is blocked on this machine as %s; way forward: the operator, "+
				"from a shell outside any lym session, runs `lym peer block %s --remove`, then this join again",
				machine.Name, r.Blocked[at].Name, r.Blocked[at].Name)
		}
		if at := slices.IndexFunc(r.Peers, func(peer Peer) bool { return peer.PublicKey == machine.PublicKey }); at >= 0 {
			heldAs[machine.Name] = r.Peers[at].Name
			continue
		}
		if slices.ContainsFunc(r.Peers, func(peer Peer) bool { return peer.Name == machine.Name }) {
			return nil, fmt.Errorf("the name %s is held here under another key than the one it answered with; "+
				"way forward: the operator, from a shell outside any lym session, runs `lym peer forget %s`, "+
				"then this join again", machine.Name, machine.Name)
		}
		if len(r.Peers) >= peerCap {
			return nil, fmt.Errorf("this machine holds %d peers, the most it can, so %s is not added; "+
				"way forward: the operator, from a shell outside any lym session, runs `lym peer block <machine>` here, "+
				"or `lym peer leave` on a machine no longer used, then this join again", peerCap, machine.Name)
		}
		r.Peers = append(r.Peers, Peer{
			Name: machine.Name, PublicKey: machine.PublicKey, KeyFile: peerKeyFileName(machine.Name),
			Hubs: []AcceptedHub{}, Node: machine.NodeID,
		})
	}
	return heldAs, nil
}

// holds reports whether the block holds the name, the key or the node of sighting.
func (b BlockedPeer) holds(sighting Sighting) bool {
	return b.Name == sighting.Name ||
		b.PublicKey != "" && b.PublicKey == sighting.PublicKey ||
		b.NodeID != "" && b.NodeID == sighting.NodeID
}

// entryNames returns names with each that heldAs holds replaced by the name it holds for it.
func entryNames(names []string, heldAs map[string]string) []string {
	resolved := make([]string, len(names))
	for i, name := range names {
		resolved[i] = cmp.Or(heldAs[name], name)
	}
	return resolved
}

// checkHeld refuses a name of names, the value of flag, that no peer of record holds.
func checkHeld(record Record, flag string, names []string) error {
	for _, name := range names {
		if !slices.ContainsFunc(record.Peers, func(peer Peer) bool { return peer.Name == name }) {
			return fmt.Errorf("%s names %s, which is neither linked with this machine nor found by this join; "+
				"way forward: run `lym peer join` on that machine with its lym on, from a shell outside any lym session, "+
				"then this join again", flag, name)
		}
	}
	return nil
}

// ValidMachineName reports whether name can be the name of a machine.
func ValidMachineName(name string) bool {
	return validateMachineName(name) == nil
}

// PinReleaseKey pins key, in standard base64, as the release key this machine accepts releases from.
// machine is the machine that named it.
func PinReleaseKey(dirs Dirs, machine, key string) error {
	public, err := lymrelease.ParseKey(key)
	if err != nil {
		return fmt.Errorf("pin the release key machine %s names: %w", machine, err)
	}
	return lymrelease.WritePin(dirs.Release, lymrelease.Pin{Machine: machine, PublicKey: public})
}

// Join records this machine's join and role in one update of the record, and rewrites the policy in the same step.
// A record that has not joined loses every peer, with its key files and its relay key line.
// This machine keeps a key for each found machine it adds.
// On a farm-user machine the removed peers' ports stay parked, as a block leaves them.
// An error from a step after the record changed comes with the result, since the join stands.
func Join(dirs Dirs, request JoinRequest) (JoinResult, error) {
	boot, _ := readBoot(dirs)
	var result JoinResult
	for _, machine := range request.Found {
		if err := unmarkKey(dirs, machine.Name); err != nil {
			return JoinResult{}, err
		}
	}
	err := records.UpdateJSON(dirs.RecordPath(), dirs.recordLockPath(), func(current Record, _ bool) (Record, error) {
		held := dropFreedParks(dirs, current)
		next, dropped, err := held.Joining(request)
		if err != nil {
			return Record{}, err
		}
		for _, peer := range held.Peers {
			if !slices.Contains(dropped, peer.Name) {
				continue
			}
			if err := removePeerKey(dirs, peer.Name); err != nil {
				return Record{}, err
			}
			if request.FarmUser {
				next.Revoked = withRevokedPorts(next.Revoked, peer, boot)
			}
		}
		for _, machine := range request.Found {
			if !slices.ContainsFunc(next.Peers, func(peer Peer) bool { return peer.Name == machine.Name }) {
				continue
			}
			if _, _, err := ensurePeerKey(dirs, machine.Name); err != nil {
				return Record{}, err
			}
		}
		written, err := writePolicy(dirs, next, request.FarmUser)
		if err != nil {
			return Record{}, err
		}
		result = JoinResult{Record: next, Policy: written, Dropped: dropped}
		return next, nil
	})
	if err != nil {
		return JoinResult{}, err
	}
	var failures []error
	for _, name := range result.Dropped {
		if err := SyncLinkLine(dirs, name); err != nil {
			failures = append(failures, fmt.Errorf("the join is recorded, but the relay key line of %s in %s stays: %w; "+
				"way forward: fix the cause, then run `lym peer forget %s`", name, dirs.AuthorizedKeys, err, name))
		}
	}
	return result, errors.Join(failures...)
}
