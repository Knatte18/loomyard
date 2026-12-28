# Fabric's engine redesign: before and after figures, 2026-12-03

```yaml
date: 2026-12-03
commit: dd91b43a0
by: fabric-redesign-measure, darn writer on claude-sonnet-5-5
status: open
outcome: >-
  open; git processes were cut further: many reads are answered in process (`01ccb3803`),
  and a pair add went from 49 to 37 processes (`09fd48822`).
  Both changes missed a target of half, and the shortfall was accepted in their rulings;
  the sum over the verb calls here was not counted again.
  No decision keeps or drops the two missed line targets;
  the later code cuts (board project `code-cuts-on-main`) set no target for lines,
  and take unused code out of the engine in `cuts-fabric-unused` and `cuts-fabric-choices`.
```

A measurement report on neve of the redesign of `internal/fabricengine`.
It records one session and is not meant to stay true.

The sides:

| Side | Commit | Used for |
|---|---|---|
| Before, counts | `0e4f21e36` | production lines, engine tests, builder calls |
| Before, runs | `42172d7c2`, which replaced the engine's narrow tests with broad flow tests | time, git processes |
| Landed | `dd91b43a0` | every after figure |

The range between the sides also holds commits unrelated to the redesign,
so no difference below is the redesign's alone.

## Answer in brief

| Figure | Before | Landed | Target | Verdict |
|---|---|---|---|---|
| Fabric production lines, with the git client packages' net growth | 54,685 | 54,794 | about 44,000 | **missed** by about 10,800 |
| Engine production lines | 34,584 | 31,313 | about 22,000 | **missed** by about 9,300 |
| Engine top-level tests | 466 | 24 | at most 60 | met |
| Engine fixture builder calls | 2,001 | 64 | at most 400, the cap set to the total | met; the cap is 64 |
| Engine `tier1` package time, median of three | 6.0 s | 9.4 s | at most 40 s | met |
| Git processes of any one verb call | per call below | no call higher | no call above its before figure | met |
| Git processes, sum over the calls both sides make | 1,055 | 1,024 | at least 40 percent lower | **missed**: 2.9 percent lower, 633 needed |
| Git processes, pull's fast-forward case | 9 | 9 | at most 10 | met |

- The time target was met on the before side too.
  The 155.3 s of [fabric-core-remeasure-2026-12-01.md](fabric-core-remeasure-2026-12-01.md) was read at `67f6a9c60`,
  before the narrow tests were replaced, in another session.
- The ranges of the two sides' times overlap, and the load was high, so the medians show no change in either direction.
- Over the shared calls some git commands fell, `merge-base`, `branch` and `config` the most,
  while `rev-list` and `for-each-ref` rose, so the sum barely moved.

## Lines

All lines of the non-test `.go` files of each package, from `git grep -c ''` at each commit.

| Package | `0e4f21e36` | `42172d7c2` | `dd91b43a0` |
|---|---|---|---|
| `internal/fabricengine` | 34,584 | 34,723 | 31,313 |
| `internal/fabriccore` | 12,874 | 12,874 | 14,016 |
| `internal/fabriclayout` | 2,297 | 2,297 | 2,298 |
| `internal/fabriccli` | 4,930 | 4,930 | 4,931 |
| The four fabric packages | 54,685 | 54,824 | 52,558 |
| `internal/gitrepo` | 4,305 | 4,399 | 6,541 |
| `internal/dotgit` | 589 | 589 | 589 |
| `internal/gitexec` | 675 | 675 | 675 |
| Net growth of the three git client packages from `0e4f21e36` | 0 | 94 | 2,236 |
| Fabric with that growth | 54,685 | 54,918 | 54,794 |

The growth of `internal/gitrepo` by commit, as added less removed lines:

| Commit | Lines | Subject |
|---|---|---|
| `ef009db5d` | 1,321 | fabric's git-output parsers move into `internal/gitrepo` typed reads |
| `80ad14428` | 491 | every fabric verb runs through the runner registry |
| `9a14cf816` | 273 | the farm over a private network, unrelated to fabric |
| `dd4433edc` | 73 | landed runs' records kept in archive tags, unrelated to the redesign |
| `13a9cfabe` | 57 | one snapshot reader |
| `762fdbfba` | 21 | the first broad tests |

Leaving the two unrelated commits out would still leave fabric at 54,448.

## Tests and builder calls

- Top-level tests are the `func Test` lines of `internal/fabricengine`'s test files, `TestMain` among them:
  466 at `0e4f21e36`, 19 at `42172d7c2` and 24 at `dd91b43a0`.
- Builder calls are the total `TestEngineTests_StayWithinTheBuilderCallCap` counts.
  The 2,001 of `0e4f21e36` was the test's cap there and was not run again.
  The 64 of `dd91b43a0` is read from the test's failure message with `builderCallCap` set to 0 for one uncommitted run.

## Time

Each run was `lym gate test --wait --tier 1 --no-carry ./internal/fabricengine -- -count=1`.
The first three ran without `--host local`, and two of them went to the farm host septim.
Those two were run again on neve with the flag, and every later run carried it.
The before side ran on a detached checkout of `42172d7c2` in the same worktree.
A package time is its `ok` line; the wall is the tier's, build and vet included, slot wait excluded.

| Order | Side | Host | Start | neve load at call start and end | Slot wait | Wall | Package time |
|---|---|---|---|---|---|---|---|
| 1 | before | neve | 12:59:26 | 45.55, 45.22 | 50.4 s | 9.4 s | 6.82 s |
| 2 | landed | septim | 13:00:34 | 44.29, 41.35 | 1.6 s | 8.0 s | 2.45 s |
| 3 | before | septim | 13:00:47 | 41.35, 39.92 | 1.4 s | 7.2 s | 1.38 s |
| 4 | landed | neve | 13:01:27 | 32.46, 32.27 | 0.0 s | 19.9 s | 18.33 s |
| 5 | before | neve | 13:01:50 | 32.27, 32.81 | 28.2 s | 6.2 s | 4.38 s |
| 6 | landed | neve | 13:02:27 | 33.23, 35.94 | 32.3 s | 11.1 s | 9.37 s |
| 7 | before | neve | 13:03:17 | 34.27, 33.02 | 6.0 s | 7.5 s | 6.03 s |
| 8 | landed | neve | 13:03:34 | 32.46, 30.10 | 0.0 s | 6.3 s | 4.51 s |

| Side, neve only | Package times | Median |
|---|---|---|
| Before (`42172d7c2`) | 6.82, 4.38, 6.03 s | 6.03 s |
| Landed (`dd91b43a0`) | 18.33, 9.37, 4.51 s | 9.37 s |

- Septim, another host, outside the medians: 1.38 s before and 2.45 s landed.
  Its load was not recorded; the load beside its rows is neve's.
- Every run passed: 53 tests on the before side and 67 on the landed side, none failed or skipped.
- The load is the one-minute figure of `/proc/loadavg` on a machine of 12 threads.
  A reading at call start comes before the slot wait.

## Git processes per verb call

### Method

One counting run per side on neve:

```
FABRICENGINE_TRACE2_ROOT=<dir> lym gate test --wait --tier 1 --no-carry --host local \
    ./internal/fabricengine -- -count=1 -parallel=1
```

With that variable set, each verb call a broad test makes writes git's trace2 events to a directory of its own,
and the tests run one at a time.
The landed run started at 13:03:45 (load 28.09, 24.08 at its end), the before run at 13:03:59 (23.03, 19.65).

A call's figure is the trace2 files in its directory whose session id has no `/`, which are the top-level processes,
less those that record the `LYM_FIXTURE_GIT` marker (13 before and 38 landed).
A detached child of a call inherits the directory, so its git processes count toward the call.
Every process traced on either side had written its exit event.
The files were read by this `jq -n -r` filter, which prints one row per file:

```jq
reduce inputs as $event (
  {};
  .[input_filename] |= (
    . // {top: true, fixture: false, exited: false, name: "", worktree: "", argv: ""}
    | if ($event.sid | contains("/")) then .top = false else . end
    | if $event.event == "def_param" and $event.param == "LYM_FIXTURE_GIT" then .fixture = true else . end
    | if $event.event == "exit" or $event.event == "atexit" then .exited = true else . end
    | if $event.event == "cmd_name" then .name = $event.name else . end
    | if $event.event == "def_repo" and .worktree == "" then .worktree = $event.worktree else . end
    | if $event.event == "start" then .argv = ($event.argv | join(" ")) else . end
  )
)
| to_entries[]
| [(.key | sub("/[^/]*$"; "")), .value.top, .value.fixture, .value.exited,
   .value.name, .value.worktree, .value.argv]
| @tsv
```

### The two sides' calls

Each side ran its own tests.
The landed side's tests add cases and keep the before side's, so 91 calls are made on both sides:
77 that start git and 14 that start none.
In `TestRecordsWriteLock_MergeInRecordsTheStartsLandedWhileItWaited` the landed test makes a refused `MergeIn` first,
so its second call is compared with the before side's first.

Five calls exist on the landed side alone and are outside the sum:

| Test and subtest | Call | Landed |
|---|---|---|
| `TestDestructionGate…/ParentResetOverATrackedChangeOnARewrittenPathIsRefusedAtDirtiness` | `ResetParentToOrigin` | 2 |
| `TestPushPairAnchored…/ReplaySetsAsideTheCommitOfARunOriginEnded` | `PushPairAnchored` | 33 |
| `TestRecordsWriteLock_MergeInRecordsTheStartsLandedWhileItWaited` | the refused `MergeIn` | 16 |
| `TestTakeOverRun_LandsTheEntryOnATipPushedWhileItsPushWasRejected` | `TakeOverRun` | 74 |
| `TestTeardownLock_TakeOverMovesOntoTheTipPushedWhileItWaited` | `TakeOverRun` | 40 |

Over all 96 calls the landed side starts 1,189.
The landed `TestPushPairAnchored…` also registers a run ledger for the whole test,
so its shared calls do not run under exactly the before side's setup.

### Sum by verb

| Verb | Calls | Before | Landed |
|---|---|---|---|
| `Add` | 2 | 58 | 58 |
| `Checkout` | 2 | 22 | 22 |
| `CheckoutDetached` | 3 | 5 | 5 |
| `Cleanup` | 2 | 19 | 18 |
| `CloneHub` | 5 | 83 | 80 |
| `Commit` | 8 | 91 | 91 |
| `CommitAnchoredPaths` | 2 | 5 | 5 |
| `HandOverTips` | 2 | 47 | 45 |
| `LandingCommits` | 2 | 2 | 2 |
| `Merge` | 4 | 96 | 94 |
| `MergeAbort` | 1 | 1 | 1 |
| `MergeContinue` | 3 | 10 | 10 |
| `MergeIn` | 3 | 57 | 56 |
| `Prune` | 3 | 7 | 7 |
| `Pull` | 5 | 72 | 68 |
| `PushPairAnchored` | 11 | 239 | 229 |
| `PushPrimeCodeTip` | 2 | 20 | 19 |
| `Reconcile` | 2 | 11 | 9 |
| `ReconcileOrigin` | 4 | 25 | 23 |
| `Remove` | 5 | 105 | 102 |
| `ResetPairCode` | 1 | 1 | 1 |
| `RestoreDetached` | 3 | 7 | 7 |
| `TakeOverRun` | 2 | 72 | 72 |
| Together, the calls that start git | 77 | 1,055 | 1,024 |

27 of those calls start fewer processes on the landed side, 50 the same number and none more.

### Sum by git command, over the shared calls

| Command | Before | Landed |
|---|---|---|
| `branch` | 37 | 12 |
| `merge-base` | 75 | 51 |
| `config` | 44 | 33 |
| `show` | 6 | 0 |
| `remote` | 34 | 32 |
| `switch` | 6 | 5 |
| `rev-list` | 99 | 113 |
| `for-each-ref` | 47 | 64 |
| `cat-file` | 12 | 17 |
| `checkout` | 6 | 7 |
| `ls-tree` | 12 | 13 |
| `fetch` | 124 | 124 |
| `diff` | 95 | 95 |
| `ls-remote` | 66 | 66 |
| `rev-parse` | 64 | 64 |
| `status` | 62 | 62 |
| Every other command, each unchanged | 266 | 266 |
| Together | 1,055 | 1,024 |

### Pull's fast-forward case

It is the first `Pull` of `TestPull_…/PairFastForwardsBothSidesThenRefusesARewoundBranch`,
and it starts 9 processes on each side, of the same commands:

| Side of the pair | Processes |
|---|---|
| Records | `fetch --prune` of every branch, `fetch`, `pull --ff-only` |
| Code | `fetch --prune` of every branch, `fetch`, `status` twice, `merge-base --is-ancestor`, `reset --hard` |

Each side of the pair fetches twice.
The target of at most 10 assumed one fetch on each side; the case meets it with a different mix.

### Fetches per side of pull and push

Top-level `fetch` processes, by the repository each ran in.
Every call both sides make fetches the same number of times before and landed.
`Bolt` is the hub's board repository.

| Test and subtest, call | Code | Records | Bolt |
|---|---|---|---|
| `TestPull_…/PairFastForwards…`, `001-Pull` | 2 | 2 | 0 |
| `TestPull_…/PairFastForwards…`, `002-Pull` | 2 | 2 | 0 |
| `TestPull_…/PrimeReanchors…`, `003-Pull` | 2 | 0 | 0 |
| `TestPull_…/PrimeReanchors…`, `004-Pull` | 2 | 0 | 0 |
| `TestRemoteRefsLock_…`, `001-Pull` | 2 | 2 | 0 |
| `TestPushPairAnchored…/LandsBothSidesAndReplays…`, `002` | 0 | 2 | 2 |
| `TestPushPairAnchored…/CodeBranchOriginMoved…` | 4 | 2 | 0 |
| `TestPushPairAnchored…/OriginDecliningThePush…` | 10 | 0 | 0 |
| `TestPushPairAnchored…/RecordsBranchWithAnotherAnchor…` | 0 | 2 | 2 |
| `TestPushPairAnchored…/RecordsSideOverAnUncommittedChange…` | 0 | 2 | 2 |
| `TestPushPairAnchored…/ReplayConflict…` | 0 | 2 | 2 |
| `TestPushPairAnchored…/ReplaySetsAside…`, landed only | 0 | 2 | 2 |
| `PushPrimeCodeTip`, `005` of the landing test of `TestMerge_…` | 4 | 0 | 0 |

Every other `Pull`, `PushPairAnchored` and `PushPrimeCodeTip` call fetches nothing on either side.

### Every shared call

Each entry is the call's number and verb, then the before and the landed figure.

| Test and subtest | Calls, before → landed |
|---|---|
| `TestAdd_…/RollsBackAFailedAddOfAPairOriginHolds` | 001 `Add` 30 → 30 |
| `TestAdd_…/WiresThePairAndHooksWhereGlobalConfigPoints` | 001 `Add` 28 → 28 |
| `TestCheckoutAndDetach_…` | 001 `Checkout` 8 → 8; 002 `Checkout` 14 → 14; 003 `CheckoutDetached` 1 → 1; 004 `CheckoutDetached` 2 → 2; 005 `RestoreDetached` 5 → 5; 006 `RestoreDetached` 1 → 1; 007 `CheckoutDetached` 2 → 2; 008 `RestoreDetached` 1 → 1 |
| `TestCloneHub_…` | 001 `CloneHub` 17 → 16; 002 16 → 15; 003 1 → 1; 004 11 → 11; 005 38 → 37 |
| `TestCommit_…` | 001 `Commit` 16 → 16; 002 `WeftSHAForWarpSHA` 0 → 0; 003 `Commit` 11 → 11; 004 9 → 9; 005 13 → 13; 006 4 → 4; 007 6 → 6; 008 `CommitAnchoredPaths` 3 → 3; 009 2 → 2; 010 0 → 0 |
| `TestDestructionGate…/ForcedRemoveOfAWorktree…` | 001 `Remove` 5 → 5 |
| `TestDestructionGate…/RemoveOverAnUntrackedFileGoesThroughWithForce` | 001 `Remove` 25 → 24 |
| `TestDestructionGate…/RemoveOverAnUntrackedFileIsRefusedWithoutForce` | 001 `Remove` 1 → 1 |
| `TestDestructionGate…/ResetOverTrackedChanges…` | 001 `ResetPairCode` 1 → 1 |
| `TestDestructionGate…/ResetOfThePrimeCheckout…` | 001 `ResetPairCode` 0 → 0 |
| `TestDestructionGate…/UnwireOfAJunction…` | 001 `UnwireJunctions` 0 → 0 |
| `TestMerge_…/AConflictingPair…` | 001 `Merge` 24 → 23; 002 `MergeIn` 19 → 19; 003 `MergeContinue` 2 → 2; 004 `MergeAbort` 1 → 1; 005 `MergeContinue` 4 → 4; 006 `MergeIn` 19 → 19; 007 `MergeContinue` 4 → 4; 008 `Merge` 25 → 24 |
| `TestMerge_…/HandsOverTheUnpushedTips…` | 001 `Merge` 24 → 24; 002 `HandOverTips` 26 → 25 |
| `TestMerge_…/LandsThePairAndPushesOnlyTheLandingTip` | 001 `Merge` 23 → 23; 002 `LandingCommits` 1 → 1; 003 `PushPrimeCodeTip` 8 → 7; 004 `LandingCommits` 1 → 1; 005 `PushPrimeCodeTip` 12 → 12; 006 `PrimeCodeRefusalStands` 0 → 0; 007 `ClearPrimeCodeRefusal` 0 → 0; 008 `PrimeCodeRefusalStands` 0 → 0 |
| `TestMerge_…/PushesTheTipTheLastTransitionNames…` | 001 `HandOverTips` 21 → 20 |
| `TestPairPushLock_…` | 001 `PushPairAnchored` 23 → 21 |
| `TestPruneAndCleanup_…` | 001 `Prune` 2 → 2; 002 `Prune` 2 → 2; 003 `Prune` 3 → 3; 004 `Cleanup` 1 → 1; 005 `Cleanup` 18 → 17 |
| `TestPull_…/PairFastForwardsBothSidesThenRefusesARewoundBranch` | 001 `Pull` 9 → 9; 002 `Pull` 15 → 14 |
| `TestPull_…/PrimeReanchorsOnARewrittenOrigin…` | 001 `Commit` 16 → 16; 002 `Commit` 16 → 16; 003 `Pull` 24 → 23; 004 `Pull` 18 → 16 |
| `TestPushPairAnchored…/AuthRefusalOnOrigin…` | 001 `PushPairAnchored` 19 → 18 |
| `TestPushPairAnchored…/CodeBranchOriginMoved…` | 001 25 → 24 |
| `TestPushPairAnchored…/CodeBranchOriginRewound…` | 001 16 → 15 |
| `TestPushPairAnchored…/LandsBothSidesAndReplays…` | 001 23 → 21; 002 36 → 34 |
| `TestPushPairAnchored…/OriginDecliningThePush…` | 001 42 → 41 |
| `TestPushPairAnchored…/RecordsBranchWithAnotherAnchor…` | 001 11 → 11 |
| `TestPushPairAnchored…/RecordsSideOverAnUncommittedChange…` | 001 17 → 17 |
| `TestPushPairAnchored…/ReplayConflict…` | 001 22 → 22 |
| `TestPushPairAnchored…/UnreachableOrigin…` | 001 5 → 5 |
| `TestPushPairAnchored…/HeldTeardownLock…` | 001 0 → 0 |
| `TestReconcile_…/RepairsLocalDriftAndConverges` | 001 `Reconcile` 7 → 6; 002 `Reconcile` 4 → 3 |
| `TestReconcile_…/SettlesBranchesAgainstOrigin` | 001 `ReconcileOrigin` 2 → 2; 002 9 → 8; 003 2 → 2; 004 12 → 11 |
| `TestRecordsWriteLock_…` | `MergeIn` 19 → 18 |
| `TestRemoteRefsLock_…` | 001 `Pull` 6 → 6 |
| `TestRemove_…/OriginUnreachable` | 001 `Remove` 27 → 26 |
| `TestRemove_…/WithRemote` | 001 `Remove` 47 → 46 |
| `TestRequiredSeams_…` | 001 `UpstreamRunUnfinished` 0 → 0; 002 `ReturnToPreviousTransition` 0 → 0; 003 `Pull` 0 → 0; 004 `Add` 0 → 0 |
| `TestTakeOverRun_MovesARun…/RefusesAReAnchoredRecordsBranch…` | 001 `TakeOverRun` 24 → 24 |
| `TestTakeOverRun_MovesARun…/RefusesOnAHeldTeardownLock…` | 001 `TakeOverRun` 0 → 0; 002 0 → 0; 003 48 → 48 |

## Machine

```yaml
machine: AMD Ryzen AI 7 445 w/ Radeon 840M, 12 threads, 30 GB, neve
os: Linux 7.0.0-31-generic (Ubuntu)
go: go1.26.8 linux/amd64
git: 2.53.0
gate: slots 2, tier1 parallel 4, -parallel=12
date: 2026-12-03, 12:59 to 13:05
```

## Limits

- Three runs a side under a load of about three times the thread count; one side's own runs differ by up to four times.
- One counting run per side.
- The process figures cover the cases the broad tests fix, not every way a verb is called.
