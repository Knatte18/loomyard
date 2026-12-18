// dirs.go names the directories and files the peer record, its locks and the policy file live in.

package peerengine

import (
	"path/filepath"

	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
)

// recordLockSuffix follows the record's path in the name of the lock that guards it.
const recordLockSuffix = ".lock"

// Dirs holds the places the package reads and writes.
type Dirs struct {
	// Release holds the credential directory that keeps this machine's keys, and the pin and release key it trusts.
	Release lymrelease.Dirs
	// State is the per-user lym state directory the peer record lies under.
	State string
	// PolicyFile is the path of the policy file a farm-user machine keeps apart from the record.
	PolicyFile string
	// Lym is the path of the operator's lym, which the peer setup script installs as the farm server.
	// Empty writes no peer setup script.
	Lym string
	// AuthorizedKeys is the path of the operator's own authorized keys file, which holds an own-user peer's relay key line.
	// Empty writes no such line.
	AuthorizedKeys string
	// Path is the PATH of the approving process, which the relay key line's command runs with.
	// Empty leaves the PATH out of the line.
	Path string
}

// UserDirs returns the places of the user whose per-user lym state directory is state.
func UserDirs(state string) Dirs {
	return Dirs{
		Release:    lymrelease.UserDirs(state),
		State:      state,
		PolicyFile: filepath.Join(netdirs.FarmPolicyDir, netdirs.FarmPolicyFileName),
	}
}

// RecordPath returns the path of the machine-wide peer record.
func (d Dirs) RecordPath() string {
	return filepath.Join(d.State, netdirs.PeersDirName, netdirs.PeerRecordName)
}

// SetupScriptPath returns the path of the peer setup script, which lies beside the record.
func (d Dirs) SetupScriptPath() string {
	return filepath.Join(d.State, netdirs.PeersDirName, netdirs.PeerSetupScriptName)
}

// KeyPath returns the path of this machine's private key file for peer in the credential directory.
func (d Dirs) KeyPath(peer string) string {
	return filepath.Join(d.Release.Credential, peerKeyFileName(peer))
}

// DeployDir returns the directory that keeps what this machine's deploys to peer's farm machine over SSH leave.
// Every hub on this machine that deploys there shares it.
func (d Dirs) DeployDir(peer string) string {
	return filepath.Join(d.State, netdirs.PeersDirName, netdirs.PeerDeploysDirName, peer)
}

// forwardsDir returns the directory that holds the claims on the ports a sender forwards, under the peers directory.
func (d Dirs) forwardsDir() string {
	return filepath.Join(d.State, netdirs.PeersDirName, netdirs.PeerForwardsDirName)
}

// appliedPath returns the path of the file that holds the revision of the setup script that ran last.
func (d Dirs) appliedPath() string {
	return filepath.Join(filepath.Dir(d.PolicyFile), netdirs.PeerSetupAppliedName)
}

func (d Dirs) recordLockPath() string {
	return d.RecordPath() + recordLockSuffix
}

// linkLineLockPath returns the path of the lock that guards the operator's authorized keys file's relay key lines.
func (d Dirs) linkLineLockPath() string {
	return d.RecordPath() + linkLineLockSuffix
}
