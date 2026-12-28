# Measured: six choices about fabric's pull, flags, commit pairs, merge, status and exclude list

```yaml
date: 2026-12-28
commit: b546bae8d
by: cuts-fabric-choices, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:cuts-fabric-choices | b546bae8d, 1113bfe1e | 40,232 → 40,209 | 56,285 → 57,523 | 54,064 → 55,308 | 768.0 → 781.9 | 56.4 → 86.8 | 104,021 → 103,885 | `fabric status` 0.674 → 0.117 s | `fabric status` 177.5 → 43.3 MB | `fabric status` 7 → 9 | 21.5 to 59.4 | `fabric status` takes 83 % less CPU and 76 % less memory. The binary is 136 KB smaller, and 23 fewer tests run. The price is about 1,240 more processes in the tests and one git process for each read of a checkout's changes. The other reason: five features are gone that nobody has to keep working. |

## What was cut

| Part | Commit | What is gone |
|---|---|---|
| 1 | `3328eae7b` | `lym fabric pull --hub` |
| 2 | `a883e1256` | `--force` of `lym fabric cleanup`, `--squash` and `-m` of `lym fabric merge` |
| 3 | `2564019cc` | the stored index of commit pairs; a pull, its last reader, keeps the pairs in memory |
| 4 | `310a0433d` | the records side of a merge, with its fetch |
| 5 | `1f5ce4a28` | the second way to read a checkout's changed files |
| 6 | `1113bfe1e` | the rewrite of a hub's own `fabric.warp_exclude`; its list is added to the shipped one |

They take out 916 lines of production code net and 297 lines of tests, comments and blank lines included.

**The fetch of part 4.**
Nothing was found that relies on a merge refreshing the tracking refs of the records branches.
The reads that name origin's state "as last fetched" are of runs another machine owns, or of the pair's own pushed tips.
The first follow the fetch of a reconcile, a pull or a takeover, and the second the pair's own push, which writes the ref.
This was read from the code, not tried.

## Part 5 by itself

`WorktreeChangedFiles` and `UntrackedFiles` now ask git, so each call starts one process,
and more only when the checkout holds an untracked nested repository.

**`lym board` verbs**, counted with `strace` on the builds of `310a0433d` and `1f5ce4a28`.
Each verb ran in a sandbox, with pushes off and without the background pusher a write starts:

| Verb | Processes before | Processes after | Extra |
|---|---|---|---|
| `list`, `get`, `find`, `prune` | 1 | 1 | 0 |
| `rerender` | 5 | 6 | 1 |
| `upsert`, `upsert-batch`, `set-deps`, `rename`, `remove` | 7 | 9 | 2 |
| `sync` | 14 | 14 | 0 |

- A write reads the changed files once to commit them and once before it appends its event.
- `sync` has no network in the sandbox and was ended after 60 seconds, so its count covers only what ran until then.

**A dobby pass**, read from the code and not run:

- A tick that pulls nothing starts none.
- The pull of the board starts one, and at most three when the board moves under it.
  The dobby pulls at most once in five minutes.
- Each event it records starts one.
- The pusher of the board starts one each time it asks whether the board is ahead.

**The exception is a board replay by entry**, which starts one more for each commit it replays.
Each such commit already starts processes of its own.
The newest 3,000 entries of this hub's board reflog hold no replay.

No ordinary command starts more than a handful, so the part was made.

**Time.**
The fall of `fabric status` is put down to this part, since no other part touches what that verb reads.
It was not timed between the two builds of this part alone.
In the sandbox of the count, a board write took 5 to 8 seconds after and 20 to 31 before.
That is one traced run each over a cold copy of the board, so it is context and no figure.

The binary went from 103,901 to 103,889 KB with this part, which is no effect.

## Tests that are gone

59 names are gone and 36 are new.
One new top-level test covers new behaviour: `TestWarpExcludePathsAddsTheHubsListToTheShippedOne`, with three cases.

Renamed, with the same checks:

- `TestBoltAndHubPullFlows` is now `TestBoltPullFlow`, with 25 of its cases.
- `TestCommitFlow/UnbornWarpRecordsNothing` is now `/WeftLandedOnAnUnbornWarp`,
  and `/WeftNoOpRecordsNothing` is `/WeftNoOpLandsTheWarpSideAlone`.
- `TestPullFlow/Rebuild` is now `/PairsAreReadBeforeAnyReset`, `/RebuildFailure` is `/PairsReadFailure`,
  and `/EmptyIndexResets` is `/NoPairResets`.

They tested only removed code:

- The pull of the whole hub:
  `TestCommand_PullHub` with its cases `DirtyPrimeStopsAndFailsTheVerb` and `RunsOnceTheHolderReleases`,
  and these 14 cases of `TestBoltAndHubPullFlows`:
  `ABeamWithNoUpstreamIsNotPulled`, `AFailedBoardPullStillListsThePrime`, `AProbedBeamWithAnUpstreamIsPulled`,
  `AnUnreadableBeamGetsNoActionAndTheNextIsProbed`, `AnUnreadableBeamListEnds`,
  `HubVerdict_BeamWithAFailedProbe`, `HubVerdict_EachSideMovedOrCurrent`,
  `HubVerdict_FailedPullsAndAWarningOnACurrentPair`,
  `HubVerdict_SkippedBoardAndRecordsLeftBehindWithAWarning`, `HubVerdict_SkippedGit`,
  `SkipGitListsNoPrimePull`, `SkipGitProbesAndPullsNoBeam`, `TheBoardPullIsListedFirst` and `ThenThePrimePull`.
- The write of the index after a commit and after a branch switch:
  `TestCommitFlow/WeftCommitRecorded`, `TestCommitFlow/CorrespondenceFailed`
  and `TestCheckoutFlow/RefreshFailedLeavesTheSwitch`.
  `TestCheckoutFlow/Switched` is new and holds the end of a switch.
- The records side of a merge: `TestMergeLifecycleFlows/Abort/TheRecordsSideIsReadBeforeTheReset`
  and `/RecordsSideLanded`.
- The rewrite of a hub's list: `TestAddTemplateExcludePaths` with its cases `NoOwnList`, `OwnListHoldsEveryPath`,
  `OwnListIsNull`, `OwnListIsTilde` and `OwnListLacksPaths`.

## Spread

Gate calls:

| Call | Side | CPU s | Wall s | Processes | Git calls | Tests |
|---|---|---|---|---|---|---|
| 1798453171766804804-3818845 | before | 768.0 | 56.4 | 56,285 | 54,064 | 40,232 |
| 1798455084622088471-700814 | after | 781.9 | 86.8 | 57,523 | 55,308 | 40,209 |

- Each side ran once, passed all but 58 skipped tests and failed none.
- The names were compared with each counted once.
  The after side ran `internal/hubforge` a second time by itself, since it had passed its cost baseline,
  so a comparison that counts how often a name occurs shows its 55 tests as new.
- `internal/fabriccli` starts 98 fewer processes and `internal/landingshed` 86 fewer.
  `internal/beamcli` starts 229 more, `internal/battencli` 218, `internal/configcli` 167, `internal/boardengine` 155
  and `internal/loomcli` 115.
  The rise is put down to part 5, the one part that adds a process.

Commands, 15 timed runs of each build in turn, each cell the median with the lowest and highest in parentheses:

| Command | CPU s before | CPU s after | Peak memory MB before | Peak memory MB after |
|---|---|---|---|---|
| `version` | 0.042 (0.026–0.067) | 0.038 (0.024–0.067) | 41.3 (40.2–42.8) | 41.9 (40.9–42.7) |
| `--help` | 0.042 (0.027–0.049) | 0.038 (0.028–0.054) | 40.9 (39.0–41.6) | 41.7 (40.4–43.1) |
| `board list` | 0.492 (0.299–0.623) | 0.415 (0.279–0.651) | 47.9 (47.1–50.9) | 48.7 (47.7–50.9) |
| `config gate --resolved` | 0.059 (0.042–0.096) | 0.054 (0.041–0.079) | 43.3 (42.4–44.9) | 43.6 (41.7–45.5) |
| `quarry toc internal/gatecli` | 0.942 (0.846–1.085) | 0.966 (0.871–1.014) | 80.9 (76.7–83.9) | 81.4 (73.7–85.2) |
| `loom peers` | 0.942 (0.364–1.558) | 0.946 (0.391–1.498) | 101.5 (74.2–104.9) | 102.5 (75.3–104.3) |
| `loom lint-limits` | 1.211 (0.953–1.754) | 1.318 (0.970–1.580) | 253.7 (207.5–298.0) | 253.9 (208.7–315.5) |
| `fabric status` | 0.674 (0.533–0.947) | 0.117 (0.094–0.142) | 177.5 (176.6–178.4) | 43.3 (41.9–44.7) |

- Every command exited 0.
  All but `fabric status` started as many processes with either build.
- The two builds gave the same `fabric status` answer in a clean pair.
- The load was high, but the runs of `fabric status` before and after do not overlap.
