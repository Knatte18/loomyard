// record.go holds the peer record's types and the verbs that change it.
// They set the pool of run slots and keep a row off.
// The verb that sets the RAM root's size lies with the sizing rules.

package peerengine

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/Knatte18/lymnet/internal/records"
)

// Mode is how a machine serves the work its peers send.
type Mode string

const (
	// ModeFarmUser serves under a separate farm user, with the policy in a file the farm user reads.
	ModeFarmUser Mode = "farm-user"
	// ModeOwnUser serves under the operator's own user, with the record itself as the policy.
	ModeOwnUser Mode = "own-user"
	// ModeNone serves no peer and only sends work.
	ModeNone Mode = "none"
)

// AcceptedHub is a hub this machine accepts work from.
type AcceptedHub struct {
	// Origin is the hub's origin repository.
	Origin string `json:"origin"`
	// Packages are the OS packages the peer named for the hub.
	Packages []string `json:"packages,omitempty"`
}

// SSHLink is the link of a peer over the operator's SSH login.
// The zero SSHLink is none.
type SSHLink struct {
	// Destination is the SSH destination this machine logs in to, empty when this machine is the one logged in to.
	Destination string `json:"destination,omitempty"`
	// Admitted says the peer logs in to this machine, which holds its key line.
	Admitted bool `json:"admitted,omitempty"`
	// HostKey is the fingerprint of the host key of a machine found on the local network, empty for any other.
	// The machine that announces it is logged in to at the address it announces, and Destination is its last known one.
	HostKey string `json:"host_key,omitempty"`
}

// Peer is a machine this machine is linked with.
type Peer struct {
	// Name is the peer's machine name.
	Name string `json:"name"`
	// SSH is the destination the peer takes inbound connections at, empty when it takes none.
	SSH string `json:"ssh,omitempty"`
	// PublicKey is the peer's public key for this machine.
	PublicKey string `json:"public_key"`
	// Mode is how the peer serves, empty until the peer has said.
	Mode Mode `json:"mode"`
	// KeyFile is the name of this machine's key for the peer in the credential directory.
	KeyFile string `json:"key_file"`
	// Hubs are the hubs this machine accepts work from the peer for.
	Hubs []AcceptedHub `json:"hubs"`
	// Farmed has this machine run the peer's tier runs.
	Farmed bool `json:"farmed,omitempty"`
	// TrustOrch takes mail from the peer's orch with an orch's authority.
	TrustOrch bool `json:"trust_orch,omitempty"`
	// Node is the stable id of the tailnet node the peer runs behind, empty while none is known.
	Node string `json:"node,omitempty"`
	// Proven is set once a connection has proved PublicKey.
	Proven bool `json:"proven,omitempty"`
	// Sends says the peer may send tier runs.
	Sends bool `json:"sends,omitempty"`
	// Farms says the peer runs tier runs for this machine.
	Farms bool `json:"farms,omitempty"`
	// BlockedBy says the peer blocks this machine.
	BlockedBy bool `json:"blocked_by,omitempty"`
	// Unbound are the join flags that named the peer and dropped when its key was replaced.
	Unbound []string `json:"unbound,omitempty"`
	// SSHLink is the link over the operator's SSH login, zero for none.
	SSHLink SSHLink `json:"ssh_link,omitzero"`
	// Via are the names of the peers that have relayed a proven connection to the peer.
	Via []string `json:"via,omitempty"`
}

// RelayedAlone reports whether this machine knows the peer through relays and no way of its own.
func (p Peer) RelayedAlone() bool {
	return len(p.Via) > 0 && p.Node == "" && p.SSHLink == SSHLink{}
}

// Record is the machine-wide record of peers.
// The zero Record is a machine that has not joined, serves in no mode yet and has no peer.
type Record struct {
	// Joined is set once the operator opted this machine in.
	Joined bool `json:"joined,omitempty"`
	// Send lets this machine's hubs send tier runs to farms.
	Send bool `json:"send,omitempty"`
	// FarmAll has this machine run tier runs for every linked sender.
	FarmAll bool `json:"farm_all,omitempty"`
	// Relay has this machine connect two of its peers that have no link of their own.
	Relay bool `json:"relay,omitempty"`
	// Mode is the serving mode the operator chose for own-user serving, empty until then.
	Mode Mode `json:"mode,omitempty"`
	// Peers are the linked peers.
	Peers []Peer `json:"peers"`
	// Slots is the machine's pool of run slots, which every peer's runs share, 0 while none is set.
	Slots int `json:"slots,omitempty"`
	// KeptOff are the language rows whose gates never run on this machine, for its own hubs and its peers' alike.
	// The entry "all" keeps every row off.
	KeptOff []string `json:"kept_off,omitempty"`
	// Blocked are the machines the operator keeps out.
	Blocked []BlockedPeer `json:"blocked,omitempty"`
	// SSH is the destination an earlier build stored for this machine, empty on any other.
	SSH string `json:"ssh,omitempty"`
	// SSHPort is the sshd port this machine names to its peers, which the root steps set.
	// Empty until a start records one.
	SSHPort string `json:"ssh_port,omitempty"`
	// RAMRootMB is the size in MB the operator set for this machine's RAM root, 0 to size it from the machine's memory.
	RAMRootMB int64 `json:"ram_root_mb,omitempty"`
	// DiskRoot is what the operator allows this machine's farm to keep on disk.
	DiskRoot DiskRootSettings `json:"disk_root,omitzero"`
	// Share is how many of the machine's threads the farm may use, kept until the operator changes it.
	Share ShareSettings `json:"share,omitzero"`
	// Gaming is what gaming mode means on this machine.
	Gaming GamingSettings `json:"gaming,omitzero"`
	// GamingOn is the last report that gaming mode is on, nil once a report said it is off.
	GamingOn *GamingState `json:"gaming_on,omitempty"`
}

// ServingMode returns the mode the machine tells its peers it serves in.
// farmUser says the machine has a farm user.
func (r Record) ServingMode(farmUser bool) Mode {
	switch {
	case r.Mode == ModeOwnUser:
		return ModeOwnUser
	case farmUser:
		return ModeFarmUser
	}
	return ModeNone
}

// ReadRecord reads the peer record.
// A machine with no record reads as the zero Record.
func ReadRecord(dirs Dirs) (Record, error) {
	record, _, err := records.ReadJSON[Record](dirs.RecordPath(), dirs.recordLockPath())
	if err != nil {
		return Record{}, fmt.Errorf("read peer record: %w", err)
	}
	return record, nil
}

// coveredPackages returns the sorted union of the packages of the hubs of each peer the machine's farm role covers.
func coveredPackages(record Record) ([]string, error) {
	var names []string
	for _, peer := range record.Peers {
		if !record.FarmsFor(peer.Name) {
			continue
		}
		for _, hub := range peer.Hubs {
			for _, name := range hub.Packages {
				if !packageNamePattern.MatchString(name) {
					return nil, fmt.Errorf("peer %s: hub %s names the package %q, which is no Debian package name; "+
						"way forward: the operator of %s corrects that hub's farm packages there", peer.Name, hub.Origin, name, peer.Name)
				}
				names = append(names, name)
			}
		}
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}

// StripOriginCredentials returns origin without the user and password of an http or https URL.
// It returns any other origin as it is.
// An origin so stripped names the same repository and holds no secret.
func StripOriginCredentials(origin string) string {
	parsed, err := url.Parse(origin)
	if err != nil || parsed.User == nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return origin
	}
	parsed.User = nil
	return parsed.String()
}

// cleanOrigin returns origin trimmed and without credentials.
func cleanOrigin(origin string) (string, error) {
	origin = StripOriginCredentials(strings.TrimSpace(origin))
	if origin == "" {
		return "", errors.New("a hub origin is empty: name each accepted hub by its origin repository")
	}
	return origin, nil
}

// acceptedHubs returns the hubs named, each origin once and without its credentials.
func acceptedHubs(named []OfferHub) ([]AcceptedHub, error) {
	hubs := make([]AcceptedHub, 0, len(named))
	for _, hub := range named {
		origin, err := cleanOrigin(hub.Origin)
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(hubs, func(held AcceptedHub) bool { return held.Origin == origin }) {
			hubs = append(hubs, AcceptedHub{Origin: origin, Packages: hub.Packages})
		}
	}
	return hubs, nil
}

// SetSlots sets the machine's pool of run slots and rewrites the policy in the same step.
// A count below 1 is recorded as 1.
// It returns the written record and the count it replaced, 0 when none was set, both taken under the record's lock.
func SetSlots(dirs Dirs, slots int, farmUser bool) (Record, int, PolicyWrite, error) {
	var written PolicyWrite
	var result Record
	var replaced int
	err := records.UpdateJSON(dirs.RecordPath(), dirs.recordLockPath(), func(current Record, _ bool) (Record, error) {
		next := current
		replaced = next.Slots
		next.Slots = max(slots, 1)
		var err error
		if written, err = writePolicy(dirs, next, farmUser); err != nil {
			return Record{}, err
		}
		result = next
		return next, nil
	})
	if err != nil {
		return Record{}, 0, PolicyNone, err
	}
	return result, replaced, written, nil
}

// SetKeptOff keeps the language row off this machine, or with remove lets it run here again.
// The row must be one the language table names; the row "all" keeps every row off.
// It rewrites the policy in the same step.
func SetKeptOff(dirs Dirs, row string, remove bool, farmUser bool) (Record, PolicyWrite, error) {
	var written PolicyWrite
	var result Record
	err := records.UpdateJSON(dirs.RecordPath(), dirs.recordLockPath(), func(current Record, _ bool) (Record, error) {
		next := current
		next.KeptOff = slices.Clone(current.KeptOff)
		switch {
		case remove && !slices.Contains(next.KeptOff, row):
			return Record{}, fmt.Errorf("row %s is not kept off on this machine: `lym peer list` names the kept-off rows", row)
		case remove:
			next.KeptOff = slices.DeleteFunc(next.KeptOff, func(entry string) bool { return entry == row })
		case !slices.Contains(next.KeptOff, row):
			next.KeptOff = append(next.KeptOff, row)
		}
		if len(next.KeptOff) == 0 {
			next.KeptOff = nil
		}
		var err error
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
