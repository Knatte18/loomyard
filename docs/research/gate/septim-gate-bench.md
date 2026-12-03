# Tier0, tier1 and tier2 on Septim with all cores and honest warm runs, 2026-11-29

```yaml
date: 2026-11-29
commit: 37f70891c
by: septim-gate-bench, darn writer on claude-sonnet-5-5
status: acted-on
outcome: >-
  the gate farm was built to run tiers on Septim (`9bcd3c373`, `farm-tier-run`),
  and `TestFailBatch` no longer needs a git checkout (`bb240857e`, `webster-test-fixes`);
  concurrent runs there are still unmeasured.
```

Closes two gaps in [septim-gate-measure](septim-gate-measure.md):
its warm runs were answered from Go's test-result cache, and it used about 6 of Septim's 16 hardware threads.
Every run here is on Septim.
Neve figures come from Neve's existing run records.

## Findings

- With a warm build cache, a changed tree and all cores, `tier1` took 85 s on Septim (run 5).
  Neve's recorded whole-tree runs have a median of 235 s, and of 170 s when at most two other runs overlapped them.
- All cores (`-p=16`) cut a warm `tier1` run from 82 s to 69 s against `-p=4` and `GOMAXPROCS=4`, and used 10.1 cores on average against 6.7.
- `internal/fabricengine` sets the floor of warm `tier1`: it ran 65 of the 69 s at all cores, and 65 of the 82 s at four.
- Cold `tier1`, split into steps: `go vet` 21 s, test compilation 9 s, test execution 71 s.
  Test execution is the largest part.
- `tier2` barely uses the machine: 1.3 cores on average with a warm cache.
  `internal/loomcli` alone ran 57 of its 58 s.
- `tier0` took 42 s cold and 17 s warm, and sending the tree took 1.5 to 1.6 s.
- Septim would hold two four-core slots, estimated from average core use; concurrent runs were not measured.
- One test fails on a tree that is not a git checkout (`TestFailBatch`, `tier0`).
  No other run had a failure.

## Method

- Tree: commit `37f70891c` (6631 files, 105 MB as a tar), sent by `git archive` over SSH into `/dev/shm/septim-gate-bench`.
  Each run got a newly extracted tree at the same path.
- Septim: 16 hardware threads, 30 GiB, WSL2 with NAT networking, Go 1.26.8, git 2.43.0, tmux 3.4, jq 1.7.
  The load average was 0.00 before run 1.
  The runs followed each other, so later load readings carry the run before.
- Package lists and the `-skip` list: those of Neve's own whole-tree runs, taken from its run records.
- "All cores" is `GOFLAGS=-p=16` with `GOMAXPROCS` unset.
  `tier1` and `tier2` keep the flags of the hub's tier environment: `-trimpath`, and `-timeout=20m` for `tier1`.
- `tier1` runs `go vet ./...` first, inside the timed command, except in run 4.
- `GOCACHE` sat in the tmpfs.
  A cold run started with an empty one.
  A warm run reused its tier's cache: runs 2, 3 and 5 that of run 1, run 7 that of run 6, run 9 that of run 8.
- Warm runs passed `-count=1`, so every test ran.
- Wall, user and system time are from `/usr/bin/time`.
  Average cores is user plus system time divided by wall time.
- Module downloads: none was needed.
- The prebuilt `lym` binary that Neve's `tier1` and `tier2` runs hand to their tests was not provided,
  so each test binary that needs `lym` built it itself.

## Runs

| Run | What | Wall s | User s | Sys s | Average cores | Packages answered `(cached)` | Failures |
|---|---|---|---|---|---|---|---|
| 1 | `tier1` cold | 116.8 | 890.3 | 298.7 | 10.2 | 0 of 83 | 0 |
| 2 | `tier1` warm | 68.6 | 475.8 | 216.2 | 10.1 | 0 of 83 | 0 |
| 3 | `tier1` warm, `-p=4`, `GOMAXPROCS=4` | 81.8 | 374.4 | 172.6 | 6.7 | 0 of 83 | 0 |
| 4a | `tier1` cold: `go vet ./...` | 20.6 | 237.0 | 32.0 | 13.1 | none run | 0 |
| 4b | then `go test -count=1 -run '^$'` | 9.1 | 105.7 | 18.3 | 13.6 | 0 of 83 | 0 |
| 4c | then the full test run, `-count=1` | 71.3 | 533.6 | 222.6 | 10.6 | 0 of 83 | 0 |
| 4 | the three steps summed | 101.0 | 876.2 | 272.9 | 11.4 | | 0 |
| 5 | `tier1` warm after a one-line change | 85.2 | 701.8 | 243.0 | 11.1 | 0 of 83 | 0 |
| 6 | `tier2` cold | 73.7 | 199.7 | 42.7 | 3.3 | 0 of 10 | 0 |
| 7 | `tier2` warm | 58.1 | 52.3 | 22.0 | 1.3 | 0 of 10 | 0 |
| 8 | `tier0` cold | 42.0 | 474.1 | 122.2 | 14.2 | 0 of 222 | 1 test |
| 9 | `tier0` warm | 16.6 | 147.1 | 74.4 | 13.3 | 0 of 222 | 1 test |

Test entries, subtests included:

| Runs | Passed | Failed | Skipped |
|---|---|---|---|
| `tier1` (1, 2, 3, 4c, 5) | 5231 | 0 | 2733 |
| `tier2` (6, 7) | 305 | 0 | 1368 |
| `tier0` (8, 9) | 32256 | 3 | 1196 |

The change of run 5 appended `const BenchProbe = ""` to `internal/lymdirs/dirs.go`,
a package that 192 of the module's 243 packages depend on.
It added 17 s of wall time and 253 s of CPU time over run 2.

Build cache after a cold run: 2.3 GB for `tier1` (run 1), 584 MB for `tier2`, 1.5 GB for `tier0`.

## Tree transfer

| Before run | 1 | 2 | 3 | 4 | 5 | 6 | 7 | 8 | 9 |
|---|---|---|---|---|---|---|---|---|---|
| Wall s | 1.55 | 1.49 | 1.54 | 1.55 | 1.56 | 1.57 | 1.49 | 1.56 | 1.61 |

Each figure is one `git archive` piped over a new SSH connection into `tar`.

## Slowest packages

Elapsed seconds that `go test` reports per package.
Packages run side by side, so these overlap.

| Run | Slowest | Second | Third |
|---|---|---|---|
| 1 | `fabricengine` 87.9 | `loomcli` 39.4 | `battencli` 34.9 |
| 2 | `fabricengine` 65.0 | `loomcli` 26.0 | `fabriccli` 24.1 |
| 3 | `fabricengine` 65.3 | `gatecli` 30.4 | `loomcli` 21.2 |
| 4c | `fabricengine` 68.6 | `fabriccli` 28.1 | `battencli` 27.7 |
| 5 | `fabricengine` 65.4 | `fabriccli` 24.8 | `loomcli` 24.4 |
| 6 | `loomcli` 58.5 | `reedcli` 35.5 | `reedengine` 11.2 |
| 7 | `loomcli` 57.1 | `reedcli` 34.5 | `reedengine` 10.1 |
| 8 | `cmd/lym` 12.9 | `landingshed` 10.5 | `loomrecipe` 10.0 |
| 9 | `cmd/lym` 10.5 | `loomrecipe` 8.2 | `loomcli` 7.6 |

### The ten slowest of runs 2 and 7

Runs 2 and 7 are the warm all-cores runs of `tier1` and `tier2`.
Elapsed seconds from the `go test -json` logs; a test is a top-level test, its subtests included.
`tier2` has ten packages, so its package list is the whole tier.

| Rank | Run 2 package | s | Run 7 package | s |
|---|---|---|---|---|
| 1 | `internal/fabricengine` | 65.0 | `internal/loomcli` | 57.1 |
| 2 | `internal/loomcli` | 26.0 | `internal/reedcli` | 34.5 |
| 3 | `internal/fabriccli` | 24.1 | `internal/reedengine` | 10.1 |
| 4 | `internal/battencli` | 23.5 | `internal/pairteardown` | 4.2 |
| 5 | `internal/hubreconcile` | 16.7 | `internal/creelcli` | 1.8 |
| 6 | `internal/gatecli` | 14.2 | `internal/testkit/tmuxrec` | 0.4 |
| 7 | `cmd/lym` | 13.5 | `internal/testkit/tmuxkit` | 0.3 |
| 8 | `internal/boardcli` | 12.6 | `internal/standalonegeom` | 0.3 |
| 9 | `internal/creelcli` | 12.5 | `internal/webstercli` | 0.2 |
| 10 | `internal/hubforge` | 11.7 | `internal/fabricengine` | 0.2 |

| Rank | Run 2 test | s | Run 7 test | s |
|---|---|---|---|---|
| 1 | `fabriccli` `TestCommand_HubMutationScenario` | 13.5 | `loomcli` `TestSmokeStatusStrandAcrossDriverSeeds` | 26.6 |
| 2 | `fabriccli` `TestCommand_AdoptRemoteWeftScenario` | 13.3 | `reedcli` `TestSmokeTeardown` | 22.5 |
| 3 | `fabriccli` `TestCommand_MergeScenario` | 13.0 | `reedcli` `TestWatchdogDaemon` | 10.1 |
| 4 | `fabricengine` `TestCloneSingleRepo_FailedSeedPushLeavesNothing` | 12.1 | `reedcli` `TestSmokeLifecycle` | 7.3 |
| 5 | `boardcli` `TestBoardServeScenario` | 11.6 | `loomcli` `TestSmokeStepBootstrapWiring` | 6.5 |
| 6 | `loomshed` `TestVerifyGate_RoundScenario` | 9.8 | `reedengine` `TestOwnWindow_RealTmux` | 5.1 |
| 7 | `fabricengine` `TestAnchorChange` | 9.3 | `reedengine` `TestBindings_StatusBarClicksSelectAndZoomByRangeType` | 5.0 |
| 8 | `creelcli` `TestCreelCLI` | 8.9 | `reedcli` `TestSmokeColdStart` | 4.9 |
| 9 | `gatecli` `TestGateRunner` | 8.4 | `reedengine` `TestRevive_RestartedServerKeepsSpawnOrder` | 4.6 |
| 10 | `boardengine/boardtest` `TestSync` | 8.2 | `loomcli` `TestSmokeRunStandalone` | 4.5 |

## Four-core slots on Septim

**Two, as an estimate from runs 2 and 3; concurrent runs were not measured.**

- A slot at `-p=4` and `GOMAXPROCS=4` used 6.7 cores on average (run 3), not 4:
  the two settings do not cap what a run's processes use together.
  Septim's 16 threads divided by 6.7 is 2.4.
- Two slots ask for 13.4 threads on average.
  Three ask for 20, more than the machine has.
- One run alone at all cores (run 2) finished 13 s sooner than one in a slot (run 3), which took 19% longer.
  Two slots would therefore finish more runs per hour than one run at a time,
  if neither slows the other much.
- The averages hide peaks, and thread contention, memory and the tmpfs under two runs are untested.

## Reading the figures

- **Cold against warm.** An empty build cache cost `tier1` 48 s (run 1 against run 2) and `tier0` 25 s.
- **The split run is not run 1 in pieces.**
  Its steps sum to 101 s against run 1's 117 s, and the cause of the difference was not measured.
  Each is a single sample.
  `go vet` runs first and already compiles dependencies, so the 9 s of step 4b is only what vet left to build,
  not the compile time from an empty cache.
  Step 4b also starts every test binary, with no test selected.
- **More cores, more CPU time.**
  The same warm run took 692 CPU-seconds at all cores and 547 at four.
  Why was not measured.
- **One sample per run.** No figure here has a spread.

## Failures

`TestFailBatch` in `internal/websterengine` failed in runs 8 and 9, as two subtests and their parent:
`records the batch terminal failed` and `the error carries its way forward and wraps ErrBatchFailed`.
Both run `git status` in the test's working directory and got `fatal: not a git repository`.
A tree sent by `git archive` has no `.git`, so the test passes only inside a checkout.
It is a `tier0` test only, which is why no other tier met it.

The earlier measurement's `tier1` failures, from a missing `jq`, did not recur.
Septim's git 2.43.0 still skips the reftable cases, which need 2.45:
`TestListWorktrees_RelativeGitdirMatchesGit`, `TestOtherWorktrees/reftable_backend_falls_back_to_git`
and `TestSnapshotReader_RefStorage/Reftable`.

## Neve, from run records

Whole-tree runs of 2026-11-28 and 29 that passed and ran, at `-p=4` and with a warm build cache.
No run log among them has a package answered `(cached)`.
CPU time is not recorded.
Overlap is the number of other test runs on the machine during the run.

| Tier | Runs | Median wall s | Runs with at most 2 overlapping | Their median wall s | Median wall s on 2026-11-29 | Septim, warm, all cores |
|---|---|---|---|---|---|---|
| `tier0` | 127 | 111 | 51 | 81 | 97 | 17 (run 9) |
| `tier1` | 127 | 235 | 26 | 170 | 198 | 85 (run 5) |
| `tier2` | 128 | 100 | 40 | 82 | 98 | 58 (run 7) |

The two columns of machines are not measured alike.
Septim ran one tier at a time on an otherwise idle machine, and Neve's runs shared it with agents and other runs.
Neve's runs each tested their own changed tree, and only run 5 reproduces a change.

## What this says about `tier0`

[septim-farm-study](septim-farm-study.md) keeps `tier0` local because a short run gains least once the fixed cost of sending is counted.
For a whole-tree run the fixed cost is small: 1.6 s of transfer on top of 17 s warm, against Neve's 81 s with little overlap.
The study's median `tier0` run was 8 s, over all runs, most of them narrower than the whole tree.
Narrow runs were not measured here, so these figures do not settle whether sending them pays.

## Not measured

- Two or more runs at once on Septim.
- Runs scoped to a few packages.
- A cache kept across a WSL2 restart; `/dev/shm` does not survive one.

## Left behind on Septim

- `/dev/shm/septim-gate-bench` was deleted.
- `/tmp/lym-1000` holds 216 KB of directories, last changed while the runs ran.
- The module cache did not grow (233 MB).
