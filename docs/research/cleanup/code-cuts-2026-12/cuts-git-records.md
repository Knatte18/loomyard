# What can go from the git and records packages

```yaml
date: 2026-12-27
commit: 30636220d
by: cuts-git-records, darn writer on claude-opus-5-6
status: acted-on
outcome: >-
  cut 1, the old detached push child, is made (`cuts-old-push-child`),
  and so are cut 2, the snapshot reads of the whole hub,
  and cut 8, the engine methods nothing runs (both `cuts-fabric-unused`),
  cut 3, the template copy in `gitkit` (`cuts-test-repeats`),
  cut 4, the move of the GitHub token files (`cuts-old-account-records`),
  cut 5, the hand-written atomic file writes (`cuts-one-atomic-write`),
  and cut 7, the ownership check written out by each caller (`cuts-ownership-check`);
  `Fabric.RecordsFileUncommitted` of cut 8 is gone (`cuts-old-dobby-records`);
  both cuts that change an answer are made (`cuts-fabric-choices`);
  the other cuts stand as written.
```

Eight cuts leave the behaviour as it is and take out about 1,130 lines of production and test-support code
and about 660 lines of tests.
The largest is a push child that nothing starts any more.
Two more cuts change an answer or give up a safety check, so they stand in a section of their own.

The study covers `internal/fabriccore`, `fabriclayout`, `fabricvocab`, `gitrepo`, `gitexec`, `dotgit`, `gitkit`,
`gitmark`, `githubclient`, `pairteardown`, `runpusher`, `pushledger`, `entrymerge` and `weftname`.
`internal/fabricengine` was read only where a finding leads into it.

Line counts leave out blank lines and comment lines.
A count marked "estimate" was not counted line by line.
No code was changed and no test was run, so what would break is read from the code.

| # | Cut | Production | Tests | Size | Sure |
|---|---|---|---|---|---|
| 1 | The old detached push child | 365 | 250 (estimate) | large | high |
| 2 | Snapshot reads of the whole hub | 135 | 76 | medium | high |
| 3 | The template copy in `gitkit` | 240 (test support) | 220 (estimate) | medium | high |
| 4 | The move of the GitHub token files | 100 | 100 (estimate) | small | high, after one check |
| 5 | Hand-written atomic file writes | 120 (estimate) | 0 | medium | medium |
| 6 | Three starters of one pusher process | 60 (estimate) | 0 | medium | medium |
| 7 | The ownership check written out by each caller | 55 (estimate) | 0 | medium | medium |
| 8 | Three engine methods nothing runs | 50 | 10 (estimate) | small | high |

## Cuts that keep the behaviour

### 1. The old detached push child

Every background push now starts `lym loom pusher`:
`pushSpawnCommand` in `internal/fabricengine/spawn.go`, `spawnSync` in `internal/boardengine/spawn.go`
and `spawnPusher` in `internal/runpusher/start.go`.
What served the child they replaced (`3fb0787e3`, 2026-11-27) is still there:
the hidden path flags of `lym fabric push` and the hidden `--deferrable` of `lym board sync`.

What goes:

| Where | What | Lines |
|---|---|---|
| `fabricengine/coalesce.go` | `pushSideDetached`, `CoalescePushBothAt`, `CoalescePushRequest`, `coalescePushSides` | 115 |
| `fabriccli/weft_verbs.go` | the five hidden flags, the bypass in the pre-run and in `push` | 63 |
| `fabriccli/roleguard.go` | `isOwnPairPath`, `isBenchPairPath`, `injectedPathsAreOwn` and the path-flag branch of `sandboxedRoleRefusal` | 48 |
| `fabricengine/teardownlock.go` | `DetachedPush`, `detachedPushHeldHook` | 43 |
| `fabriccore/teardownlock.go` | `DetachedPushFacts`, `DetachedPushSkip` | 20 |
| `fabricengine/pendingflags.go` | `exitDeferred`, `pushDeferral` | 15 |
| `fabriccore/pushlock.go` | `SidesProgressed` | 13 |
| `boardcli/cli.go`, `boardengine/spawn.go` | the `--deferrable` flag and its branch | 14 |
| `pauserecord/hold.go` | `SetGateDeferral`, `gateDeferral`, `Gate.Defer` and its branch | 15 |
| `cmd/lym/main.go`, `tendercli/gate.go`, `fabriclayout` | `pauseSlugOverride`, `DetachedChild.Deferrable` and `ParentLocked`, three flag constants, `PushSpawn.ParentLocked` | 13 |
| `fabricengine/reviewpair.go` | `isReviewSibling` | 7 |

`coalescePush`, `headOrEmpty`, `coalesceFlagged`, `TeardownLockRefusal` and `DetachedChild.HubScope` stay:
the live pushes and the board's pusher use them.

**How it is known.**
A `grep` for the five flag names, their constants, `--deferrable` and `DeferrableSyncFlag`
over the repository's Go, YAML, shell, markdown, template, service and JSON files finds no code that passes one.
It finds the declarations, the code that reads them, tests, and `docs/research/weft-main-push-race.md`, an older study.
The configuration under `_bolt/_lym` of the nine hubs on this machine names none either.
`SetGateDeferral` is called only by the two parts that go,
so the gate's `Defer`, which the board's pusher still sets, finds no function to call and waits as it would without it.

**What could break.**
A `lym` older than `3fb0787e3` that still runs starts its child from the binary on disk, and would then fail to push.
The commits stay local for the next pusher.
The hidden flags become unknown flags, with cobra's error in place of the guard's.

**Tests.**
These go, since they test only the child:

- `syncdeferral_test.go` in `boardcli` (67 lines)
- the `DetachedPushSkip` table in `fabriccore/teardownlock_test.go` (40)
- `checkPauseSlugOverride` and the flag rows of `checkDetachedChild` in `cmd/lym/main_test.go` (32 and more)
- the path-flag rows of `fabriccli/roleguard_test.go`
- the bypass subtest and the `CoalescePushRequest` rows of `fabriccli/addpushsync_integration_test.go`
- the deferral table in `pauserecord/hold_test.go`

These call the old push as a tool and need `PushPairAnchored`, or a plain push, in its place:
`AddPairWith` in `hubforge/hub.go`, `fabriccli/anchor_integration_test.go`, `viewcli/hubs_test.go`,
`hubgeom/hubtemplate_integration_test.go`, `fabricengine/broadflows_test.go`,
`boardengine/pushreplay_integration_test.go` and `pairteardown/handover_integration_test.go`.
`AddPairWith` serves many packages, so change it first and see that the fixtures did not get slower:
`PushPairAnchored` reads more than the old push does.

`pattern/PATTERN-pair-remote.md` names `coalescePushSides` twice and must follow.
One of the two says `lym fabric push` runs it, which is true only of the path-flag branch that goes.

### 2. Snapshot reads of the whole hub

`newSnapshotReader` in `internal/fabricengine/snapshotread.go` takes the hub's stores
and registers a read of each hub-wide fact.
Every caller passes nil for the stores.
The reads that need a store then do nothing, and no rule asks for the others.

What goes:

- in `snapshotread.go`: `eachStore`, `readWorktrees`, `readLocalRefs`, `readOriginRefs`, `readAnchors`, `readRecordsStore`
  and `readPendingTeardowns` (110 lines), their registrations, the `stores` field and the parameter
- in `internal/fabriccore/snapshot.go`: `StoreRefs`, `RecordsStore`, `Snapshot.Stores`, `Worktrees`, `Anchors`,
  `RecordsStore` and `PendingTeardowns`, and the constants `FieldWorktrees`, `FieldAnchors`, `FieldRecordsStore`
  and `FieldPendingTeardowns` (about 20 lines)

One value in there is live: `Stores[StoreCode].OriginRead`.
It is set in `fabricengine/originjudge.go` and read in `fabriccore/originjudge.go` and `fabricengine/originreconcile.go`.
A boolean on `ReconcileFacts` replaces it, and the loop that builds ref maps to carry it goes.
`FieldLocalRefs`, `FieldOriginRefs`, `readSeams`, `localRefs` and `Refs` stay.

**How it is known.**
`grep -rn 'newSnapshotReader(' internal | grep -v ', nil)'` finds only the definition.
A `grep` for the six field constants shows that rules ask only for `FieldLocalRefs` and `FieldOriginRefs`,
and the readers of those rules register a read of their own (`remove.go`, `remoteteardown.go`, `originjudge.go`).
No configuration or script can reach a field.

**Tests.**
`testkit/fabrickit/builder.go` (48 lines) and `builder_test.go` (28) go:
`LocalRef` and `Anchor` have no user but that test.
`fabriccore/requiredseam_test.go` and `pushside_test.go` then write the snapshot as a literal,
and `fabriccore/originjudge_test.go` sets the new boolean.
The compiler shows every place that is missed.

### 3. The template copy in `gitkit`

`CopyRepo` in `internal/gitkit/gitkit.go` builds a repository with a bare remote once,
then copies it file by file and rewrites its remote.
Only `internal/lymcwd/lymcwd_test.go` calls it, in three places, and uses only the path of the repository.
A helper that runs `git init` and one commit serves those three.

What goes: `CopyRepo`, `RepoFixture`, `buildRepoTemplate`, `initRepo`, `commitAll`, `initBareRemote`, `mustGit`,
`rewriteOriginURLInConfig`, `copyDirRecursive` and `stripHookSamples` (169 lines).
`hubforge/hub.go` holds near copies of the last two, so this ends a duplicate too.

The same change can take these, each with no user or one:

| What | Lines | Used by |
|---|---|---|
| `RemoveLooseObject` | 10 | nothing |
| `ExcludeLines` | 12 | its own test |
| `CommitFileOnBranch` | 5 | its own test |
| `SkipBelowGitVersion` and its version parsing | 30 | `dotgit/worktrees_git_test.go` |
| `SeedConfig` | 15 | `reedcli/smoke_test.go` |

The one user of `SkipBelowGitVersion` can skip when git refuses `worktree add --relative-paths` as an unknown option.
That was not tried on an old git.

**How it is known.**
`grep -rn 'gitkit\.<name>('` over `internal`, `cmd`, `tools` and `lymnet`, for each name.

**Tests.**
`callerset_enforcement_test.go`, which holds `CopyRepo` to its one caller, and `bench_test.go` go (84 lines together),
as do the tests of the removed helpers in `gitkit_test.go`.
Keep `WriteFixtureGitConfig`, which `hubforge` uses, and a check of the keys it writes.
The tests that would show a mistake are `TestResolve_AnchorScenario` and `TestResolveWithin` in `lymcwd`;
they need the repository at `<temp>/hub`, since one uses its parent directory.
Update `pattern/PATTERN-leaf-packages.md`, `docs/overview.md`, `gitkit/doc.go`
and the row in `cmd/lym/gitkitspawnreference_test.go`.

### 4. The move of the GitHub token files

`CredentialDir` in `internal/githubclient/credentialdir.go` moves token files from the config directory
to the state directory each time it is asked for the path.
The move came on 2026-12-11 (`09a5cf53d`), and nothing writes the old place.

What goes: `migrateCredentials`, `migrateTokenFile`, `copyTokenFile`, `oldPlaceTokenNames`, `ErrCredentialMigration`,
`CredentialMigrationLockName` in `lymdirs`, and the warning in `SlackMachine` in `hubgeom/slackgeom.go`.
`CredentialDir` is then a lookup and a join.
The file has 113 lines, of which about 100 go.
Nearly all of `credentialdir_test.go` (112 lines) goes with them; keep the case that checks the path.

**How it is known.**
On this machine `~/.config/lym` holds neither `credentials.json` nor `slack.json`, and the state directory holds both.
A `grep` for the constants finds no other user.

**Check first.**
The other machines were not looked at.
Each must have run a build from 2026-12-11 or later once.
On one that has not, the GitHub token is found again by itself, but `slack.json` must be moved by hand.

### 5. Hand-written atomic file writes

Seven functions each write a temporary file, close it, rename it and remove it on failure, as `fsx.AtomicWriteBytes` does:

| Function | Lines |
|---|---|
| `writeFileAtomically` in `fabricengine/gitexclude.go` | 25 |
| `writeBytesAtomic` in `landingshed/mergerecord.go` | 25 |
| `WriteFileAtomic` in `runplan/fingerprint.go` | 25 |
| `writeJSONAtomic` in `parentlock/store.go` | 21, of which the encoding stays |
| `writeFileAtomically` in `shedverbs/looppid.go` | 21 |
| `writeFileAtomically` in `hubforge/template.go` (test support) | 21 |
| `writeAtomically` in `pauserecord/hold.go` | 18 |

`fsx` needs one more function, which takes the file's mode and sets it before the rename.
Only the first is in the area studied, so a study of code that does the same job twice may list these too.

**What could break.**

- `fsx.AtomicWriteBytes` leaves a file at mode 0600.
  The exclude file and `runplan` need 0644, the git hook 0755, and `hubforge` the mode its caller gives.
- `fsx` creates a missing directory.
  `gitexclude.go`, `parentlock`, `pauserecord` and `runplan` fail there today, so check that no caller relies on it.
- The error text and the name of the temporary file change.

The tests of each of the seven packages reach their writer.
Each function can be replaced in a commit of its own.

### 6. Three starters of one pusher process

`spawnPusher` in `runpusher/start.go` (27 lines), `startDetachedPush` in `fabricengine/spawn.go` (17)
and `spawnSync` in `boardengine/spawn.go` (25) build, detach, start, log and register the same command.
The two engines each also hold a hook that runs the pusher inside the current process,
and `loomcli/pusher.go` installs both.
One small package below the three can hold the start and one hook.

This removes a source of faults, which is why it is listed at this size.
Only `spawnPusher` keeps the process's standard error in a file,
so a stalled pusher that one of the others started leaves no goroutine stacks behind.
The board note `pusher-stderr-discarded` describes that bug, and this cut would fix it.

**What could break.**
`spawnSync` registers its process under `RoleSync` and the other two under `RolePush`,
so the role must be a parameter.
The hooks take different arguments, a board path and a set of flags.
`fabricengine/spawn_test.go`, the spawn tests of `boardengine` and the pusher tests of `loomcli` reach them.

### 7. The ownership check written out by each caller

"Which machine owns this run, what does `lym adopt` take for it, and is that another machine" takes three calls on
`boardengine.Owners`: `Effective`, `AdoptSubject` and `OwnedElsewhere`.
At least ten callers write the three out:

- for the worktree above a beam, with the prime as the fallback, in the same twelve lines each:
  `beamcli/create.go`, `beamcli/land.go`, `beamcli/dobbybeamland.go`, `beamcli/rootdrive.go`,
  and nearly the same in `runpusher/parentseams.go`
- for a run: `pairteardown/originseams.go`, `pairteardown/runread.go`, `battencli/cancelcmd.go`,
  `loomcli/ownercheck.go` and `tendercli/runintents.go`

One method on `Owners` replaces them.
It returns the owner, the subject and the verdict for a slug, and reads the empty slug as the prime.
The rule for the prime then stands in one place.

**What could break.**
Some callers name in their error which of the reads failed, so that text changes or the method's errors must say it.
`tendercli/runintents.go` reads the subject only for a run owned elsewhere,
and would now also fail when that read fails for a run owned here.
The tests of `lym beam create`, `land` and `root-drive` and of `lym adopt` reach these paths.

### 8. Three engine methods nothing runs

- `Fabric.WeftSHAForWarpSHA` in `fabricengine/index.go` (29 lines).
  `resolveRevertTarget` in `revert.go` holds the lookup in use, with the same rebuild of a stale index.
- `Fabric.RecordsFileAtUpstream` in `fabricengine/committedfile.go` (14 lines)
- `Fabric.RecordsFileUncommitted` in `fabricengine/diff.go` (7 lines)

**How it is known.**
`grep -rnw <name>` over `internal`, `cmd`, `tools` and `lymnet` finds the last two only where they are declared.
It finds the first in one assertion in `broadsync_test.go`, which goes or reads the index instead.
`ErrStaleSHA` and `ErrNoCorrespondence` stay, since `revert.go` returns them.

The same commit can take these leftovers, a line or a few each:
`ActionAnchorWrite`, `ActionPendingWrite`, `MergeReasonNotFabricManaged` and `MergeStopNone` in `fabriccore`,
which nothing names, and `HeadDetached` in `gitrepo/merge.go`, which only `gogit_test.go` calls.

## Cuts for the operator to decide

These do not remove a verb or a setting, but the answer changes or a safety check goes.

### A. The second way to read a checkout's status

`WorktreeChangedFiles` and `UntrackedFiles` in `internal/gitrepo/worktree.go` ask go-git.
`Status` and `HasUncommittedChanges` in the same package ask git.
Both of the first can be built on `Status`, which saves about 55 production lines (estimate; 72 go) and no test.

The two ways disagree:

- go-git's status reads the ignore files in the checkout and `info/exclude`,
  but not the global one that `core.excludesFile` names.
  A file only the global one ignores counts as untracked for `lym fabric status`, the task patch and the board,
  and as ignored for the farm's check in `gatecli/farmattempt.go`.
- go-git converts no line endings, so under `core.autocrlf` it can report files git calls clean.

With the cut, all of them answer as git does.
The price is one git process for each call, on paths such as `Bolt.HasUncommitted` that start none today.
How often they run was not measured, so count that first.
`gitreads_integration_test.go` and `localwrites_integration_test.go` in `gitrepo` hold the expected lists;
a rename must still give both of its paths.

I recommend this one, for the end of the disagreement more than for the lines.

### B. The records side of a merge

A merge has only a code side now, but the code still reads and judges a records side.
`resolveMergeSources` in `fabricengine/mergeguards.go` fetches the records repository on every merge
and picks a commit that no decision uses.
`fabriccore/mergeflow.go` always writes the outcome of that side as already up to date,
so the check whether its conclude commit landed never says yes for a merge started today.

What goes, about 50 production lines (estimate) and one fetch over the network per merge:
`MergeRecord.RecordsSide`, `MergeFacts.RecordsConclude`, `RecordsSource` and `RecordsStart`, `FieldMergeRecordsLanded`,
`readRecordsLanded` and the records half of `resolveMergeSources`.

What is given up:

- A merge that a much older binary parked, with a records side of its own, is no longer checked for one that landed.
- An older binary refuses to resume a merge record with an empty `weft_outcome`.
  Keep writing that field to avoid this.
- The fetch also refreshes the records branches' tracking refs.
  Whether something later relies on that was not checked.

Keep the call of `originNamespaceAt` there: it refuses a records repository that lost its fetch settings.

## Bugs met on the way

Three are filed as notes on the board; all are read from the code and not reproduced.

- `takeover-closes-open-pr`: removing a pair closes the run's open pull request,
  also when another machine owns the run now.
- `pusher-stderr-discarded`: see cut 6.
- `branch-slug-empty-prefix`: on a machine with no branch prefix, another machine's prefix stays on the slug.

Two things were seen and not filed, since no harm from them was found:

- `HandOver` in `pairteardown/handover.go` removes a pair without calling `EndSession` first,
  which the comment on `RemovePair` asks for.
  Whether a session can outlive the pair was not settled.
- `FilesInDirAtRevision` and `FilesUnderDirAtRevision` in `gitrepo/blobread.go` promise regular files
  but leave out executable ones.
  Their callers list records, which are not executable.

## Looked at and left

- **Writing the push's tracking ref and upstream in process** (`gitrepo/trackingwrites.go`, 287 lines,
  and `repairMovedWorktreeInProcess`, 27):
  git could do all of it, but this was added on 2026-12-19 (`7fb00112a`) to start fewer processes,
  and `PATTERN-gitrepo-client-boundary` allows it.
- **`includeIf` in `dotgit`** (about 330 lines, estimate):
  the fallback to git gives the same answers, but costs a process per directory wherever the setting is used.
- **`gitrepo/internal/gitoracle`** (171 test lines):
  a package of its own keeps the comparison with git free of the code it checks.
- **The refusals of older layouts** in `fabriccore/recordslayout.go`, `clonerules.go` and `cloneflow.go`:
  each protects data and is small.
- **The skipped `clear.json` of `pushledger`**: five hubs on this machine still hold the file, and the skip is one line.
- **`pairteardown`, `gitexec`, `entrymerge`, `gitmark`, `weftname`, `fabricvocab`**: nothing of 50 lines was found.
  The seams of `pairteardown` that look like layers are what its tests replace.

## Not read

- `fabricengine`, apart from the files named above, and its tests.
- In `gitrepo`: the tests of fixtures, merges, push retries, remote refs and tree streams.
  Push and local-write tests were only searched.
- The tests of `fabriccore` for the files from `i` to `z`, those of `fabriclayout` and most of those of `githubclient`,
  apart from search hits.
  Tests there that repeat each other would have been missed.
- Parts of `fabriclayout`: `hubpaths.go`, `refnames.go`, `readtypes.go` and the end of `verbresults.go`.
- Other machines, and hubs that are not on this one.
