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
	"github.com/Knatte18/lymnet/netdirs"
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

// AcceptedHub is a hub this machine accepts work from, with the loopback port the record pins for it.
type AcceptedHub struct {
	// Origin is the hub's origin repository.
	Origin string `json:"origin"`
	// Port is the loopback port pinned for the hub, taken from the range netdirs names.
	Port int `json:"port"`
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
}

// SSHOnly reports whether the peer is linked over SSH alone, with no tailnet connection that has shown its node.
func (p Peer) SSHOnly() bool {
	return p.SSHLink != (SSHLink{}) && p.Node == ""
}

// RevokedPeer is a peer, or a key of one, whose connection may still hold its ports, so they stay pinned.
// The entry is a dropped peer's, or that of a peer that named fewer hubs, whose dropped ports it holds.
// A boot after the peer setup script's drop-in ends every such connection, and frees the ports.
type RevokedPeer struct {
	// Name is the peer's machine name.
	Name string `json:"name"`
	// Ports are the loopback ports the peer had pinned.
	Ports []int `json:"ports"`
	// Boot is the id of the boot the removal or the narrowing ran in.
	// An entry an earlier build wrote has none, and is freed by the root step's boot alone.
	Boot string `json:"boot,omitempty"`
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
	// Mode is the serving mode the operator chose for own-user serving, empty until then.
	Mode Mode `json:"mode,omitempty"`
	// Peers are the linked peers.
	Peers []Peer `json:"peers"`
	// Slots is the machine's pool of run slots, which every peer's runs share, 0 while none is set.
	Slots int `json:"slots,omitempty"`
	// KeptOff are the language rows whose gates never run on this machine, for its own hubs and its peers' alike.
	// The entry "all" keeps every row off.
	KeptOff []string `json:"kept_off,omitempty"`
	// Revoked are the peers whose ports no other peer may take yet.
	Revoked []RevokedPeer `json:"revoked,omitempty"`
	// Blocked are the machines the operator keeps out.
	Blocked []BlockedPeer `json:"blocked,omitempty"`
	// SSH is the destination an earlier build stored for this machine, empty on any other.
	SSH string `json:"ssh,omitempty"`
	// SSHPort is the sshd port this machine names to its peers, which the root steps set.
	// Empty until a start records one.
	SSHPort string `json:"ssh_port,omitempty"`
	// RAMRootMB is the size in MB the operator set for this machine's RAM root, 0 to size it from the machine's memory.
	RAMRootMB int64 `json:"ram_root_mb,omitempty"`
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
// A revoked entry that a boot has freed is left out.
func ReadRecord(dirs Dirs) (Record, error) {
	record, _, err := records.ReadJSON[Record](dirs.RecordPath(), dirs.recordLockPath())
	if err != nil {
		return Record{}, fmt.Errorf("read peer record: %w", err)
	}
	return dropFreedParks(dirs, record), nil
}

// coveredPackages returns the sorted union of the packages of the hubs of each peer the machine's farm role covers.
// It refuses a name that is no Debian package name, since the names reach a root script.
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

// cleanOrigins trims the hub origins, strips their credentials, drops duplicates and refuses an empty origin.
func cleanOrigins(origins []string) ([]string, error) {
	var cleaned []string
	for _, origin := range origins {
		origin = StripOriginCredentials(strings.TrimSpace(origin))
		if origin == "" {
			return nil, errors.New("a hub origin is empty: name each accepted hub by its origin repository")
		}
		if !slices.Contains(cleaned, origin) {
			cleaned = append(cleaned, origin)
		}
	}
	return cleaned, nil
}

// pinHubs returns the accepted hubs for origins.
// It keeps the port the peer already has for an origin.
// It pins the lowest port free across every peer and every revoked entry for each other.
// parked words the steps that free parked ports for a refusal, and is empty on a machine with no farm user.
func pinHubs(record Record, peer Peer, origins []string, parked string) ([]AcceptedHub, error) {
	used := map[int]bool{}
	for _, other := range record.Peers {
		if other.Name == peer.Name {
			continue
		}
		for _, hub := range other.Hubs {
			used[hub.Port] = true
		}
	}
	for _, revoked := range record.Revoked {
		for _, port := range revoked.Ports {
			used[port] = true
		}
	}

	kept := map[string]int{}
	for _, hub := range peer.Hubs {
		if slices.Contains(origins, hub.Origin) {
			kept[hub.Origin] = hub.Port
			used[hub.Port] = true
		}
	}

	hubs := make([]AcceptedHub, 0, len(origins))
	for _, origin := range origins {
		port, found := kept[origin]
		if !found {
			var err error
			if port, err = lowestFreePort(used, origin, parked); err != nil {
				return nil, err
			}
			used[port] = true
		}
		hubs = append(hubs, AcceptedHub{Origin: origin, Port: port})
	}
	return hubs, nil
}

// lowestFreePort returns the lowest port in the range that used does not hold.
// When none is left, the refusal also names parked, the steps that free parked ports, unless it is empty.
func lowestFreePort(used map[int]bool, origin, parked string) (int, error) {
	for port := netdirs.PeerPortFirst; port <= netdirs.PeerPortLast; port++ {
		if !used[port] {
			return port, nil
		}
	}
	wayForward := "run `lym peer block <machine>` for a peer this machine no longer uses, " +
		"or `lym peer leave` on the machine no longer used"
	if parked != "" {
		wayForward += "; to free parked ports, " + parked
	}
	return 0, fmt.Errorf("no free loopback port from %d to %d is left for hub %s: %s",
		netdirs.PeerPortFirst, netdirs.PeerPortLast, origin, wayForward)
}

// SetSlots sets the machine's pool of run slots and rewrites the policy in the same step.
// A count below 1 is recorded as 1.
// It returns the written record and the count it replaced, 0 when none was set, both taken under the record's lock.
func SetSlots(dirs Dirs, slots int, farmUser bool) (Record, int, PolicyWrite, error) {
	var written PolicyWrite
	var result Record
	var replaced int
	err := records.UpdateJSON(dirs.RecordPath(), dirs.recordLockPath(), func(current Record, _ bool) (Record, error) {
		next := dropFreedParks(dirs, current)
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

// withRevokedPorts returns revoked with the peer's pinned ports added to its entry, making the entry when there is none.
// The entry takes boot, empty when the boot is unknown.
// The latest change that added a port therefore decides when the entry's ports are freed.
func withRevokedPorts(revoked []RevokedPeer, peer Peer, boot string) []RevokedPeer {
	next := slices.Clone(revoked)
	index := slices.IndexFunc(next, func(entry RevokedPeer) bool { return entry.Name == peer.Name })
	if index < 0 {
		next = append(next, RevokedPeer{Name: peer.Name})
		index = len(next) - 1
	}
	ports := slices.Clone(next[index].Ports)
	for _, hub := range peer.Hubs {
		if !slices.Contains(ports, hub.Port) {
			ports = append(ports, hub.Port)
		}
	}
	next[index].Ports = ports
	next[index].Boot = boot
	return next
}

// SetKeptOff keeps the language row off this machine, or with remove lets it run here again.
// The row "all" keeps every row off; the caller has checked that the row is one the language table names.
// It rewrites the policy in the same step.
// Removing a row the record does not hold is an error that names the list verb.
func SetKeptOff(dirs Dirs, row string, remove bool, farmUser bool) (Record, PolicyWrite, error) {
	var written PolicyWrite
	var result Record
	err := records.UpdateJSON(dirs.RecordPath(), dirs.recordLockPath(), func(current Record, _ bool) (Record, error) {
		next := dropFreedParks(dirs, current)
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
