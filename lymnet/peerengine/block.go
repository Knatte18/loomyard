// block.go drops peers from the record: by leaving, blocking and forgetting.
// It also lifts a block.

package peerengine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/Knatte18/lymnet/internal/records"
)

// BlockedPeer is a machine the operator keeps out, by each of its name, key and node id.
// The key and the node id are empty where the record knew none.
type BlockedPeer struct {
	// Name is the blocked machine's name.
	Name string `json:"name"`
	// PublicKey is the key the machine's entry held.
	PublicKey string `json:"public_key,omitempty"`
	// NodeID is the tailnet node the machine ran behind.
	NodeID string `json:"node_id,omitempty"`
}

// Dropped says what a removed peer entry had bound to it.
// The zero Dropped is an entry that had nothing bound, or no entry.
type Dropped struct {
	// Farmed says the machine ran the peer's tier runs by name.
	Farmed bool
	// TrustOrch says the machine trusted the peer's orch.
	TrustOrch bool
	// LastFarmed says the peer was the last one the machine ran tier runs for, so it has no farm role left.
	LastFarmed bool
	// Relayed are the names of the peers known through the removed one alone, which are removed with it.
	Relayed []string
}

// Leave takes this machine out: it clears the join, every role and every peer.
// Blocks, kept-off rows, the pool, the mode and the SSH port stay, and so does every key of this machine.
// It rewrites the policy in the same step and removes every key line and confirmed host key.
// An error from a step after the record changed comes with the changed record.
func Leave(dirs Dirs, farmUser bool) (Record, PolicyWrite, error) {
	// A line whose earlier removal failed names a peer the record no longer holds.
	names, err := linkLinePeers(dirs)
	if err != nil {
		return Record{}, PolicyNone, err
	}
	record, written, err := updateRecordAndPolicy(dirs, farmUser, func(next *Record) error {
		for _, peer := range next.Peers {
			names = append(names, peer.Name)
		}
		next.Joined, next.Send, next.FarmAll, next.Relay, next.Peers = false, false, false, false, nil
		return nil
	})
	if err != nil {
		return Record{}, PolicyNone, err
	}
	slices.Sort(names)
	return record, written, removeLinkTraces(dirs, slices.Compact(names))
}

// BlockPeer removes the entry of peer, if any, and records that the machine is kept out.
// It also removes the peers known through that machine as their relay alone.
// It rewrites the policy in the same step and removes the key line and confirmed host key of each removed peer.
func BlockPeer(dirs Dirs, peer string, farmUser bool) (Dropped, PolicyWrite, error) {
	if err := validateMachineName(peer); err != nil {
		return Dropped{}, PolicyNone, err
	}
	var dropped Dropped
	_, written, err := updateRecordAndPolicy(dirs, farmUser, func(next *Record) error {
		at := slices.IndexFunc(next.Blocked, func(blocked BlockedPeer) bool { return blocked.Name == peer })
		next.Blocked = slices.Clone(next.Blocked)
		if at < 0 {
			at = len(next.Blocked)
			next.Blocked = append(next.Blocked, BlockedPeer{Name: peer})
		}
		held, bound, found := removeEntry(next, peer)
		if !found {
			return nil
		}
		next.Blocked[at].PublicKey, next.Blocked[at].NodeID = held.PublicKey, held.Node
		dropped = bound
		return nil
	})
	if err != nil {
		return Dropped{}, PolicyNone, err
	}
	return dropped, written, removeLinkTraces(dirs, append([]string{peer}, dropped.Relayed...))
}

// UnblockPeer lifts the block of peer and rewrites the policy in the same step.
// Lifting a block the record does not hold is an error that names the list verb.
func UnblockPeer(dirs Dirs, peer string, farmUser bool) (PolicyWrite, error) {
	_, written, err := updateRecordAndPolicy(dirs, farmUser, func(next *Record) error {
		kept := slices.DeleteFunc(slices.Clone(next.Blocked), func(blocked BlockedPeer) bool { return blocked.Name == peer })
		if len(kept) == len(next.Blocked) {
			return fmt.Errorf("machine %s is not blocked on this machine: `lym peer list` names the blocked machines", peer)
		}
		next.Blocked = kept
		return nil
	})
	return written, err
}

// ForgetPeer removes the entry of peer and records nothing about it.
// It also removes the peers known through that machine as their relay alone.
// It rewrites the policy in the same step and removes the key line and confirmed host key of each removed peer.
// Forgetting a machine with no entry is an error that names the list verb.
func ForgetPeer(dirs Dirs, peer string, farmUser bool) (Dropped, PolicyWrite, error) {
	var dropped Dropped
	_, written, err := updateRecordAndPolicy(dirs, farmUser, func(next *Record) error {
		_, bound, found := removeEntry(next, peer)
		if !found {
			return fmt.Errorf("machine %s is not linked with this machine: `lym peer list` names the linked machines", peer)
		}
		dropped = bound
		return nil
	})
	if err != nil {
		return Dropped{}, PolicyNone, err
	}
	return dropped, written, removeLinkTraces(dirs, append([]string{peer}, dropped.Relayed...))
}

// updateRecordAndPolicy applies change to the record under its lock and rewrites the policy in the same step.
// It returns the changed record.
func updateRecordAndPolicy(dirs Dirs, farmUser bool, change func(next *Record) error) (Record, PolicyWrite, error) {
	var written PolicyWrite
	var result Record
	err := records.UpdateJSON(dirs.RecordPath(), dirs.recordLockPath(), func(current Record, _ bool) (Record, error) {
		next := current
		err := change(&next)
		if err != nil {
			return Record{}, err
		}
		if written, err = writePolicy(dirs, next, farmUser); err != nil {
			return Record{}, err
		}
		result = next
		return next, nil
	})
	if err != nil {
		return Record{}, PolicyNone, err
	}
	return result, written, nil
}

// removeEntry removes the entry of peer from record, and reports false when record holds none.
// It also takes peer out as a relay, and removes each entry whose one way that was.
// It returns the removed entry and what it had bound to it.
func removeEntry(record *Record, peer string) (Peer, Dropped, bool) {
	index := slices.IndexFunc(record.Peers, func(candidate Peer) bool { return candidate.Name == peer })
	if index < 0 {
		return Peer{}, Dropped{}, false
	}
	held := record.Peers[index]
	dropped := Dropped{Farmed: held.Farmed, TrustOrch: held.TrustOrch}
	farmed := held.Farmed
	kept := make([]Peer, 0, len(record.Peers))
	for at, other := range record.Peers {
		if at == index {
			continue
		}
		relayedAlone := other.RelayedAlone()
		other.Via = slices.DeleteFunc(slices.Clone(other.Via), func(relay string) bool { return relay == peer })
		if relayedAlone && len(other.Via) == 0 {
			dropped.Relayed = append(dropped.Relayed, other.Name)
			farmed = farmed || other.Farmed
			continue
		}
		kept = append(kept, other)
	}
	record.Peers = kept
	dropped.LastFarmed = farmed && !record.Farms()
	return held, dropped, true
}

// removeLinkTraces brings the key line of each of names in step with a record that no longer holds it.
// It also removes the host key the operator confirmed for each.
func removeLinkTraces(dirs Dirs, names []string) error {
	var failures []error
	for _, name := range names {
		if err := SyncLinkLine(dirs, name); err != nil {
			failures = append(failures, fmt.Errorf("the peer record did change, but the relay key line of %s in %s stays: %w; "+
				"way forward: fix the cause, then run the same command again", name, dirs.AuthorizedKeys, err))
		}
		if err := os.Remove(dirs.HostKeyPath(name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			failures = append(failures, fmt.Errorf("the peer record did change, but the host key of %s stays: %w; "+
				"way forward: fix the cause, then run the same command again", name, err))
		}
	}
	return errors.Join(failures...)
}

// linkLinePeers returns the machines that the relay key lines of the operator's authorized keys file name.
func linkLinePeers(dirs Dirs) ([]string, error) {
	if dirs.AuthorizedKeys == "" {
		return nil, nil
	}
	pieces, _, err := readKeyLines(resolvedKeysPath(dirs.AuthorizedKeys))
	if err != nil {
		return nil, err
	}
	var names []string
	for _, piece := range pieces {
		line := strings.TrimRight(piece, "\r\n")
		comment := line[strings.LastIndexByte(line, ' ')+1:]
		if name, found := strings.CutPrefix(comment, peerKeyCommentPrefix); found && validateMachineName(name) == nil {
			names = append(names, name)
		}
	}
	return names, nil
}
