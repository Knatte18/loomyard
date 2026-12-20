// record.go holds the peer record's types and the verbs that change it.
// They approve, revoke, set a slot cap, switch serving on or off and keep a row off.
// The verb that sets the RAM root's size lies with the sizing rules.

package peerengine

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/lymnet/internal/records"
	"github.com/Knatte18/lymnet/lymrelease"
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
	// Packages are the OS packages the peer's offer named for the hub.
	Packages []string `json:"packages,omitempty"`
}

// DeclinedHub is a hub a peer offered or had accepted that the operator left out of an approval.
type DeclinedHub struct {
	// Origin is the hub's origin repository.
	Origin string `json:"origin"`
	// Packages are the OS packages the hub named when it was declined.
	Packages []string `json:"packages,omitempty"`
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
	// Declined are the hubs the operator left out of this peer's approvals.
	Declined []DeclinedHub `json:"declined,omitempty"`
}

// RevokedPeer is a peer, or a key of one, whose connection may still hold its ports, so they stay pinned.
// The entry is a revoked peer's, or that of a peer approved again.
// After an approval for fewer hubs it holds the dropped hubs' ports, and after one with another key every earlier port.
// A boot after the peer setup script's drop-in ends every such connection, and frees the ports.
type RevokedPeer struct {
	// Name is the peer's machine name.
	Name string `json:"name"`
	// Ports are the loopback ports the peer had pinned.
	Ports []int `json:"ports"`
	// Boot is the id of the boot the revoke or the narrowing approval ran in.
	// An entry an earlier build wrote has none, and is freed by the root step's boot alone.
	Boot string `json:"boot,omitempty"`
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
	SSH string `json:"ssh,omitempty"`
	// SSHPort is the sshd port this machine's offers name, which the root steps set.
	// Empty until a start or an offer records one.
	SSHPort string `json:"ssh_port,omitempty"`
	// PeerService is set once a start has started the peer service.
	PeerService bool `json:"peer_service,omitempty"`
	// RAMRootMB is the size in MB the operator set for this machine's RAM root, 0 to size it from the machine's memory.
	RAMRootMB int64 `json:"ram_root_mb,omitempty"`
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

// Approval is one approval of a peer.
type Approval struct {
	// Machine is this machine's name.
	Machine string
	// Peer is the machine to approve.
	Peer string
	// Token is the peer's offer token, empty to approve a pending offer or to change an approved peer's hubs and slots.
	Token string
	// Pending approves the peer's one pending offer when Token is empty.
	Pending bool
	// PendingDigest is the digest of the pending offer the operator was shown.
	PendingDigest string
	// Hubs are the origin repositories of the hubs this machine accepts work from the peer for.
	Hubs []string
	// Slots is the most slots the peer's runs may take at once, 1 when not above 0.
	Slots int
	// FarmUser reports that this machine serves under a farm user.
	FarmUser bool
}

// Approve records the peer under the record's lock and rewrites the policy in the same step.
// The offer is the token's, or with Pending the peer's one pending offer whose digest is PendingDigest.
// It must name the peer, and a release key it names must be the one this machine trusts.
// A machine that trusts no release key pins the offer's, and one that trusts a key pins nothing.
// An approval with no offer changes only the hubs and slots of a peer already approved.
// Each offered hub the approval leaves out, and each accepted hub it drops, is recorded as declined.
// A hub the approval keeps that the offer does not list keeps the packages the record holds for it.
// A declined hub that a change with no offer admits takes the packages it was declined with.
// An approved offer, from a token or from the store, leaves every pending offer of the machine out of the store,
// and the approved peer's key is no longer marked.
// On a farm-user machine, an offer whose public key differs from the approved peer's key revokes the old key:
// every earlier port of the peer is parked, and every hub of the approval gets a fresh port.
// An error from a step after the record changed comes with the changed record, since the approval stands.
func Approve(dirs Dirs, approval Approval) (Record, PolicyWrite, error) {
	if err := validateMachineName(approval.Peer); err != nil {
		return Record{}, PolicyNone, err
	}
	trust, trusting, err := lymrelease.Trusted(dirs.Release)
	if err != nil {
		return Record{}, PolicyNone, fmt.Errorf("read the release key this machine trusts: %w", err)
	}
	origins, err := cleanOrigins(approval.Hubs)
	if err != nil {
		return Record{}, PolicyNone, err
	}

	var offer Offer
	fromPending := approval.Token == "" && approval.Pending
	offered := approval.Token != "" || approval.Pending
	if offered {
		if fromPending {
			offer, err = takePending(dirs, approval)
		} else {
			offer, err = ReadOffer(approval.Token)
		}
		if err != nil {
			return Record{}, PolicyNone, err
		}
		if err := checkOffer(offer, approval, trust, trusting); err != nil {
			return Record{}, PolicyNone, err
		}
	}

	parked := ""
	if approval.FarmUser {
		setup, err := ReadSetupRecords(dirs)
		if err != nil {
			return Record{}, PolicyNone, err
		}
		parked = parkedWayForward(setup)
	}
	boot, _ := readBoot(dirs)

	var written PolicyWrite
	var result Record
	err = records.UpdateJSON(dirs.RecordPath(), dirs.recordLockPath(), func(current Record, _ bool) (Record, error) {
		next := dropFreedParks(dirs, current)
		next.Peers = slices.Clone(current.Peers)
		index := slices.IndexFunc(next.Peers, func(peer Peer) bool { return peer.Name == approval.Peer })
		if index < 0 && !offered {
			return Record{}, fmt.Errorf("peer %s has no offer on this machine: "+
				"run `lym peer offer %s` on %s, then approve with its token as `--offer`",
				approval.Peer, approval.Machine, approval.Peer)
		}

		var peer Peer
		if index >= 0 {
			peer = next.Peers[index]
		}
		if offered {
			if approval.FarmUser && index >= 0 && peer.PublicKey != offer.PublicKey {
				next.Revoked = withRevokedPorts(next.Revoked, peer, boot)
				peer.Hubs = nil
			}
			peer.Name = offer.Machine
			peer.SSH = offer.SSH
			peer.PublicKey = offer.PublicKey
			peer.Mode = offer.Mode
		}
		hubs, err := pinHubs(next, peer, origins, parked)
		if err != nil {
			return Record{}, err
		}
		dropped := droppedHubs(peer.Hubs, hubs)
		var declined []DeclinedHub
		if offered {
			for _, hub := range offer.Hubs {
				if !slices.Contains(origins, hub.Origin) {
					declined = append(declined, DeclinedHub{Origin: hub.Origin, Packages: hub.Packages})
				}
			}
			for i := range hubs {
				inOffer := slices.IndexFunc(offer.Hubs, func(hub OfferHub) bool { return hub.Origin == hubs[i].Origin })
				inRecord := slices.IndexFunc(peer.Hubs, func(hub AcceptedHub) bool { return hub.Origin == hubs[i].Origin })
				switch {
				case inOffer >= 0:
					hubs[i].Packages = offer.Hubs[inOffer].Packages
				case inRecord >= 0:
					hubs[i].Packages = peer.Hubs[inRecord].Packages
				}
			}
		} else {
			for _, hub := range dropped {
				declined = append(declined, DeclinedHub{Origin: hub.Origin, Packages: hub.Packages})
			}
			for i := range hubs {
				inRecord := slices.IndexFunc(peer.Hubs, func(hub AcceptedHub) bool { return hub.Origin == hubs[i].Origin })
				inDeclined := slices.IndexFunc(peer.Declined, func(hub DeclinedHub) bool { return hub.Origin == hubs[i].Origin })
				switch {
				case inRecord >= 0:
					hubs[i].Packages = peer.Hubs[inRecord].Packages
				case inDeclined >= 0:
					hubs[i].Packages = peer.Declined[inDeclined].Packages
				}
			}
		}
		peer.Declined = withDeclinedHubs(peer.Declined, declined, origins)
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
		// The peer's connection may still listen on a dropped hub's port until a boot ends it.
		if approval.FarmUser && len(dropped) > 0 {
			next.Revoked = withRevokedPorts(next.Revoked, Peer{Name: peer.Name, Hubs: dropped}, boot)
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
	// Every step runs, so a failed pin leaves no mark and no pending offer behind.
	var failures []error
	if _, err := pinWhenTrustingNone(dirs, offer); err != nil {
		failures = append(failures, fmt.Errorf("peer %s is approved but its release key is not pinned: %w; "+
			"way forward: run `lym machine release trust %s %s`", approval.Peer, err, approval.Peer, offer.ReleaseKey))
	}
	if err := unmarkKey(dirs, approval.Peer); err != nil {
		failures = append(failures, err)
	}
	if offered {
		if err := removePending(dirs, offer); err != nil {
			failures = append(failures, err)
		}
	}
	return result, written, errors.Join(failures...)
}

// takePending returns the one pending offer of the peer of approval, the one its PendingDigest names.
// The offer stays in the store.
func takePending(dirs Dirs, approval Approval) (Offer, error) {
	held, err := PendingOffers(dirs, approval.Peer, time.Now())
	if err != nil {
		return Offer{}, err
	}
	switch {
	case len(held) == 0:
		return Offer{}, fmt.Errorf("peer %s has no pending offer on this machine: "+
			"run `lym peer offer %s` on %s, then approve with its token as `--offer`",
			approval.Peer, approval.Machine, approval.Peer)
	case len(held) > 1:
		return Offer{}, fmt.Errorf("peer %s: %w", approval.Peer, ErrTwoPendingOffers)
	}
	digest, err := held[0].Digest()
	if err != nil {
		return Offer{}, err
	}
	if digest != approval.PendingDigest {
		return Offer{}, fmt.Errorf("the pending offer of peer %s is not the one shown: "+
			"run `lym peer approve %s` again, which shows the newer offer's code", approval.Peer, approval.Peer)
	}
	return held[0].Offer, nil
}

// pinWhenTrustingNone pins the release key offer names on a machine that trusts none, and reports whether it pinned.
func pinWhenTrustingNone(dirs Dirs, offer Offer) (bool, error) {
	if offer.ReleaseKey == "" {
		return false, nil
	}
	_, trusting, err := lymrelease.Trusted(dirs.Release)
	if err != nil {
		return false, fmt.Errorf("read the release key this machine trusts: %w", err)
	}
	if trusting {
		return false, nil
	}
	key, err := lymrelease.ParseKey(offer.ReleaseKey)
	if err != nil {
		return false, fmt.Errorf("read the release key in the offer: %w", err)
	}
	if err := lymrelease.WritePin(dirs.Release, lymrelease.Pin{Machine: offer.Machine, PublicKey: key}); err != nil {
		return false, err
	}
	return true, nil
}

// withDeclinedHubs returns previous with each hub of declined added or put in place of its origin's entry.
// The result leaves out any hub whose origin approved holds.
func withDeclinedHubs(previous, declined []DeclinedHub, approved []string) []DeclinedHub {
	next := slices.Clone(previous)
	for _, hub := range declined {
		index := slices.IndexFunc(next, func(held DeclinedHub) bool { return held.Origin == hub.Origin })
		if index < 0 {
			next = append(next, hub)
		} else {
			next[index] = hub
		}
	}
	next = slices.DeleteFunc(next, func(held DeclinedHub) bool { return slices.Contains(approved, held.Origin) })
	if len(next) == 0 {
		return nil
	}
	return next
}

// approvedPackages returns the sorted union of the packages of every approved peer's hubs.
// It refuses a name that is no Debian package name, since the names reach a root script.
func approvedPackages(record Record) ([]string, error) {
	var names []string
	for _, peer := range record.Peers {
		for _, hub := range peer.Hubs {
			for _, name := range hub.Packages {
				if !packageNamePattern.MatchString(name) {
					return nil, fmt.Errorf("peer %s: hub %s names the package %q, which is no Debian package name; "+
						"way forward: run `lym peer approve %s` with a fresh offer", peer.Name, hub.Origin, name, peer.Name)
				}
				names = append(names, name)
			}
		}
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}

// checkOffer refuses an offer that is not for the named peer, that names a login and no host,
// or that names a package which is no Debian package name.
// On a machine that trusts a release key it also refuses an offer that names another.
func checkOffer(offer Offer, approval Approval, trust lymrelease.Trust, trusting bool) error {
	if offer.Machine != approval.Peer {
		return fmt.Errorf("the offer token comes from machine %s, not %s: "+
			"approve it under the name %s, or run a fresh `lym peer offer %s` on %s",
			offer.Machine, approval.Peer, offer.Machine, approval.Machine, approval.Peer)
	}
	if offer.SSH == "" && offer.SSHUser != "" {
		return fmt.Errorf("the offer token of %s names no host: run `lym peer offer %s --ssh ssh://<user>@<host>:<port>` "+
			"on %s, then approve with that token", approval.Peer, approval.Machine, approval.Peer)
	}
	if err := checkPackages(offer.Hubs); err != nil {
		return fmt.Errorf("the offer of machine %s is refused: %w; way forward: the operator of %s corrects "+
			"that hub's farm packages there, then approve a fresh offer", offer.Machine, err, offer.Machine)
	}
	if !trusting || offer.ReleaseKey == "" {
		return nil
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
	wayForward := "run `lym peer revoke <machine>` for a peer this machine no longer uses"
	if parked != "" {
		wayForward += "; to free parked ports, " + parked
	}
	return 0, fmt.Errorf("no free loopback port from %d to %d is left for hub %s: %s",
		netdirs.PeerPortFirst, netdirs.PeerPortLast, origin, wayForward)
}

// Revoke removes the peer from the record and rewrites the policy in the same step.
// On a farm-user machine the peer's ports stay out of other peers' reach until a boot frees them.
// It writes no root step and no authorized keys.
func Revoke(dirs Dirs, peer string, farmUser bool) (Record, PolicyWrite, error) {
	var written PolicyWrite
	var result Record
	err := records.UpdateJSON(dirs.RecordPath(), dirs.recordLockPath(), func(current Record, _ bool) (Record, error) {
		index := slices.IndexFunc(current.Peers, func(candidate Peer) bool { return candidate.Name == peer })
		if index < 0 {
			return Record{}, fmt.Errorf("peer %s is not approved on this machine: `lym peer list` names the peers", peer)
		}
		next := dropFreedParks(dirs, current)
		next.Peers = slices.Delete(slices.Clone(current.Peers), index, index+1)
		if farmUser {
			boot, _ := readBoot(dirs)
			next.Revoked = withRevokedPorts(next.Revoked, current.Peers[index], boot)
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

// SetSlots sets the slot cap of a peer this machine approved and rewrites the policy in the same step.
// The peer's hubs, ports, key and mode stay as they are, and a cap below 1 is recorded as 1.
// It returns the written record and the cap it replaced, both taken under the record's lock.
// It refuses a peer the record does not approve.
func SetSlots(dirs Dirs, peer string, slots int, farmUser bool) (Record, int, PolicyWrite, error) {
	var written PolicyWrite
	var result Record
	var replaced int
	err := records.UpdateJSON(dirs.RecordPath(), dirs.recordLockPath(), func(current Record, _ bool) (Record, error) {
		index := slices.IndexFunc(current.Peers, func(candidate Peer) bool { return candidate.Name == peer })
		if index < 0 {
			return Record{}, fmt.Errorf("peer %s is not approved on this machine: approve it with `lym peer approve %s`, "+
				"which sets its cap with `--slots`", peer, peer)
		}
		next := dropFreedParks(dirs, current)
		next.Peers = slices.Clone(current.Peers)
		replaced = next.Peers[index].Slots
		next.Peers[index].Slots = max(slots, 1)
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

// SetServing records whether this machine takes new work from its peers.
// It rewrites the policy in the same step.
// Switching on with ModeOwnUser also records the own-user mode; switching off keeps the mode as it was.
func SetServing(dirs Dirs, on bool, mode Mode, farmUser bool) (Record, PolicyWrite, error) {
	var written PolicyWrite
	var result Record
	err := records.UpdateJSON(dirs.RecordPath(), dirs.recordLockPath(), func(current Record, _ bool) (Record, error) {
		next := dropFreedParks(dirs, current)
		next.ServingOff = !on
		if on && mode == ModeOwnUser {
			next.Mode = ModeOwnUser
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
