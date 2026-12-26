// pending.go keeps the marks on the keys discovery made, apart from the record, and copies and removes a peer's key.

package peerengine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"time"

	"github.com/Knatte18/lymnet/internal/filelock"
	"github.com/Knatte18/lymnet/internal/records"
)

// markedCap is the most marked keys a machine keeps of each kind, those a connection proved and those none did.
const markedCap = 256

// MarkedKey is a key that discovery made for a machine the record has not taken in.
type MarkedKey struct {
	// Name is the machine's name.
	Name string `json:"name"`
	// Marked is when discovery made the key.
	Marked time.Time `json:"marked"`
	// Proved says a connection proved the key, so the other machine may hold it as this machine's.
	Proved bool `json:"proved,omitempty"`
}

// Pending is the store of marked keys.
// Those of each kind stand in the order they were made or last proved.
type Pending struct {
	Marked []MarkedKey `json:"marked,omitempty"`
}

// DiscoveryKey returns this machine's public key for peer in authorized-keys form, for a connection discovery makes.
// It makes the key when there is none and marks it, and past the cap on marks removes the oldest marked key not proved.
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
	// A machine that never ran discovery keeps no store.
	if !slices.ContainsFunc(pending.Marked, marks) {
		return nil
	}
	return records.UpdateJSON(dirs.PendingPath(), dirs.pendingLockPath(), func(pending Pending, _ bool) (Pending, error) {
		pending.Marked = slices.DeleteFunc(pending.Marked, marks)
		return pending, nil
	})
}

// markProved notes on the mark of this machine's key for peer that a connection proved the key just now.
// Past the cap on such marks it removes the key proved longest ago.
// A key with no mark gets none.
func markProved(dirs Dirs, peer string) error {
	return records.UpdateJSON(dirs.PendingPath(), dirs.pendingLockPath(), func(pending Pending, _ bool) (Pending, error) {
		at := slices.IndexFunc(pending.Marked, func(mark MarkedKey) bool { return mark.Name == peer })
		if at < 0 {
			return pending, nil
		}
		mark := pending.Marked[at]
		mark.Proved = true
		pending.Marked = append(slices.Delete(pending.Marked, at, at+1), mark)
		return dropMarkedPastCap(dirs, pending)
	})
}

// dropMarkedPastCap removes the oldest marked keys of each kind until the marks of that kind are within their cap.
func dropMarkedPastCap(dirs Dirs, pending Pending) (Pending, error) {
	excess := map[bool]int{false: -markedCap, true: -markedCap}
	for _, mark := range pending.Marked {
		excess[mark.Proved]++
	}
	kept := make([]MarkedKey, 0, len(pending.Marked))
	for _, mark := range pending.Marked {
		if excess[mark.Proved] <= 0 {
			kept = append(kept, mark)
			continue
		}
		if err := removePeerKey(dirs, mark.Name); err != nil {
			return pending, err
		}
		excess[mark.Proved]--
	}
	pending.Marked = kept
	return pending, nil
}

// copyPeerKey gives this machine's key for from the name to as well, and with it the confirmed host key of from.
// The key replaces any key held for to,
// and the mark on that name is dropped.
// The files of from stay.
func copyPeerKey(dirs Dirs, from, to string) error {
	source, target := dirs.KeyPath(from), dirs.KeyPath(to)
	held, err := filelock.Acquire(target + keyLockSuffix)
	if err != nil {
		return fmt.Errorf("lock key for peer %s: %w", to, err)
	}
	defer held.Release()

	for _, suffix := range []string{"", publicKeySuffix} {
		if err := copySecretFile(source+suffix, target+suffix); err != nil {
			return fmt.Errorf("copy the key of peer %s to %s: %w", from, to, err)
		}
	}
	if err := copySecretFile(dirs.HostKeyPath(from), dirs.HostKeyPath(to)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("copy the host key of peer %s to %s: %w", from, to, err)
	}
	return unmarkKey(dirs, to)
}

// copySecretFile writes the content of the file at source to target, which only its owner reads.
func copySecretFile(source, target string) error {
	data, err := os.ReadFile(source)
	if err != nil {
		return err
	}
	return records.WriteFile(target, data, secretFileMode)
}

// removeRenamedPeerKey removes this machine's confirmed host key and key files for peer, a name a peer gave up.
// It keeps them when an entry of the record holds the name again.
func removeRenamedPeerKey(dirs Dirs, peer string) error {
	// The record's lock keeps a machine from taking the name while its files are removed.
	err := records.UpdateJSON(dirs.RecordPath(), dirs.recordLockPath(), func(record Record, _ bool) (Record, error) {
		if slices.ContainsFunc(record.Peers, func(held Peer) bool { return held.Name == peer }) {
			return Record{}, errRecordUnchanged
		}
		if err := os.Remove(dirs.HostKeyPath(peer)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return Record{}, fmt.Errorf("remove the host key of peer %s: %w", peer, err)
		}
		if err := removePeerKey(dirs, peer); err != nil {
			return Record{}, err
		}
		return Record{}, errRecordUnchanged
	})
	if errors.Is(err, errRecordUnchanged) {
		return nil
	}
	return err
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
