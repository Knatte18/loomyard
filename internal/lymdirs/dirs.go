// dirs.go declares the names of lym's directories.
// They are the two worktree-level directories and the Bolt checkout.
// The subdirectories of a worktree's `.lym`, a hub's `.lym` and the per-user lym state directory are declared here too.
// The gate farm's directories and files on the calling machine and on the farm machine are declared here as well.
// internal/lymdirs is the sole declarer of the worktree-level and Bolt literals;
// TestEnforcement_GeometryLiterals in internal/lymcwd/enforcement_test.go enforces it.

package lymdirs

// LymDirName is the durable, fabric-synced, git-tracked lym directory within a worktree.
const LymDirName = "_lym"

// DotLymDirName is the ephemeral, machine-bound directory in a worktree that git never tracks.
// Every never-tracked file lives under it, at the subpath that mirrors the `_lym` content it relates to.
// What lives under it is a cache a fresh machine rebuilds or starts without; an absent cache reads as empty.
const DotLymDirName = ".lym"

// LogsDirName is the directory under a worktree's `.lym` that holds the trace logs, one file per process.
const LogsDirName = "logs"

// LoomDirName is the directory under a worktree's `_lym` and `.lym` that holds loom's own files.
const LoomDirName = "loom"

// ShedDirName is the directory under a worktree's `_lym` and `.lym` that holds the shed run directories.
const ShedDirName = "shed"

// BoltDirName is the name of the Bolt checkout inside a hub.
const BoltDirName = "_bolt"

// TenterConfigDirName is the directory in the hub's Bolt checkout that holds the policy every agent's tenter reads.
// The tenter lym's own programs run a worktree's code inside reads it too.
// The operator writes it from outside tenter; lym and its agents only read it.
const TenterConfigDirName = "_tenter"

// CredentialDirName is the directory under the per-user lym state directory that holds lym's secrets.
// These are GitHub's token cache, the Slack token file, the release private key and this machine's SSH key for each peer.
// No tent may read it.
const CredentialDirName = "lym-credentials"

// CredentialMigrationLockName is the lock file in the credential directory that a move of token files into it holds.
const CredentialMigrationLockName = "migration.lock"

// SlackTokenFileName is the Slack token file in the credential directory.
// It holds the bot token, the app-level token and the app id.
const SlackTokenFileName = "slack.json"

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

// OldLayoutBoardDirName is the board directory a hub of an earlier layout holds beside its pairs, with no Bolt checkout.
// No lym reads such a hub; the name serves to tell one apart and name its way forward.
const OldLayoutBoardDirName = "_board"

// PauseDirName is the directory under the hub's board-level `.lym` that holds the pause record and its lock.
const PauseDirName = "pause"

// HibernateDirName is the directory under the hub's board-level `.lym` that holds the hibernate request and its lock.
// It also holds the whole text of a notice too long for one creel line.
const HibernateDirName = "hibernate"

// CreelDirName is the directory under the hub's board-level `.lym` that holds creel's journal and the daemon lock.
const CreelDirName = "creel"

// SlackDirName is the directory under the hub's board-level `.lym` that holds the Slack setup file and channel map.
// It also holds the inbox, outbound record, relay state, relay lock and relay log.
const SlackDirName = "slack"

// FailedPushDirName is the directory under the hub's board-level `.lym` that holds the failed-push records.
// It holds one record per repository side and branch.
const FailedPushDirName = "failed-push"

// HousekeepingDirName is the directory under the hub's board-level `.lym` that holds the store compaction records.
// It holds one record per object store, naming when that store was last compacted.
const HousekeepingDirName = "housekeeping"

// RunProcDirName is the directory under the hub's board-level `.lym` that holds the owner record of a run's processes.
const RunProcDirName = "runproc"

// AdoptDirName is the directory under the hub's board-level `.lym` for the adopt.
// It holds each subject's adopt check files and fix scratch, and no record, lock or worker output.
// It also holds the log of the test suite that an adopt starts.
const AdoptDirName = "adopt"

// ClaudeAccountsDirName is the directory under the hub's board-level `.lym`.
// It holds the Claude account file and the per-hub usage records an older build wrote.
const ClaudeAccountsDirName = "claude"

// ClaudeAccountsFileName is the name of the Claude account file under that directory.
// It maps each worktree to its account and holds the pick counters.
const ClaudeAccountsFileName = "accounts.json"

// ClaudeUsageDirName is the directory that holds one usage record per Claude account.
// It sits under the machine-wide Claude account directory.
// It also sits under a hub's Claude accounts directory, for an older build's records.
const ClaudeUsageDirName = "usage"

// FrontTaskDirName is the directory under the hub's board-level `.lym` that holds the front-task record and its lock.
// It also holds the output of the actions it runs.
const FrontTaskDirName = "fronttask"

// ForeignWaitsFileName is the cache, under the hub's board-level `.lym`, of this machine's reads of other hubs' boards.
// It holds which reads failed and whether the board files still owe a render.
const ForeignWaitsFileName = "foreign-waits.json"

// DriftJudgeDirName is the directory under the hub's board-level `.lym` that holds the task checkout snapshots.
// Each task's snapshot of its checkouts is taken before the drift judge runs.
const DriftJudgeDirName = "drift-judge"

// HandOverDirName is the directory under the hub's board-level `.lym` that holds this machine's hand-over marks.
// It holds one mark per slug.
// A pair removal does not take it, since it sits under the hub's `.lym` and never in a pair.
const HandOverDirName = "hand-over"

// PusherDirName is the directory under the hub's board-level `.lym` that holds the pusher locks and their holder records.
// It holds, per push target, the lock the target's one background pusher holds while it runs,
// and the record of the process holding it.
// It also holds the file the target's pushers write their standard error to,
// and the copy of it a takeover keeps from a stalled holder.
const PusherDirName = "pusher"

// PushLedgerDirName is the directory under the hub's board-level `.lym` that holds the ledger of owed pushes.
// It holds one entry per push target, the ledger lock and the hub's last milestone.
const PushLedgerDirName = "push-ledger"

// IgnoreCheckDirName is the directory under the hub's board-level `.lym` that holds scratch repositories.
// Ignore rules are checked in them, each in its own, removed after use.
const IgnoreCheckDirName = "ignore-check"

// OrphanDirName is the directory under the hub's board-level `.lym` that holds the dobby's record of orphan pairs.
// The record keeps when each orphan was first noticed, so a dobby restart neither resets nor skips its grace.
const OrphanDirName = "orphan"

// LandingQueueDirName is the directory under the hub's board-level `.lym` that holds the landing queue.
// It holds one directory per parent branch, with one entry per queued run.
// Each such directory also holds at most one move mark and at most one gate mark.
const LandingQueueDirName = "landing-queue"

// HubFrictionDirName is the directory under the hub's board-level `.lym` that holds the friction notes runs handed on.
// It is machine-local, and a cache: every note in it is also in its run's tracked records archive.
const HubFrictionDirName = "friction"

// HubFrictionRunsDirName is the directory under the hub friction directory that holds one directory per run slug.
// Each of those holds the copies of that run's friction notes.
const HubFrictionRunsDirName = "runs"

// HubFrictionLockName is the lock file under the hub friction directory, beside its runs directory.
// Every writer of the directory holds it for its file work.
const HubFrictionLockName = "friction.lock"

// HubFrictionRecordName is the covered-notes record under the hub friction directory, beside its runs directory.
// It names the reflection in flight over the directory:
// the worktree whose dobby started it, the notes it covers, its attempt directory, report, deadline and strand.
const HubFrictionRecordName = "reflection.json"

// HubFrictionRetryName is the reflection's retry state under the hub friction directory, beside its runs directory:
// the failed attempts in a row and when the next reflection may start.
const HubFrictionRetryName = "retry.json"

// FrictionReflectDirName is the directory under a worktree's `.lym/beam/` that holds its dobby's reflection attempts.
// Each attempt directory holds the copies of the notes the reflection covers and the agent's report.
const FrictionReflectDirName = "friction-reflect"

// DetachMarkerName is the file under a worktree's `.lym` that names the task branch the worktree is detached from.
// It is a never-tracked cache, and an absent one reads as none.
const DetachMarkerName = "detach-marker"

// BeamDirName is the directory under a worktree's `.lym` that holds dobby's lock, state record and markers.
const BeamDirName = "beam"

// AutonomyDirName is the directory under a worktree's `.lym` that holds the autonomy module's files:
// its tick record, relay record and forward files.
// It holds caches a fresh machine starts without.
const AutonomyDirName = "autonomy"

// ReportMarkName is the batched report's mark in a worktree's `.lym/beam/` directory.
// It holds the ids of the events the dobby's report mails listed.
// It is a never-tracked cache, and a fresh machine without it lists the events stamped from the dobby's start.
const ReportMarkName = "report-mark.json"

// IntakeRecordName is the intake agent's record in the prime's `.lym/beam/` directory.
// It names the agent's strand and the issues it works, and stands only while the agent does.
const IntakeRecordName = "intake.json"

// TriageRecordName is the triage agent's record in the `.lym/beam/` directory of the worktree whose dobby starts it.
// It names the agent's strand and the notes it works, and stands only while the agent does.
const TriageRecordName = "triage.json"

// IntakeReportDirName is the directory in the prime's `.lym/beam/` directory that holds the intake agent's reports.
const IntakeReportDirName = "intake"

// HubEventsDirName is the directory under the Bolt checkout's `_lym` that holds the hub's event record.
const HubEventsDirName = "events"

// HubEventsFileName is the hub's event record in that directory: one JSON object per line, one line per event.
const HubEventsFileName = "hub-events.jsonl"

// HubWebLogFileName is the hub's web log, beside the event record in its directory:
// one JSON object per line, one line per web search or page fetch an agent asked for.
const HubWebLogFileName = "web-log.jsonl"

// HubDigestFileName is the operator's digest of the event record's important events, in the Bolt checkout's root.
const HubDigestFileName = "digest.md"

// CreelFlagDirName is the directory under the `creel` directory that holds one flag file per strand with unread mail.
const CreelFlagDirName = "flags"

// CreelSocketRootName is the creel root, the directory under the lym temp root that holds one directory per hub.
// Each hub's directory holds that hub's creel socket alone.
const CreelSocketRootName = "creel"

// CreelSocketName is the name of a hub's creel socket inside its directory under the creel root.
const CreelSocketName = "creel.sock"

// HubsDirName is the hub directory under the per-user lym state directory.
// It holds the machine record of hubs and its lock, and nothing else.
const HubsDirName = "hubs"

// GitHooksDirName is the directory under the per-user lym state directory that holds lym's own git hooks.
// Every git lym starts takes it as its hooks directory.
// It sits outside every worktree and holds lym's own post-checkout hook and nothing else.
const GitHooksDirName = "git-hooks"

// ReedLaunchDirName is the directory under the per-user lym state directory that holds reed's launch scripts.
// It holds one directory per anchor, named by the anchor's hash, and each holds one script per strand.
// A pane shell sources a script outside any confinement.
// A confined session can write its own worktree, so the scripts sit outside every worktree.
const ReedLaunchDirName = "reed-launch"

// ReedIdentityDirName is the directory under the per-user lym state directory that holds reed's strand identity records.
// It holds one directory per anchor, named by the anchor's hash.
// Each holds one record per strand added from that anchor, named by the strand's GUID, with its lock beside it.
// A record places its strand: its name, worktree, starter and server, and the pane it is bound to.
// A confined session can write its own worktree, so the records sit outside every worktree.
const ReedIdentityDirName = "reed-identity"

// BrokerRunDirName is the directory under the per-user lym state directory that holds the strand broker's runs.
// It holds one directory per run the broker starts for a confined caller: the run's prompt and its recorded result.
// A confined session must neither swap a prompt nor forge a result, so the runs sit outside every worktree.
const BrokerRunDirName = "broker-runs"

// GitShimDirName is the directory under the per-user lym state directory that roots the git shims.
// It holds one directory per lym binary, each with one script `git` that runs that binary's `gitshim` verb.
// A tent reads and executes the scripts and never writes them.
const GitShimDirName = "git-shim"

// LymHostDirName is the host-private directory under the per-user lym state directory for host git runs.
// It holds one directory per hub, named by the hash of the hub's path.
// Each holds one private directory per host git operation: a stage's index copy and the lock git takes beside it.
// A confined session writes nothing there.
const LymHostDirName = "lym-host"

// TenterGitDirName is the directory under the per-user lym state directory for the host git policy.
// It holds one tenter config directory per hub, named by the hash of the hub's path.
// A confined session writes neither it nor its parent,
// so no session can delete a config directory or plant a link to another approved one in its place.
const TenterGitDirName = "tenter-git"

// AutorunApprovalDirName is the directory under the per-user lym state directory that holds the autorun approvals.
// It holds one directory per anchor, named by the anchor's hash, and each holds the task's approval record and its lock.
// A record names the task head whose editor and direnv autorun files the operator approved for landing.
// A confined session must not forge an approval, so the records sit outside every worktree.
const AutorunApprovalDirName = "autorun-approval"

// AutorunApprovalFileName is the name of a task's autorun approval record in its anchor's directory.
const AutorunApprovalFileName = "approval.json"

// AutorunApprovalLockName is the name of the lock beside a task's autorun approval record.
const AutorunApprovalLockName = "approval.lock"

// ClaudeRegistryDirName is the machine-wide Claude account directory under the per-user lym state directory.
// It is a sibling of the hub directory.
// It holds the registry of Claude account numbers, the usage records, the session ledger and the sample logs.
// It also holds the cached status lines and the login renewals' records.
// It holds their locks too.
const ClaudeRegistryDirName = "claude-accounts"

// ClaudeRegistryFileName is the name of the machine-wide Claude account registry under that directory.
const ClaudeRegistryFileName = "registry.json"

// ClaudeLedgerFileName is the name of the session ledger under the machine-wide Claude account directory.
// It holds one entry per launch that ran a status line: its account, hub, kind, model and last activity.
const ClaudeLedgerFileName = "ledger.json"

// ClaudeSamplesDirName is the directory that holds one sample log per account.
// It sits under the machine-wide Claude account directory.
const ClaudeSamplesDirName = "samples"

// ClaudeStatusLineDirName is the directory that holds one cached status line per launch, named by the launch's id.
// It sits under the machine-wide Claude account directory.
const ClaudeStatusLineDirName = "statusline"

// ClaudeLoginRenewalDirName is the directory that holds the login renewals' records, two per account config directory.
// One is the lock every renewal of that directory's login holds while it runs Claude Code.
// Two renewals so never spend one refresh token.
// The other is the back-off of an account whose renewal keeps failing.
// It sits under the machine-wide Claude account directory, which no tented session writes.
const ClaudeLoginRenewalDirName = "login-renewal"

// ClaudeTentConfigDirName is a directory under the per-user lym state directory, a sibling of the hub directories.
// It holds one Claude config directory per account for the sessions lym starts inside tenter.
// Each holds a stand-in login in place of the account's real one, so the sessions on it, which write it, hold no token.
// Its name opens with no eight hex characters, so no grant on a hub's directory pattern covers it.
const ClaudeTentConfigDirName = "claude-tent"

// CreelSlackBudgetDirName is the directory under the per-user lym state directory that holds creel's Slack budgets.
// It holds one record per hub, with its lock, counting the bytes the hub's tented senders posted to Slack that UTC day.
// It sits outside every tent, so no tented sender resets its own count.
const CreelSlackBudgetDirName = "creel-slack-budget"

// HostWaitDirName is the machine-wide directory of host waits under the per-user lym state directory.
// It holds one wait record per remote host, which a network failure against the host starts.
// Every git network call of the machine to that host waits it out.
// It holds the records' locks too.
const HostWaitDirName = "host-wait"

// HubViewDirName is the directory under the per-user lym state directory of the machine-wide hub view server.
// It holds the server's state record, locks, launcher page and log.
// The record holds the server's token, so the files are its owner's alone.
const HubViewDirName = "hub-view"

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

// ParentReviewDirName is the directory under a worktree's `.lym` that holds a run's parent-review asks.
// It holds the ask record and the parent orch's report for each answered ask.
const ParentReviewDirName = "parent-review"

// ImplementerDirName is the directory under a worktree's `.lym` that holds what both implementers share.
// It holds the plan-conflict record and the last-routed conflict.
const ImplementerDirName = "implementer"

// HeddleDirName is the directory under a worktree's `.lym` that holds heddle's render lock.
const HeddleDirName = "heddle"

// ReviewSnapshotDirName is the directory under a worktree's `.lym` that holds the review target snapshots.
// It holds one copy of the overlay target files per snapshot id.
// It is a never-tracked cache, and an absent one reads as empty.
const ReviewSnapshotDirName = "review-snapshot"

// UsageDirName is the directory under a worktree's `_lym` that holds a run's usage records.
// It holds one file per agent session, plus the run's identity and its landed diff size.
// It also sits under the hub's board-level `.lym`, holding the hub's never-tracked session history.
const UsageDirName = "usage"

// KeptDirName is the directory under a worktree's `_lym` that holds the run's kept records:
// the asks copies, the landing fixer reports, the row gate fixer records, the landing record and the index row.
// It sits outside the reviews root, so no review walk reads it as a segment.
const KeptDirName = "kept"

// KeptAsksDirName is the directory under the kept directory that holds the copies of the parent asks.
const KeptAsksDirName = "asks"

// KeptLandingFixerDirName is the directory under the kept directory that holds the landing fixer and fix review reports.
const KeptLandingFixerDirName = "landing-fixer"

// KeptGateFixerDirName is the directory under the kept directory that holds the row gate fixers' records:
// one directory per row visit, holding each gate entry's fixer records, reports and replies.
const KeptGateFixerDirName = "gatefix"

// RaddleDirName is the directory under a worktree's `_lym` that holds a raddle run's files:
// the proposals, the approval, the run's state, the staged store and the part records.
// internal/lymdirs is the only place `raddle` is named under `_lym`.
const RaddleDirName = "raddle"

// WeaverDirName is the directory under a worktree's `_lym` and `.lym` that holds Weaver's run:
// the durable state, reports, journal and outcome under `_lym`, and the prompts and locks under `.lym`.
const WeaverDirName = "weaver"

// WindowPlacesDirName is the directory under the hub's board-level `.lym` for the remembered window places.
// It holds the places and their lock.
// It is a never-tracked cache, and an absent one reads as empty.
const WindowPlacesDirName = "window-places"

// LocksDirName is the directory under a checkout's `.lym` that holds the lock files for the checkout's tracked files.
const LocksDirName = "locks"

// HardenSandboxDirName is the directory under a worktree's `.lym` that holds a run's throwaway sandbox hubs.
// It is a never-tracked cache that goes with the worktree, and an absent one reads as empty.
const HardenSandboxDirName = "harden-sandbox"

// HardenDirName is the directory under a worktree's `_lym` that holds a Hardener campaign's archived rounds.
// It also holds the campaign's final bouncer ledger.
const HardenDirName = "harden"

// FarmDirName is the directory under the hub's board-level `.lym`, on the calling machine, for the hub's gate farm.
// It holds the hub's farm token, the kept farm server binaries and the listener's state record, locks, log and socket.
// It also keeps the dependencies fetched on this machine for its farm.
const FarmDirName = "farm"

// FarmTokenFileName is the file under the farm directory, on the calling machine, that holds the hub's farm token.
// The token is this machine's alone and the file has mode 0600.
const FarmTokenFileName = "token"

// FarmServerBinDirName is the directory under the farm directory that holds the lym binaries kept for the farm's server.
// It sits on the calling machine, and each binary is named by its SHA-256.
const FarmServerBinDirName = "lymfarm-bin"

// FarmListenerStateName is the file under the farm directory that holds the farm listener's state record.
// It sits on the calling machine.
const FarmListenerStateName = "listener.json"

// FarmListenerLockName is the file under the farm directory that the farm listener holds locked while it runs.
// It sits on the calling machine.
const FarmListenerLockName = "listener.lock"

// FarmListenerStartLockName is the file under the farm directory that a starter of the farm listener holds locked.
// The lock makes concurrent starters start one listener.
// It sits on the calling machine.
const FarmListenerStartLockName = "listener-start.lock"

// FarmListenerLogName is the file under the farm directory, on the calling machine, that holds the farm listener's log.
const FarmListenerLogName = "listener.log"

// FarmListenerSocketName is the unix socket under the farm directory that the farm listener serves.
// It sits on the calling machine.
const FarmListenerSocketName = "listener.sock"

// FarmStartLockName is the file under the farm directory that a start of the farm's server over SSH holds locked.
// The lock makes concurrent starts run one.
// It sits on the calling machine.
const FarmStartLockName = "start.lock"

// FarmStartStampName is the file under the farm directory, touched when a gate call starts the farm's server over SSH.
// Its modification time is the last such start.
// It sits on the calling machine.
const FarmStartStampName = "start.at"

// FarmStartLogName is the file under the farm directory that logs the starts gate calls run in the background.
// It sits on the calling machine.
const FarmStartLogName = "start.log"

// FarmJoinStampName is the file under the farm directory that a gate call touches when it starts a pairing of its hub.
// Its modification time is the last such pairing.
// It sits on the calling machine.
const FarmJoinStampName = "join.at"

// FarmJoinLockName is the file under the farm directory that a gate call holds locked.
// It holds it while it decides on and starts a pairing of its hub.
// The lock makes concurrent gate calls start one pairing.
// It sits on the calling machine.
const FarmJoinLockName = "join.lock"

// FarmJoinLogName is the file under the farm directory that logs the pairings gate calls run in the background.
// It sits on the calling machine.
const FarmJoinLogName = "join.log"

// FarmLackingName is the file under the farm directory that names the packages the hub's farm machine lacks.
// A pairing that reaches the farm machine writes it, and a gate call warns from it.
// It sits on the calling machine.
const FarmLackingName = "lacking.json"

// FarmSetupScriptName is the file under a farm machine's directory that holds that farm machine's setup script.
// The operator runs it on the farm machine, and again after a reboot or a closed keeper window.
// It sits on the calling machine.
const FarmSetupScriptName = "lymfarm-setup.cmd"

// FarmMachinesDirName is the directory under the per-user lym state directory that holds one directory per farm machine.
// Each is named by the farm machine's SSH host and port.
// It holds what every hub on the calling machine shares of that farm machine.
const FarmMachinesDirName = "farm-machines"

// FarmMachineRecordName is the file in a farm machine's directory that records that farm machine's pairing.
// It holds the farm machine's SSH destination and each paired hub's packages.
// Its lock sits beside it.
const FarmMachineRecordName = "machine.json"

// FarmThrottleRecordName is the file in a farm machine's directory that records when that farm machine's throttle ends.
// Its lock sits beside it, and a farm machine with no record is not throttled.
const FarmThrottleRecordName = "throttle.json"

// FarmThrottleSlotLockName is the file in a farm machine's directory that this machine's farm run there holds locked.
// It is held while that farm machine is throttled, so this machine runs one run there at a time.
const FarmThrottleSlotLockName = "throttle-slot.lock"

// FarmInstallDir is the absolute install directory on the farm machine, inside its Linux file system.
// It holds the installed farm server and that server's lock, pid file and handoff socket.
// It also holds the stored pairings, each hub's start log, the server an update replaced and the update record.
// The farm machine's setup creates it for the farm user, readable by that user alone.
const FarmInstallDir = "/var/lib/lymfarm"

// FarmToolchainParent is the absolute directory that holds the farm's toolchain directory of each language.
// It lies on the farm machine, inside its Linux file system, and the farm machine's setup creates it for the farm user.
const FarmToolchainParent = "/var/lib/lymfarm-toolchains"

// FarmStatusDir is the absolute directory on a farm-user machine that holds the status record of the runs for peers.
// The peer setup script makes it, owned by the farm user and readable by every user, and each run's runner masks it.
const FarmStatusDir = "/var/lib/lymfarm-status"

// OwnFarmStatusDirName is the directory of that record in own-user mode, under the per-user lym state directory.
// The server makes it at its start, closed to every other user.
const OwnFarmStatusDirName = "farm-own-user-status"

// FarmStatusRecordName is the status record in either directory.
// It names each run the farm server runs for a peer, and the server rewrites it at every change.
const FarmStatusRecordName = "peer-runs.json"

// OwnFarmInstallDirName is the directory under the per-user lym state directory of a farm server in own-user mode.
// It holds that server's lock, pid file, log and stored pairings, and each peer's caches.
// A peer's caches belong to that peer's subordinate id, so only the server removes them.
const OwnFarmInstallDirName = "farm-own-user"

// OwnFarmToolchainDirName is the toolchain parent of own-user mode under the per-user lym state directory.
const OwnFarmToolchainDirName = "farm-own-user-toolchains"

// OwnFarmStoresDirName is the directory under own-user mode's install directory that holds a directory per peer.
// Each holds the caches that peer's runs share.
const OwnFarmStoresDirName = "stores"

// OwnFarmStartLogName is the file under own-user mode's install directory that holds the output of the server's start.
const OwnFarmStartLogName = "start.log"

// OwnFarmMountParent is the directory an own-user server covers with a tmpfs in its own mount namespace.
// Its mount points and the RAM root lie there, outside the operator's home, which every runner masks.
const OwnFarmMountParent = "/srv"

// OwnFarmInstallMount is where an own-user server mounts its install directory.
const OwnFarmInstallMount = OwnFarmMountParent + "/lfi"

// OwnFarmToolchainMount is where an own-user server mounts its toolchain parent.
const OwnFarmToolchainMount = OwnFarmMountParent + "/lft"

// OwnFarmBinaryMount is where an own-user server mounts the lym it runs, which its runners run too.
const OwnFarmBinaryMount = OwnFarmMountParent + "/lfb"

// FarmDpkgStatusFile is the dpkg database of the farm distribution's installed packages, on the farm machine.
const FarmDpkgStatusFile = "/var/lib/dpkg/status"

// FarmUserName is the farm machine's farm user: the unprivileged account the hub logs in as over SSH.
// The farm server and every run's commands run as it.
// The farm machine's setup creates it, and its SSH key is never authorized for root.
const FarmUserName = "lymfarm"

// farmToolchainDirPrefix opens the name of a language's toolchain directory under FarmToolchainParent.
const farmToolchainDirPrefix = "lymfarm-"

// FarmToolchainDirName returns the name, under the toolchain parent, of the directory that holds language's toolchains.
func FarmToolchainDirName(language string) string {
	return farmToolchainDirPrefix + language
}

// FarmToolchainIncomingPattern is the os.MkdirTemp pattern of a staging directory under a farm's toolchain directory.
// A toolchain distribution a caller sends is unpacked there before it takes its version's name.
const FarmToolchainIncomingPattern = ".incoming-*"

// FarmToolchainLiveLockName is a lock file under the farm's toolchain parent.
// Every live farm server holds it shared.
// A start that takes it exclusive knows no other live server shares the parent.
const FarmToolchainLiveLockName = "lymfarm-toolchains.lock"

// FarmToolchainStoreLockName is a lock file under the farm's toolchain parent.
// A farm server holds it while it keeps a toolchain distribution there.
// So servers that share the parent keep one version at a time.
const FarmToolchainStoreLockName = "lymfarm-toolchains-store.lock"

// FarmServerLockName is the file under the farm's install directory that the running farm server holds locked.
// The lock keeps a second server from starting beside it.
// The peer setup script takes it briefly to replace the installed server while no server runs.
const FarmServerLockName = "lymfarm.lock"

// FarmServerPidName is the file under the farm's install directory that holds the pid of the farm server's lock holder.
const FarmServerPidName = "lymfarm.pid"

// FarmHandoffSocketName is the unix socket under the farm's install directory.
// A newly started farm server reaches the running one over it.
const FarmHandoffSocketName = "handoff.sock"

// FarmServerName is the file under the farm's install directory that holds the installed farm server, a lym binary.
// The server and each run's runner are its farm modes.
const FarmServerName = "lym"

// FarmPreviousServerName is the file under the farm's install directory.
// It keeps the farm server an update replaced.
// A server whose swapped start fails its start probes puts it back.
const FarmPreviousServerName = "lymfarm.previous"

// FarmPreviousReleaseDirName is the directory under the farm's install directory.
// It keeps the record of the release whose server the previous server file holds.
const FarmPreviousReleaseDirName = "lym-release.previous"

// FarmRepinMarkName is the mark in a hub's farm directory that a farm start asking for a new pin leaves.
// The hub's listener reads it.
const FarmRepinMarkName = "repin"

// FarmFetchPrefix opens the temporary name of a fetched farm server in the farm's install directory.
// A start script of an earlier build fetched to such a name, and the prefix names what it left there.
const FarmFetchPrefix = ".fetch-"

// FarmUpdatePrefix opens the temporary name of what the farm server receives or stages in its install directory.
// Those are an update's binary and a pushed plugin tar.
// A release directory staged or set aside has such a name too, as has the previous server a swap sets aside.
// A start of the server removes what is left under such a name.
const FarmUpdatePrefix = ".update-"

// FarmUpdateRecordName is the file under the farm's install directory that records the farm server's updates:
// when it last put one in place, and each build it refused for good, with its cause, within a bound.
const FarmUpdateRecordName = "update.json"

// FarmPairingsDirName is the directory under the farm's install directory that holds one stored pairing per hub.
const FarmPairingsDirName = "pairings"

// FarmStartScriptPrefix opens the name of each hub's start log under the farm's install directory;
// the hub's short name follows it.
// The farm entry writes the log in the directory of the hub machine's peer name under the install directory.
const FarmStartScriptPrefix = "start-"

// FarmStartLogSuffix closes the name of a hub's start log.
// The log holds the output of the farm server the entry starts for that hub.
const FarmStartLogSuffix = ".log"

// FarmRAMRootDir is the absolute directory on the farm machine, in memory, that holds the files of a run on the farm.
// A tmpfs of the farm user is mounted at it at every start of the distribution, as the farm machine's setup writes it,
// and its path is short so that a unix socket path below a run directory stays within limits.
const FarmRAMRootDir = "/srv/lf"

// FarmRAMRootSize is the size of the tmpfs mounted at the farm's RAM root, in the form the tmpfs mount option takes.
const FarmRAMRootSize = "16g"

// FarmRunTreeName is the directory under a run's directory in the farm's RAM root that holds the run's source tree.
const FarmRunTreeName = "tree"

// FarmRunPoolName is the directory under a run's directory in the farm's RAM root that holds the run's slot pool.
const FarmRunPoolName = "pool"

// FarmRunHomeName is the directory under a run's directory in the farm's RAM root that serves as the run's HOME.
const FarmRunHomeName = "home"

// FarmRunTmpName is the directory under a run's directory in the farm's RAM root that holds the run's temporary files.
const FarmRunTmpName = "tmp"

// FarmRunBuildName is the directory under a farm run's directory that holds a copy of the run's built tree.
// The copy is whole, as the run's build left the tree, and the farm server keeps it once the run ends.
const FarmRunBuildName = "build"

// FarmRunBuildIncomingName is the directory under a farm run's directory that a built tree is copied to first.
// The copy takes FarmRunBuildName once it is whole.
const FarmRunBuildIncomingName = "build-incoming"

// FarmPeersDirName is the directory under the farm's RAM root that holds one directory per peer.
// Each holds that peer's run directories, caches, tree stores and kept builds.
const FarmPeersDirName = "peers"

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
// The kind's settings, or its preparation of each run, point a run at that directory.
const FarmDependencyRootName = "deps"

// FarmFetchRootName is the directory under the farm directory that keeps the dependencies fetched for the farm.
// A dependency kind keeps its fetched files in a directory of its own there, named after the kind.
// A gate call fetches a dependency there and sends it to a farm that lacks it.
const FarmFetchRootName = "fetched"

// FarmRetiredFetchRootName is the directory under the farm directory that kept the farm's fetched Python wheels.
// FarmFetchRootName keeps them now.
// A gate call removes it before it fetches, so its wheels are fetched again once.
const FarmRetiredFetchRootName = "wheels"

// FarmLogName is the file under the farm's RAM root that holds the log of the farm server and its runners.
// In own-user mode it lies under the install directory, where the operator's user reads it.
const FarmLogName = "lymfarm.log"

// FarmTreeStoreDirName is the directory under a peer's directory in the farm's RAM root that holds its hubs' tree stores.
// Each hub's store of the tree objects of its runs lies under the hub's short name.
const FarmTreeStoreDirName = "trees"

// FarmBuildStoreDirName is the directory under a peer's directory in the farm's RAM root for its hubs' kept builds.
// Each hub's kept builds lie under the hub's short name, a directory per build key.
const FarmBuildStoreDirName = "builds"

// FarmTreeListName is the file in a hub's tree store that lists the trees the store holds whole, newest first.
const FarmTreeListName = "held"
