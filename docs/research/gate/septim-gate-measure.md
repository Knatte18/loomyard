# Tier1 and tier2 on Septim against Neve, 2026-11-29

```yaml
date: 2026-11-29
commit: 997ccc9a3
by: septim-gate-measure, darn writer on claude-sonnet-5-5
status: acted-on
outcome: >-
  the gate farm was built for Septim (`8cc33e0e4`, `farm-core-connect`; `9bcd3c373`, `farm-tier-run`),
  and its start probes refuse mirrored networking (`abfd2cdc9`, `farm-start-probes`).
```

Measures what [septim-farm-study](septim-farm-study.md) left open: how fast Septim's WSL2 runs `tier1` and `tier2`.
Nothing was built.

## Verdict

**Worth building, from these numbers, with WSL2 on NAT networking.**

- `tier1` with an empty build cache took 136 s on an idle Septim.
  Neve's runs with a warm build cache had a median of 237 s, and of 170 s when at most two other runs overlapped them.
- `tier2` with an empty build cache took 80 s, against Neve medians of 100 s and 82 s.
  The gain per run is small; sending it away mainly frees a Neve slot.
- Sending the tree takes under 2 s.
- Mirrored networking must not be used: it made `tier1` take 725 s.

The numbers do not show how much faster Septim is core for core, since the two machines were not measured alike.
See [How comparable the figures are](#how-comparable-the-figures-are).

## Method

- Tree: commit `507ccbd61`, sent as `git archive` over SSH into `/dev/shm/septim-gate-measure` on Septim.
  No checkout was made there.
- Septim: 16 cores, 30 GB, WSL2, Go 1.26.8, git 2.43.0, tmux 3.4.
  Idle apart from the run itself.
- Neve: 12 threads, 30 GiB, Go 1.26.8, git 2.53.0.
- Commands: those of Neve's own whole-tree runs, taken from its run records, with the hub's tier environment (`-p=4`, `GOMAXPROCS=4`).
  `tier1` runs `go vet ./...` first.
- Each Septim tier had its own `GOCACHE` in the tmpfs, empty before the cold run and kept for the warm run.
- CPU time is user plus system time from `/usr/bin/time`.
- `LYM_PREBUILT_LYM` was not set on Septim.
- No measurement run was made on Neve, by the operator's decision.
  The Neve figures come from its existing run records of 2026-11-28 and 2026-11-29.

## Septim, NAT networking

| Run | Wall s | CPU s (user + sys) | Packages answered `(cached)` | Result |
|---|---|---|---|---|
| `tier1` cold | 135.6 | 819.3 (585.3 + 234.0) | 0 of 83 | 52 failed, 5175 passed, 2733 skipped |
| `tier1` warm | 17.7 | 40.3 (18.8 + 21.5) | 81 of 83 | the same counts |
| `tier2` cold | 80.3 | 185.4 (150.3 + 35.0) | 0 of 10 | 0 failed, 305 passed, 1368 skipped |
| `tier2` warm | 1.0 | 2.8 (1.5 + 1.3) | 10 of 10 | the same counts |

**The warm runs measure Go's test-result cache, not test speed.**
They repeat an unchanged tree on the same `GOCACHE`, so almost no test ran.
The two packages `tier1` warm did not answer from the cache are the two that failed.
Do not compare these rows with a Neve run, which tests a changed tree.

| Other figure | Value |
|---|---|
| Tar transfer of the tree (104 MB, 6623 files) | 1.4 s and 1.7 s, two transfers |
| `tier1` build cache after the cold run | 2.3 GB |
| `tier2` build cache after the cold run | 584 MB |
| `go build ./cmd/lym` on the warm `tier1` cache | 1.8 s wall, 2.6 CPU s |
| Load average during `tier1` cold | 0.0 before, 6.6 after (1-minute) |

## Neve, from run records

These are whole-tree runs that passed, with a warm build cache.
No run log among them holds a `(cached)` line, so their tests ran.
CPU time and load average are not recorded.
The load each run met is given as the number of other tier runs on the machine that overlapped it.

| Runs | `tier1` count | `tier1` median wall s | `tier2` count | `tier2` median wall s |
|---|---|---|---|---|
| All, 2026-11-28 and 29 | 119 | 237 | 119 | 100 |
| At most 2 overlapping runs | 20 | 170 | 30 | 82 |
| 9 or more overlapping runs | 51 | 344 | 19 | 125 |
| 2026-11-29 only | 19 | 198 | 20 | 97 |

The median run overlapped 8 other runs for `tier1` and 4 for `tier2`.
The fastest took 101 s for `tier1` and 62 s for `tier2`.

Single runs near the measured commit:

| Run (2026-11-29) | Wall s | Overlapping runs |
|---|---|---|
| `tier1` 11:58, landing the measured commit | 201 | 5 |
| `tier1` 12:12 | 292 | 6 |
| `tier2` 12:17 | 98 | 6 |

Two one-off `uptime` readings show Neve's load that day: a 1-minute average of 27.7 at 12:08 and 23.7 at 12:44.

## Per package, with tests running

Septim's cold run against the median of Neve's passed runs of 2026-11-29, elapsed seconds per package.

| Tier | Package | Neve | Septim |
|---|---|---|---|
| `tier1` | `internal/fabricengine` | 160.3 | 85.4 |
| `tier1` | `internal/loomcli` | 49.4 | 31.7 |
| `tier1` | `internal/gatecli` | 30.8 | 34.1 |
| `tier1` | `internal/fabriccli` | 26.5 | 14.5 |
| `tier1` | `internal/battencli` | 20.4 | 9.6 |
| `tier2` | `internal/loomcli` | 89.2 | 59.8 |
| `tier2` | `internal/reedcli` | 52.2 | 38.9 |
| `tier2` | `internal/reedengine` | 35.4 | 15.3 |

## How comparable the figures are

In Septim's favour:

- It ran one tier at a time on an idle machine, while Neve's runs shared the machine with agents and other slots.

Against Septim:

- Its cold runs compiled everything, and Neve's runs had a warm build cache.
- Without `LYM_PREBUILT_LYM`, each test binary that needs `lym` builds it itself.
  The test files of 14 packages import the helper that does so; one such build cost 2.6 CPU s on a warm cache.
- `-p=4` and `GOMAXPROCS=4` are sized for Neve, and Septim's load stayed far below its 16 cores.

## Failures and skips under NAT

All 52 failed test entries in `tier1`, subtests included, have one cause: `jq` is not installed on Septim.

| Package | Failed top-level tests |
|---|---|
| `tools/forkaudit` | `TestForkauditPlanSection`, `TestForkauditRefusals`, `TestForkauditReport`, `TestForkauditTraceCrossCheck` |
| `tools/retro` | `TestRetroScript_WritesTheFiguresOfEachRun` |

`tier2` had no failure on tmux 3.4.

Septim skipped three `tier1` entries that Neve runs, because its git 2.43.0 is below the 2.45 that reftable needs:
`TestListWorktrees_RelativeGitdirMatchesGit`, `TestOtherWorktrees/reftable_backend_falls_back_to_git`
and `TestSnapshotReader_RefStorage/Reftable`.

## Mirrored networking

The first attempt ran with WSL2 on mirrored networking.

| Run | Wall s | CPU s (user + sys) | Result |
|---|---|---|---|
| `tier1` cold | 725.0 | 679.2 (487.8 + 191.4) | 54 failed, 5173 passed, 2733 skipped |
| `tier1` warm | cut after about 430 | not obtained | WSL2 was shut down to change the networking mode |

Under mirrored networking a TCP connect to a closed localhost port hung until its timeout instead of being refused.
After the change to NAT the same connect was refused in 2 ms.
Tests that point git at an unreachable origin therefore waited on the network, not on the CPU.
The two failures beyond the `jq` ones were `TestSpawnStatusPush` and its subtest in `internal/fabricengine`.

| Test | Mirrored s | NAT s | Neve median s |
|---|---|---|---|
| `TestPushFailureClasses` | 241.9 | 2.9 | 7.8 |
| `TestPushOwedForCatchUp` | 240.8 | 0.9 | 1.9 |
| `TestReconcileOrigin_Judge` | 180.7 | 0.9 | 3.2 |
| `TestAnchorChange` | 136.7 | 28.9 | 43.5 |
| `TestSpawnStatusPush` | 122.4 (failed) | 2.3 | 0.4 |
| `TestOutcomeClassOf` | 120.1 | 0.1 | 0.2 |
| `TestHubCatchUp` | 61.4 | 1.5 | 4.5 |
| `TestPushPairAnchored_PushesBothSidesRetriesAndReportsEachSide` | 60.9 | 1.1 | 2.7 |
| `TestPusherDeps_BoardPushCommitsTheBoardWrite` | 60.3 | 0.3 | 0.8 |
| `TestPushPrimeCodeTip` | 60.2 | 0.2 | 0.7 |
| `TestIsTransportFailure_RealGit` | 60.1 | 0.04 | 0.09 |
| `TestRunRule` | 60.0 | 0.01 | 0.01 |
| `TestCleanupVerb_RefusesOutsideThePrimeThenListsAndThenRemovesEverySeededLeftover` | 41.2 | 1.2 | 3.7 |

## Open points the numbers do not settle

- **A changed tree on a warm cache.**
  This is the normal case for a farm that keeps its cache in RAM, and it was not measured.
- **Concurrent runs.** Septim's slot count and its times under two or more runs are unknown, as is the effect of a higher `-p`.
- **Staying up.** No night idle, unattended restart or sleep was tried.
  A WSL2 shutdown empties `/dev/shm`, so a RAM build cache is lost with it.
- **NAT and reaching Septim.** SSH worked after the change.
  Whether it keeps working across restarts was not tried; the study expects a port forward that must be refreshed.
- **Machine setup.** `jq` is missing, and Septim's module cache lacked modules the tree needs.
- **Isolation.** The run did not test that nothing of the tree leaves WSL2.
- **Other callers.** Whether OSL-1046 reaches Septim, and whether the C# work hubs build on Linux.

## Left behind

- Septim: `/dev/shm/septim-gate-measure` was deleted.
  `go mod download` grew `~/go/pkg/mod` from 173 MB to 233 MB, and that stays.
- Neve: `/home/knatte/.cache/septim-gate-measure` (655 MB) is the build cache of an aborted run and can be deleted.
