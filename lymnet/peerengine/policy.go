// policy.go holds the policy file a serving process reads, how it is kept in step with the record,
// and the authorized-key line it states.

package peerengine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"time"

	"github.com/Knatte18/lymnet/internal/records"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
)

// policyFileMode lets the farm user read the policy file.
const policyFileMode = 0o644

// errRecordUnchanged ends a locked read of the record with nothing written to the record.
var errRecordUnchanged = errors.New("record unchanged")

// PolicyWrite reports how a change to the record reached the policy.
type PolicyWrite int

const (
	// PolicyWritten means the whole policy was written to the policy file.
	PolicyWritten PolicyWrite = iota
	// PolicyInRecord means the record is the policy, as on a machine that serves under its own user.
	PolicyInRecord
	// PolicyAwaitsSetup means a farm-user machine has no policy directory yet, so only the record took the change.
	PolicyAwaitsSetup
	// PolicyNone means the machine serves no peer, so only the record changed and no policy exists.
	PolicyNone
)

// PolicyPeer is one covered peer in the policy.
type PolicyPeer struct {
	// Name is the peer's machine name.
	Name string `json:"name"`
	// Hubs are the hubs the machine accepts work from the peer for.
	Hubs []AcceptedHub `json:"hubs"`
}

// PolicyGaming is a report that gaming mode is on, with what it changes for a serving process.
type PolicyGaming struct {
	GamingState
	// Slots are the run slots offered at most meanwhile, 0 for no change.
	Slots int `json:"slots,omitempty"`
}

// Policy states which peers a serving process takes work from.
// The zero Policy covers no peer.
type Policy struct {
	// ServingOff says the machine has no farm role, so it takes no new work from any peer.
	ServingOff bool `json:"serving_off"`
	// Peers are the peers the machine's farm role covers.
	Peers []PolicyPeer `json:"peers"`
	// FarmAll says the farm role covers every linked sender.
	FarmAll bool `json:"farm_all,omitempty"`
	// Slots is the machine's pool of run slots, which every peer's runs share.
	Slots int `json:"slots,omitempty"`
	// DiskRoot is what the machine allows its farm to keep on disk.
	DiskRoot DiskRootSettings `json:"disk_root,omitzero"`
	// Gaming is the last report that gaming mode is on, nil for none.
	Gaming *PolicyGaming `json:"gaming,omitempty"`
	// KeptOff are the language rows whose gates never run on this machine; the entry "all" keeps every row off.
	KeptOff []string `json:"kept_off,omitempty"`
	// Blocked are the names of the machines this machine keeps out.
	Blocked []string `json:"blocked,omitempty"`
	// LoginKey is the machine's own public key for its farm user's login, in authorized-keys form.
	// No run is taken under it.
	// Only the policy file of a farm-user machine holds one.
	LoginKey string `json:"login_key,omitempty"`
	// ReleaseKey is the release key the machine trusts, in standard base64, empty while it trusts none.
	// Only the policy file of a farm-user machine holds one.
	ReleaseKey string `json:"release_key,omitempty"`
}

// ReadPolicy reads the policy at path.
// A missing file reads as the zero Policy, which is also what comes with an error.
func ReadPolicy(path string) (Policy, error) {
	policy, _, err := readDocument[Policy](path, "policy")
	return policy, err
}

// ReadRecordPolicy returns the policy that the peer record at path states.
// A missing file reads as the zero Policy, which is also what comes with an error.
func ReadRecordPolicy(path string) (Policy, error) {
	record, found, err := readDocument[Record](path, "peer record")
	if !found {
		return Policy{}, err
	}
	return policyOf(record), nil
}

// readDocument reads the JSON file at path, which an error calls what, and reports whether it was read.
// A missing file is no error and yields the zero value, which is also what comes with an error.
func readDocument[T any](path, what string) (T, bool, error) {
	var zero T
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return zero, false, nil
	}
	if err != nil {
		return zero, false, fmt.Errorf("read %s: %w", what, err)
	}
	var document T
	if err := json.Unmarshal(data, &document); err != nil {
		return zero, false, fmt.Errorf("decode %s %s: %w", what, path, err)
	}
	return document, true, nil
}

// Accepts returns the entry of the named peer, and false when the policy does not cover it.
func (p Policy) Accepts(peer string) (PolicyPeer, bool) {
	index := slices.IndexFunc(p.Peers, func(candidate PolicyPeer) bool { return candidate.Name == peer })
	if index < 0 {
		return PolicyPeer{}, false
	}
	return p.Peers[index], true
}

// GamingProgram returns the file name of the program that has gaming mode on at now, and "" while it is off.
func (p Policy) GamingProgram(now time.Time) string {
	if p.Gaming == nil || !now.Before(p.Gaming.Until) {
		return ""
	}
	return p.Gaming.Program
}

// Pool returns the run slots a farm server serving under the policy offers at now, 0 while it covers no peer.
// With a peer it is Slots, and a count below 1 counts as 1.
// Gaming mode lowers it to its own count and never raises it.
func (p Policy) Pool(now time.Time) int {
	if len(p.Peers) == 0 {
		return 0
	}
	pool := max(p.Slots, 1)
	if p.GamingProgram(now) != "" && p.Gaming.Slots > 0 {
		pool = min(pool, p.Gaming.Slots)
	}
	return pool
}

// Pool returns the run slots a farm server serving under the record's policy offers at now.
func (r Record) Pool(now time.Time) int {
	return policyOf(r).Pool(now)
}

// policyOf returns the policy the record states.
func policyOf(record Record) Policy {
	policy := Policy{
		ServingOff: !record.Farms(), FarmAll: record.Joined && record.FarmAll, Peers: make([]PolicyPeer, 0, len(record.Peers)),
		Slots: record.Slots, KeptOff: record.KeptOff, DiskRoot: record.DiskRoot,
	}
	if record.GamingOn != nil {
		policy.Gaming = &PolicyGaming{GamingState: *record.GamingOn, Slots: record.Gaming.Slots}
	}
	for _, blocked := range record.Blocked {
		policy.Blocked = append(policy.Blocked, blocked.Name)
	}
	for _, peer := range record.Peers {
		if record.FarmsFor(peer.Name) {
			policy.Peers = append(policy.Peers, PolicyPeer{Name: peer.Name, Hubs: peer.Hubs})
		}
	}
	return policy
}

// KeyLines returns the farm user's authorized-key lines for policy.
// They are one line, of the machine's own login key, and none while the policy holds no such key.
// The line holds the key to the farm user's login as its forced command.
// It admits the key from a loopback address alone and lets it forward nothing.
func KeyLines(policy Policy) (string, error) {
	if policy.LoginKey == "" {
		return "", nil
	}
	key, err := authorizedKey(policy.LoginKey)
	if err != nil {
		return "", fmt.Errorf("the policy's login key: %w; "+
			"way forward: run `lym peer start` on this machine, which writes the policy anew", err)
	}
	return fmt.Sprintf(`restrict,from="%s",command="%s" %s %s`, farmLoginSources, loginPath(), key, farmLoginKeyComment) + "\n", nil
}

// HasFarmUser reports whether this machine has the farm user's account.
func HasFarmUser() bool {
	_, err := user.Lookup(netdirs.FarmUserName)
	return err == nil
}

// SyncPolicy brings the policy in step with the record and reports how the policy stands.
// It writes the policy file only when the file's content differs from the record's.
// A change the record took before the policy directory existed so reaches the policy once the directory does.
func SyncPolicy(dirs Dirs, farmUser bool) (PolicyWrite, error) {
	var written PolicyWrite
	// The record's lock keeps a newer policy, written by a concurrent change, from being overwritten with an older one.
	err := records.UpdateJSON(dirs.RecordPath(), dirs.recordLockPath(), func(record Record, _ bool) (Record, error) {
		if farmUser {
			want, err := policyText(dirs, record)
			if err != nil {
				return Record{}, err
			}
			held, err := os.ReadFile(dirs.PolicyFile)
			switch {
			case err == nil && bytes.Equal(held, want):
				written = PolicyWritten
				return Record{}, errRecordUnchanged
			case err != nil && !errors.Is(err, fs.ErrNotExist):
				return Record{}, fmt.Errorf("read policy: %w", err)
			}
		}
		var err error
		if written, err = writePolicy(dirs, record, farmUser); err != nil {
			return Record{}, err
		}
		return Record{}, errRecordUnchanged
	})
	if !errors.Is(err, errRecordUnchanged) {
		return PolicyNone, err
	}
	return written, nil
}

// writePolicy brings the policy in step with record and reports how.
// A farm-user machine with a policy directory has its file written whatever the record's mode,
// since the farm user serves under that file.
// A machine that serves under its own user and has no such directory needs no file, since the record is its policy.
func writePolicy(dirs Dirs, record Record, farmUser bool) (PolicyWrite, error) {
	if !farmUser {
		if record.Mode == ModeOwnUser {
			return PolicyInRecord, nil
		}
		return PolicyNone, nil
	}

	directory := filepath.Dir(dirs.PolicyFile)
	if _, err := os.Stat(directory); errors.Is(err, fs.ErrNotExist) {
		if record.Mode == ModeOwnUser {
			return PolicyInRecord, nil
		}
		return PolicyAwaitsSetup, nil
	} else if err != nil {
		return PolicyNone, fmt.Errorf("check policy directory: %w", err)
	}

	data, err := policyText(dirs, record)
	if err != nil {
		return PolicyNone, err
	}
	if err := records.WriteFile(dirs.PolicyFile, data, policyFileMode); err != nil {
		return PolicyNone, fmt.Errorf("write policy %s: %w", dirs.PolicyFile, err)
	}
	return PolicyWritten, nil
}

// policyText returns the policy file's content for record.
// It holds the login key of dirs, which is made when there is none, and the release key the machine trusts.
func policyText(dirs Dirs, record Record) ([]byte, error) {
	policy := policyOf(record)
	var err error
	if policy.LoginKey, err = ensureKey(dirs, netdirs.FarmLoginKeyName); err != nil {
		return nil, fmt.Errorf("the key for this machine's farm user: %w", err)
	}
	trust, trusting, err := lymrelease.Trusted(dirs.Release)
	if err != nil {
		return nil, fmt.Errorf("read the release key this machine trusts: %w", err)
	}
	if trusting {
		policy.ReleaseKey = lymrelease.EncodeKey(trust.Key)
	}
	data, err := json.MarshalIndent(policy, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode policy: %w", err)
	}
	return data, nil
}
