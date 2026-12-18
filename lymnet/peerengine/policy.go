// policy.go holds the policy file a serving process reads, and how the record's verbs keep it in step with the record.

package peerengine

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/Knatte18/lymnet/internal/records"
)

// policyFileMode lets the farm user read the policy file.
const policyFileMode = 0o644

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

// PolicyPeer is one approved peer in the policy.
type PolicyPeer struct {
	// Name is the peer's machine name.
	Name string `json:"name"`
	// Hubs are the hubs the machine accepts work from the peer for, with their pinned ports.
	Hubs []AcceptedHub `json:"hubs"`
	// Slots is the most slots the peer's runs take at once.
	Slots int `json:"slots"`
}

// Policy states which peers a serving process takes work from.
// The zero Policy approves no peer.
type Policy struct {
	// ServingOff stops the machine taking new work from every peer.
	ServingOff bool `json:"serving_off"`
	// Peers are the approved peers.
	Peers []PolicyPeer `json:"peers"`
	// KeptOff are the language rows whose gates never run on this machine; the entry "all" keeps every row off.
	KeptOff []string `json:"kept_off,omitempty"`
}

// ReadPolicy reads the policy at path.
// A missing file reads as the zero Policy, as does an unreadable or malformed one, which also returns the error.
func ReadPolicy(path string) (Policy, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Policy{}, nil
	}
	if err != nil {
		return Policy{}, fmt.Errorf("read policy: %w", err)
	}
	var policy Policy
	if err := json.Unmarshal(data, &policy); err != nil {
		return Policy{}, fmt.Errorf("decode policy %s: %w", path, err)
	}
	return policy, nil
}

// Accepts returns the entry of the named peer, and false when the policy does not approve it.
func (p Policy) Accepts(peer string) (PolicyPeer, bool) {
	index := slices.IndexFunc(p.Peers, func(candidate PolicyPeer) bool { return candidate.Name == peer })
	if index < 0 {
		return PolicyPeer{}, false
	}
	return p.Peers[index], true
}

// Pool returns the run slots a farm server serving under the policy offers: the sum of every approved peer's cap.
// A cap below 1 counts as 1, as the server admits such a peer with one slot.
func (p Policy) Pool() int {
	pool := 0
	for _, peer := range p.Peers {
		pool += max(peer.Slots, 1)
	}
	return pool
}

// Pool returns the run slots a farm server serving under the record's policy offers.
func (r Record) Pool() int {
	return policyOf(r).Pool()
}

// policyOf returns the policy the record states.
func policyOf(record Record) Policy {
	policy := Policy{ServingOff: record.ServingOff, Peers: make([]PolicyPeer, 0, len(record.Peers)), KeptOff: record.KeptOff}
	for _, peer := range record.Peers {
		policy.Peers = append(policy.Peers, PolicyPeer{Name: peer.Name, Hubs: peer.Hubs, Slots: peer.Slots})
	}
	return policy
}

// writePolicy brings the policy in step with record and reports how.
// A farm-user machine with a policy directory has its file written whatever the record's mode.
// Its farm user's server reads that file.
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

	data, err := policyText(record)
	if err != nil {
		return PolicyNone, err
	}
	if err := records.WriteFile(dirs.PolicyFile, data, policyFileMode); err != nil {
		return PolicyNone, fmt.Errorf("write policy %s: %w", dirs.PolicyFile, err)
	}
	return PolicyWritten, nil
}

// policyText returns the policy file's content for record.
func policyText(record Record) ([]byte, error) {
	data, err := json.MarshalIndent(policyOf(record), "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode policy: %w", err)
	}
	return data, nil
}
