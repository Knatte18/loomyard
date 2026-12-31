// Package netdirs names the directories, files, ports and accounts of a release, of peers and of the gate farm.
// The names lie under the base directories a caller hands in, or at fixed paths on a farm machine.
package netdirs

// CredentialDirName is the directory under the per-user lym state directory that holds lym's secrets.
// These are GitHub's token cache, the Slack token file, the release private key and this machine's SSH key for each peer.
const CredentialDirName = "lym-credentials"

// ReleaseKeyFileName is the file in the credential directory that holds the machine's ed25519 release private key.
const ReleaseKeyFileName = "release-key"

// ReleaseDirName is the release directory under the per-user lym state directory.
// It holds one release, its manifest, signature and plugin tar, and the install lock and install marker beside them.
// A signed production deploy writes it on the signing machine, and a listener's install writes it on a receiving machine.
// The farm keeps its stored release under this name in its install directory.
const ReleaseDirName = "lym-release"

// ReleaseManifestFileName is the file in the release directory that holds the release's manifest.
const ReleaseManifestFileName = "manifest.json"

// ReleaseSignatureFileName is the file in the release directory that holds the signature over the manifest.
const ReleaseSignatureFileName = "manifest.sig"

// ReleasePluginTarFileName is the file in the release directory that holds a tar of the plugin's tracked files.
const ReleasePluginTarFileName = "plugin.tar"

// ReleaseInstallLockName is the machine-wide lock file in the release directory that an install holds.
// It makes two hubs' listeners on one machine install once.
// The farm server takes a lock of this name around every change of its release records.
// That lock lies in its install directory, beside the release directory.
const ReleaseInstallLockName = "install.lock"

// ReleaseInstallMarkerName is the empty file in the release directory that stands while an install is unfinished.
// One left behind means that the install broke off, so the directory may name a release whose lym is not in place.
const ReleaseInstallMarkerName = "installing"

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
// It names each linked peer and what each says of itself.
const PeerRecordName = "peers.json"

// PeerPendingName is the store in the peers directory of the keys made for machines the peer record has not taken in.
// Its lock sits beside it.
const PeerPendingName = "pending.json"

// FarmFailedReleaseName is the record in the peers directory of the release whose farm server failed to start here.
// Its lock sits beside it.
const FarmFailedReleaseName = "farm-release-failed.json"

// FarmReleaseLiftName is the file in the peers directory whose content changes each time that record is lifted.
// The record's lock covers it too.
const FarmReleaseLiftName = "farm-release-lifted"

// FarmLoginKeyName is this machine's key for the login to its own farm user, in the credential directory.
// The public half sits beside it with a `.pub` suffix.
const FarmLoginKeyName = "farm-login"

// PeerServiceLockName is the lock file in the peers directory that the running peer service holds.
// The lock keeps a second service from running beside it.
const PeerServiceLockName = "peer-service.lock"

// PeerServiceStateName is the record in the peers directory of the peers the running peer service has met.
// Its lock sits beside it.
const PeerServiceStateName = "peer-service.json"

// PeerLocalStateName is the record in the peers directory of the machines heard on the local network.
// Its lock sits beside it.
const PeerLocalStateName = "local-network.json"

// PeerHostExchangeName is the record in the peers directory of a WSL distribution of what its Windows host last heard.
// Its lock sits beside it.
const PeerHostExchangeName = "host-exchange.json"

// PeerHostAnnouncementName is the record in the peers directory of a WSL distribution that its Windows host announces.
// Its lock sits beside it.
const PeerHostAnnouncementName = "host-announcement.json"

// PeerLinkSocketName is the unix socket in the peers directory that serves a session over SSH.
// The running peer service listens on it.
const PeerLinkSocketName = "link.sock"

// PeerMailSignalName is the file in the peers directory that is written each time a letter for a peer is posted here.
// Its content says nothing, and the running peer service watches it.
const PeerMailSignalName = "mail.signal"

// PeerFarmSignalName is the file in the peers directory that is written each time the peer service is to act:
// it then reads this machine's hubs anew and connects their farm listeners.
// Its content says nothing, and the running peer service watches it.
const PeerFarmSignalName = "farm.signal"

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
// Turning the farm on opens that window, and `lym peer start` alone writes the script.
const FarmWindowScriptName = "farm-window.sh"

// PeerTailnetFeedName is the file in the peers directory of a WSL distribution that holds its host's tailnet status.
const PeerTailnetFeedName = "tailnet-status.json"

// PeerHostShareName is the file in the peers directory of a WSL farm that holds what its host last said of its CPUs.
const PeerHostShareName = "host-cpus.json"

// FarmSetupRecordDir is the absolute directory on a farm machine that holds what each root step recorded of its last run.
// The root steps make it, owned by root, so no other user changes a record.
const FarmSetupRecordDir = "/var/lib/lymfarm-setup"

// PeerSetupRecordName is the file in the setup record directory that the peer setup script writes as its last step.
// It holds the script's revision, the SSH port it set and the release key it wrote into the farm user's login.
const PeerSetupRecordName = "peer-setup.json"

// WindowsSetupRecordName is the file in the setup record directory that the Windows host script writes as its last step.
// It holds the script's revision, the port it set and the size of the RAM root it mounted.
const WindowsSetupRecordName = "windows-setup.json"

// MemInfoFile is the file whose MemTotal line holds the machine's memory, which sizes the farm's RAM root.
const MemInfoFile = "/proc/meminfo"

// PeerKeyPrefix opens the name of this machine's key for a peer in the credential directory;
// the peer's machine name follows it, and the public half sits beside it with a `.pub` suffix.
const PeerKeyPrefix = "peer-"

// PeerDiscoveryPort is the port the peer discovery of a farm machine listens on.
// The Windows host of a WSL distribution proxies it on the host's tailnet address alone.
const PeerDiscoveryPort = 42099

// PeerLocalGroup is the multicast group joined machines announce themselves to on a local network.
// It lies in the range an organization uses within its own networks.
const PeerLocalGroup = "239.255.42.99"

// PeerLocalPort is the UDP port of the announcements to PeerLocalGroup.
// A joined machine takes questions sent to its own address on it too.
const PeerLocalPort = 42100

// PeerLocalQuestion is the protocol label of the packet that asks joined machines to announce themselves to its sender.
// A script on a Windows host spells it and stays there across builds, so it never changes.
const PeerLocalQuestion = "lym-peer-lan-ask-1"

// NeighboursFile is the file in which Linux lists the machines of its networks whose addresses it has resolved.
const NeighboursFile = "/proc/net/arp"

// FarmPolicyDir is the absolute directory on a farm-user machine that holds the policy file.
// The peer setup script makes it, owned by the operator's user and readable by the farm user, which writes nothing there.
const FarmPolicyDir = "/var/lib/lymfarm-policy"

// FarmPolicyFileName is the policy file in the policy directory.
// The farm user's server reads it.
// It names each covered peer with the hubs it may send work for, and it names the pool of run slots.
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
// It holds the installed farm server and that server's lock and pid file.
// It also holds the log of each peer's starts, the server an update replaced and the update record.
// The farm machine's setup creates it for the farm user, readable by that user alone.
const FarmInstallDir = "/var/lib/lymfarm"

// FarmUserName is the farm machine's farm user, an unprivileged account.
// The farm server and every run's commands run as it.
// The farm machine's setup creates it, and the machine alone holds a key that logs in as it.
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

// FarmLoginName is the file in the login directory that the farm user's one authorized key runs as its forced command.
// That key is the machine's own.
// The peer setup script writes it, owned by root, so no lym and no farm user can change it.
const FarmLoginName = "login"

// FarmKeysName is the file in the login directory that sshd runs as the farm user's AuthorizedKeysCommand.
// The peer setup script writes it, owned by root, and it runs the farm user's lym in its keys mode.
const FarmKeysName = "keys"
