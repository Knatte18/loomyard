// farmnames.go declares the gate farm's names.
// They cover the listener's files on the calling machine.
// They also cover the directories, files, locks and mounts on the farm machine, own-user mode's included.

package netdirs

// FarmDirName is the directory under the hub's board-level `.lym`, on the calling machine, for the hub's gate farm.
// It holds the hub's farm token and the listener's state record, locks, log and sockets.
// It also keeps the dependencies fetched on this machine for its farm.
const FarmDirName = "farm"

// FarmListenerStateName is the file under the farm directory that holds the farm listener's state record.
// It sits on the calling machine.
const FarmListenerStateName = "listener.json"

// FarmListenerLockName is the file under the farm directory that the farm listener holds locked while it runs.
// It sits on the calling machine.
const FarmListenerLockName = "listener.lock"

// FarmListenerLogName is the file under the farm directory, on the calling machine, that holds the farm listener's log.
const FarmListenerLogName = "listener.log"

// FarmListenerSocketName is the unix socket under the farm directory on which the farm listener takes gate calls.
// It sits on the calling machine.
const FarmListenerSocketName = "listener.sock"

// FarmConnectionSocketName is the unix socket under the farm directory on which the farm listener takes farms.
// It sits on the calling machine.
const FarmConnectionSocketName = "farms.sock"

// FarmServerSocketName is the unix socket in the farm status directory of either mode.
// The farm server takes the farm connections of this machine's peer service on it.
const FarmServerSocketName = "farm.sock"

// FarmToolchainParent is the absolute directory that holds the farm's toolchain directory of each language.
// It lies on the farm machine, inside its Linux file system, and the farm machine's setup creates it for the farm user.
const FarmToolchainParent = "/var/lib/lymfarm-toolchains"

// FarmDpkgStatusFile is the dpkg database of the farm distribution's installed packages, on the farm machine.
const FarmDpkgStatusFile = "/var/lib/dpkg/status"

// FarmRAMRootDir is the absolute directory on the farm machine, in memory, that holds the files of the hubs on `ram`.
// Every run sees its files there.
// A tmpfs of the farm user is mounted at it at every start of the distribution, as the farm machine's setup writes it,
// and its path is short so that a unix socket path below a run directory stays within limits.
const FarmRAMRootDir = "/srv/lf"

// FarmStatusRecordName is the status record in the farm status directory of either mode.
// It names each connected peer and each run the farm server runs for a peer, and the server rewrites it at every change.
const FarmStatusRecordName = "peer-runs.json"

// FarmPreviousServerName is the file under the farm's install directory.
// It keeps the farm server an update replaced.
// A server whose swapped start fails its start probes puts it back.
const FarmPreviousServerName = "lymfarm.previous"

// FarmPreviousReleaseDirName is the directory under the farm's install directory.
// It keeps the record of the release whose server the previous server file holds.
const FarmPreviousReleaseDirName = "lym-release.previous"

// FarmUpdatePrefix opens the temporary name of what the farm server receives or stages in its install directory.
// Those are an update's binary and a pushed plugin tar.
// A release directory staged or set aside has such a name too, as has the previous server a swap sets aside.
// A start of the server removes what is left under such a name.
const FarmUpdatePrefix = ".update-"

// FarmUpdateRecordName is the file under the farm's install directory that records the farm server's updates:
// each build it refused, with its cause, within a bound.
const FarmUpdateRecordName = "update.json"

// FarmPairingsDirName is the directory under the farm's install directory in which an earlier build stored pairings.
// The farm server removes it at its start.
const FarmPairingsDirName = "pairings"

// FarmStartLogName is the file that holds the output of the farm server the farm user's login starts.
// It lies in the farm's install directory.
const FarmStartLogName = "start.log"

// farmToolchainDirPrefix opens the name of a language's toolchain directory under FarmToolchainParent.
const farmToolchainDirPrefix = "lymfarm-"

// FarmToolchainDirName returns the name, under the toolchain parent, of the directory that holds language's toolchains.
func FarmToolchainDirName(language string) string {
	return farmToolchainDirPrefix + language
}

// FarmToolchainIncomingPattern is the os.MkdirTemp pattern of a staging directory under a farm's toolchain directory.
// A toolchain distribution a caller sends is unpacked there before it takes its version's name.
// One that leaves the farm is moved there before it is removed.
const FarmToolchainIncomingPattern = ".incoming-*"

// FarmToolchainLiveLockName is a lock file under the farm's toolchain parent.
// Every live farm server holds it shared.
// A start that takes it exclusive knows no other live server shares the parent.
const FarmToolchainLiveLockName = "lymfarm-toolchains.lock"

// FarmToolchainStoreLockName is a lock file under the farm's toolchain parent.
// A farm server holds it while it keeps a toolchain distribution there, records a use of one or takes one away.
// So servers that share the parent do one of these at a time.
const FarmToolchainStoreLockName = "lymfarm-toolchains-store.lock"

// FarmRunViewName is the name, below the farm root's path, at which each run sees its own directory.
// It is the same for every run, since a build may store its tree's path, and a later run may start from that build.
// It is short so that a unix socket path below it stays within limits, and no cache directory has it.
const FarmRunViewName = "run"

// FarmRunTreeName is the directory under a run's directory, in either farm root, that holds the run's source tree.
const FarmRunTreeName = "tree"

// FarmRunPoolName is the directory under a run's directory, in either farm root, that holds the run's slot pool.
const FarmRunPoolName = "pool"

// FarmRunHomeName is the directory under a run's directory, in either farm root, that serves as the run's HOME.
const FarmRunHomeName = "home"

// FarmRunTmpName is the directory under a run's directory, in either farm root, that holds the run's temporary files.
const FarmRunTmpName = "tmp"

// FarmRunBuildName is the directory under a farm run's directory that holds a copy of the run's built tree.
// The copy is whole, as the run's build left the tree, and the farm server keeps it once the run ends.
const FarmRunBuildName = "build"

// FarmRunBuildIncomingName is the directory under a farm run's directory that a built tree is copied to first.
// The copy takes FarmRunBuildName once it is whole.
const FarmRunBuildIncomingName = "build-incoming"

// FarmDiskRootDirName is the directory under the farm server's install directory that is the farm's disk root.
// It is laid out as the RAM root is and holds the files of the hubs whose storage is disk.
// The temporary files of their runs may lie in the RAM root instead.
const FarmDiskRootDirName = "disk"

// FarmPeersDirName is the directory under each of the farm's roots that holds one directory per peer.
// Each holds that peer's run directories, tree stores, kept builds and data files, and its caches outside own-user mode.
const FarmPeersDirName = "peers"

// FarmDiskHubsDirName is the directory under a peer's directory in the disk root that names the peer's hubs there.
// It holds an empty file per hub, whose modification time is the hub's last grant on disk.
// The file has the name of the hub's directories: its short name and a digest of its origin.
const FarmDiskHubsDirName = "diskhubs"

// FarmPrebuiltDirName is the directory of a peer's caches that holds the store of prebuilt `lym` binaries and its lock.
const FarmPrebuiltDirName = "prebuilt"

// FarmPrebuiltStoreName is the store in that directory, which keeps the binaries by content hash.
// It also holds an index entry per source key that names the binary built from that source.
const FarmPrebuiltStoreName = "store"

// FarmGoCacheDirName is the directory of a peer's caches that holds the Go build cache the peer's runs share.
const FarmGoCacheDirName = "gocache"

// FarmGoModCacheDirName is the directory of a peer's caches that holds the Go module cache the peer's runs share.
const FarmGoModCacheDirName = "gomodcache"

// FarmNuGetPackagesDirName is the directory of a peer's caches for the NuGet global packages folder.
// Every .NET run of the peer shares that folder.
const FarmNuGetPackagesDirName = "nugetpackages"

// FarmDependencyRootName is the directory of a peer's caches that keeps the dependencies the peer's runs share.
// A dependency kind that keeps its files there keeps them in a directory of its own, named after the kind.
const FarmDependencyRootName = "deps"

// FarmLogName is the file under the farm's RAM root that holds the log of the farm server and its runners.
// In own-user mode it lies under the install directory, where the operator's user reads it.
const FarmLogName = "lymfarm.log"

// FarmTreeStoreDirName is the directory under a peer's directory, in either farm root, that holds its hubs' tree stores.
// Each hub's store of the tree objects of its runs lies under the hub's short name and a digest of its origin.
const FarmTreeStoreDirName = "trees"

// FarmBuildStoreDirName is the directory under a peer's directory, in either farm root, for its hubs' kept builds.
// Each hub's kept builds lie under the hub's short name and a digest of its origin, a directory per build key.
const FarmBuildStoreDirName = "builds"

// FarmDataStoreDirName is the directory under a peer's directory, in either farm root, for its hubs' data files.
// They are the files of the directories outside the worktree that a hub's runs need.
// Each hub's lie under the hub's short name and a digest of its origin, each named by the SHA-256 of its content.
const FarmDataStoreDirName = "datafiles"

// FarmTreeListName is the file in a hub's tree store that lists the trees the store holds whole, newest first.
const FarmTreeListName = "held"

// OwnFarmStatusDirName is the directory under the per-user lym state directory for own-user mode's status record.
// The server makes it at its start, closed to every other user.
const OwnFarmStatusDirName = "farm-own-user-status"

// OwnFarmInstallDirName is the directory under the per-user lym state directory of a farm server in own-user mode.
// It holds that server's lock, pid file and log, its disk root and each peer's identity.
// A peer's files belong to that peer's subordinate id, so only the server removes them.
const OwnFarmInstallDirName = "farm-own-user"

// OwnFarmToolchainDirName is the toolchain parent of own-user mode under the per-user lym state directory.
const OwnFarmToolchainDirName = "farm-own-user-toolchains"

// OwnFarmStartLogName is the file under own-user mode's install directory that holds the output of the server's start.
const OwnFarmStartLogName = "start.log"

// OwnFarmStoresDirName is the directory of own-user mode that holds a directory per peer, owned by the peer's identity.
// Under each root it holds the caches the peer's runs share.
// Under the install directory each is empty, and its owner alone records the peer's identity.
const OwnFarmStoresDirName = "stores"

// OwnFarmMountParent is the directory an own-user server covers with a tmpfs in its own mount namespace.
// Its mount points and the RAM root lie there, outside the operator's home, which every runner masks.
const OwnFarmMountParent = "/srv"

// OwnFarmInstallMount is where an own-user server mounts its install directory.
const OwnFarmInstallMount = OwnFarmMountParent + "/lfi"

// OwnFarmToolchainMount is where an own-user server mounts its toolchain parent.
const OwnFarmToolchainMount = OwnFarmMountParent + "/lft"

// OwnFarmBinaryMount is where an own-user server mounts the lym it runs, which its runners run too.
const OwnFarmBinaryMount = OwnFarmMountParent + "/lfb"
