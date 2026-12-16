// doc.go carries the package-level doc comment for internal/lymdirs.

// Package lymdirs is a stdlib-free leaf that names the lym directory tokens for every package that needs them.
// It exists so no engine owns them.
// Naming them from it cannot create an import cycle through internal/logger or internal/lymcwd.
// LymDirName is the tracked directory in a worktree, and DotLymDirName is the one git never tracks.
// BoltDirName names the Bolt checkout inside a hub.
// OldLayoutBoardDirName names the board directory of an earlier hub layout, which lym only recognizes to refuse.
// The other constants name the directories modules keep under a worktree's or the hub's never-tracked directory.
// HandOverDirName sits beside the other hub-level names and holds a machine's hand-over marks.
// HubsDirName and ClaudeRegistryDirName sit under the per-user lym state directory, outside every hub.
// HubViewDirName sits there too and holds the files of the machine-wide hub view server.
// CredentialDirName sits there too and holds lym's token files and the release private key, which no tent may read.
// ClaudeRegistryDirName is the machine-wide Claude account directory:
// the account registry, the usage records, the session ledger, the sample logs and the cached status lines.
// It also holds the login renewals' records.
// Every hub of the machine shares it.
// GitHooksDirName sits there too and is the hooks directory of every git lym starts.
// ReedLaunchDirName sits there too and holds reed's launch scripts, one directory per anchor.
// ReedIdentityDirName sits there too and holds reed's strand identity records, one directory per anchor.
// BrokerRunDirName sits there too and holds the strand broker's runs, one directory per run.
// GitShimDirName sits there too and holds the git shim scripts, one directory per lym binary, which no tent writes.
// LymHostDirName sits there too and holds the private directories of host git operations, one directory per hub.
// TenterGitDirName sits there too and holds the host git policy's tenter config directories, one per hub.
// AutorunApprovalDirName sits there too and holds the operator's autorun approvals, one directory per anchor.
// FarmDirName sits there too and, with the other `Farm` constants, names the gate farm's files:
// the listener's side under the hub's directory, and the install, memory and Go directories on the farm machine.
// They also name the farm machine's dpkg status file and its farm user's account.
// FarmMachinesDirName sits under the per-user lym state directory and holds each farm machine's setup script and record.
// The memory directory holds one directory per peer, with that peer's runs and, outside own-user mode, its caches.
// OwnFarmInstallDirName and OwnFarmToolchainDirName sit under the per-user lym state directory too.
// They hold the install directory and the toolchains of a farm server in own-user mode.
// FarmStatusDir, and OwnFarmStatusDirName under the per-user lym state directory, hold the record of the runs for peers.
// PeersDirName sits under the per-user lym state directory and holds the machine-wide peer record, PeerRecordName.
// PeerSetupScriptName names the peer setup script, which sits in that directory beside the record.
// PeerSetupAppliedName names the file in the policy directory that holds the revision of the script that ran last.
// PeerKeyPrefix opens the names of this machine's keys for its peers in the credential directory.
// PeerForwardsDirName names the directory in that one that holds the claims on the ports a sender forwards.
// PeerPortFirst and PeerPortLast bound the loopback ports the record pins for the hubs peers send work from.
// FarmPolicyDir and FarmPolicyFileName name the policy file a farm-user machine's server reads.
// PusherDirName holds each push target's pusher lock and the record of the process holding it.
// PushLedgerDirName holds the ledger of owed pushes, one entry per push target.
// IgnoreCheckDirName holds the scratch repositories that ignore rules are checked in.
// HubFrictionDirName holds the friction notes runs handed on, one directory per run under HubFrictionRunsDirName.
// HubFrictionRecordName names the covered-notes record of the dobby's reflection, beside HubFrictionRunsDirName.
// HubFrictionRetryName names the retry state of that reflection.
// FrictionReflectDirName names the directory under a worktree's `.lym/beam/` that holds that reflection's attempts.
// HardenSandboxDirName names the directory under a worktree's `.lym` that holds a run's throwaway sandbox hubs.
// UsageDirName, KeptDirName, RaddleDirName, WeaverDirName and HardenDirName are the exceptions:
// they sit under a worktree's tracked LymDirName.
// UsageDirName also names the directory under the hub's never-tracked `.lym` that holds the session history.
// Each constant's doc comment says where its directory sits and what it holds.
package lymdirs
