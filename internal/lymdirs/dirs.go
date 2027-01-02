// dirs.go declares the names of lym's directories and files in a worktree, a hub and the per-user lym state directory,
// and those of the gate farm's names that lym's own code uses.
// The worktree-level and Bolt literals are declared in internal/lymdirs alone.

package lymdirs

import "github.com/Knatte18/lymnet/netdirs"

// LymDirName is the durable, fabric-synced, git-tracked lym directory within a worktree.
const LymDirName = "_lym"

// DotLymDirName is the ephemeral, machine-bound directory in a worktree that git never tracks.
// Every never-tracked file lives under it, at the subpath that mirrors the `_lym` content it relates to.
// What lives under it is a cache a fresh machine rebuilds or starts without;
// an absent cache reads as empty.
const DotLymDirName = ".lym"

// LogsDirName is the directory under a worktree's `.lym` that holds the trace logs.
const LogsDirName = "logs"

// LoomDirName is the directory under a worktree's `_lym` and `.lym` that holds loom's own files.
const LoomDirName = "loom"

// ShedDirName is the directory under a worktree's `_lym` and `.lym` that holds the shed run directories.
const ShedDirName = "shed"

// BoltDirName is the name of the Bolt checkout inside a hub.
const BoltDirName = "_bolt"

// CredentialDirName is the directory under the per-user lym state directory that holds lym's secrets.
// These are GitHub's token cache, the Slack token file, the release private key and this machine's SSH key for each peer.
const CredentialDirName = netdirs.CredentialDirName

// SlackTokenFileName is the Slack token file in the credential directory.
// It holds the bot token, the app-level token and the app id.
const SlackTokenFileName = "slack.json"

// OldLayoutBoardDirName is the board directory a hub of an earlier layout holds beside its pairs, with no Bolt checkout.
// No lym reads such a hub;
// the name serves to tell one apart and name its way forward.
const OldLayoutBoardDirName = "_board"

// PauseDirName is the directory under the hub's board-level `.lym` that holds the pause record and its locks.
const PauseDirName = "pause"

// HibernateDirName is the directory under the hub's board-level `.lym` that holds the hibernate request and its lock.
// It also holds the whole text of a notice too long for one creel line.
const HibernateDirName = "hibernate"

// TentDirName is the directory under the hub's board-level `.lym` that holds the lock and the log of a camp's start.
const TentDirName = "tent"

// TentGatesDirName is the directory under TentDirName with one folder per worktree.
// Each holds the files that lym and the programs in that worktree's tents hand each other.
// No tent can write the directory itself, so no program replaces such a folder.
const TentGatesDirName = "gates"

// TentRunsDirName is the directory under TentDirName with one folder per worktree.
// Each holds the detached gate runs that calls from that worktree's tents start.
// No tent can write it, so no program in one changes what a run was asked or what it printed.
const TentRunsDirName = "runs"

// TentSessionsDirName is the directory under TentDirName with one empty file per session launched in a tent.
// No tent can write it, so no program in one hides that its conversation began there.
const TentSessionsDirName = "sessions"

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

// ReportReadsDirName is the directory under the hub's board-level `.lym` that holds what reports read from archive tags.
// It holds one file per tagged commit, and the lock of them all stands beside it.
// It is a never-tracked cache,
// and an absent one reads as empty.
const ReportReadsDirName = "report-reads"

// RunProcDirName is the directory under the hub's board-level `.lym` that holds the owner record of a run's processes.
const RunProcDirName = "runproc"

// AdoptDirName is the directory under the hub's board-level `.lym` for the adopt.
// It holds each subject's adopt check files and fix scratch, and no record, lock or worker output.
// It also holds the log of the test suite that an adopt starts.
const AdoptDirName = "adopt"

// ClaudeAccountsDirName is the directory under the hub's board-level `.lym` that holds the Claude account file.
const ClaudeAccountsDirName = "claude"

// ClaudeAccountsFileName is the name of the Claude account file under that directory.
// It maps each worktree to its account and holds the pick counters.
const ClaudeAccountsFileName = "accounts.json"

// ClaudeUsageDirName is the directory that holds one usage record per Claude account.
// It sits under the machine-wide Claude account directory.
const ClaudeUsageDirName = "usage"

// FrontTaskDirName is the directory under the hub's board-level `.lym` that holds the front-task record and its lock.
// It also holds the output of the actions it runs.
const FrontTaskDirName = "fronttask"

// ActionRunsDirName is the directory under the hub's board-level `.lym` that holds the runs of the board's actions.
// It holds one directory per action, and in it one per run with the run's record and logs.
const ActionRunsDirName = "action"

// ForeignWaitsFileName is the cache, under the hub's board-level `.lym`, of this machine's reads of other hubs' boards.
// It holds which reads failed and whether the board files still owe a render.
const ForeignWaitsFileName = "foreign-waits.json"

// UnfinishedMoveFileName is the record, under the hub's board-level `.lym`, of a move of the hub that has not ended.
// It holds the folders the hub stood in.
const UnfinishedMoveFileName = "unfinished-move.json"

// RewriteFormatLockName is the lock file, under the hub's board-level `.lym`, that formatting a rewritten block holds.
const RewriteFormatLockName = "rewrite-format.lock"

// HubStopLockName is the lock file, under the hub's board-level `.lym`, that a stop of the whole hub holds while it runs.
const HubStopLockName = "hub-stop.lock"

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
// and the file a takeover keeps the goroutine stacks of a stalled holder in.
const PusherDirName = "pusher"

// PushLedgerDirName is the directory under the hub's board-level `.lym` that holds the ledger of owed pushes.
// It holds one entry per push target, the ledger lock and the hub's last milestone.
const PushLedgerDirName = "push-ledger"

// IgnoreCheckDirName is the directory under the hub's board-level `.lym` that holds scratch repositories.
// Ignore rules are checked in them, each in its own, removed after use.
const IgnoreCheckDirName = "ignore-check"

// OrphanDirName is the directory under the hub's board-level `.lym` that holds the dobby's record of orphan pairs.
// The record keeps when each orphan was first seen, noticed and last seen with a live process.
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
// It is a never-tracked cache,
// and an absent one reads as none.
const DetachMarkerName = "detach-marker"

// BeamDirName is the directory under a worktree's `.lym` that holds dobby's lock, state record and markers.
const BeamDirName = "beam"

// AutonomyDirName is the directory under a worktree's `.lym` that holds the autonomy module's files:
// its cache of the offers it made and its forward files.
// It holds caches a fresh machine starts without.
const AutonomyDirName = "autonomy"

// RelayDirName is the directory under a worktree's `.lym` that holds the run relay's files:
// its tick record, relay record, forward files and answerer directories.
// It holds caches a fresh machine starts without.
const RelayDirName = "relay"

// ReportMarkName is the batched report's mark in a worktree's `.lym/beam/` directory.
// It holds the ids of the events the dobby's report mails listed.
// It is a never-tracked cache,
// and a fresh machine without it lists the events stamped from the dobby's start.
const ReportMarkName = "report-mark.json"

// IntakeRecordName is the intake agent's record in the prime's `.lym/beam/` directory.
// It names the agent's strand and the issues it works, and stands only while the agent does.
const IntakeRecordName = "intake.json"

// IntakeWaitingName is the record of the issues waiting for vetting, in the prime's `.lym/beam/` directory.
// It is a never-tracked cache, and a machine without it takes every edit of such an issue as unread.
const IntakeWaitingName = "intake-waiting.json"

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

// GitHooksDirName is the hooks directory of every git lym starts, under the per-user lym state directory.
// It sits outside every worktree, so a repository's own hooks never run.
// Lym installs no hook in it.
const GitHooksDirName = "git-hooks"

// ReedLaunchDirName is the directory under the per-user lym state directory that holds reed's launch scripts.
// It holds one directory per anchor, named by the anchor's hash,
// and each holds one script per strand.
// A pane shell sources a script outside any confinement.
// A confined session can write its own worktree, so the scripts sit outside every worktree.
const ReedLaunchDirName = "reed-launch"

// ReedIdentityDirName is the directory under the per-user lym state directory that holds reed's strand identity records.
// It holds one directory per anchor, named by the anchor's hash.
// Each holds one record per strand added from that anchor, named by the strand's GUID, with its lock beside it.
// Each also holds the anchor's removal log.
// A record places its strand: its name, worktree, starter and server, and the pane it is bound to.
// A confined session can write its own worktree, so the records sit outside every worktree.
const ReedIdentityDirName = "reed-identity"

// ReedRemovalLogFileName is the name of the removal log in an anchor's directory of strand identity records.
// The log says who removed each strand of the anchor and why.
// Its leading dot keeps it apart from the records, which are named by GUID.
const ReedRemovalLogFileName = ".removals.json"

// AutorunApprovalDirName is the directory under the per-user lym state directory that holds the autorun approvals.
// It holds one directory per anchor, named by the anchor's hash,
// and each holds the task's approval record and its lock.
// A record names the task head whose autorun files the operator approved for landing.
// A confined session must not forge an approval, so the records sit outside every worktree.
const AutorunApprovalDirName = "autorun-approval"

// AutorunApprovalFileName is the name of a task's autorun approval record in its anchor's directory.
const AutorunApprovalFileName = "approval.json"

// AutorunApprovalLockName is the name of the lock beside a task's autorun approval record.
const AutorunApprovalLockName = "approval.lock"

// ClaudeRegistryDirName is the machine-wide Claude account directory under the per-user lym state directory.
// It is a sibling of the hub directory.
// It holds the registry of Claude account numbers, the usage records, the session ledger and the sample logs.
// It also holds the cached status lines.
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

// HostWaitDirName is the machine-wide directory of host waits under the per-user lym state directory.
// It holds one wait record per remote host, which a network failure against the host starts.
// Every git network call of the machine to that host waits it out.
// It holds the records' locks too.
const HostWaitDirName = "host-wait"

// HubViewDirName is the directory under the per-user lym state directory of the machine-wide hub view server.
// It holds the server's state record, locks, launcher page and log.
// The record holds the server's token, so the files are its owner's alone.
const HubViewDirName = "hub-view"

// TestTimingDirName is the directory under the per-user lym state directory of the test timing tool's machine-wide locks.
const TestTimingDirName = "testtiming"

// TestTimingRedundancyLockName is the lock in that directory.
// One redundancy measurement of the machine holds it at a time.
const TestTimingRedundancyLockName = "redundancy.lock"

// DeployDirName is the directory under the per-user lym state directory of the lock a production deploy holds.
const DeployDirName = "deploy"

// DeployLockName is the lock in that directory.
// A deploy that signs releases holds it shared from just before its install until it ends.
const DeployLockName = "running.lock"

// FarmPolicyDir is the absolute directory on a farm-user machine that holds the policy file.
// The peer setup script makes it, owned by the operator's user and readable by the farm user, which writes nothing there.
const FarmPolicyDir = netdirs.FarmPolicyDir

// FarmPolicyFileName is the policy file in the policy directory, for the farm user's server.
// It names each linked peer with the hubs it may send work for, and it names the pool of run slots.
const FarmPolicyFileName = netdirs.FarmPolicyFileName

// ParentReviewDirName is the directory under a worktree's `.lym` that holds a run's parent-review asks.
// It holds the ask record and the parent orch's report for each answered ask.
const ParentReviewDirName = "parent-review"

// ImplementerDirName is the directory under a worktree's `.lym` for plan conflicts.
// It holds the plan-conflict record and the last-routed conflict.
const ImplementerDirName = "implementer"

// RewriteDirName is the directory under a worktree's `.lym` for a rewrite.
// It holds the plan of each round, its agents' prompts, the diffs its reviewers read, the measurements of finished blocks
// and the record of large files.
const RewriteDirName = "rewrite"

// HeddleDirName is the directory under a worktree's `.lym` that holds heddle's render lock.
const HeddleDirName = "heddle"

// ReviewSnapshotDirName is the directory under a worktree's `.lym` that holds the review target snapshots.
// It holds one copy of the overlay target files per snapshot id.
// It is a never-tracked cache,
// and an absent one reads as empty.
const ReviewSnapshotDirName = "review-snapshot"

// UsageDirName is the directory under a worktree's `_lym` that holds a run's usage records.
// It holds one file per agent session, plus the run's identity and its landed diff size.
// It also sits under the hub's board-level `.lym`, holding the hub's never-tracked session history and engine versions.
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
// It is a never-tracked cache,
// and an absent one reads as empty.
const WindowPlacesDirName = "window-places"

// LocksDirName is the directory under a checkout's `.lym` that holds the lock files for the checkout's tracked files.
const LocksDirName = "locks"

// HardenSandboxDirName is the directory under a worktree's `.lym` that holds a run's throwaway sandbox hubs.
// It is a never-tracked cache that goes with the worktree,
// and an absent one reads as empty.
const HardenSandboxDirName = "harden-sandbox"

// HardenDirName is the directory under a worktree's `_lym` that holds a Hardener campaign's archived rounds.
// It also holds the campaign's final bouncer ledger.
const HardenDirName = "harden"

// FarmDirName is the directory under the hub's board-level `.lym`, on the calling machine, for the hub's gate farm.
// It holds the hub's farm token and the listener's state record, locks, log and sockets.
// It also keeps the dependencies fetched on this machine for its farm.
const FarmDirName = netdirs.FarmDirName

// FarmTokenFileName is the file under the farm directory, on the calling machine, that holds the hub's farm token.
// The token is this machine's alone and the file has mode 0600.
const FarmTokenFileName = "token"

// FarmListenerStartLockName is the file under the farm directory that a starter of the farm listener holds locked.
// The lock makes concurrent starters start one listener.
// It sits on the calling machine.
const FarmListenerStartLockName = "listener-start.lock"

// FarmMachinesDirName is the directory under the per-user lym state directory that holds one directory per farm machine.
// Each is named by the farm machine's machine name when its throttle was first set, and holds that throttle.
// A directory may hold the throttle of another linked farm machine than the one that now has its name.
// The machine that has the name then uses another directory:
// its name, a dash and the first 12 hex digits of the SHA-256 of its public key.
const FarmMachinesDirName = "farm-machines"

// EarlierFarmMachineRecordName is the file in a farm machine's directory that an earlier build wrote.
// It holds the machine's SSH destination, and is only read, to tell whose throttle a record with no public key is.
const EarlierFarmMachineRecordName = "machine.json"

// FarmThrottleRecordName is the file in a farm machine's directory that records when that farm machine's throttle ends.
// Its lock sits beside it.
const FarmThrottleRecordName = "throttle.json"

// FarmThrottleSlotLockName is the file in a farm machine's directory that this machine's farm run there holds locked.
// It is held while that farm machine is throttled, so this machine runs one run there at a time.
const FarmThrottleSlotLockName = "throttle-slot.lock"

// FarmUserName is the farm machine's farm user: the unprivileged account the farm server runs as.
// Every run's commands run as it too.
// The farm machine's setup creates it,
// and its SSH key is never authorized for root.
const FarmUserName = netdirs.FarmUserName

// FarmFetchRootName is the directory under the farm directory that keeps the dependencies fetched for the farm.
// A dependency kind keeps its fetched files in a directory of its own there, named after the kind.
const FarmFetchRootName = "fetched"

// FarmRetiredFetchRootName is the directory under the farm directory that kept the farm's fetched Python wheels.
// FarmFetchRootName keeps them now.
// A gate call removes it.
const FarmRetiredFetchRootName = "wheels"
