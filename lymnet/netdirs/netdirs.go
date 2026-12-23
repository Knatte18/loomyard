// Package netdirs names the directories, files, ports and accounts of a release, of peers and of the gate farm.
// The names lie under the base directories a caller hands in, or at fixed paths on a farm machine.
package netdirs

// CredentialDirName is the directory under the per-user lym state directory that holds lym's secrets.
// These are GitHub's token cache, the Slack token file, the release private key and this machine's SSH key for each peer.
const CredentialDirName = "lym-credentials"

// ReleaseKeyFileName is the file in the credential directory that holds the machine's ed25519 release private key.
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
// It names each linked peer, what each says of itself and the loopback ports pinned for it.
const PeerRecordName = "peers.json"

// PeerPendingName is the store in the peers directory of the keys made for machines that no connection has proved.
// Its lock sits beside it.
const PeerPendingName = "pending.json"

// PeerServiceLockName is the lock file in the peers directory that the running peer service holds.
// A second service finds it held and ends.
const PeerServiceLockName = "peer-service.lock"

// PeerServiceStateName is the record in the peers directory of the peers the running peer service has met.
// Its lock sits beside it.
const PeerServiceStateName = "peer-service.json"

// PeerLinkSocketName is the unix socket in the peers directory that serves a session over SSH.
// The running peer service listens on it.
const PeerLinkSocketName = "link.sock"

// PeerHostKeyPrefix opens the name of a peer's known-hosts file in the peers directory.
// The peer's machine name ends it.
const PeerHostKeyPrefix = "known-hosts-"

// PeerServiceLogName is the file in the peers directory that holds the output of a peer service started outside its unit.
const PeerServiceLogName = "peer-service.log"

// PeerServiceUnitName is the systemd user unit that runs the peer service.
const PeerServiceUnitName = "lym-peer-service.service"

// OwnFarmServerUnitName is the systemd user unit that runs the farm server in own-user mode.
const OwnFarmServerUnitName = "lym-farm-server.service"

// PeerSetupScriptName is the peer setup script of a machine with the farm user, in the peers directory beside the record.
// The operator runs it as root, and `lym peer start` alone writes it.
const PeerSetupScriptName = "peer-setup.sh"

// WindowsSetupScriptName is the Windows script of a farm machine in WSL, in the peers directory beside the record.
// The operator runs it from Windows, and `lym peer start` alone writes it.
// An earlier build's script had another name, so the task cleanup of that script never matches this one.
const WindowsSetupScriptName = "lym-farm-setup.cmd"

// FarmWindowScriptName is the shell script the farm window of a WSL farm machine runs, in the peers directory.
// The logon task opens that window, and `lym peer start` alone writes the script.
const FarmWindowScriptName = "farm-window.sh"

// PeerTailnetFeedName is the file in the peers directory of a WSL distribution that holds its host's tailnet status.
const PeerTailnetFeedName = "tailnet-status.json"

// FarmSetupRecordDir is the absolute directory on a farm machine that holds what each root step recorded of its last run.
// The root steps make it, owned by root, so no other user changes a record.
const FarmSetupRecordDir = "/var/lib/lymfarm-setup"

// PeerSetupRecordName is the file in the setup record directory that the peer setup script writes as its last step.
// It holds the script's revision, the boot it ran in and the SSH port it set.
const PeerSetupRecordName = "peer-setup.json"

// WindowsSetupRecordName is the file in the setup record directory that the Windows host script writes as its last step.
// It holds the script's revision, the port it set and the size of the RAM root it mounted.
const WindowsSetupRecordName = "windows-setup.json"

// BootIDFile is the file that holds the id of the machine's current boot, which differs after every boot.
const BootIDFile = "/proc/sys/kernel/random/boot_id"

// MemInfoFile is the file whose MemTotal line holds the machine's memory, which sizes the farm's RAM root.
const MemInfoFile = "/proc/meminfo"

// PeerKeyPrefix opens the name of this machine's key for a peer in the credential directory;
// the peer's machine name follows it, and the public half sits beside it with a `.pub` suffix.
const PeerKeyPrefix = "peer-"

// PeerForwardsDirName is the directory in the peers directory that holds the claims on the ports a sender forwards.
// A claim is a lock file and a record of the hub that holds it, which the kernel frees with its holder.
const PeerForwardsDirName = "forwards"

// PeerDeploysDirName is the directory in the peers directory that holds a directory per peer, under its machine name.
// That directory keeps what this machine's deploys over SSH to the peer's farm machine leave.
// Every hub on this machine that deploys there shares it.
const PeerDeploysDirName = "deploys"

// DeployKeptDirName is the release directory in a peer's deploy directory.
// It keeps the release whose farm server last served there, with that release's lym beside its files.
// A deploy whose check fails swaps back to it.
const DeployKeptDirName = "kept"

// DeployLymName is the file in the kept release directory that holds the kept release's lym.
const DeployLymName = "lym"

// DeployFailedName is the record in a peer's deploy directory of the last release that failed its check there.
// No release up to its serial is pushed to that farm machine again.
const DeployFailedName = "failed.json"

// DeployPendingName is the record in a peer's deploy directory of a release whose install or check there has not ended.
// A listener that starts while it is there takes the check up.
const DeployPendingName = "pending.json"

// DeployLockName is the lock file in a peer's deploy directory that a deploy holds from its install to its check's end.
const DeployLockName = "deploy.lock"

// PeerPortFirst is the lowest loopback port the peer record pins for a hub a peer sends work from.
const PeerPortFirst = 42100

// PeerPortLast is the highest loopback port the peer record pins for such a hub.
const PeerPortLast = 42999

// PeerDiscoveryPort is the port the peer discovery of a farm machine listens on.
// It lies below the pinned range, so the Windows logon task can proxy it on the host's tailnet address alone.
const PeerDiscoveryPort = 42099

// FarmPolicyDir is the absolute directory on a farm-user machine that holds the policy file.
// The peer setup script makes it, owned by the operator's user and readable by the farm user, which writes nothing there.
const FarmPolicyDir = "/var/lib/lymfarm-policy"

// FarmPolicyFileName is the policy file in the policy directory.
// The farm user's server reads it.
// It names each covered peer with the hubs and ports it may use, and it names the pool of run slots.
const FarmPolicyFileName = "policy.json"

// FarmReleaseShareDir is the absolute directory on a farm-user machine that holds the release the machine holds.
// It holds that release's manifest, signature and plugin tar, and its lym, for the farm user's server to follow.
// The peer setup script makes it, owned by the operator's user and readable by the farm user, which writes nothing there.
const FarmReleaseShareDir = "/var/lib/lymfarm-release"

// ReleaseShareLymName is the file in the release share directory that holds the shared release's lym.
const ReleaseShareLymName = "lym"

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

// FarmLoginDir is the absolute directory on a farm-user machine, owned by root, that holds the farm user's login.
const FarmLoginDir = "/usr/local/lib/lymfarm"

// FarmLoginName is the file in the login directory that a farm-user machine's authorized keys name.
// Every peer's key runs it as its forced command.
// The peer setup script writes it, owned by root, so no lym and no farm user can change it.
const FarmLoginName = "login"

// FarmKeysName is the file in the login directory that sshd runs as the farm user's AuthorizedKeysCommand.
// The peer setup script writes it, owned by root, and it runs the farm user's lym in its keys mode.
const FarmKeysName = "keys"
