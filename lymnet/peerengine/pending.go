// pending.go keeps the offers discovery exchanged and the marks on the keys discovery made, apart from the record.

package peerengine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"time"

	"github.com/Knatte18/lymnet/internal/filelock"
	"github.com/Knatte18/lymnet/internal/records"
)

// pendingCap is the most pending offers a machine holds.
const pendingCap = 64

// sourceCap is the most pending offers a machine holds from one source address of its own.
const sourceCap = 8

// markedCap is the most keys discovery made that a machine keeps marked.
const markedCap = 256

// pendingExpiry is how long after its last exchange a pending offer is held.
const pendingExpiry = 7 * 24 * time.Hour

// ErrTwoPendingOffers refuses an approval of a machine that two pending offers name.
var ErrTwoPendingOffers = errors.New("two pending offers name the machine; " +
	"way forward: run `lym peer offer <this machine>` on it, with `--ssh` where that machine is a WSL distribution, " +
	"and `lym peer approve <machine> --offer <token>` here")

// ErrPendingFull refuses an offer from a new source address while the store holds all the offers it can.
var ErrPendingFull = errors.New("the store of pending offers is full; " +
	"way forward: run `lym peer offer <this machine> --ssh …` on the other machine, " +
	"and `lym peer approve <machine> --offer <token>` here")

// PendingOffer is a peer's offer that waits for the operator's approval, and grants nothing until then.
type PendingOffer struct {
	// Offer is what the peer told this machine.
	Offer Offer `json:"offer"`
	// Source is the address the offer came from.
	Source string `json:"source"`
	// Exchanged is when the offer was last exchanged.
	Exchanged time.Time `json:"exchanged"`
}

// MarkedKey is a key that discovery made for a peer and that no approval or token has used.
type MarkedKey struct {
	// Name is the peer's machine name.
	Name string `json:"name"`
	// Marked is when discovery made the key.
	Marked time.Time `json:"marked"`
}

// Pending is the store of pending offers and marked keys, each list in the order its entries first arrived.
type Pending struct {
	// Offers are the pending offers.
	Offers []PendingOffer `json:"offers"`
	// Marked are the marked keys.
	Marked []MarkedKey `json:"marked,omitempty"`
}

// PendingSource is where an offer came from.
type PendingSource struct {
	// Address is the source address of the exchange.
	Address string
	// Shared reports that every offer comes from this one address, as in a WSL distribution behind its Windows host.
	Shared bool
}

// Digest returns the hex SHA-256 that names the whole offer an operator was shown.
// Another release key, hub, package or destination gives another digest, and a new exchange of the same offer does not.
func (p PendingOffer) Digest() (string, error) {
	data, err := json.Marshal(p.Offer)
	if err != nil {
		return "", fmt.Errorf("encode the pending offer of %s: %w", p.Offer.Machine, err)
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:]), nil
}

// RecordPending stores offer as pending, exchanged at now, and drops every expired offer.
// An offer of the same machine and public key is replaced.
// Off a shared source, an address at its cap loses its own oldest offer,
// and a full store returns ErrPendingFull for an address that holds none, so no address evicts another's offer.
// From a shared source a full store loses its oldest offer.
// A dropped offer leaves its peer's key, since the peer may have approved it already.
func RecordPending(dirs Dirs, offer Offer, source PendingSource, now time.Time) error {
	return records.UpdateJSON(dirs.PendingPath(), dirs.pendingLockPath(), func(pending Pending, _ bool) (Pending, error) {
		pending.Offers = unexpiredOffers(pending.Offers, now)
		entry := PendingOffer{Offer: offer, Source: source.Address, Exchanged: now}
		same := slices.IndexFunc(pending.Offers, func(held PendingOffer) bool {
			return held.Offer.Machine == offer.Machine && held.Offer.PublicKey == offer.PublicKey
		})
		if same >= 0 {
			pending.Offers[same] = entry
			return pending, nil
		}

		oldestOfSource := slices.IndexFunc(pending.Offers, func(held PendingOffer) bool { return held.Source == source.Address })
		fromSource := 0
		for _, held := range pending.Offers {
			if held.Source == source.Address {
				fromSource++
			}
		}
		if !source.Shared && fromSource >= sourceCap {
			pending.Offers = slices.Delete(pending.Offers, oldestOfSource, oldestOfSource+1)
		}
		if len(pending.Offers) >= pendingCap {
			evicted := oldestOfSource
			if source.Shared {
				evicted = 0
			}
			if evicted < 0 {
				return pending, ErrPendingFull
			}
			pending.Offers = slices.Delete(pending.Offers, evicted, evicted+1)
		}
		pending.Offers = append(pending.Offers, entry)
		return pending, nil
	})
}

// PendingOffers returns the unexpired offers that name machine, oldest first.
func PendingOffers(dirs Dirs, machine string, now time.Time) ([]PendingOffer, error) {
	pending, _, err := records.ReadJSON[Pending](dirs.PendingPath(), dirs.pendingLockPath())
	if err != nil {
		return nil, fmt.Errorf("read pending offers: %w", err)
	}
	return slices.DeleteFunc(unexpiredOffers(pending.Offers, now), func(held PendingOffer) bool {
		return held.Offer.Machine != machine
	}), nil
}

// removePending removes every pending offer of offer's machine, whatever its public key.
func removePending(dirs Dirs, offer Offer) error {
	return records.UpdateJSON(dirs.PendingPath(), dirs.pendingLockPath(), func(pending Pending, _ bool) (Pending, error) {
		pending.Offers = slices.DeleteFunc(pending.Offers, func(held PendingOffer) bool {
			return held.Offer.Machine == offer.Machine
		})
		return pending, nil
	})
}

// DiscoveryKey returns this machine's public key for peer in authorized-keys form, for an offer discovery sends.
// It makes the key when there is none and marks it, and past the cap on marks removes an old marked key.
// A key that already existed gets no mark.
func DiscoveryKey(dirs Dirs, peer string, now time.Time) (string, error) {
	if err := validateMachineName(peer); err != nil {
		return "", err
	}
	var publicKey string
	err := records.UpdateJSON(dirs.PendingPath(), dirs.pendingLockPath(), func(pending Pending, _ bool) (Pending, error) {
		_, statErr := os.Stat(dirs.KeyPath(peer))
		missing := errors.Is(statErr, fs.ErrNotExist)
		if statErr != nil && !missing {
			return pending, fmt.Errorf("look for the key for peer %s: %w", peer, statErr)
		}
		key, _, err := ensurePeerKey(dirs, peer)
		if err != nil {
			return pending, err
		}
		publicKey = key
		if !missing {
			return pending, nil
		}
		pending.Marked = append(pending.Marked, MarkedKey{Name: peer, Marked: now})
		pending.Offers = unexpiredOffers(pending.Offers, now)
		return dropMarkedPastCap(dirs, pending)
	})
	if err != nil {
		return "", err
	}
	return publicKey, nil
}

// unmarkKey removes the mark on this machine's key for peer, so the cap on marks never removes that key.
func unmarkKey(dirs Dirs, peer string) error {
	marks := func(mark MarkedKey) bool { return mark.Name == peer }
	pending, _, err := records.ReadJSON[Pending](dirs.PendingPath(), dirs.pendingLockPath())
	if err != nil {
		return fmt.Errorf("read the marked keys: %w", err)
	}
	// A machine that never ran discovery keeps no pending store.
	if !slices.ContainsFunc(pending.Marked, marks) {
		return nil
	}
	return records.UpdateJSON(dirs.PendingPath(), dirs.pendingLockPath(), func(pending Pending, _ bool) (Pending, error) {
		pending.Marked = slices.DeleteFunc(pending.Marked, marks)
		return pending, nil
	})
}

// ensureUnmarkedKey makes this machine's key for peer when it has none and clears any mark on it.
// Both happen under one hold of the pending lock, so a discovery exchange cannot mark the key between the two steps.
func ensureUnmarkedKey(dirs Dirs, peer string) error {
	return records.UpdateJSON(dirs.PendingPath(), dirs.pendingLockPath(), func(pending Pending, _ bool) (Pending, error) {
		if _, _, err := ensurePeerKey(dirs, peer); err != nil {
			return pending, err
		}
		pending.Marked = slices.DeleteFunc(pending.Marked, func(mark MarkedKey) bool { return mark.Name == peer })
		return pending, nil
	})
}

// dropMarkedPastCap removes the oldest marked keys whose peer has no pending offer, until the marks are within their cap.
func dropMarkedPastCap(dirs Dirs, pending Pending) (Pending, error) {
	for len(pending.Marked) > markedCap {
		// The cap on offers is below the cap on marks, so a mark with no pending offer exists.
		oldest := slices.IndexFunc(pending.Marked, func(mark MarkedKey) bool {
			return !slices.ContainsFunc(pending.Offers, func(held PendingOffer) bool { return held.Offer.Machine == mark.Name })
		})
		if err := removePeerKey(dirs, pending.Marked[oldest].Name); err != nil {
			return pending, err
		}
		pending.Marked = slices.Delete(pending.Marked, oldest, oldest+1)
	}
	return pending, nil
}

// removePeerKey removes this machine's private and public key files for peer and the lock a key's creator holds.
func removePeerKey(dirs Dirs, peer string) error {
	path := dirs.KeyPath(peer)
	held, err := filelock.Acquire(path + keyLockSuffix)
	if err != nil {
		return fmt.Errorf("lock key for peer %s: %w", peer, err)
	}
	defer held.Release()

	for _, file := range []string{path, path + publicKeySuffix, path + keyLockSuffix} {
		if err := os.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove key for peer %s: %w", peer, err)
		}
	}
	return nil
}

// unexpiredOffers returns the offers exchanged within the expiry before now.
func unexpiredOffers(offers []PendingOffer, now time.Time) []PendingOffer {
	return slices.DeleteFunc(offers, func(held PendingOffer) bool { return now.Sub(held.Exchanged) > pendingExpiry })
}
