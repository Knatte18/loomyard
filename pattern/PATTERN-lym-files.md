# PATTERN-lym-files

## Durable and ephemeral state

A file lym adds is tracked under `_lym`, or never tracked under `.lym`, at the subpath mirroring the `_lym` content
it relates to.
`_lym` holds tracked content only.
The exceptions are heddle's rendered files and `.heddle` at a warp worktree's anchor,
and state a confined session must not reach, which goes under the user state dir.
Only `internal/lymdirs` names `_lym` or `.lym` in a path, bar a `tools/` script's variable block
(`TestEnforcement_GeometryLiterals` in `internal/lymcwd` holds this for production path construction; review the rest).
Review holds everything else in this section.

- Nothing a run, the orch or a landing depends on lives only under `.lym`.
  Decisions, landings, stop reports and board state are always in git (board, records, decision record).
  Never-tracked state such as the creel journal is a delivery path or cache that a fresh machine starts without.
- `.lym` holds only caches.
  The cancel and pause intents live in the batten record,
  and the pull-request record and the fixer attempt counts live in the pair's tracked records.
  Everything else run-related under `.lym` is a cache.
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
- A module's local config override is `.lym/config/<module>.local.yaml`, never `.lym/config/<module>.yaml`,
  which is the editor staging copy's.
  Its machine override is `.lym/config/<module>.machine.yaml` under the board dir.
- The split is structural, held in `fabriclayout.StructuralCommittedDirs` and `StructuralNeverCommittedDirs`.
  It is never read from `fabric.pathspec`.
- Weft content is per-branch and is never a merge participant in either direction.
- `internal/logger`'s durable trace sink arms its cwd-anchored fallback only inside a worktree lym owns,
  one with `_lym` at the anchor.
  A plain checkout gets no sink rather than a `.lym` lym does not own.
- Heddle's rendered files, the paths of its file targets such as `CLAUDE.local.md` and `AGENTS.override.md`,
  sit beside the repository's own instruction files at the anchor.
  They stay untracked through the warp repository's `info/exclude`.
  `.heddle` sits beside them, so a rename onto them never crosses a filesystem.
- A confined session is granted its worktree, `.lym` included.
  A file there that lym runs or trusts outside the confinement would let the session run code unconfined.

### Tracked-file locks

A lock file is never-tracked state, and never sits beside a tracked file.

- The lock of a file in `_lym` or the Bolt checkout lives under that checkout's `.lym/locks/`.
  A `_lym` file's lock path comes from `lock.TrackedFileLockPath`, mirroring the file's path.
  A Bolt file's lock path comes from `lock.TrackedLockPath`, by name.
  Neither is ever `path + ".lock"` or `".swaplock"`.
- A push lock lives in the git dir,
  and a push round's queued pushes and their outcomes live beside it in the repository's common git dir,
  since every worktree and process of that repository shares the round.
- lym writes no ignore of a lock file's name, to `.git/info/exclude` or a `.gitignore`,
  so a stray lock shows in `git status`.
  Bound: an older hub's exclude file may still hide the names in `earlierLayoutLockFiles` (`internal/fabriccore`),
  which no current code writes beside a tracked file.
- `internal/lock` refuses a lock path beside a file under `_lym` or in a Bolt checkout,
  a `_bolt` directory holding a `.git` entry (`TestAcquire_LockInTrackedTree`).

## Machine-wide state

State that is a fact of the machine rather than of one hub, such as a Claude account's usage,
lives once, outside every hub, so no hub reads a stale or missing copy.
It goes under the per-user lym state directory, `standalonestate.UserStateDir`,
as does worktree state a confined session must not reach.
Review holds this section.

- Each subdirectory is named only by `internal/lymdirs`, bar those the network module keeps there,
  which `lymnet/netdirs` names; `lymdirs` takes the shared names from `netdirs`.
  Each constant's doc comment says what its directory holds.
- A worktree's state that a confined session must not reach, or must not forge, gets one directory per anchor,
  named by `standalonestate.Hash8` of the anchor's path.
  The worktree's teardown in `pairteardown` and reed's `Down` delete the anchor's directory,
  except the autorun approvals:
  an approval covers only files as the operator saw them, so a later task in the same anchor gains nothing.
  A move of the hub deletes the launch scripts of each anchor's old path,
  and takes its autorun approval and strand identity records to the directories of the new path.
- A confined session writes neither the release directory nor the pin directory;
  the pin is a receiving machine's whole trust root.
- What lives there is a cache a fresh machine starts without, and an absent file reads as empty.
- Each record is Go-written JSON, read and rewritten through `internal/state`,
  or `lymnet/internal/records` for the network module's, so an unknown key survives a rewrite.
  Its lock sits beside it, since the directory belongs to no checkout and holds no tracked file.
- Exceptions to the record rules:
  - A cached status line and a reed launch script are plain text replaced atomically by rename, with no lock:
    a shell reads each, and one locked engine writes each anchor's launch scripts.
  - A reed identity record is read with no lock.
  - The peer service's mail and farm signals are no records and have no lock:
    their content says nothing, and each write is the message.
  - The lift mark of a failed farm release is no JSON record: it holds one random token, which is only compared.
    It is replaced whole through a rename under the failed release record's lock,
    and a farm server's start reads it with no lock.
  - The farm server's status record is no such JSON record and has no lock:
    the server is its one writer and replaces it whole through a rename,
    since a reader of another user may make no lock file there.
    On a machine with the farm user it lies in `netdirs.FarmStatusDir`, outside every user's state directory,
    since the farm user writes it and the operator's user reads it.
- A move of state from a hub's `.lym` to the machine-wide directory keeps every hub's older copy readable
  across the upgrade.

## Temp root

A temp file or directory that lym or its tests create lives in the process run directory of `internal/lymtemp`,
never directly in the system temp directory, bar the files of a gate's tent below.
`internal/lymtemp`'s package doc has the root, the directory names and what the sweep removes.

- No code hands a child a `TMPDIR` that is not a run directory or a session directory.
- A gate call on Linux hands its tiers and builds that run outside a tent the session directory of its hub,
  which `lymtemp.SessionDir` makes.
  A call that runs alone clears what ended processes left there (`internal/gatecli`'s doc, "Temporary files").
- The files that lym and a program in a gate's tent hand each other lie in the directory of `tentrun.Tent`,
  made with its `MkdirTemp`: a tent has a `/tmp` of its own, and both sides must reach them.
  A tent writes that directory and never the folder that holds it.
- `testmain.Main` removes the run directory after a test binary's run, and `lym`'s `main` removes it on normal exit.
  A killed process skips this; its directory waits for a later sweep.
- Creel's socket directories sit under `lymdirs.CreelSocketRootName` in the temp root, outside every run directory,
  made with `lymtemp.MkdirPrivate`; the sweep never touches them.

`TestBareTemp_NoCreationInTheBareSystemTempDirectory` in `cmd/lym` fails an `os.MkdirTemp` or `os.CreateTemp` call
whose first argument is `""` or `os.TempDir()`, in any Go file, test files included,
outside `internal/lymtemp` and `lymnet/internal/tempdir`, whose `tempdir.Make` the network module's files use.
`t.TempDir()` and any other directory stay allowed.

- Its allowlist is keyed `<file>:<call>` and admits one call with a reason naming the obstacle.
  An admitted site removes what it creates on normal exit, unless its reason says what else does;
  the entry lets through only that site's directory left behind after a kill.
- Bound: the scan sees the static shape only.
  A variable holding `""` or the system temp directory passes.

## Filesystem links

Only `internal/fslink`'s `CreateDirLink` or `CreateFileLink` creates a filesystem link;
no `os.Symlink` or `os.Link` outside `internal/fslink`.
`CreateDirLink` makes a junction on Windows and a symlink elsewhere; `CreateFileLink` refuses on Windows.

`TestFslinkOnly_NoRawLinkCalls` in `internal/fslink` scans every production Go file, `tools/` included,
and exempts the network module's link owner, `lymnet/internal/links`.
A dot import of `os` is reported too.

- Its allowlist is keyed `<file>:<call>` and admits one call with a reason naming the obstacle to using `fslink`.
- The mirror in `lymnet/lymrelease` copies a plugin-tree symlink through `links`,
  keeping its raw target without reading whether it names a file or a directory.
  `ExtractPluginTar` creates a tar's symlink entry through `os.Root.Symlink`,
  which confines the link to its root and which the scan does not count.
- Bound: test files are not scanned, since tests plant hostile or foreign links that `fslink` would refuse.
- Nothing here claims how a link behaves on Windows: `fslink`'s Windows path has never been executed.
