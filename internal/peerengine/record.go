// record.go holds the peer record's types and the verbs that change it: approve, revoke, serving on or off and keep-off.

package peerengine

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/lymrelease"
	"github.com/Knatte18/loomyard/internal/state"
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
	// Port is the loopback port pinned for the hub, taken from the range lymdirs names.
	Port int `json:"port"`
}

// Peer is a machine this machine approved.
type Peer struct {
	// Name is the peer's machine name.
	Name string `json:"name"`
	// SSH is the destination the peer takes inbound connections at, empty when it takes none.
	SSH string `json:"ssh,omitempty"`
	// PublicKey is the peer's public key for this machine, from its offer.
	PublicKey string `json:"public_key"`
	// Mode is how the peer serves, from its offer.
	Mode Mode `json:"mode"`
	// KeyFile is the name of this machine's key for the peer in the credential directory.
	KeyFile string `json:"key_file"`
	// Hubs are the hubs this machine accepts work from the peer for.
	Hubs []AcceptedHub `json:"hubs"`
	// Slots is the most slots the peer's runs take at once.
	Slots int `json:"slots"`
}

// RevokedPeer is a peer whose key line the applied peer setup script may still hold, so its ports stay pinned.
// The entry is that of a revoked peer, or of a peer approved again for fewer hubs, whose dropped hubs' ports it holds.
// A script of the entry's revision or a later one no longer holds the key line, and frees the ports.
type RevokedPeer struct {
	// Name is the peer's machine name.
	Name string `json:"name"`
	// Ports are the loopback ports the peer had pinned.
	Ports []int `json:"ports"`
	// Setup is the revision the revoke or the narrowing approval itself made.
	// An entry an earlier build wrote has none, which reads as revision 0.
	Setup int `json:"setup,omitempty"`
}

// Record is the machine-wide record of peers.
// The zero Record is a machine that serves, in no mode yet, with no peer.
type Record struct {
	// ServingOff stops this machine taking new work from any peer.
	ServingOff bool `json:"serving_off"`
	// Mode is the serving mode the operator chose for own-user serving, empty until then.
	Mode Mode `json:"mode,omitempty"`
	// Peers are the approved peers.
	Peers []Peer `json:"peers"`
	// KeptOff are the language rows whose gates never run on this machine, for its own hubs and its peers' alike.
	// The entry "all" keeps every row off.
	KeptOff []string `json:"kept_off,omitempty"`
	// Revoked are the peers whose ports no other peer may take yet.
	Revoked []RevokedPeer `json:"revoked,omitempty"`
	// SSH is the destination this machine's offers name, empty until an offer on a farm-user machine names one.
	// The peer setup script takes the sshd port from it.
	SSH string `json:"ssh,omitempty"`
	// Setup is the revision of the peer setup script the record states.
	// Every locked change on a machine with the farm user raises it by one, whether or not a script could be written then.
	Setup int `json:"setup,omitempty"`
}

// ReadRecord reads the peer record.
// A machine with no record reads as the zero Record.
// A revoked entry whose revision the applied peer setup script has reached is left out.
func ReadRecord(dirs Dirs) (Record, error) {
	record, _, err := state.ReadJSON[Record](dirs.RecordPath(), dirs.recordLockPath())
	if err != nil {
		return Record{}, fmt.Errorf("read peer record: %w", err)
	}
	return dropAppliedRevokes(dirs, record), nil
}

// Approval is one approval of a peer.
type Approval struct {
	// Machine is this machine's name.
	Machine string
	// Peer is the machine to approve.
	Peer string
	// Token is the peer's offer token, empty to change an approved peer's hubs and slots only.
	Token string
	// Hubs are the origin repositories of the hubs this machine accepts work from the peer for.
	Hubs []string
	// Slots is the most slots the peer's runs may take at once, 1 when not above 0.
	Slots int
	// FarmUser reports that this machine serves under a farm user.
	FarmUser bool
}

// Approve records the peer under the record's lock and rewrites the policy in the same step.
// A token must name the peer, and the release key it names must be the one this machine trusts.
// An approval with no token changes only the hubs and slots of a peer already approved.
func Approve(dirs Dirs, approval Approval) (Record, PolicyWrite, error) {
	if err := validateMachineName(approval.Peer); err != nil {
		return Record{}, PolicyNone, err
	}
	trust, err := requireTrust(dirs)
	if err != nil {
		return Record{}, PolicyNone, err
	}
	origins, err := cleanOrigins(approval.Hubs)
	if err != nil {
		return Record{}, PolicyNone, err
	}

	var offer Offer
	if approval.Token != "" {
		if offer, err = ReadOffer(approval.Token); err != nil {
			return Record{}, PolicyNone, err
		}
		if err := checkOffer(offer, approval, trust); err != nil {
			return Record{}, PolicyNone, err
		}
	}

	var written PolicyWrite
	var result Record
	err = state.UpdateJSON(dirs.RecordPath(), dirs.recordLockPath(), func(current Record, _ bool) (Record, error) {
		next := dropAppliedRevokes(dirs, current)
		next.Peers = slices.Clone(current.Peers)
		index := slices.IndexFunc(next.Peers, func(peer Peer) bool { return peer.Name == approval.Peer })
		if index < 0 && approval.Token == "" {
			return Record{}, fmt.Errorf("peer %s has no offer on this machine: "+
				"run `lym peer offer %s` on %s, then approve with its token as `--offer`",
				approval.Peer, approval.Machine, approval.Peer)
		}

		var peer Peer
		if index >= 0 {
			peer = next.Peers[index]
		}
		if approval.Token != "" {
			peer.Name = offer.Machine
			peer.SSH = offer.SSH
			peer.PublicKey = offer.PublicKey
			peer.Mode = offer.Mode
		}
		hubs, err := pinHubs(next, peer, origins, approval.FarmUser)
		if err != nil {
			return Record{}, err
		}
		dropped := droppedHubs(peer.Hubs, hubs)
		peer.Hubs = hubs
		peer.Slots = max(approval.Slots, 1)
		if _, peer.KeyFile, err = ensurePeerKey(dirs, peer.Name); err != nil {
			return Record{}, err
		}

		if index >= 0 {
			next.Peers[index] = peer
		} else {
			next.Peers = append(next.Peers, peer)
		}
		if approval.FarmUser {
			next.Setup++
			// The applied key line still lets the peer listen on a dropped hub's port until a script of this revision runs.
			if len(dropped) > 0 {
				next.Revoked = withRevokedPorts(next.Revoked, Peer{Name: peer.Name, Hubs: dropped}, next.Setup)
			}
		}
		// The script is written first, so a render or write failure leaves the policy as it was.
		if err = writeSetupScript(dirs, next, approval.FarmUser); err != nil {
			return Record{}, err
		}
		if written, err = writePolicy(dirs, next, approval.FarmUser); err != nil {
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

// checkOffer refuses an offer that is not for the named peer or that names another release key than this machine trusts.
func checkOffer(offer Offer, approval Approval, trust lymrelease.Trust) error {
	if offer.Machine != approval.Peer {
		return fmt.Errorf("the offer token comes from machine %s, not %s: "+
			"approve it under the name %s, or run a fresh `lym peer offer %s` on %s",
			offer.Machine, approval.Peer, offer.Machine, approval.Machine, approval.Peer)
	}
	offered, err := lymrelease.ParseKey(offer.ReleaseKey)
	if err != nil {
		return fmt.Errorf("read the release key in the offer token: %w", err)
	}
	if !offered.Equal(trust.Key) {
		return fmt.Errorf("this machine trusts release key %s but the offer names %s: "+
			"run `lym machine release trust` on the machine that trusts the other key, "+
			"then run a fresh `lym peer offer %s` on %s, since the old token keeps its key",
			lymrelease.EncodeKey(trust.Key), offer.ReleaseKey, approval.Machine, approval.Peer)
	}
	return nil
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

// droppedHubs returns the hubs of previous whose origin kept no longer holds.
func droppedHubs(previous, kept []AcceptedHub) []AcceptedHub {
	var dropped []AcceptedHub
	for _, hub := range previous {
		if !slices.ContainsFunc(kept, func(candidate AcceptedHub) bool { return candidate.Origin == hub.Origin }) {
			dropped = append(dropped, hub)
		}
	}
	return dropped
}

// pinHubs returns the accepted hubs for origins.
// It keeps the port the peer already has for an origin.
// It pins the lowest port free across every peer and every revoked entry for each other.
func pinHubs(record Record, peer Peer, origins []string, farmUser bool) ([]AcceptedHub, error) {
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
			if port, err = lowestFreePort(used, origin, farmUser); err != nil {
				return nil, err
			}
			used[port] = true
		}
		hubs = append(hubs, AcceptedHub{Origin: origin, Port: port})
	}
	return hubs, nil
}

// lowestFreePort returns the lowest port in the range that used does not hold.
func lowestFreePort(used map[int]bool, origin string, farmUser bool) (int, error) {
	for port := lymdirs.PeerPortFirst; port <= lymdirs.PeerPortLast; port++ {
		if !used[port] {
			return port, nil
		}
	}
	wayForward := "run `lym peer revoke <machine>` for a peer this machine no longer uses"
	if farmUser {
		wayForward += ", then run the peer setup script on this machine, since only that run frees a revoked peer's ports"
	}
	return 0, fmt.Errorf("no free loopback port from %d to %d is left for hub %s: %s",
		lymdirs.PeerPortFirst, lymdirs.PeerPortLast, origin, wayForward)
}

// Revoke removes the peer from the record and rewrites the policy and the setup script in the same step.
// On a farm-user machine the peer's ports stay out of other peers' reach until a setup script of this revision runs.
// It never touches the farm user's authorized keys.
func Revoke(dirs Dirs, peer string, farmUser bool) (Record, PolicyWrite, error) {
	var written PolicyWrite
	var result Record
	err := state.UpdateJSON(dirs.RecordPath(), dirs.recordLockPath(), func(current Record, _ bool) (Record, error) {
		index := slices.IndexFunc(current.Peers, func(candidate Peer) bool { return candidate.Name == peer })
		if index < 0 {
			return Record{}, fmt.Errorf("peer %s is not approved on this machine: `lym peer list` names the peers", peer)
		}
		next := dropAppliedRevokes(dirs, current)
		next.Peers = slices.Delete(slices.Clone(current.Peers), index, index+1)
		if farmUser {
			next.Setup++
			next.Revoked = withRevokedPorts(next.Revoked, current.Peers[index], next.Setup)
		}
		var err error
		// The script is written first, so a render or write failure leaves the policy as it was.
		if err = writeSetupScript(dirs, next, farmUser); err != nil {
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

// withRevokedPorts returns revoked with the peer's pinned ports added to its entry, making the entry when there is none.
// The entry takes setup as its revision, so the later change a port was added by decides when the entry is freed.
func withRevokedPorts(revoked []RevokedPeer, peer Peer, setup int) []RevokedPeer {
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
	next[index].Setup = setup
	return next
}

// SetKeptOff keeps the language row off this machine, or with remove lets it run here again.
// The row "all" keeps every row off; the caller has checked that the row is one the language table names.
// It rewrites the policy and the setup script in the same step.
// Removing a row the record does not hold is an error that names the list verb.
func SetKeptOff(dirs Dirs, row string, remove bool, farmUser bool) (Record, PolicyWrite, error) {
	var written PolicyWrite
	var result Record
	err := state.UpdateJSON(dirs.RecordPath(), dirs.recordLockPath(), func(current Record, _ bool) (Record, error) {
		next := dropAppliedRevokes(dirs, current)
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
		if farmUser {
			next.Setup++
		}
		var err error
		// The script is written first, so a render or write failure leaves the policy as it was.
		if err = writeSetupScript(dirs, next, farmUser); err != nil {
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

// SetServing records whether this machine takes new work from its peers.
// It rewrites the policy and the setup script in the same step.
// Switching on with ModeOwnUser also records the own-user mode; switching off keeps the mode as it was.
func SetServing(dirs Dirs, on bool, mode Mode, farmUser bool) (Record, PolicyWrite, error) {
	var written PolicyWrite
	var result Record
	err := state.UpdateJSON(dirs.RecordPath(), dirs.recordLockPath(), func(current Record, _ bool) (Record, error) {
		next := dropAppliedRevokes(dirs, current)
		next.ServingOff = !on
		if on && mode == ModeOwnUser {
			next.Mode = ModeOwnUser
		}
		if farmUser {
			next.Setup++
		}
		var err error
		// The script is written first, so a render or write failure leaves the policy as it was.
		if err = writeSetupScript(dirs, next, farmUser); err != nil {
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
