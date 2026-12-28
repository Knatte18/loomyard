# What can go from the fabric engine and its command

```yaml
date: 2026-12-27
commit: 30636220d
by: cuts-fabric-engine, darn writer on claude-opus-5-6
status: acted-on
outcome: >-
  cuts 1, 2, 4 and 5 are made (`cuts-fabric-unused`):
  the hooks and options nothing sets but `removeAfterLockHook`, which a test sets again,
  the checkout hook, the second holder record of the push lock and the second listing of archive tags;
  the proposals A to D are made (`cuts-fabric-choices`);
  cut 3 stands as written.
```

Three cuts leave every answer as it is and take out about 325 lines of production code.
Two more, of about 105 lines, end a job done twice, and each changes an error text or an error case.
The largest is test hooks: the tests that set them were deleted on 2026-12-02 and the hooks stayed.
Four further proposals change what a verb answers or remove a flag, so they are the operator's.

The study covers `internal/fabricengine` and `internal/fabriccli` with their tests.
Paths without a package are in `internal/fabricengine`.
[cuts-git-records.md](cuts-git-records.md) covers part of the engine too, and its cuts are not repeated here.

Line counts leave out blank lines and comment lines.
A count marked "estimate" was not counted line by line.
No code was changed and no test was run, so what would break is read from the code.

| # | Cut | Production | Tests | Size | Sure |
|---|---|---|---|---|---|
| 1 | Hooks and options nothing sets | 185 (estimate) | 20 (estimate) | medium | high |
| 2 | The checkout hook whose warning nobody sees | 70, of which 29 shell | 20 (estimate) | small | high |
| 3 | Command adapters written by hand | 70 (estimate) | 0 | small | high |
| 4 | The second holder record of the push lock | 60 (estimate) | 34 | small | high |
| 5 | The second listing of archive tags | 45 (estimate) | 30 (estimate) | small | medium |
| A | The stored index of commit pairs | 180 (estimate) | 20 (estimate) | medium | medium |
| B | `lym fabric pull --hub` | 340 | 133 and table rows | medium | high |
| C | The rewrite of a hub's `fabric.warp_exclude` | 50 (estimate) | 50 (estimate) | small | high |
| D | Three small flags | under 50 each | few | small | high |

## Cuts that keep the behaviour

### 1. Hooks and options nothing sets

`42172d7c2` (2026-12-02) replaced the engine's narrow tests with broad ones and removed the setters of these hooks.
Each is now always nil or zero.
Delete it and its branch, and call the real function where the hook stood in for one.

| What goes | Where | Lines (estimate) |
|---|---|---|
| `anchorSeams` with `runFail` and `headSHA`, `Topology.anchor`, `runEnv.anchorSeams`, `AnchorChange.seams` | `anchormove.go`, `anchorchange.go`, `runners.go`, `addanchor.go` | 30 |
| `leftoverSeam`, `Topology.leftover` and the parameter it is passed through | `leftoverremove.go`, `destroy.go`, `remove.go`, `weftwiring.go` | 20 |
| `owedTipPushedHook`, and `runEnv.refPushed`, which exists only to call it | `handover.go`, `runners.go`, `destroy.go` | 13 |
| `Topology.archiveSleep` and the `sleep` parameters it feeds | `runners.go`, `archive.go`, `remoteteardown.go`, `taskbranchdiscard.go` | 9 |
| `Topology.teardownChildEnds`, `inProcessHold.childEnds` | `remoteteardown.go` | 8 |
| `scratchBeforeLinkHook`; `scratchPathTracked` becomes a call of `PathTracked` | `scratchlink.go` | 8 |
| `seedPushHook` | `destroy.go` | 7 |
| `ReconcileOptions.VerdictHook` | `originreconcile.go`, `originjudge.go` | 7 |
| `removeAfterLockHook` | `teardownlock.go`, `remove.go` | 6 |
| `archiveTagPushHook` | `archive.go` | 6 |
| `removeAfterTeardownHook`, `removeBeforeWeftDeleteHook`, `teardownChildReadHook`, `housekeepHook`, `hubWorkspaceBeforeLockHook`, `Topology.beforeWire`, `Topology.cleanupAfterEnumerate` | their declaration and one use each | 28 |

The same change can take these, which are dead in the same way:

- `slugSpec`, `pathRequest.slug` and its block in `checkPathRequest` in `destroy.go`.
  Every request passes nil, so the check never runs.
  `branchRequest.force` and `remoteBranchRequest.force`, which no check reads.
  About 15 lines.
- The two snapshots `discardTaskBranch` and `discardUnderHold` return, `remoteOutcome.discardSnapshot`
  and `AnchorChange.applySnapshot`, which nothing reads.
  About 10 lines.
- `ReconcileOptions.PushLockWait`, the loop in `waitRecordsLocks`, `pushLockPoll`
  and `WaitOnPushLockAgain` in `fabriccore/reconcileff.go` with its test.
  About 16 lines, and 20 of tests.
  Its one production setter went with `71d6ee1a0` (2026-11-18), so a reconcile has not waited since.

These stay, since tests still set them: `lockWaitHook`, `squashHooks`, `takeoverBeforePushHook`,
`dropLocalAfterTipReadHook` and `ReconcileOptions.CallHook`.
The hidden `--wait` flag of the teardown child stays too: its parent passes it.
`detachedPushHeldHook` belongs to cut 1 of the git and records study.

**How it is known.**
`grep -rnw <name>` over the Go files of `internal`, `cmd` and `tools`, tests included, for each name.
It finds the declaration and the reads, and no assignment;
`anchor`, `leftover` and `archiveSleep` are copied onward, but only from the zero value.
All but `VerdictHook` and `PushLockWait` are unexported, and `export_test.go`, read whole, sets none of them.
No configuration, stencil or script can reach a Go variable.

**What could break.**
Only the build.
`replay-crash-loses-commits` changes `destroy.go` and `runners.go`, so make this cut after it has landed.

### 2. The checkout hook whose warning nobody sees

`InstallPostCheckoutHook` in `hook.go` writes `post-checkout.sh` into lym's own hooks directory.
The script warns on standard error when the two sides of a pair are on different branches, and always exits 0.

Since `7a399a741` (2026-12-11) only the git processes lym starts use that directory,
through the `-c core.hooksPath` that `confinedArgs` in `gitexec/confine.go` adds.
`checkedResult` in `gitexec/gitexec.go` keeps standard error only for a git that failed.
So the script runs on lym's own checkouts, starts up to two git processes, and its warning is dropped.
An operator's or an agent's own `git checkout` does not run it.

What goes: `hook.go` (30 lines), `post-checkout.sh` (29), `runHookInstall` and its line in the registry in `runners.go`,
and `ActionHookInstall` with its two uses in `fabriccore/add.go` and `fabriccore/cloneflow.go` (about 11 together).
Nothing replaces them.
`gitexec.HooksDir` and the override stay: they keep a repository's own hooks from running.

**How it is known.**
`grep -rni 'post-checkout\|hooksPath\|HooksDir'`
over `internal`, `cmd`, `contracts`, `tools`, `pattern` and `docs/overview.md` finds one setter of the path and no other reader.
A `grep` for `GIT_CONFIG_` finds nothing that hands the setting to an agent's session.

**What could break.**
The hook block of `TestAdd_WiresAPairAndRollsBackAFailedOne` in `broadflows_test.go` and `PostCheckoutScriptForTest` go.
The `hook_install` steps in `fabriccore/add_test.go` and `cloneflow_test.go` go, with the row `AtTheHook`.
Correct the comments in `gitexec/doc.go` and `lymdirs/dirs.go` that name the hook.

The file already installed on a machine keeps running unseen until someone deletes it.
Hubs older than the change still hold a copy in the prime's `.git/hooks`, which does warn; this cut leaves it alone.
If the operator wants the warning, it is a bug to fix instead of a cut.

### 3. Command adapters written by hand

Ten commands of `fabriccli` write out what `clihelp.WrapRunCtx` does:
return when an earlier step aborted, take the output, set the exit code, and return nil.
They are status, commit, push, pull, sync and diff in `weft_verbs.go`, three in `merge_verbs.go` and one in `handpush.go`.
The other verbs of the package, in `fabric.go`, already use the adapter.

With it, each `ShouldAbort` block and `out :=` line goes, and each `SetExit` followed by `return nil` becomes one `return`.
There are 34 such `SetExit` calls in the three files.

**What could break.**
A command that reads its own flags must be declared before the function that reads them, as `cloneCmd` is.
`cli_test.go`, `addpushsync_integration_test.go` and `roleguard_test.go` reach these commands.

This is the least of the five: it removes repeated lines, not a source of faults.
Other command packages write the same lines by hand, and this study did not count them.
Do it after cut 1 of the git and records study, which removes part of `push`.

## Cuts that change an error

### 4. The second holder record of the push lock

`holdPushLock` in `pushlockholder.go` writes the holder's pid and time to `fabric.push.holder` beside the push lock,
so that a push that gives up can name the holder.
Since `fc5548018` (2026-12-23) every exclusive lock writes such a record into the lock file itself,
and `lock.HolderNote` reads it.
The two are used side by side for the same lock:
`takeoverwrite.go` names the holder through `HolderNote`,
and `pushLockBusyError` in `pushanchored.go` through the older file.
Only the newer one records the start time, so only it can tell a reused pid.

What goes: `pushlockholder.go` (44 lines), `PushLockHolder` and `DescribePushLockHolder` in `fabriccore/pushlock.go` (20),
and `TestDescribePushLockHolder` (34).
The four callers of `holdPushLock` use the lock's own `Release`, and `pushLockBusyError` calls `HolderNote`.
The row for the file in `cmd/lym/destructiveguard_test.go` goes too.

**How it is known.**
`grep -rn 'fabric.push.holder\|PushLockHolder'` over `internal`, `cmd`, `contracts`, `pattern` and `docs/overview.md`
finds only these files and their test.

**What changes.**
The text of the busy error, which gains the holder's command line.
On a system other than Linux the error no longer names a holder, since the lock records one on Linux only.
A stale `fabric.push.holder` file may stay in a lock directory; nothing reads it.

### 5. The second listing of archive tags

`SlugRecordsTags` and `RecordsArchiveTags` in `snapshotrecords.go` both list the local archive tags,
add those only origin holds, fetch their commits, and sort by time and then name.
They have drifted:

- `SlugRecordsTags` takes any error from reading origin's address as "no origin" and leaves origin's tags out.
  `RecordsArchiveTags` does so only when no origin is configured.
- `SlugRecordsTags` fetches commit by commit without `--no-tags`.
  The other fetches once and passes it, so that git writes no local tags.

`SlugRecordsTags` can call `RecordsArchiveTags(recordsRoot, slug)`, add the local `set-aside` tags and sort.
Its loop that reads the files stays.
`OriginOnlyTags` and `RecordsTagOrder` in `fabriccore/recordsreads.go` go,
with the fields `OnOrigin` and `OriginOnly` of `RecordsTag`, which no production code reads.

**How it is known.**
`grep -rnE` for the four names over `internal` and `cmd`:
`SlugRecordsTags` has one caller, in `battencli/readopt.go`, and the two core functions have no other user.

**What changes.**
An address that cannot be read becomes an error in place of a short list.
That fixes half of the bug note `origin-url-error-reads-no-origin`; `RecordsBranchFile` holds the other half.

**What could break.**
Only `RecordsArchiveTags` has a test over real repositories, in `broadflows_test.go`.
`battencli/owner_readopt_test.go` uses made-up tags, so add a set-aside tag to the engine's test in the same change.
Whether the fetch without `--no-tags` really writes local tags was not tried.

## For the operator to decide

### A. The stored index of commit pairs

`fabric-corrindex.json`, in each records worktree's git directory,
holds which records commit belongs to which code commit.
The `Warp-SHA` trailers of the records commits hold the same, and the code calls the file derived.
Two verbs read it:

- `lym fabric pull`, when origin was rewritten, and it rebuilds the file from the trailers right before
- `lym fabric diff`

For `diff` alone, every commit and merge writes the file, every `lym fabric checkout` rebuilds it,
and a stale hit rebuilds it again.
A rebuild starts one git process for each code commit named in a trailer.
The largest file on this machine is 237 KB.

What goes:

- `corrindex.go` (62 lines) and most of `index.go` (140) and `revert.go` (46)
- `runCorrespondenceWrite` and `runCorrespondenceRefresh`, their action kinds and rules in `fabriccore`,
  and the error states for an index that could not be written

What replaces it: the pull keeps the pairs in memory.
`diff` lists the code commit's first parents once and takes the first that a trailer names.
Do not have `diff` rebuild the list with counts, which is the slow part.

What changes:

- `diff` can start from another records commit than today.
  It becomes right where the file lags behind, as after an ordinary pull (bug note `diff-anchor-lags-or-lost`).
  It no longer knows the pair a merge wrote, which has no trailer; the next rebuild loses that pair today too.
- A commit or a checkout can no longer fail over the index.
- `ErrStaleSHA` goes.

`fabriccore`'s commit, merge flow, checkout and pull tests hold the steps that go.
`hubforge` calls `RebuildIndex` once, and `broadsync_test.go` reads the index once.
`replay-crash-loses-commits` changes `runners.go` as well.

If the operator would rather drop `lym fabric diff`, the same code goes with no replacement for it.
[The study of unused features](../unused-features-2026-11-18/report.md) lists the verb among those nothing names.

I recommend this cut with `diff` kept: it ends a copy that is known to go wrong.

### B. `lym fabric pull --hub`

The flag pulls the board, the prime pair and each local beam pair.
`grep -rnE -- '--hub\b|PullHub|HubPull'` over `internal`, `cmd`, `contracts`, `tools`, `docs` and `pattern`
finds it only in fabric itself, and the hubs on this machine do not name it in their records.
It was added on 2026-10-28 (`0f04334ff`).
Whether the operator types it leaves no trace, so ask.

What goes: `fabriccli/hubpull.go` (56 lines), `hubpull.go` (134), `fabriccore/hubpull.go` (147),
their types in `fabriclayout/verbresults.go` and the flag.
Of the tests, `fabriccli/hubpull_integration_test.go` (133) and the hub rows of `fabriccore/boltpull_test.go` go.

### C. The rewrite of a hub's `fabric.warp_exclude`

A hub that sets `fabric.warp_exclude` replaces the shipped list, so `AddTemplateExcludePaths` in `reinterpret.go`
adds each newly shipped path to the hub's own list, once for each release that adds one.
Someone must change `TemplateExcludePathsReinterpretationID` by hand for that, and no test was found that asks for it.

The shipped paths can stand in Go instead, with the hub's list added to them, as `fabric.secret_paths` works.
`reinterpret.go` (61 lines) and its test go; about 10 lines come in.
None of the nine hubs on this machine sets the key.
`pattern/PATTERN-fabric-core.md` names the test and must follow.

What is given up: a hub can no longer take a shipped path out of the list.

### D. Three small flags

- `lym fabric cleanup --force` does nothing: the comment on `Cleanup` says so, and the code never uses it.
  `contracts/stencils/shed/shed-template-driver-guide.md` still names it.
- `lym fabric merge --squash` and `-m` are named nowhere outside `fabriccli`.
  The landing passes the engine's options directly, so only the flags would go.

## Bugs met on the way

Four are filed as notes on the board, all read from the code and not reproduced:

- `cancelled-run-blocks-anchor`: a run cancelled with its pair kept still blocks `lym fabric anchor`,
  and the way forward it names cannot clear that.
- `prune-leaves-half-removed-dir`: a prune does not finish a directory git removed only half.
- `origin-url-error-reads-no-origin`: see cut 5.
- `diff-anchor-lags-or-lost`: see proposal A.

One was seen and not filed: `moveAsideWayForward` in `clone.go` prints commands with unquoted paths,
which fail when pasted for a hub whose path holds a space.

## Looked at and left

- **The pending flags of the push lock** (`pendingflags.go`):
  their content is written and never used, so an empty file would do.
  It saves under 50 lines; take it along with cut 1 of the git and records study, which rewrites the file.
- **The runner registry and the snapshot fields**: apart from what the git and records study lists,
  every action kind and field was found in use.
- **Executors in `destroy.go` with one caller**: they must stand in that file, and each probes just before it acts.
- **`resetWeftToIntegrated` beside `cherryPickOnto`, and three ways to tag a commit**:
  about 20 lines each, with no drift found.
- **`indexEntry` and `treeChange` in `integrateweft.go`**, which copy types of `gitrepo`: about 40 lines.
- **Taking the records write lock, or a pair's teardown lock, written out at several places**:
  a helper saves about 30 lines each.
- **`lockHeld` in `fabriccli/anchordeps.go`**, the same in `battencli` and `runpusher`:
  about 20 lines together, for a study of code that does the same job twice.
- **`foreignOwner` in `fabriccli/anchordeps.go` and `readLocalReading` in `remove.go`**:
  two more places for cut 7 of the git and records study.
- **Refusals of older layouts and lock files**: small, and they protect data.
- **Refs that are not stored as files** (reftable): supported, with a test of its own.
- **The integration tests of `fabriccli`**: no other test over real repositories was found for their flows,
  and no test repeats a core table by 50 lines or more.

## Not read

- Every production file of both packages was read by a subagent, and every test of `fabriccli`.
  The findings above were then checked in the code; the rejected candidates were not all checked again.
- The engine's broad tests were read only where a finding leads into them, and otherwise searched by name.
- `fabriccore`, `fabriclayout`, `hubforge` and other packages, apart from the functions named above.
- Other machines, and hubs that are not on this one.
