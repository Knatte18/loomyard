// Package netdirs names the directories, files, ports and accounts of a release, of peers and of the gate farm.
// The names lie under the base directories a caller hands in, or at fixed paths on a farm machine.
package netdirs

// CredentialDirName is the directory under the per-user lym state directory that holds lym's secrets.
// These are GitHub's token cache, the Slack token file, the release private key and this machine's SSH key for each peer.
// No tent may read it.
const CredentialDirName = "lym-credentials"

// ReleaseKeyFileName is the file in the credential directory that holds the machine's ed25519 release private key.
// No tent may read it.
const ReleaseKeyFileName = "release-key"

// ReleaseDirName is the release directory under the per-user lym state directory.
// It holds one release, its manifest, signature and plugin tar, and the install lock beside them.
// A signed production deploy writes it on the signing machine, and a listener's install writes it on a receiving machine.
// The farm keeps its stored release under this name in its install directory.
const ReleaseDirName = "lym-release"

// ReleaseManifestFileName is the file in the release directory that holds the release's manifest.
// A signed production deploy writes it on the signing machine, and a listener's install writes it on a receiving machine.
const ReleaseManifestFileName = "manifest.json"

// ReleaseSignatureFileName is the file in the release directory that holds the signature over the manifest.
// A signed production deploy writes it on the signing machine, and a listener's install writes it on a receiving machine.
const ReleaseSignatureFileName = "manifest.sig"

// ReleasePluginTarFileName is the file in the release directory that holds a tar of the plugin's tracked files.
// A signed production deploy writes it on the signing machine, and a listener's install writes it on a receiving machine.
const ReleasePluginTarFileName = "plugin.tar"

// ReleaseInstallLockName is the machine-wide lock file in the release directory that an install holds.
// It makes two hubs' listeners on one machine install once.
// The farm server takes a lock of this name around every change of its release records.
// That lock lies in its install directory, beside the release directory.
const ReleaseInstallLockName = "install.lock"

// ReleasePinDirName is the pin directory under the per-user lym state directory, beside the release directory.
// It holds the pin file and the refused-serial record, each with its lock beside it.
// A confined session writes nothing there.
const ReleasePinDirName = "lym-release-pin"

// ReleasePinFileName is the pin file in the pin directory.
// It names the trusted machine and its public key, and the operator's trust command writes it.
const ReleasePinFileName = "pin.json"

// ReleaseRefusedFileName is the file in the pin directory that records the release serials an install refused.
// A listener writes it, and a change of the pin clears it.
const ReleaseRefusedFileName = "refused.json"

// PeersDirName is the directory under the per-user lym state directory that holds the machine-wide peer record.
// The record's lock sits beside it.
const PeersDirName = "peers"

// PeerRecordName is the machine-wide peer record in the peers directory.
// It names each peer this machine approved, what it accepts from each and the loopback ports it pinned for them.
const PeerRecordName = "peers.json"

// PeerSetupScriptName is the peer setup script of a machine with the farm user, in the peers directory beside the record.
// The operator runs it as root, and every locked change of the record rewrites it.
const PeerSetupScriptName = "peer-setup.sh"

// PeerSetupAppliedName is the file in the policy directory that holds the revision of the last peer setup script run.
// The script writes it as its last step.
// The peer record frees a revoked peer's ports only for a revision at or below it.
const PeerSetupAppliedName = "setup-applied"

// PeerKeyPrefix opens the name of this machine's key for a peer in the credential directory;
// the peer's machine name follows it, and the public half sits beside it with a `.pub` suffix.
const PeerKeyPrefix = "peer-"

// PeerForwardsDirName is the directory in the peers directory that holds the claims on the ports a sender forwards.
// A claim is a lock file and a record of the hub that holds it, which the kernel frees with its holder.
const PeerForwardsDirName = "forwards"

// PeerPortFirst is the lowest loopback port the peer record pins for a hub a peer sends work from.
const PeerPortFirst = 42100

// PeerPortLast is the highest loopback port the peer record pins for such a hub.
const PeerPortLast = 42999

// FarmPolicyDir is the absolute directory on a farm-user machine that holds the policy file.
// The peer setup script makes it, owned by the operator's user and readable by the farm user, which writes nothing there.
const FarmPolicyDir = "/var/lib/lymfarm-policy"

// FarmPolicyFileName is the policy file in the policy directory.
// It names each approved peer, the hubs and ports it may use and its slot cap, for the farm user's server to read.
const FarmPolicyFileName = "policy.json"

// FarmStatusDir is the absolute directory on a farm-user machine that holds the status record of the runs for peers.
// The peer setup script makes it, owned by the farm user and readable by every user, and each run's runner masks it.
const FarmStatusDir = "/var/lib/lymfarm-status"

// FarmInstallDir is the absolute install directory on the farm machine, inside its Linux file system.
// It holds the installed farm server and that server's lock, pid file and handoff socket.
// It also holds the stored pairings, each hub's start log, the server an update replaced and the update record.
// The farm machine's setup creates it for the farm user, readable by that user alone.
const FarmInstallDir = "/var/lib/lymfarm"

// FarmUserName is the farm machine's farm user: the unprivileged account the hub logs in as over SSH.
// The farm server and every run's commands run as it.
// The farm machine's setup creates it, and its SSH key is never authorized for root.
const FarmUserName = "lymfarm"

// FarmServerLockName is the file under the farm's install directory that the running farm server holds locked.
// The lock keeps a second server from starting beside it.
// The peer setup script takes it briefly to replace the installed server while no server runs.
const FarmServerLockName = "lymfarm.lock"

// FarmServerPidName is the file under the farm's install directory that holds the pid of the farm server's lock holder.
const FarmServerPidName = "lymfarm.pid"

// FarmServerName is the file under the farm's install directory that holds the installed farm server, a lym binary.
// The server and each run's runner are its farm modes.
const FarmServerName = "lym"
