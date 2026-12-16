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
	if err := replaceFile(dirs.PolicyFile, data, policyFileMode); err != nil {
		return PolicyNone, err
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

// replaceFile writes data to path with mode through a temporary file and a rename, so a reader never sees a partial file.
func replaceFile(path string, data []byte, mode os.FileMode) error {
	temporary, err := os.CreateTemp(filepath.Dir(path), ".tmp-")
	if err != nil {
		return fmt.Errorf("create temp file for %s: %w", path, err)
	}
	defer os.Remove(temporary.Name())

	if err := temporary.Chmod(mode); err != nil {
		temporary.Close()
		return fmt.Errorf("set mode of %s: %w", path, err)
	}
	if _, err := temporary.Write(data); err != nil {
		temporary.Close()
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("close %s: %w", path, err)
	}
	if err := os.Rename(temporary.Name(), path); err != nil {
		return fmt.Errorf("replace %s: %w", path, err)
	}
	return nil
}
