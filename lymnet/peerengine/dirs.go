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
	// ReleaseShare is the directory a farm-user machine shares the release it holds in, for the farm user's server to follow.
	ReleaseShare string
	// Lym is the path of the operator's lym.
	// The peer setup script installs it as the farm server, and the Windows script runs it in the distribution.
	// WriteRootSteps refuses it empty.
	Lym string
	// AuthorizedKeys is the path of the operator's own authorized keys file, which holds an own-user peer's relay key line.
	// Empty writes no such line.
	AuthorizedKeys string
	// Path is the PATH of the writing process, which the relay key line's command runs with.
	// Empty leaves the PATH out of the line.
	Path string
	// SetupRecordDir is the directory the root steps record what they ran in.
	// Empty reads as no record, which frees no parked port.
	SetupRecordDir string
	// BootIDFile is the file that holds the current boot's id.
	// Empty reads as an unknown boot, which frees no parked port.
	BootIDFile string
	// DpkgStatus is the dpkg status file the base packages are checked in.
	// Empty checks no package, and so does a missing file, as on a machine with no dpkg.
	DpkgStatus string
	// MemInfo is the file, in the form of /proc/meminfo, that the machine's memory is read from to size the RAM root.
	// Empty leaves the size of the RAM root the Windows script mounted unchecked.
	MemInfo string
}

// UserDirs returns the places of the user whose per-user lym state directory is state.
func UserDirs(state string) Dirs {
	return Dirs{
		Release:        lymrelease.UserDirs(state),
		State:          state,
		PolicyFile:     filepath.Join(netdirs.FarmPolicyDir, netdirs.FarmPolicyFileName),
		ReleaseShare:   netdirs.FarmReleaseShareDir,
		SetupRecordDir: netdirs.FarmSetupRecordDir,
		BootIDFile:     netdirs.BootIDFile,
		DpkgStatus:     netdirs.FarmDpkgStatusFile,
		MemInfo:        netdirs.MemInfoFile,
	}
}

// RecordPath returns the path of the machine-wide peer record.
func (d Dirs) RecordPath() string {
	return filepath.Join(d.State, netdirs.PeersDirName, netdirs.PeerRecordName)
}

// PendingPath returns the path of the store of marked keys, which lies beside the record.
func (d Dirs) PendingPath() string {
	return filepath.Join(d.State, netdirs.PeersDirName, netdirs.PeerPendingName)
}

// SetupScriptPath returns the path of the peer setup script, which lies beside the record.
func (d Dirs) SetupScriptPath() string {
	return filepath.Join(d.State, netdirs.PeersDirName, netdirs.PeerSetupScriptName)
}

// WindowsSetupScriptPath returns the path of the Windows script, which lies beside the record.
func (d Dirs) WindowsSetupScriptPath() string {
	return filepath.Join(d.State, netdirs.PeersDirName, netdirs.WindowsSetupScriptName)
}

// FarmWindowScriptPath returns the path of the farm window's script, which lies beside the record.
func (d Dirs) FarmWindowScriptPath() string {
	return filepath.Join(d.State, netdirs.PeersDirName, netdirs.FarmWindowScriptName)
}

// TailnetFeedPath returns the path of the file that holds the tailnet status a Windows host hands this distribution.
func (d Dirs) TailnetFeedPath() string {
	return filepath.Join(d.State, netdirs.PeersDirName, netdirs.PeerTailnetFeedName)
}

// KeyPath returns the path of this machine's private key file for peer in the credential directory.
func (d Dirs) KeyPath(peer string) string {
	return filepath.Join(d.Release.Credential, peerKeyFileName(peer))
}

// HostKeyPath returns the path of the known-hosts file that holds the host key the operator confirmed for peer.
func (d Dirs) HostKeyPath(peer string) string {
	return filepath.Join(d.State, netdirs.PeersDirName, netdirs.PeerHostKeyPrefix+peer)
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

func (d Dirs) recordLockPath() string {
	return d.RecordPath() + recordLockSuffix
}

// pendingLockPath returns the path of the lock that guards the store of marked keys.
func (d Dirs) pendingLockPath() string {
	return d.PendingPath() + recordLockSuffix
}

// linkLineLockPath returns the path of the lock that guards the operator's authorized keys file's relay key lines.
func (d Dirs) linkLineLockPath() string {
	return d.RecordPath() + linkLineLockSuffix
}
