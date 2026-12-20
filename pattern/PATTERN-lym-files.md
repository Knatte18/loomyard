# PATTERN-lym-files

Placing a file, temp dir, lock or link: tracked under `_lym`; cache under `.lym`; machine-wide and session-unreachable worktree state under the user state dir; named only by `lymdirs`; temp via `lymtemp` bar host stage dirs in `lym-host` and a tented start's stand-in login file; locks via `lock`, links via `fslink`.

## Durable and ephemeral state

Rule: Adding file: tracked under `_lym`, never-tracked under `.lym`, same subpath, bar heddle's rendered files and `.heddle` at a warp worktree's anchor, and state a confined session must not reach under the user state dir; only `lymdirs` names either, bar a `tools/` script's variable block.

Held by review alone; no test enforces it.

Every never-tracked file lives under `.lym`, at the mirrored subpath of the `_lym` content it relates to.
The Rule names the exceptions, each in a bullet below.
`_lym` holds tracked content only.

- A lock file is never-tracked state.
  The lock of a tracked file sits under its checkout's `.lym/locks/`, mirroring the file's path, never beside the file.
  See Tracked-file locks below.
- Nothing a run, the orch or a landing depends on lives only under `.lym`.
  Decisions, landings, stop reports and board state are always in git (board, records, decision record).
  Never-tracked state such as the creel journal is a delivery path or cache that a fresh machine starts without.
- `.lym` holds only caches.
  The cancel and pause intents live in the batten record, and the pull-request record and the fixer attempt counts live in the pair's tracked records.
  Everything else run-related under `.lym` is a cache:
  the merge record, the driver park marker and resume report, the driver beat, batten's per-row marks, the dobby's `beam/state.json` and `beam/listing.json`,
  the run relay's `relay/tick.json`, `relay/relay.json`, `relay/forwards` and `relay/answerers` files,
  the autonomy module's `autonomy/cache.json` and `autonomy/forwards` files,
  the intake agent's `beam/intake.json` and its reports, the triage agent's `beam/triage.json` and its attempts,
  shuttle run directories, reed state, loom scratch, gate and verify records, the parent lock, the run process registry,
  the creel journal, adopt check views, failed-push records, the hibernate request, the pause record,
  the push ledger, the Go driver's network wait record, the merge-in base file,
  the landing queue's entries, move mark and gate mark, the detach marker,
  the board's unread marks and owed render for the other hubs' boards it reads, `foreign-waits.json`,
  the hub's session history of finished agent sessions,
  the hub friction directory's copies of the friction notes runs handed on, each also in its run's records archive,
  that directory's covered-notes record and reflection retry state,
  and the dobby's friction reflection attempt directories under its worktree's `.lym/beam/`.
- An absent cache reads as empty and refuses nothing.
  A lost sent-notice memory can repeat a notice or a revive once.
- A tracked value that holds only on the machine that wrote it, such as a Claude session id or an absolute path,
  is read as such on any other machine.
- The two are siblings under `AnchorPath()`.
  In a hub the sibling is `BoltDir(hub)`; standalone it is `standalonestate.Derive`.
- Nothing lym keeps or reads in a worktree lies outside its anchor, and lym creates no file of its own there.
  The repository's `PATTERN.md` and `pattern/` are read at the anchor.
  A repository that still keeps them in its worktree root is read there until it moves them.
- No engine derives its own `.lym` path; each module exposes a scratch accessor beside its durable one.
- A module's local config override sits in the mirrored directory, as `.lym/config/<module>.local.yaml`.
  It never sits at the mirrored file path `.lym/config/<module>.yaml`, which is the editor staging copy's.
- A module's machine override sits under the board dir's `.lym/config/`, as `.lym/config/<module>.machine.yaml`.
- The split is structural, held in `fabriclayout.StructuralCommittedDirs` and `StructuralNeverCommittedDirs`.
  It is never read from `fabric.pathspec`.
- Weft content is per-branch and is never a merge participant in either direction.
- `internal/logger`'s durable trace sink arms its cwd-anchored fallback only inside a worktree lym owns.
  Such a worktree has `_lym` at the anchor.
  A plain checkout gets no sink rather than a `.lym` lym does not own.
- Heddle's rendered files and its `.heddle` temporary directory sit at a warp worktree's anchor, outside `.lym`.
  The rendered files are the paths of heddle's file targets, such as `CLAUDE.local.md` and `AGENTS.override.md`.
  They stay untracked through the warp repository's `info/exclude` lines.
  Fabric seeds those lines from its exclude-list key under the anchor.
  The files sit beside the repository's own instruction files in the sessions' working directory.
  The temporary directory sits beside them, so a rename onto them never crosses a filesystem.
- A worktree's never-tracked state that a confined session must not reach sits outside the worktree,
  under the per-user lym state directory.
  A confined session is granted its worktree, `.lym` included,
  so a file there that lym runs or trusts outside the confinement would let the session run code unconfined.
  See Machine-wide state below for where it sits.

### Single declarer

Only `internal/lymdirs` names `_lym` or `.lym` in a path.
The one exception is a `tools/` script's variable block.

## Machine-wide state

Rule: Placing state that is a fact of the machine rather than of one hub, or a worktree's state a confined session must not reach: under the per-user lym state directory, in a directory `lymdirs` names.

Held by review alone; no test enforces it.

A fact every hub on the machine shares lives once, outside every hub, so no hub reads a stale or missing copy of it.
A worktree's state that lym runs or trusts outside every confinement lives there too:
a confined session is granted its worktree's `.lym`,
and its start is refused when a write grant covers the directory that holds that state.

- The per-user lym state directory is `standalonestate.UserStateDir`.
  Its subdirectories are named only by `internal/lymdirs`, beside the worktree and hub names,
  bar those the network module keeps there, which `lymnet/netdirs` names.
  `lymdirs` takes the names both modules use from `netdirs`.
- The hub directory `lymdirs.HubsDirName` holds the machine record of hubs.
- The hub view's directory `lymdirs.HubViewDirName` holds the machine-wide server's owner-only state file with its token,
  its locks, launcher page and log.
- The machine-wide Claude account directory `lymdirs.ClaudeRegistryDirName` holds the account registry,
  each account's usage record, the session ledger, each account's sample log,
  and the cached status lines, one per launch under `lymdirs.ClaudeStatusLineDirName`.
  An account's usage, its window readings and its usage-limit block, is the machine's:
  every hub's status line and usage-limit switch write the one record, and every hub's pick reads it.
- The Claude tent directory `lymdirs.ClaudeTentConfigDirName` holds one Claude config directory per account,
  which a confined session on that account runs on and writes.
  Each holds a stand-in login and links to `~/.claude`'s shared entries, never the account's real login.
  No unconfined session runs on it, and its name matches no grant on a hub's directory pattern.
- The deploy directory `lymdirs.DeployDirName` holds the lock `lymdirs.DeployLockName`,
  which a production deploy that signs releases holds shared while it runs.
  A gate call probes it to learn whether a release is still coming.
- The host wait directory `lymdirs.HostWaitDirName` holds one wait record per remote host.
  A network failure against the host starts its wait, which every hub's git network calls to that host wait out.
- Each directory of a worktree's state a confined session must not reach holds one directory per anchor.
  Each is named by `standalonestate.Hash8` of the anchor's path.
  Its path is added to `shuttleengine`'s guarded paths, which a confined session's start refuses a write grant to,
  and the worktree's teardown in `pairteardown` and reed's `Down` delete its anchor's directory.
- The reed launch directory `lymdirs.ReedLaunchDirName` holds the launch scripts of each anchor.
  They are a worktree's state a confined session must not reach, since a pane shell sources them outside any confinement.
  A launch script is no record: it is a plain-text script replaced atomically by rename.
  It takes no lock, since one locked engine writes each anchor's directory.
- The reed identity directory `lymdirs.ReedIdentityDirName` holds the strand identity records of each anchor, one per strand.
  They place a strand for a process outside every tent, so a confined session must not forge them.
  Reed rewrites a record under its op lock and the record's own lock, and a reader reads it with no lock.
- The broker run directory `lymdirs.BrokerRunDirName` holds one directory per run the strand broker starts:
  the run's prompt and its recorded result, which a confined session must neither swap nor forge.
  It is no worktree's state, so it holds no directory per anchor, and `shuttleengine` guards it like the others.
- The git shim directory `lymdirs.GitShimDirName` holds one directory per lym binary, each with that binary's `git` script.
  A tent reads and executes the script and never writes it.
- The autorun approval directory `lymdirs.AutorunApprovalDirName` holds each anchor's approval record and its lock.
  The record names the task head whose editor and direnv autorun files the operator approved for landing,
  so a confined session must not forge it.
  No teardown deletes it: it approves only files as the operator saw them, so a later task in the same anchor gains nothing.
- The test timing directory `lymdirs.TestTimingDirName` holds the lock `lymdirs.TestTimingRedundancyLockName`,
  which one redundancy measurement of the machine holds at a time, whichever hub or checkout it runs from.
- The host-private directory `lymdirs.LymHostDirName` holds one directory per hub, named by `standalonestate.Hash8` of the hub's path,
  and in it one private directory per host git operation, such as the index copy of a stage.
  A confined session does not write it.
- The release directory `netdirs.ReleaseDirName` holds one release:
  the manifest, its signature, the plugin tar and the machine-wide install lock.
  A confined session does not write it.
- The pin directory `netdirs.ReleasePinDirName` holds the pin file, naming the trusted machine and its public key,
  and the record of refused release serials.
  A confined session does not write it, and the pin is a receiving machine's whole trust root.
- The credential directory `netdirs.CredentialDirName` holds lym's token files,
  the release private key `netdirs.ReleaseKeyFileName` and this machine's SSH key for each peer,
  each named with `netdirs.PeerKeyPrefix`, and no tent may read it.
- The peers directory `netdirs.PeersDirName` holds the machine-wide peer record and its lock.
  It also holds the store of pending offers `netdirs.PeerPendingName` and its lock.
  It also holds the lock `netdirs.PeerServiceLockName`, which the running peer service holds,
  and the log `netdirs.PeerServiceLogName` of a peer service started outside its unit.
  The running service records the peers it met in `netdirs.PeerServiceStateName`, with its lock.
  The unit files of that service and of the own-user farm server lie in the user unit directory under the config home.
  It also holds the lock that guards the relay key lines of the operator's own `authorized_keys`, named from the record's path.
  On a machine with the farm user it also holds the peer setup script `netdirs.PeerSetupScriptName`,
  which the operator runs as root.
  On a farm machine in WSL it also holds the Windows script `netdirs.WindowsSetupScriptName`,
  which the operator runs from Windows.
  The peer setup script's last step writes `netdirs.PeerSetupRecordName` into the root-owned `netdirs.FarmSetupRecordDir`,
  with the script's revision, the boot it ran in and its SSH port.
  The Windows host script records itself there as `netdirs.WindowsSetupRecordName`.
  Its subdirectory `netdirs.PeerForwardsDirName` holds one claim lock and one record per forwarded peer port,
  taken through the module's `filelock` and rewritten through its `records`.
- The own-user farm server's directory `lymdirs.OwnFarmInstallDirName` holds its lock, pid file and logs.
  It also holds the stored pairings with their tokens, and each peer's caches, which belong to that peer's subordinate id.
  Its toolchain parent is `lymdirs.OwnFarmToolchainDirName`.
  The server mounts both, in its own mount namespace, at the `/srv` paths `lymdirs` names beside them.
- The own-user farm server's status directory `lymdirs.OwnFarmStatusDirName` holds the record of its runs for peers.
  On a machine with the farm user that record lies in `lymdirs.FarmStatusDir`, outside every user's state directory,
  since the farm user writes it and the operator's user reads it.
  The server is its one writer and replaces it whole through a rename,
  since a reader of another user may make no lock file there.
- The host git policy's directory `lymdirs.TenterGitDirName` holds one config directory per hub.
  A confined session writes neither a config directory nor its parent,
  so it cannot put another approved policy in its place.
- What lives there is still a cache a fresh machine starts without, and an absent file reads as empty.
  Each record there is Go-written JSON read and rewritten through `internal/state`, so an unknown key survives a rewrite.
  The farm server's status record above is the one exception.
- Each record's lock sits beside it, since the directory belongs to no checkout and holds no tracked file.
- A cached status line is no record: it is a plain-text file, the due Unix second then the line.
  It is replaced atomically and takes no lock, since the launch's status line shell command reads it.
- A move of state from a hub's `.lym` to the machine-wide directory keeps every hub's older copy readable across the upgrade.
  The Claude usage record takes the newest per-hub reading once, and a per-hub usage-limit block counts until it passes.

## Temp root

Rule: Creating temp file or dir: under `internal/lymtemp`'s run dir, or its session dir for a process that outlives its starter; never `os.TempDir()`, bar the exceptions below. (test)

A temp file or directory that lym or its tests create lives in the process run directory of `internal/lymtemp`,
or in a session directory when its process outlives its starter.
It never lives directly in the system temp directory.

- One exception is the per-operation directories of host git runs under `lymdirs.LymHostDirName`,
  since the run directories lie under the temp root that a confined session writes.
  Creel's daemon removes its hub's leftover stage directories at its start.
- The other is the empty file that stands in for an account's login file in a start made inside a tent.
  It lies in the system temp directory, since the agent policy grants the temp root and tenter refuses a login file a grant reaches.
  It is not removed: it goes with the session's private `/tmp`.
- The root is `<system temp>/lym-<uid>` off Windows and `<system temp>\lym` on Windows.
  On Windows the system temp directory is already per user.
  The root is created 0700 and refused unless it is a real directory owned by the user; a refused root creates nothing.
- Each process has one run directory below the root, named `r` plus four random lower-case letters or digits.
  It is created 0700 with `os.Mkdir`; a taken name is retried up to a bound and then refused, naming the root.
  The directory holds a lock file its process holds until it removes the directory.
  That lock comes from `internal/lock/oslock`, the base `lock` builds on, without `lock`'s refusal of a tracked tree:
  the root never lies in a checkout, and the temp package then reaches no `lymdirs` name.
  `lymtemp.MkdirTemp` and `lymtemp.CreateTemp` create below it.
- A session directory is named `s` plus the first four bytes of the SHA-256 of an owner path, hex-encoded.
  `lymtemp.SessionDir` makes it below the root, created 0700 and refused unless it is the user's private directory.
  It refuses an owner path that does not exist, since the sweep would remove the directory at once.
  It is for a process that outlives its starter and so holds no run directory's lock,
  such as the empty directory that stands in for an account's config directory in a start made inside a tent.
  The file `<directory>.owner` beside it names the owner path, whose life bounds the directory's.
- A process takes a lym root as its own when its system temp directory is already a run or session directory under it.
  It makes its run directory beside the parent's, so nesting never pushes a tmux socket path past the `sun_path` limit.
  No code hands a child a `TMPDIR` that is not a run directory or a session directory.
- `testmain.Main` removes the run directory after a test binary's run, and `lym`'s `main` removes it on normal exit.
- `Root.Sweep` removes the run directories of dead owners.
  It removes a directory past the creation grace of 10 minutes whose lock the sweep can take, or that has none.
  It also removes a session directory, with its owner file, once the owner path the file names is gone.
  It keeps a session directory with no owner file.
  It also removes an owner file whose session directory is gone.
  It never reads inside a live run directory and never touches an unprefixed entry or a link, nor any file but a session directory's owner file.
- Creel's per-hub socket is `creel/<shortname>-<h>/creel.sock` under the root, alone in its hub's directory.
  The creel root `creel` and each hub's directory are created 0700 and refused unless they are real directories owned by the user.
  `creel` is an unprefixed entry, which `Root.Sweep` never touches, so it never removes a socket.
- Bound: a killed process skips its removal.
  Its directory waits for the next start's sweep once the OS has released the lock.
- The scan in `cmd/lym/baretemp_test.go` covers every Go file outside `internal/lymtemp`, production or test,
  and outside the network module's owner, `lymnet/internal/tempdir`, whose `tempdir.Make` the module's files use.
  It fails an `os.MkdirTemp` or `os.CreateTemp` call whose first argument is `""` or `os.TempDir()`.
  `t.TempDir()` and a dir naming any other directory stay allowed.
- The scan's allowlist is keyed `<file>:<call>` and admits one call with a reason naming the obstacle.
  An admitted site removes what it creates on normal exit, unless an exception above says what else does.
  Such an entry lets through only that site's directory left in the system temp directory after a kill.
- Bound: the scan sees the static shape only.
  A directory held in a variable that holds `""` or the system temp directory passes.

## Tracked-file locks

Rule: Tracked-file lock: path via `lock`. (test)

A lock file is machine-local, so it never sits beside a tracked file.

- The lock of a file in `_lym` or the Bolt checkout lives under that checkout's `.lym/locks/`.
  A `_lym` file's lock path comes from `lock.TrackedFileLockPath`, mirroring the file's path.
  A Bolt file's lock path comes from `lock.TrackedLockPath`, by name.
  Neither is ever `path + ".lock"` or `".swaplock"`.
- A push lock lives in the git dir, and a push round's queued pushes and their outcomes live beside it
  in the repository's common git dir, since every worktree and process of that repository shares the round.
- No `*.lock` or `*.swaplock` ignore in `.git/info/exclude` or a `.gitignore` hides a stray lock.
  A stray lock therefore shows in `git status`.
- A test refuses a lock path built beside a file under `_lym` or in a Bolt checkout.
  A Bolt checkout is a `_bolt` directory holding a `.git` entry.

## Filesystem links

Rule: Creating a filesystem link: only `internal/fslink`'s `CreateDirLink` or `CreateFileLink`; no `os.Symlink` or `os.Link` outside `internal/fslink`. (test)

Every filesystem link lym creates goes through `internal/fslink`'s `CreateDirLink` or `CreateFileLink`.
They own the platform difference between link kinds.

- `CreateDirLink` links a directory, a junction on Windows and a symlink elsewhere.
- `CreateFileLink` links a file as a symlink, and refuses on Windows, where a file symlink needs elevated privileges.
- The scan in `internal/fslink/linkcalls_enforcement_test.go` parses every production Go file of the module, `tools/` included.
  It sits in that package's small test binary rather than `cmd/lym`'s, so every task gate's guard step runs it.
  It reports each `os.Symlink` or `os.Link` call outside `internal/fslink`
  and the network module's owner, `lymnet/internal/links`, under any name the file binds `os` to.
  A dot import of `os` binds no name, so the scan reports the import line itself.
- The scan's allowlist is keyed `<file>:<call>` and admits one call with a reason.
  The reason names the obstacle to going through `internal/fslink`.
- The mirror in `lymnet/lymrelease` copies a plugin-tree symlink through the module's `links`,
  which keeps its raw target without reading whether it names a file or a directory.
  `ExtractPluginTar` creates a tar's symlink entry through `os.Root.Symlink`,
  which confines the link to its root and which the scan does not count.
- Bound: test files are not scanned.
  Tests plant links as hostile or foreign fixtures that fslink's refusals would block.
- The entry claims nothing about how a link behaves on Windows.
  `internal/fslink`'s Windows path has never been executed.
