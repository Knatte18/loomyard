# Test time by package, tier2 included, 2026-12-06

```yaml
date: 2026-12-06
commit: 9a0861673
by: test-time-remeasure, darn writer on claude-opus-5-5
status: open
outcome: >-
  open; of the gate's fixed cost, an unchanged tree now reuses the stored `lym` build and a call that runs on this machine reads `git status` once,
  while the repeated `go vet` stays, as its own cache keeps a repeat cheap;
  `internal/fabriccli`'s tier1 scenarios were cut and its verb decisions tested at tier0 (`ts-fabriccli`);
  `internal/hubreconcile`'s walk decisions were moved to tier0 table rows and its tier1 walks cut from 36 to 23 (`ts-hubreconcile`);
  `internal/beamcli`'s tier1 serial phase was cut by running its slowest serial tests in parallel and folding tests that each built a hub into subtests over shared rigs,
  but its tier1 total moved within the spread of a shared host and the full rewrite the study proposes is not built;
  `internal/boardengine`'s owner and hold decisions are tested at tier0, and its tier1 tests share hubs in parallel;
  `internal/configsync`'s tier0 time was cut: the run-profile key move reads the registry once and parses a block's keys only when it holds an old one,
  and its hub base file decisions are tested as rows over bytes (`ts-configsync`);
  the rewrite of `internal/reedengine` and `internal/reedcli` acted on its rank 7 and 8 rows (`ts-reed`);
  the single scenarios it left to a split were split:
  `internal/pairteardown`'s tier2 `TestRun_TeardownScenario` into three tests over their own hubs with its claim reads at tier0,
  and `internal/boardcli`'s tier1 `TestBoardServeScenario`, whose serve step waited out the server's lock wait, into a tier0 test and one tier1 test;
  `internal/gatecli`'s farm decisions were moved to `internal/farmcore` and tested at tier0, and its farm integration tests share one live farm;
  its non-farm decisions were moved to `internal/gatecore` and tested at tier0, and its non-farm integration tests run as flows over shared hubs (`ts-gatecli-nonfarm`),
  but its tier1 and tier2 package times stayed within the spread of a shared host and above their 20 s and 30 s targets, as its farm tests take most of them;
  its farm integration tests were then cut (`ts-gatecli-farm`): a farm attempt's end is decided in `internal/farmcore`,
  the live rows that only provoked one end are gone but for the one that pins how the results file facts are derived, the .NET farm test runs no local comparison,
  and the umask 077 farm test no longer runs alone ahead of the package;
  its tier1 wall went from 43.5 and 41.1 s to 37.2 and 34.6 s, and its tier2 wall from 56.5 and 50.7 s to 36.7 and 38.5 s,
  the 36.7 s a call whose .NET farm run crashed the CLR and ran again on this machine, so both stay above their targets;
  no other ranked package has been acted on yet.
```

Where tier0, tier1 and tier2 time goes in every package under `internal/`, `cmd/` and `tools/` that holds tests,
at commit `9a0861673`, by the method of [test-time-measure-2026-11-27](../test-time-measure-2026-11-27/report.md).
It also splits the gate's own fixed cost of a call into its steps,
and asks why folding `internal/gatecli`'s and `internal/loomcli`'s slow tests into fewer broad ones (`fae477c70`)
showed no gain.
The data of every call is in [calls.tsv](calls.tsv), and every package's row in [packages.tsv](packages.tsv).

## Findings

- The fixed cost the 2026-11-27 study found is gone.
  A tier1 call's wall less its test time had a median of 11.8 s then and has 0.79 s now.
  Build or link now outweighs the tests in 35 of the 99 packages with tier1 tests, against 72 of 82 then.
- What is left of a call's own cost is about 1.5 to 2.6 s with no test run,
  and 0.7 to 0.8 s of it is two `git status` runs of the worktree.
  A call whose package's tests use the `lym` binary pays about 3.1 s more to build it.
- Test time is concentrated in a few packages.
  `internal/gatecli` and `internal/loomcli` have the longest tier1 and tier2 runs,
  and `internal/fabriccli`, `internal/battencli`, `internal/beamcli` and `internal/boardengine` follow at tier1.
  `internal/fabricengine`, the slowest package on 2026-11-27 at 142 s of tier1, ran 19 s.
- The same test on the same code ran 3.3 s in one run and 78.4 s in another.
  For `internal/gatecli` and `internal/loomcli`,
  load from other work on the machine costs more than the rigs their tests build;
  see [Why folding gatecli's and loomcli's tests showed no gain](#why-folding-gateclis-and-loomclis-tests-showed-no-gain).
- Slot waits cost more than every fixed step together:
  46 of the 387 calls waited for a gate slot, 2,485 s in all, the longest 357 s.

## Method

- One call per package and tier: `lym gate test --wait --no-carry --host local --tier <n> ./<pkg> -- -count=1 -v`.
  `--no-carry` forces a run where an earlier pass would be carried over, `--wait` keeps the call in one process,
  and `--host local` keeps every call on this machine, since tier2 may otherwise go to the farm.
- A package holds tests of a tier when one of its test files calls `tiergate.Require` with that tier:
  235 packages hold tier0 tests, 99 tier1 and 14 tier2.
  A package without tests of a tier got no call for it.
- Each tier's run selects the tests of the tiers it covers too:
  a tier1 call runs the package's tier0 tests, and a tier2 call its tier0 and tier1 tests.
  The tiers' times of one package therefore overlap, as they did in the earlier study.
- The ten packages with the largest summed wall time ran a second time, every tier they have: 26 calls.
- Nine fixed-cost calls ran one package per tier with `-run=^$`, so no test ran and only the call's own steps remained;
  see [The gate's fixed cost](#the-gates-fixed-cost).
- `internal/gatecli` and `internal/loomcli` each ran tier1 twice more, each started once no other gate slot was held.
- All 387 calls passed.
- **Test** is the package's time on go's `ok` line.
- **Wall** is the gate's wall time of the tier run, from the start of its command to its end, slot wait excluded.
- **Slot wait** is the time the call waited for a gate slot.
- **Build share** is `(wall - test) / wall`, summed over the package's tiers.
- **Slowest** names the longest top-level tests of any tier from the `-v` output, each at the longest time of it
  or any of its subtests: the longest one, then up to two more of 1 s or longer.
  Parallel tests overlap, so these times do not add up to the package's.
- **Tests** are the `func Test` lines of the package's own `_test.go` files, `TestMain` among them.
- **Builder calls** count the calls in those files to functions of `internal/hubforge` and `internal/gitkit`,
  `gitkit.HermeticGitEnv` apart, as `internal/fabricengine`'s builder cap test counts them.
  The count gives 24 tests and 64 builder calls for `internal/fabricengine`,
  the figures [fabric-engine-redesign-2026-12](../fabric-engine-redesign-2026-12.md) reports.
- The calls ran without `--gate`, so tests marked `//lym:only` ran too,
  among them `internal/gatecli`'s dotnet farm test and `cmd/lym`'s whole-repository checks, which a task's gate skips.

## Machine and load

AMD Ryzen AI 7 445, 12 threads, Go 1.26.8, 12:23 to 14:00.
Other runs shared the machine throughout, at a 1-minute load average from 3 to 60.

| Calls | 1-minute load average at start |
|---|---|
| tier0, first run | min 11, median 20, max 44 |
| tier1, first run | min 3, median 7, max 60; 37 of the 99 above 25 |
| tier2, first run | min 6, median 26, max 39 |
| second run | 12 to 37 |
| fixed-cost calls | 32 to 56 |
| `gatecli` and `loomcli` with no other gate slot held | 18 to 38 |

Of the 387 calls, 106 started with no other gate slot held, 261 with one and 19 with two;
the first call has no reading, and the hub has two slots.
`calls.tsv` holds the load, the slots held before and after, and what held them, per call.

The load at a call's start predicts its time poorly.
`internal/fabriccli`, `internal/battencli` and `internal/beamcli` all ran their tier1 tests longer in the second run,
which started at a lower load than the first.

## The gate's fixed cost

What a call costs beyond its package's tests, at commit `9a0861673`.
The 2026-11-27 study found about 12 s per tier1 call; since then the tier1 command lost `go build ./...`
and `lym` is built only for packages whose tests use it.

### Per call, from the first run

| Tier | Calls | Wall less test: min, median, max | Outside the tier run: min, median, max |
|---|---|---|---|
| tier0 | 235 | 0.18, 0.57, 4.24 | 0.5, 0.8, 1.6 |
| tier1 | 99 | 0.24, 0.79, 8.67 | 0.5, 0.7, 1.5 |
| tier2 | 14 | 0.31, 1.98, 7.66 | 0.6, 0.75, 1.2 |

- **Outside the tier run** is the call's own wall time less the tier run's wall and its slot wait.
- At tier1, the 20 packages whose test files import `internal/testkit/lymbin` have a median wall less test of 3.90 s;
  the other 79 have 0.76 s.
  The difference, about 3.1 s, is the build of the `lym` binary.

### Step by step, with no test run

Nine calls with `-run=^$` and `-debug-actiongraph`, three per tier, on `internal/gitexec` at tier0 and tier1
and `internal/impactset` at tier2, the smallest packages with tests of those tiers.
The steps come from the call's `-vv` log lines and the action graph of `go test`.
Seconds; the ranges leave out three calls' slot waits.

| Step | tier0 | tier1 | tier2 |
|---|---|---|---|
| `git status` of the worktree before the run | 0.37 to 0.42 | 0.35 to 0.40 | 0.33 to 0.41 |
| `go vet` of the package (tier0: the `go` command's start) | 0.08 to 0.12 | 0.17 to 0.47 | 0.24 to 0.76 |
| `go test` with no test run | 0.34 to 0.51 | 0.34 to 0.53 | 0.42 to 0.51 |
| of which the test binary's link | 0.26 to 0.38 | 0.25 to 0.34 | 0.34 to 0.40 |
| the gate's bookkeeping after the run | 0.08 to 0.10 | 0.09 to 0.10 | 0.09 to 0.10 |
| `git status` of the worktree after the run | 0.38 to 0.42 | 0.36 to 0.41 | 0.32 to 0.39 |
| the `lym` process's start and exit, outside its log | 0.15 to 0.25 | 0.16 to 0.29 | 0.20 to 0.29 |
| whole call, slot wait excluded | 1.5 to 1.9 | 1.7 to 2.1 | 1.9 to 2.6 |

No test of `internal/gitexec` or `internal/impactset` uses the `lym` binary, so these calls built none.

## Why folding gatecli's and loomcli's tests showed no gain

`fae477c70` folded narrow tests into broad ones that share a rig, on the reasoning that rigs dominate.
The figures below set the time the tests spend outside their checks against the time added by other work on the machine.

### Each package alone and beside other gate runs

tier1, seconds of test time.
"Alone" calls started only once no other gate slot was held;
"beside" calls started with one held.

| Package | Alone | Beside | Load at start, alone | Load at start, beside |
|---|---|---|---|---|
| `internal/gatecli` | 83.2, 50.0 | 126.9, 60.9 | 37.9, 33.6 | 38.0, 29.2 |
| `internal/loomcli` | 32.5, 25.2 | 28.6, 59.2 | 38.2, 18.2 | 3.9, 19.4 |

- For `internal/gatecli` the beside runs were longer, by 1.4 times on medians;
  `internal/loomcli`'s runs took 25.2 and 32.5 s alone and 28.6 and 59.2 s beside,
  so its beside run at load 3.9 (28.6 s) was quicker than one alone run at load 38.2 (32.5 s).
  Slots held do not order the times.
- The gate slots are not the only load: with no other gate slot held, the load was still 18 to 38,
  from agent sessions, builds and the tests of this call itself.
- At tier2, each package's two runs differ by 1.4 to 1.7 times:
  `internal/gatecli` 101.5 and 143.6 s, `internal/loomcli` 130.2 and 76.6 s.

### The same tests across runs

Every top-level test of 2 s or more in any of the six tier1 and tier2 runs of each package,
its longest time against its shortest.

| Package | Tests | Longest over shortest: quartiles | Widest of those whose quickest run took 2 s or more |
|---|---|---|---|
| `internal/gatecli` | 45 | 3.2, 5.1, 7.6 | `TestFarmStatusShowsAWaitThatMovesToThisMachineAndTheDownReason`, 3.3 to 78.4 s |
| `internal/loomcli` | 46 | 2.8, 4.5, 6.4 | `TestLoomStatusAndPauseOnNeverBootstrappedPair`, 2.1 to 19.9 s |

The six farm tests of `internal/gatecli`, tier1, seconds:

| Test | First | Second | Alone, first | Alone, second |
|---|---|---|---|---|
| `TestFarmRunOfADotnetFixtureGetsOnlyThePackagesItLacks` | 122.9 | 50.1 | 82.0 | 44.8 |
| `TestFarmListenerLifeCycle` | 88.3 | 28.0 | 56.5 | 32.4 |
| `TestFarmListenAuthenticatesTheFarm` | 85.9 | 20.9 | 46.7 | 23.5 |
| `TestFarmFlowsOnOneLiveFarm` | 63.2 | 39.6 | 36.6 | 30.2 |
| `TestFarmStatusShowsAWaitThatMovesToThisMachineAndTheDownReason` | 78.4 | 5.3 | 47.0 | 3.3 |
| `TestFarmRunSurvivesAStalledClientACutServerAndALostListener` | 73.6 | 16.4 | 10.1 | 19.1 |

### Rigs against checks

Each slow test's rig and checks were read from its code:
the hubs, tmux servers and farm servers it starts, and the gate calls, `lym` runs and verb runs it makes after.
The `-v` output gives no time inside a test,
so a rig's cost is bounded from the quickest run of the cheapest tests that build it:

- a hub copy and one to eight gate calls: 2.1 to 2.2 s (`TestGateTest_InertScopes`, `TestGateTest_CardTimeout`);
- a hub and a tmux server with one check: 2.1 s (`TestIntegrationDriverBootstrap_ReturnsWithoutWaitingOnTheDriver`);
- a hub and a farm server with three checks: 3.3 s (`TestFarmStatusShowsAWaitThatMovesToThisMachineAndTheDownReason`).

Every test below counts at most that bound as rig time, and never more than its own quickest run.

| Package | Tests | Farm servers in | tmux servers in | Sum of quickest runs | Rig time, at most | Sum of slowest runs | Added between quickest and slowest |
|---|---|---|---|---|---|---|---|
| `internal/gatecli` | 45 | 8 | 0 | 256.9 | 87.5 (34%) | 1,082.0 | 825.1 |
| `internal/loomcli` | 46 | 0 | 9 | 160.8 | 55.5 (35%) | 482.0 | 321.2 |

- Nearly every slow test builds one hub and shares it across its steps;
  the folded tests already ran many checks on one rig:
  `TestGateTest_GreenCarry` makes 33 gate calls and `TestGateTest_CardScope` about 23.
- The farm tests build the most:
  `TestFarmListenAuthenticatesTheFarm` starts about four farm servers, `TestFarmListenerLifeCycle` about three.

### Which costs more

Load from other work costs more.
Rigs are at most a third of these tests' time even in their quickest runs,
while the time added between a test's quickest and slowest runs is 9 times that bound for `internal/gatecli`
and 6 times for `internal/loomcli`.
Folding tests removes rigs, so it can save at most part of that third,
and the same code then runs 1.4 to 2.5 times slower or faster as the machine's load changes,
which hides a gain of that size in any one before-and-after pair of runs.
The `fae477c70` figures, 33 s alone against 86 to 128 s beside other runs for `internal/gatecli`, show the same spread.
A gain from these two packages needs fewer heavyweight checks per behaviour, or checks that need no rig,
as the rewrite list proposes, and a before-and-after measurement over several runs at a recorded load.

The six runs behind each test's quickest and slowest time mix tier1 and tier2 calls,
and the slowest run of a test may be a tier2 call, where the package's own tier2 tests run beside it.
The tier1-only figures show the same spread:
`TestFarmStatusShowsAWaitThatMovesToThisMachineAndTheDownReason` ran 3.3 to 78.4 s within tier1,
and `internal/loomcli`'s tier1 runs 25.2 to 59.2 s.

## Spread over two runs

The ten packages with the largest summed wall time, first run then second run.
Each cell is test / wall in seconds, at the 1-minute load average at the call's start.

| Package | tier0, first | tier0, second | tier1, first | tier1, second | tier2, first | tier2, second |
|---|---|---|---|---|---|---|
| `internal/gatecli` | 1.5 / 2.6 at 24 | 1.2 / 2.1 at 15 | 126.9 / 133.2 at 38 | 60.9 / 66.4 at 29 | 101.5 / 105.9 at 8 | 143.6 / 151.7 at 18 |
| `internal/loomcli` | 2.3 / 3.5 at 15 | 3.8 / 5.9 at 15 | 28.6 / 32.7 at 4 | 59.2 / 65.4 at 19 | 130.2 / 137.9 at 26 | 76.6 / 81.3 at 37 |
| `cmd/lym` | 13.0 / 15.6 at 18 | 7.7 / 9.1 at 19 | 36.3 / 41.2 at 30 | 33.6 / 44.4 at 13 | 21.2 / 25.8 at 6 | 30.1 / 37.5 at 19 |
| `internal/reedcli` | 1.6 / 4.0 at 35 | 0.6 / 1.5 at 12 | 2.3 / 5.9 at 5 | 4.2 / 9.4 at 19 | 40.6 / 46.7 at 36 | 37.4 / 45.5 at 32 |
| `internal/areacli` | – | – | 3.6 / 9.9 at 37 | 2.6 / 9.4 at 18 | 30.9 / 34.3 at 10 | 35.6 / 41.4 at 18 |
| `internal/fabriccli` | 0.2 / 2.0 at 30 | 0.1 / 0.9 at 15 | 40.5 / 41.9 at 43 | 54.4 / 56.8 at 32 | – | – |
| `internal/reedengine` | 0.7 / 1.7 at 35 | 0.6 / 1.4 at 12 | 0.4 / 0.8 at 6 | 0.5 / 1.3 at 19 | 32.2 / 32.8 at 35 | 45.2 / 46.6 at 26 |
| `internal/battencli` | 1.1 / 3.0 at 32 | 0.6 / 1.5 at 16 | 29.1 / 31.6 at 43 | 38.6 / 40.7 at 17 | – | – |
| `internal/beamcli` | 0.3 / 4.5 at 35 | 0.0 / 1.0 at 16 | 21.5 / 28.4 at 43 | 31.7 / 39.4 at 21 | – | – |
| `internal/pairteardown` | 0.5 / 1.5 at 14 | 0.5 / 1.3 at 14 | 3.3 / 4.1 at 6 | 3.9 / 4.8 at 20 | 23.9 / 26.1 at 39 | 28.1 / 30.9 at 28 |

## Every package with 3 s or more of wall

First run, in seconds, sorted by **wall**, the sum of the package's tiers' wall times.
[packages.tsv](packages.tsv) holds the same columns for all 246 packages.
Over the first run, tier0 took 294 s of wall for 115 s of test, tier1 703 s of wall for 543 s of test,
and tier2 438 s of wall for 399 s of test.

| Package | tier0 test | tier0 wall | tier1 test | tier1 wall | tier2 test | tier2 wall | wall | slot wait | build share | tests | builder calls | slowest |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| `internal/gatecli` | 1.54 | 2.6 | 126.94 | 133.2 | 101.54 | 105.9 | 241.7 | 0.0 | 4% | 196 | 76 | `TestFarmRunOfADotnetFixtureGetsOnlyThePackagesItLacks` 122.9, `TestFarmListenerLifeCycle` 88.3, `TestFarmListenAuthenticatesTheFarm` 85.9 |
| `internal/loomcli` | 2.33 | 3.5 | 28.62 | 32.7 | 130.24 | 137.9 | 174.1 | 225.7 | 7% | 411 | 407 | `TestLoomFailedReedUpRefuses` 47.2, `TestSmokeBootstrapLifecycle` 45.5, `TestFinalizeQueue_LeavesOutAMember` 43.2 |
| `cmd/lym` | 12.96 | 15.6 | 36.32 | 41.2 | 21.16 | 25.8 | 82.6 | 0.0 | 14% | 102 | 41 | `TestTestOnlyCode_EveryProductionFunctionIsReachableFromAMain` 14.5, `TestAreaHubRefusal` 12.4, `TestCSharpFixtures_CompileWithDotnet` 11.6 |
| `internal/reedcli` | 1.56 | 4.0 | 2.31 | 5.9 | 40.62 | 46.7 | 56.6 | 20.1 | 21% | 60 | 46 | `TestWatchdogDaemon` 14.9, `TestSmokeLifecycle` 14.8, `TestWatchdogReap` 12.8 |
| `internal/areacli` | – | – | 3.65 | 9.9 | 30.91 | 34.3 | 44.2 | 0.0 | 21% | 6 | 2 | `TestArea` 29.4, `TestAreaCLI` 3.5 |
| `internal/fabriccli` | 0.24 | 2.0 | 40.50 | 41.9 | – | – | 43.9 | 0.0 | 7% | 36 | 260 | `TestCommand_CloneAndReconcileOverAClonedHub` 22.0, `TestCommand_HubMutationScenario` 16.5, `TestCommand_AdoptRemoteWeftScenario` 15.2 |
| `internal/reedengine` | 0.70 | 1.7 | 0.38 | 0.8 | 32.24 | 32.8 | 35.3 | 0.0 | 5% | 277 | 0 | `TestOwnWindow_RealTmux` 22.1, `TestWindowOrder_RealTmux` 19.8, `TestGuardBootSessionLocked` 14.6 |
| `internal/battencli` | 1.07 | 3.0 | 29.13 | 31.6 | – | – | 34.6 | 0.0 | 12% | 210 | 222 | `TestVerbs_RunFromABeam` 7.8, `TestHubCatchUp` 6.2, `TestCancelIntegration_RemoveOfABeamLeavesAPlainProject` 6.2 |
| `internal/beamcli` | 0.26 | 4.5 | 21.49 | 28.4 | – | – | 32.9 | 0.0 | 33% | 82 | 105 | `TestDobby_ReexecsOntoAReplacedBinary` 8.6, `TestHubLandDeps_FileTaskReleasesTheTaskAndCodeReviewCapsReadTheHubConfig` 7.0, `TestDobbyRuns_ReadsTheLandOutcomeTheLandingCommitTheEndedEntryThePairAndTheMotifRecipe` 5.1 |
| `internal/pairteardown` | 0.49 | 1.5 | 3.35 | 4.1 | 23.95 | 26.1 | 31.7 | 0.0 | 12% | 41 | 107 | `TestRun_TeardownScenario` 20.2, `TestPushRun_HandsOverOnATakeover` 11.7, `TestReadRunPulled` 10.6 |
| `internal/boardengine` | 2.98 | 5.3 | 22.09 | 25.1 | – | – | 30.4 | 0.0 | 17% | 158 | 222 | `TestBoltReplayByEntry` 5.7, `TestWriteAdopt` 4.8, `TestReconcileOrigin_EndedRuns` 2.8 |
| `internal/boardcli` | 0.50 | 3.9 | 13.13 | 21.8 | – | – | 25.7 | 0.0 | 46% | 24 | 4 | `TestBoardServeScenario` 11.2, `TestListedAccountCells` 4.2, `TestCLI` 1.8 |
| `internal/webstercli` | 0.52 | 2.1 | 5.63 | 9.4 | 6.38 | 11.9 | 23.4 | 0.0 | 46% | 96 | 109 | `TestPersistentPreRunE_PlanDirAnchoredAtSubpath` 2.5, `TestPersistentPreRunE_BatcherSelection` 1.7, `TestWire_HubModeStaleStampReconcilesTheHubBase` 1.4 |
| `internal/fabricengine` | 0.07 | 1.0 | 18.96 | 21.5 | – | – | 22.5 | 10.1 | 15% | 24 | 64 | `TestAdd_WiresAPairAndRollsBackAFailedOne` 8.2, `TestCloneHub_BuildsAHubFromItsOriginAndReplacesAStandingOne` 7.2, `TestReconcile_RepairsALocalHubAndSettlesItAgainstOrigin` 3.1 |
| `internal/websterengine` | 8.81 | 10.6 | 5.80 | 9.4 | – | – | 20.0 | 0.0 | 26% | 224 | 222 | `TestRun_VerifyGate` 1.1 |
| `internal/creelcli` | 0.01 | 0.9 | 8.42 | 11.1 | 5.63 | 6.4 | 18.4 | 26.2 | 23% | 19 | 13 | `TestCreelCLI` 6.5, `TestSmokeCreelFakeProviderPane` 1.8, `TestHubDelivery_SkipsAWorktreeThatNoLongerResolves` 1.7 |
| `internal/boardengine/boardtest` | 4.81 | 6.6 | 9.44 | 11.0 | – | – | 17.6 | 0.0 | 19% | 4 | 1 | `TestSync` 9.4, `TestConcurrentReadsDuringUpserts` 4.8 |
| `internal/configcli` | 1.13 | 2.6 | 12.55 | 14.2 | – | – | 16.8 | 0.0 | 18% | 16 | 6 | `TestConfigOverRealHub` 6.8, `TestConfigWriteRerendersTheBoard` 4.8 |
| `internal/configsync` | 13.22 | 13.9 | – | – | – | – | 13.9 | 0.0 | 4% | 13 | 0 | `TestReconcileHubWideAt_SeedOnlyFileFollowsItsTemplate` 3.8, `TestReconcileHubWideAt_SeedsFromHubPrimeOrTemplate` 3.5, `TestReconcileHubWideAt_ProfilesStillLoadAfterARecipesBlocksDrop` 2.3 |
| `internal/hubreconcile` | 0.20 | 1.4 | 11.62 | 12.3 | – | – | 13.7 | 0.0 | 13% | 23 | 114 | `TestEnsure_AFailedBoardWriteIsRestoredAndCommittedLater` 10.2, `TestEnsure_MovesTheHubsBeamSettingsIntoThePrime` 9.6, `TestEnsure_StaleWalk` 9.4 |
| `internal/shuttleengine/claudeengine` | 5.36 | 6.3 | 6.42 | 7.2 | – | – | 13.5 | 0.0 | 12% | 198 | 0 | `TestRunPluginHook` 5.0 |
| `internal/farmserve` | 0.24 | 1.0 | 5.87 | 10.9 | – | – | 11.9 | 0.0 | 48% | 62 | 6 | `TestRunSession` 5.0, `TestRunnerMode` 4.7, `TestUpdate` 2.4 |
| `internal/farmlisten` | 0.30 | 1.0 | 2.81 | 9.9 | – | – | 10.9 | 8.1 | 71% | 18 | 1 | `TestServerDialsTheNextCandidateAndFollowsAMovedListener` 2.8 |
| `internal/driftcli` | 0.02 | 1.3 | 5.13 | 9.5 | – | – | 10.8 | 0.0 | 52% | 9 | 12 | `TestCapture_OutlivesCaller` 5.1, `TestDrift_RunsInTheAnchoredDirectory` 4.1, `TestCapture_AfterTheParentMerge` 3.5 |
| `internal/burlercli` | 0.46 | 2.7 | 3.94 | 7.8 | – | – | 10.5 | 0.0 | 58% | 19 | 2 | `TestValidateReviewVerb_RoundChecks` 3.5 |
| `internal/orchcli` | 1.40 | 3.7 | 3.27 | 6.7 | – | – | 10.4 | 16.1 | 55% | 75 | 33 | `TestHubOrchs_ListsWiredBeamsAndSkipsUnwiredPairs` 1.1 |
| `internal/shedverbs` | 0.59 | 1.6 | 4.80 | 8.7 | – | – | 10.3 | 0.0 | 47% | 96 | 2 | `TestLoopIntegration_ArmingRefusalStopsAsBootstrap` 4.3 |
| `internal/adoptcli` | 0.18 | 2.1 | 6.10 | 7.7 | – | – | 9.8 | 0.0 | 35% | 25 | 24 | `TestAdoptIntegration_SecondCloneTakesOver` 6.1, `TestCommand_RunsFromABeam` 2.6, `TestCommand_HereAdoptsTheSubjectOfItsWorktree` 2.5 |
| `internal/burlerengine` | 1.47 | 4.1 | 1.91 | 4.5 | – | – | 8.6 | 0.0 | 60% | 66 | 3 | `TestEngine_Review_AssistantPromptFollowsItsFan` 0.5 |
| `internal/testkit/lymbin` | – | – | 5.29 | 8.2 | – | – | 8.2 | 0.0 | 35% | 7 | 0 | `TestBuild_ProducesExecutableBinary` 2.7, `TestBuildWithLDFlags_ReachTheBuild` 2.3 |
| `internal/lymcwd` | 3.97 | 4.2 | 3.73 | 4.0 | – | – | 8.2 | 0.0 | 6% | 29 | 7 | `TestEnforcement_FabricVocabulary` 1.6, `TestEnforcement_BoltDirNameDeclaredOnce` 1.6 |
| `internal/hubforge` | – | – | 7.39 | 8.1 | – | – | 8.1 | 0.0 | 8% | 14 | 30 | `TestCopyRegistered_CopyHoldsTheBuildAndIsolatesWrites` 3.7, `TestSharedHub_PackedTemplateHoldsNoLooseObject` 3.2, `TestCopyHub` 3.2 |
| `internal/machinecli` | 0.02 | 0.7 | 3.79 | 7.3 | – | – | 8.0 | 0.0 | 52% | 13 | 6 | `TestName_SweepsHubs` 2.8 |
| `internal/loomshed` | 0.17 | 1.3 | 3.11 | 6.7 | – | – | 8.0 | 2.0 | 59% | 98 | 63 | `TestVerifyGate_RoundScenario` 2.7 |
| `internal/shuttleparity` | 2.38 | 4.2 | 2.44 | 3.5 | – | – | 7.7 | 2.0 | 37% | 8 | 2 | `TestLoomConfigOf_StaleStampReconcilesTheHubBase` 1.4, `TestProducers_CodexManifestHoldsClaudes` 1.2 |
| `internal/landingshed` | 2.15 | 2.9 | 4.02 | 4.8 | – | – | 7.7 | 0.0 | 19% | 124 | 53 | `TestFinalize_OverRealHub` 2.0, `TestFinalize_RemovesIgnoredLeftoversOfADeletedDirectory` 1.2, `TestPRReview_Wait` 1.1 |
| `internal/ideengine` | 0.01 | 0.9 | 5.43 | 6.5 | – | – | 7.4 | 2.0 | 26% | 12 | 49 | `TestSpawnScenario` 2.1, `TestCloneReset_CountsTheEditorFilesAsLyms` 1.4 |
| `tools/machinecost` | 0.04 | 1.7 | 4.81 | 5.6 | – | – | 7.3 | 0.0 | 33% | 13 | 0 | `TestRunProbe_MeasuresEveryPartAndLeavesNoFolders` 2.6, `TestLinkProbeProgram_EachLinkDiffers` 2.5, `TestRunProbe_FailedRunLeavesNoFolders` 2.2 |
| `internal/loomrecipe` | 5.38 | 7.0 | – | – | – | – | 7.0 | 0.0 | 23% | 87 | 0 | `TestDriftRows_EntryGate` 0.5 |
| `internal/testcover` | 0.01 | 0.2 | 3.02 | 3.3 | 3.02 | 3.4 | 6.9 | 0.0 | 12% | 29 | 2 | `TestRunAlone` 3.0 |
| `internal/cleanupcli` | 0.06 | 1.2 | 4.05 | 5.6 | – | – | 6.8 | 0.0 | 39% | 6 | 30 | `TestCleanupVerb_RefusesOutsideThePrimeThenListsAndThenRemovesEverySeededLeftover` 4.0, `TestCleanupVerb_ScratchSegmentSweepsTheAnchorOfASubpathHub` 1.5 |
| `internal/claudecli` | 0.10 | 2.7 | 1.90 | 4.1 | – | – | 6.8 | 0.0 | 70% | 4 | 2 | `TestSetPlaceAccount_MovesTheOrchAndKeepsTheTasksAccount` 1.9 |
| `internal/hardencli` | – | – | 4.88 | 6.1 | – | – | 6.1 | 0.0 | 20% | 2 | 3 | `TestSandboxVerbs` 4.9 |
| `internal/shedcli` | 0.03 | 2.1 | 2.51 | 3.8 | – | – | 5.9 | 0.0 | 57% | 19 | 10 | `TestParity_Scenario` 2.5, `TestShedVerbs_StaleStampReconcilesBeforeALoomRecipeArms` 1.4 |
| `internal/areaengine` | 0.04 | 0.6 | 0.02 | 5.3 | – | – | 5.9 | 0.0 | 98% | 25 | 0 | `TestProcArea` 0.0 |
| `internal/tendercli` | 0.03 | 1.2 | 3.83 | 4.6 | – | – | 5.8 | 0.0 | 33% | 16 | 10 | `TestInstallNetworkGate_TellsThePairsSlugAndInstallsNothingOutsideAHub` 1.6 |
| `internal/heddleengine` | 0.11 | 0.8 | 4.01 | 4.8 | – | – | 5.6 | 0.0 | 26% | 21 | 34 | `TestCloneAndWire_RendersThePrimeThroughTheHeddleSeam` 1.4, `TestSeam_PullTakeIn` 1.2 |
| `internal/shuttleengine/codexengine` | 1.56 | 4.1 | 0.24 | 0.9 | – | – | 5.0 | 0.0 | 63% | 64 | 0 | `TestPrepare_Launch` 0.4 |
| `internal/shuttlecli` | 0.20 | 1.8 | 1.57 | 3.0 | – | – | 4.8 | 32.2 | 63% | 43 | 9 | `TestCommand_AwaitForksResolvesFromTheRecordsSibling` 0.8 |
| `internal/shedengine` | 0.21 | 1.2 | 2.81 | 3.6 | – | – | 4.8 | 2.0 | 36% | 169 | 77 | `TestRejectedRecordsPush_ReadsTheTakeover` 1.8 |
| `internal/battenshed` | 1.88 | 4.4 | – | – | – | – | 4.4 | 0.0 | 57% | 111 | 0 | `TestNotice_EligibleStopHold` 0.2 |
| `internal/hubgeom` | 0.08 | 1.0 | 2.08 | 2.9 | – | – | 3.9 | 0.0 | 44% | 34 | 31 | `TestGeometryOverRealHub` 1.4 |
| `internal/prreview` | 0.04 | 2.0 | 0.95 | 1.7 | – | – | 3.7 | 0.0 | 73% | 5 | 20 | `TestReview_MakesAPairOverTheHeadBranchAndOpensItsAgent` 0.9 |
| `internal/gitkit` | 1.33 | 1.9 | 1.50 | 1.8 | – | – | 3.7 | 0.0 | 23% | 13 | 0 | `TestCopyRepoCallerSet_LymcwdOnly` 1.4 |
| `internal/fronttask` | 0.04 | 1.4 | 1.25 | 2.3 | – | – | 3.7 | 357.1 | 65% | 7 | 2 | `TestHubSettleDeps_OwnedHereReadsTheOwnerOnTheHubBoard` 1.2, `TestHubDeps_FilesAndRemovesOnTheHubBoard` 1.1 |
| `internal/arbiterstop` | 0.05 | 1.7 | 1.09 | 2.0 | – | – | 3.7 | 0.0 | 69% | 10 | 1 | `TestNewReaders_ReadTheTaskWorktree` 1.1 |
| `internal/standalonegeom` | 0.11 | 0.8 | – | – | 0.98 | 2.8 | 3.6 | 10.1 | 69% | 8 | 0 | `TestNaming_StandaloneStrandIsShortnameAndRoleWithNoParent` 0.9 |
| `cmd/testtiming` | 0.02 | 1.3 | 1.20 | 2.2 | – | – | 3.5 | 116.9 | 65% | 22 | 1 | `TestTakeGateSlot` 1.2 |
| `internal/planglyph` | 0.43 | 1.5 | 1.07 | 1.8 | – | – | 3.3 | 0.0 | 54% | 98 | 0 | `TestGlyphChain_CallerCoverageTyped` 0.6 |
| `internal/orchroute` | 0.02 | 1.2 | 0.89 | 2.1 | – | – | 3.3 | 0.0 | 72% | 3 | 4 | `TestAsker` 0.8 |
| `internal/preflightshed` | 0.02 | 0.9 | 1.56 | 2.3 | – | – | 3.2 | 0.0 | 50% | 11 | 10 | `TestPreflight_ReconcileFailureWarnsAndGoesOnToTheCheck` 1.5, `TestPreflight_StaleStampReconcilesBeforeTheCleanCheck` 1.5, `TestPreflight_Scenario` 1.4 |
| `internal/testkit` | 2.89 | 3.1 | – | – | – | – | 3.1 | 0.0 | 6% | 6 | 0 | `TestGofmt_ModuleFilesAreFormatted` 2.8 |
| `internal/runpusher` | 0.02 | 0.8 | 1.52 | 2.3 | – | – | 3.1 | 0.0 | 50% | 13 | 3 | `TestNewDeps_WaitWakesOnAPushNowMark` 1.5, `TestNewDeps_ConditionsStopOnAHandOverMarkOrARefusedPush` 1.0 |
| `internal/hibernatecli` | 0.01 | 0.8 | 1.31 | 2.3 | – | – | 3.1 | 98.4 | 57% | 5 | 2 | `TestHibernateVerbs_WireTheHub` 0.7 |
| `internal/cardverify` | 0.01 | 0.6 | 1.31 | 2.5 | – | – | 3.1 | 4.0 | 57% | 3 | 0 | `TestRunner` 1.0 |

## Packages worth a fabricengine-style rewrite

Ranked by the time a rewrite could save in a task's gate, tier1 first, then tier2, which landing gates run.
Times are seconds of test time over every run of the package; targets are for the package's test time at the same tier.

| Rank | Package | Tier | Now | Target | Tests | Builder calls |
|---|---|---|---|---|---|---|
| 1 | `internal/gatecli` | tier1 | 50.0 to 126.9 | 20 | 196 | 76 |
|  |  | tier2 | 101.5 to 143.6 | 30 |  |  |
| 2 | `internal/loomcli` | tier1 | 25.2 to 59.2 | 15 | 411 | 407 |
|  |  | tier2 | 76.6 to 130.2 | 30 |  |  |
| 3 | `internal/fabriccli` | tier1 | 40.5 to 54.4 | 15 | 36 | 260 |
| 4 | `internal/battencli` | tier1 | 29.1 to 38.6 | 10 | 210 | 222 |
| 5 | `internal/beamcli` | tier1 | 21.5 to 31.7 | 10 | 82 | 105 |
| 6 | `internal/boardengine` | tier1 | 22.1 | 8 | 158 | 222 |
| 7 | `internal/reedengine` | tier2 | 32.2 to 45.2 | 15 | 277 | 0 |
| 8 | `internal/reedcli` | tier2 | 37.4 to 40.6 | 15 | 60 | 46 |
| 9 | `internal/hubreconcile` | tier1 | 11.6 | 5 | 23 | 114 |
| 10 | `internal/configsync` | tier0 | 13.2 | 2 | 13 | 0 |

For comparison, `internal/fabricengine` after its rewrite: 24 tests, 64 builder calls, 19.0 s at tier1 in this study.

- **`internal/gatecli`.**
  The farm integration tests set the package's floor;
  see [Why folding gatecli's and loomcli's tests showed no gain](#why-folding-gateclis-and-loomclis-tests-showed-no-gain).
  `TestFarmRunOfADotnetFixtureGetsOnlyThePackagesItLacks` (45 to 123 s) runs only under the `upkeep` key,
  so a task's gate does not pay it.
  The rewrite: farm decisions in a package that does no I/O, tested as table rows at tier0,
  and one live farm shared by the tests that need it.
- **`internal/loomcli`.**
  The most tests and builder calls of any package.
  Its tier2 smoke tests each build a wired hub and a tmux server.
  The rewrite: verb decisions in a package that does no I/O, tested at tier0,
  and a few broad flow tests over one wired hub.
- **`internal/fabriccli`.**
  Its tier1 time doubled since 2026-11-27, from 22.9 s to 40.5 s.
  `TestCommand_CloneAndReconcileOverAClonedHub` (22 s) is new;
  `TestCommand_HubMutationScenario` and `TestCommand_AdoptRemoteWeftScenario` (15 to 17 s)
  are the step sequences the earlier study named.
  Most of what the command layer checks is fabricengine's behaviour, already covered there.
- **`internal/battencli`** and **`internal/beamcli`.**
  Many tests each copy a hub (222 and 105 builder calls), with no single sink: the slowest test is 6 to 9 s.
- **`internal/boardengine`.**
  222 builder calls over 158 tests; `TestBoltReplayByEntry` (5.7 s) and `TestWriteAdopt` (4.8 s) are the longest.
- **`internal/reedengine`** and **`internal/reedcli`.**
  Real tmux tests, 15 to 22 s each, run in tier2:
  `TestOwnWindow_RealTmux`, `TestWindowOrder_RealTmux`, `TestWatchdogDaemon`, `TestSmokeLifecycle`.
  The rewrite keeps one tmux test per behaviour tmux alone can show and tests the window decisions without tmux.
- **`internal/hubreconcile`.**
  Three `TestEnsure_*` tests take 9 to 10 s each; 114 builder calls over 23 tests.
- **`internal/configsync`.**
  The slowest tier0 package, 13.2 s over 13 tests.
  Tier0 tests should run in milliseconds; its `TestReconcileHubWideAt_*` tests take 2 to 4 s each.

Left out:

- `cmd/lym` (13.0 s tier0, 33.6 to 36.3 s tier1): whole-repository checks,
  many of them `//lym:only` for landing or upkeep keys.
- `internal/areacli` (30.9 to 35.6 s tier2): one test, `TestArea` (29 s), is all of it; split it instead.
- `internal/pairteardown` (23.9 to 28.1 s tier2): `TestRun_TeardownScenario` (20 s) is most of it; split it instead.
- `internal/boardcli` (13.1 s tier1): `TestBoardServeScenario` (11 s) is most of it.

## What in the gate's fixed cost could be cut

The figures are in [The gate's fixed cost](#the-gates-fixed-cost).

1. **The `lym` build, about 3.1 s** on every tier1 and tier2 call over a package whose tests use the binary.
   The binary is stored by its content hash,
   so `go build` and its link run on every call even when the tree is unchanged.
   Keying the stored binary by the source it was built from would skip the build on an unchanged tree.
2. **The two `git status` runs, 0.7 to 0.8 s** of every call, about 45 percent of a call with no test.
   One read before the run, or none on a call that carries no pass, would halve or remove it.
3. **`go vet` at tier2, 0.24 to 0.76 s.**
   tier2 covers tier1, and a tier1 call over the same tree has already vetted the same packages.
4. **One call per package.**
   Every call starts `lym` and `go` and reads the worktree again;
   a call over several packages pays those once, as the gate's own scoped runs already do.

The link of each test binary (0.25 to 0.40 s) is not on the list: each package needs its own.
