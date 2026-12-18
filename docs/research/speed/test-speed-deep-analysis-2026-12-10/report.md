# Why gatecli, loomcli and cmd/lym tests stay slow, 2026-12-10

```yaml
date: 2026-12-10
commit: 549548d92
by: test-speed-deep-analysis, darn writer on claude-fable-5-2
status: acted-on
outcome: >-
  `internal/gatecli`'s four farm-rig tests run at landing only,
  and its detached-run join waits a cap computed from the lease (rank 1, and rank 4 in part, `ts-gatecli-task-gate`);
  `internal/loomcli`'s fixtures end the pusher at once,
  one parent push flow runs over the four-pair template and the pairs its steps add,
  and the single-seam tests share hubs (ranks 2 and 5, `ts-loomcli-pusher`);
  scankit shares one read and parse of each module file, and cmd/lym's guards run in parallel (rank 7, `ts-cmdlym-one-parse`):
  cmd/lym's package time under a finalize call fell from 19.4 and 21.5 s to 7.7 and 9.0 s.
  The two before runs ran beside other test runs and the two after runs ran alone, so part of the fall is load.
  `internal/loomcli`'s fourteen queued-Finalize and index-row tests became four flows over registered templates,
  and the batch rebuild give-up and the landing hand-off became pure functions with tier0 rows in `internal/landingshed`
  (rank 3, `ts-loomcli-queue-flows`):
  a traced tier1 call started 16,063 git processes, down from 32,424; the queue tests' share fell from 21,546 to 3,543,
  and their four templates add about 1,940 to the builds outside any test.
  Each flow ran 2.3 to 3.4 s alone, and the package took 14.7 s at tier1 in one call at a load of 11.4.
  The parent push flow became four parallel flows over copies of the four-pair template,
  its owed-tip and failed-push record rules became pure functions with tier0 rows in `internal/runpusher`,
  and four rules of the `lym loom` verbs, three of them held only by hub tests,
  became pure functions in `internal/loomcore` (rank 3 and rank 5 in part, `ts-loomcli-parent-push`):
  a traced tier1 call started 15,587 git processes, down from the 16,063 measured at `314b09edf`,
  whose Go code the change's base shares.
  The four flows read 2.4 to 4.6 s and the local landing flow 5.2 s in one tier1 call of 10.6 s at a load of 8.5 on 12 cores.
  The package's other tier1 tests became one broad test per family and hub shape over registered templates,
  with a cap of 324 builder call sites on its test files (rank 3 and rank 5, `ts-loomcli-families`):
  three tier1 calls took 11.35, 12.06 and 11.59 s, a median of 11.59 s, at loads of 9.0 to 9.5 on 12 cores,
  and three tier2 calls 21.60, 23.94 and 22.24 s, a median of 22.24 s.
  The serial tests summed 2.76 to 2.84 s, none above 0.63 s.
  The one test above 6 s in a call, the batch flow, ran 3.33 s alone.
  A traced tier1 call started 16,334 git processes, against the 15,587 measured at `3e7486a84`:
  a hub copy starts two git processes, so sharing copies saved few,
  and the count rose by 747 because the pairs the tests added moved into template builds,
  which started 6,133 of them.
  A later change made `internal/loomcli`'s tests copy one registered template per hub shape through one copy helper
  that ends the processes a copy's verbs leave.
  The landing queue keeps four flows and parent push two,
  their dropped cases held by tier0 rows in `internal/landingshed` and `internal/runpusher` (ranks 3 and 5).
  The rules `wiring.go`, `landingdeps.go`, `aheadwiring.go` and `pawlwiring.go` decided between their reads
  are in `internal/loomcore` with tier0 rows.
  A tier1 run of the whole package started 15,788 git processes before the templates were cut to one per hub shape,
  the landing flows cut and the rules moved, and 8,878 after.
  `internal/gatecli`'s task-gate tier1 read 10.9 and 10.7 s at a load of 10 to 12, under its 20 s target
  ([gatecli-task-gate-remeasure-2026-12-10](../gatecli-task-gate-remeasure-2026-12-10.md)).
  The rest of rank 4 and rank 6 are open.
```

Where the test time of `internal/gatecli`, `internal/loomcli` and `cmd/lym` goes, why the earlier cuts gained little,
and what would bring each package under its target.
The study changes no code and no test.
Its data: [calls.tsv](calls.tsv) holds every call,
[tests.tsv](tests.tsv) every top-level test of 0.1 s or more per call,
[heavy-tree-waits.tsv](heavy-tree-waits.tsv) the waits `internal/gatecli`'s tests logged,
and [git-processes.tsv](git-processes.tsv) the git processes per test of the traced calls.

## Findings

- The figures the earlier reports hold against the targets come from calls without `--gate`,
  which run the tests marked `//lym:only` too.
  A task's own gate and a landing gate skip those tests, and the packages then read differently.
  Seconds of test time:

  | Package | tier1, no `--gate` | tier1, the tests a task's gate runs | tier2, no `--gate` | Target, tier1 and tier2 |
  |---|---|---|---|---|
  | `internal/gatecli` | 58.5 (one test failed), 64.4 | 29.7 | 61.7, 41.5 | 20 and 30 |
  | `internal/loomcli` | 31.5, 32.6 | the same: it marks no test | 56.4, 46.5 | 15 and 30 |
  | `cmd/lym` | 19.9, 20.0 | 3.5 | 27.6 | none set |

- **`internal/gatecli` waits in a queue of its own.**
  Its tests share a bound of 12 units on heavy process trees, served in the order the tests ask.
  A farm test takes 4 units, so three of them fill the bound and every other test waits behind them:
  in the task-gate call six tests waited 10.9 to 16.1 s for units before they did any work.
  Without the nine farm tests the same tests ran 11.5 s, with no wait logged above 1.6 s.
  The farm tests on their own ran 25.7 s, the length of one of them.
- **`internal/loomcli` spends a third of its time in one idle wait and the rest starting git.**
  One serial test, `TestHubEvents_WritingVerbsRecordOneEventEach`, runs 10.5 to 10.9 s in every call.
  Its cleanup waits out a 10 s patience for a `lym loom pusher` process that a verb left running, and then kills it.
  Without that test the package ran 24.5 s.
  The other tests start 34,104 git processes in one tier1 run, 25,691 of them in the eighteen landing flow tests.
- **`cmd/lym` is not slow where tasks pay for it.**
  A task's gate runs 72 of its tests in 3.5 s.
  The other 29 are whole-repository guards that run at landing or upkeep; they take most of the 20 s and share no parse.
- **The earlier cuts gained little because few of them touched what sets the time.**
  Folding tests, sharing a rig and moving decisions into a pure package changed how many tests and hubs there are.
  None changed the units the farm tests hold, the count of git processes or the idle wait.
  The two cuts that did show a gain removed work of that kind:
  `4fe2c185e` took `internal/loomcli`'s tests out of a serial phase,
  and `fdc4b4775` copied prebuilt hubs in place of building runs.
- **Another gate run beside a call costs more than any cut measured so far.**
  The same `internal/loomcli` tests ran 24.5 s alone and 43.9 and 58.9 s beside another worktree's whole-tree tier2 run.
- Three redesigns carry nearly all of the saving for a task's gate, in this order:
  `internal/gatecli`'s four farm-rig tests leave the task gate (18 s),
  `internal/loomcli`'s fixtures end the pusher (7 to 8 s),
  and `internal/loomcli`'s landing flows start fewer git processes (an estimated 7 to 9 s).
  See [Ranked redesigns](#ranked-redesigns).

## Method

- Every call: `lym gate test --wait --no-carry --host local --tier <n> ./<pkg> -- -count=1 -v`,
  from this worktree at `549548d92`, one at a time in the foreground, with bash's `time` in front.
- **A calls** run a whole package: two per package at tier1, two at tier2 for `internal/gatecli` and `internal/loomcli`,
  and one at tier2 for `cmd/lym`, which holds no tier2 test.
- **B calls** add `-run` and run one group of tests.
  A group that leaves tests out names every other top-level test of the package in its pattern.
  "The tests a task's gate runs" are the tests with no `//lym:only` marker.
- Three B calls (B01 to B03) ran with `GIT_TRACE2_EVENT` set to a directory and `GIT_TRACE2_ENV_VARS=LYM_FIXTURE_GIT`,
  so each git process wrote one trace file, as `cmd/testtiming`'s census does.
  The trace slows git, so no time in this report comes from a traced call but where it says so.
  A process counts toward the test whose temporary directory its repository or its arguments name.
- The fixture marker cannot split these counts into fixture and code under test:
  `internal/hubforge` sets it in the process environment while any fixture build is in flight,
  and the tests run 12 at a time.
- 23 of the 24 calls the study was allowed ran: 11 A calls and 12 B calls.
- **Test** is the time on go's `ok` line.
  **Wall** is the gate's wall time of the tier run.
  **CPU** is the user and system time `time` reported for the call, the build and `go vet` included.
- **Serial** is the summed time of the top-level tests that never pause for `t.Parallel`.
  They run one after another before the others.
  **Parallel** is the summed time of the rest, which run up to 12 at a time under `GOMAXPROCS=4`.
- **Load** is the 1-minute load average from `/proc/loadavg`, read as the call starts.
  It was 10.8 to 35.8; the machine has 12 threads and was never quiet.
- **Other gate runs** are read from the hub's gate run records, by start and end time.
  Two whole-tree tier2 runs of other worktrees overlapped calls: A04 to A07 and the end of A03, and B08 to B10.
- The gate starts every tier command at niceness 10, so its tests give way to whatever else runs.
- What each test builds and checks was read from the code:
  five readers on `claude-sonnet-5-5` each read a share of the three packages' test files whole and listed,
  per test, its fixture, its steps, its waits and what it checks.
  A sixth read the commits that set out to speed these packages up, with the figures their messages give.
  Counts from those readings are marked "from the code"; nothing in them was timed.
- One call failed, A01: `TestRunBuild/AFailedBuildIsNotRerun`, a tier0 test of `internal/gatecli`,
  gives a real shell build 200 ms and read a timeout.
  Its package time stands in the tables.
- `TestVitestJUnitContract` skipped in every `internal/gatecli` call, since this machine has no `node`.
- AMD Ryzen AI 7 445, 12 threads, Go 1.26.8, 08:49 to 09:15 local time.

## Every call

Seconds.
[calls.tsv](calls.tsv) adds the CPU times, the counts and the longest test of each call.

| Call | Package | Tier | Tests run | Test | Wall | Serial | Parallel | Load | Other gate runs |
|---|---|---|---|---|---|---|---|---|---|
| A01 | `internal/gatecli` | 1 | all | 58.5, failed | 62.8 | 0.5 | 327.5 | 16.6 | none |
| A02 | `internal/loomcli` | 1 | all | 31.5 | 33.4 | 13.1 | 151.5 | 21.7 | none |
| A03 | `cmd/lym` | 1 | all | 19.9 | 21.7 | 12.5 | 14.9 | 19.6 | tier2 whole tree, last 14 s |
| A04 | `internal/gatecli` | 2 | all | 61.7 | 63.4 | 0.8 | 508.3 | 19.2 | tier2 whole tree |
| A05 | `internal/loomcli` | 2 | all | 56.4 | 59.2 | 16.1 | 323.4 | 31.8 | tier2 whole tree |
| A06 | `cmd/lym` | 2 | all | 27.6 | 30.3 | 13.8 | 25.9 | 32.8 | tier2 whole tree |
| A07 | `internal/gatecli` | 1 | all | 64.4 | 67.7 | 1.9 | 408.5 | 35.3 | tier2 whole tree |
| A08 | `internal/loomcli` | 1 | all | 32.6 | 34.1 | 13.0 | 161.5 | 35.8 | none |
| A09 | `cmd/lym` | 1 | all | 20.0 | 21.8 | 11.5 | 17.7 | 27.0 | none |
| A10 | `internal/gatecli` | 2 | all | 41.5 | 42.9 | 0.6 | 261.1 | 22.3 | none |
| A11 | `internal/loomcli` | 2 | all | 46.5 | 48.2 | 14.3 | 225.2 | 19.2 | none |
| B01 | `internal/gatecli` | 1 | all, traced | 37.9 | 39.8 | 0.9 | 237.0 | 10.8 | none |
| B02 | `internal/loomcli` | 1 | all, traced | 38.4 | 40.9 | 14.9 | 191.1 | 14.8 | short tier0 runs |
| B03 | `internal/loomcli` | 2 | its four tier2 tests, traced | 19.8 | 22.4 | 1.6 | 20.5 | 15.8 | short tier0 and tier1 runs |
| B04 | `internal/gatecli` | 1 | the tests a task's gate runs | 29.7 | 31.6 | 0.8 | 193.8 | 21.5 | none |
| B05 | `internal/gatecli` | 1 | those less the nine farm tests | 11.5 | 13.6 | 0.8 | 44.6 | 23.1 | none |
| B06 | `cmd/lym` | 1 | the tests a task's gate runs | 3.5 | 6.3 | 2.2 | 3.0 | 20.1 | none |
| B07 | `internal/loomcli` | 1 | the eighteen landing flows | 13.8 | 16.5 | 1.3 | 109.9 | 18.0 | none |
| B08 | `internal/loomcli` | 1 | all but the landing flows | 28.9 | 32.3 | 16.6 | 93.1 | 18.2 | tier2 whole tree |
| B09 | `internal/loomcli` | 1 | all but `TestHubEvents_…` | 43.9 | 46.9 | 4.8 | 369.5 | 19.6 | tier2 whole tree |
| B10 | `internal/loomcli` | 1 | as B09 | 58.9 | 63.5 | 6.0 | 424.4 | 29.9 | tier2 whole tree |
| B11 | `internal/loomcli` | 1 | as B09 | 24.5 | 27.0 | 3.2 | 173.1 | 27.4 | none |
| B12 | `internal/gatecli` | 1 | the nine farm tests | 25.7 | 27.6 | 0.0 | 79.7 | 20.4 | none |

A06 also waited 28.2 s for a gate slot, which its wall leaves out.

## internal/gatecli

### Where the time goes

`heavytree_test.go` bounds the heavy process trees the package's tests hold at once, because the gate's memory guard
counts the test binary and every process it starts against one limit.
The bound is 12 units.
A test over a farm rig takes 4, a test that starts `lym gate test` processes whose tiers build Go code takes 2,
and a light one takes 1.
Tests are served in the order they ask, each getting all its units at once, and a wait of 1 s or more is logged.

The call over the tests a task's gate runs, B04, 29.7 s:

| Test | Units | Waited for units | Ran after the wait |
|---|---|---|---|
| `TestFarmWorktreeFlowsOnOneLiveFarm` | 4 | 3.4 | 17.0 |
| `TestFarmLeaseFlowsOnOneLiveFarm` | 4 | 6.7 | 8.4 |
| `TestFarmListenerLifeCycle` | 4 | 10.9 | 7.6 |
| `TestFarmRunOfAPythonFixtureReadsTheJUnitFileTheFarmReturns` | 4 | 15.6 | 5.0 |
| `TestFallbacksOverAScriptedFarm` | 1 | 14.1 | 1.6 |
| `TestFarmListenAuthenticatesTheFarm` | 1 | 16.1 | 2.2 |
| `TestGateTest_DetachedRun_OutsideAHub` | 1 | 15.9 | 0.3 |
| `TestGateTest_DetachedRun_FrontLifeCycle` | 1 | 15.7 | 9.3 |
| `TestGateTest_LiveFlowsOverOneHub` | 2 | under 1 | 11.7 |
| `TestGateTest_ScopeFlows` | 2 | under 1 | 9.0 |

- The package's 29.7 s is the 15.7 s `TestGateTest_DetachedRun_FrontLifeCycle` waits plus the 9.3 s it runs,
  and the binary's start and end.
  A light test waits that long because three farm rigs fill the bound and the fourth is ahead of it in the queue.
- The no-`--gate` calls add the upkeep-only .NET tests.
  `TestFarmRunOfADotnetFixtureGetsOnlyThePackagesItLacks` takes 4 units and ran 38.1 to 56.2 s,
  4.8 to 29.2 s of it waiting;
  `TestGateTest_DotnetFixture` ran 23.3 to 56.7 s, up to 40 s of it waiting.
  Which test reaches the bound first differs from run to run,
  so the no-`--gate` package time ran from 37.9 s (B01, traced) to 64.4 s (A07) on the same code.
- The farm tests alone, B12, ran 25.7 s, and only two of them waited: there the longest test sets the time.

Inside the farm tests, from B12 and from the code:

| Test | Alone | What it does |
|---|---|---|
| `TestFarmWorktreeFlowsOnOneLiveFarm` | 25.4 | One farm server; 10 spawned `lym gate test` calls, 8 of which run a real `go test` or `go build`, 3 of them on this machine and the rest on the farm; a spawned `lym gate status` poll loop before each farm call. Its first step ran 15.6 s and the module download step 6.2 s. |
| `TestFarmRunOfAPythonFixtureReadsTheJUnitFileTheFarmReturns` | 19.0 | One farm server with caches of its own; a local and a farm call, each running the Python hub's build step and pytest. |
| `TestFarmLeaseFlowsOnOneLiveFarm` | 18.8 | Two farm server starts; about 13 farm runs over a lease, 4 spawned gate calls and 4 real `go test` runs. Its steps ran 5.6, 7.0, 3.0 and 1.4 s; one row waits out a 1 s timeout and a 1 s grace. |
| `TestFarmListenerLifeCycle` | 7.4 | Three farm server starts, 9 spawned gate calls, two pairings; waits of 1 s on the listener's drain. |
| `TestFarmPair`, `TestFarmListenAuthenticatesTheFarm`, `TestStartScript`, `TestFallbacksOverAScriptedFarm` | 3.1, 2.7, 1.8, 1.4 | Light: 1 unit each. |

The tests that are no farm test, B05, 11.5 s:

| Test | Seconds | What it does, from the code |
|---|---|---|
| `TestGateTest_LiveFlowsOverOneHub` | 10.7 | 33 spawned gate calls over one hub; one step waits out a 3 s tier timeout (3.1 s), one runs a real `go test` (1.9 s). |
| `TestGateTest_DetachedRun_FrontLifeCycle` | 9.4 | 22 detached-run fronts; one step holds a run for a 4 s join cap (4.5 s). |
| `TestGateTest_ScopeFlows` | 7.4 | 45 spawned gate calls over stand-in tier commands. |
| `TestGateTest_FailureAndObserverFlows` | 3.9 | One step waits out a 1 s tier timeout (2.2 s). |
| `TestGateTest_PackageBudget` | 3.7 | A real `go test` in two rounds. |
| `TestGateRedFirst` | 3.0 | About six real `go test` runs. |

- Git is no cost here: the whole package started 2,826 git processes in B01, against `internal/loomcli`'s 34,104.
- CPU follows the farm tests.
  B05 used 39 CPU seconds, B04 123 and B12 107:
  the farm tests compile Go on the farm and here, and each rig copies a farm server and `lym`.
- No non-farm test uses the built `lym`: a gate call there starts the test binary again in a helper role.

### Why the earlier cuts gained little

| Commit | What it did | What it gained | Cause |
|---|---|---|---|
| `51fbb0224` | Split the long scenario tests into parallel rows, a hub each | 31.9 and 39.6 s before, 48.0 and 45.9 s after, at higher load | The package's time was that of an upkeep-only .NET test, which the calls ran without `--gate`. |
| `e088819e9` | Bounded heavy process trees at six units | Not timed | It made the package's time a queue; the bound and its weights were unmeasured choices. |
| `fae477c70` | Folded narrow farm tests into broad ones | Not timed | It removed rigs, and rigs were at most a third of the tests' time ([test-time-remeasure-2026-12-06](../test-time-remeasure-2026-12-06/report.md)). |
| `65dc89da1` | Broad flow tests in place of narrow ones | Median 71.9 s before, 81.5 s after | Tier1 tests rose from 50 to 63, and a flow that shares a rig runs its steps one after another. |
| `efed314ed` | Farm tests share one live farm | Merged flows 145.8 to 61.5 s of test time; package 645.3 to 664.5 s | One farm means one serial flow that holds its units for the whole of it. |
| `84d4f84c1`, `e7e532502` | Farm and non-farm decisions into `internal/farmcore` and `internal/gatecore` | Not timed | Tier1 tests fell from 64 to 40, but the rows that went were cheap steps over hubs that stayed; the farm rigs stayed. |
| `741be8244` | Cut farm integration tests | tier1 wall 43.5 and 41.1 s to 37.2 and 34.6 s | A real cut of farm runs; the calls still ran the upkeep-only tests, so the target stayed out of reach. |
| `34b2b4896` | Split the farm flow over two farms; 12 units, weighted, served in order | tier1 within the spread, tier2 71.2 and 71.4 s to 53.4 and 57.6 s | Two rigs of 4 units each now run side by side, and serving in order makes light tests wait behind rigs. |

- The before-and-after pairs whose command is on record ran without `--gate`.
  The upkeep-only .NET tests, 23 to 57 s each, so set both sides and hid what the cut did to the tests a gate runs.
- Tests came back as fast as they went: tier1 tests are 44 now against 40 after `e7e532502`.
  The Python farm test (`3faabea7f`) is one of them, a fourth rig of 4 units.

### What the tests check

From the code.

| Group | Tests | Where its decisions are | What needs a live rig |
|---|---|---|---|
| Scope, markers, carry and guard selection | `TestGateTest_ScopeFlows` | `internal/gatecore`, with 59 tier0 tests; the flow repeats rows of its scope, marker, guard and carry tables | That the verb reads a real hub's diff and config and reaches those rules: a few calls, not 45. |
| A tier run's life: timeouts, kills, slots, records | `TestGateTest_LiveFlowsOverOneHub`, `TestGateTest_FailureAndObserverFlows`, `TestRunTier…`, the memory cap tests | Mixed with process handling in `tierrun.go` and `run.go` | Real processes: a kill, a timeout and a process group are the behaviour. |
| Detached runs and their fronts | `TestGateTest_DetachedRun_FrontLifeCycle`, `…_OutsideAHub` | `internal/gatecore`'s detach rules, tested at tier0 | A real detached process and its lease file; one flow. |
| Red-first | `TestGateRedFirst`, the Python and TypeScript checkout tests | The verdict is a pure function; each row takes a hub | A checkout of the base and a real test run, once per language. |
| Farm placement, fallback and re-run | `TestFallbacksOverAScriptedFarm`, rows of `TestFarmLeaseFlowsOnOneLiveFarm` | `internal/farmcore` (6 tier0 tests) and `placeRun`, `runFarm` and `rerunAfterFarm` in `farmroute.go`, which mix the choice with slots and shell runs | Nothing for the scripted rows; they need a hub only for paths. |
| The farm listener's life: start, refuse, drain, replace | `TestFarmListenerLifeCycle`, `TestFarmListenAuthenticatesTheFarm` | `farmcore.ListenRefusal`, `MayStartListener` and `ListenerDrain`, tested at tier0 | Real processes for the listener lock, the handshake and a drain with a run in flight. |
| A run on the farm matches a local run | `TestFarmWorktreeFlowsOnOneLiveFarm`, the Python test, the two .NET tests | None: the claim is about the real toolchain on a real farm | A farm server, a toolchain and a real test run. |
| Farm attempts over a lease | `FarmAttempt` rows of `TestFarmLeaseFlowsOnOneLiveFarm` | `farmcore.AttemptEndOf`, tested at tier0, and `TestRunFarmAttemptJudgesOnTheCallersSide` over a scripted lease | The rows where the farm kills, times out or keeps a build. |
| Pairing and the start script | `TestFarmPair`, `TestStartScript` | Rendering is tested at tier0 | The script run by a real shell. |

The pure cores are built:
`internal/gatecore` and `internal/farmcore` hold the rules, and their tests take milliseconds.
What is left at tier1 is wiring and real processes.
Moving more decisions out would shorten `TestGateTest_ScopeFlows`, which does not set the package's time.

### Farm tests: cost and options

The farm tests cost a task's gate 18.2 s: 29.7 s with them (B04) and 11.5 s without (B05).
The four rig tests cause all of it:
the five other farm tests take 1 unit each or none and ran 3.1 s or less alone.
The same tests run again at every landing whose change reaches the package, in the landing gate's tier2 run.

| Option | Task gate, tier1 | Landing gate | What it loses |
|---|---|---|---|
| Keep every farm test in every gate | 29.7 | 29.7 or more | Nothing. Both targets stay missed in a task gate and at their edge at landing. |
| Mark the four rig tests for the landing key | about 12 | 29.7 or more | A change that breaks a run on a live farm passes its own gate and fails at landing, which costs a landing round. The five light farm tests still run in the task gate. |
| Mark the four rig tests `upkeep` | about 12 | about 12 | The break lands on `main` and becomes a bug note at the next upkeep run. The gate's farm path then has no check between upkeep runs. |
| Mark all nine farm tests for the landing key | 11.5 | 29.7 or more | As the second row, and pairing, the start script and the scripted fallbacks lose their task-gate check for a saving under 1 s. |

Recommended: the second row.
A break of the farm path stops before `main`, the task gate meets its 20 s target with room,
and the cost is one marker line on four tests.
The landing gate keeps its 29.7 s until the bound or the rig tests change, which the redesign below takes up.

### Redesign

1. **The four rig tests leave the task gate**, as recommended above.
   The task gate's tier1 goes from 29.7 to about 12 s; 11.5 s was measured without any farm test.
   No coverage is lost; the four tests move to the landing gate.
2. **The bound is sized from measured memory.**
   Its 12 units and its weights were never measured.
   A run that records each tree kind's peak memory against the guard's limit would say how many rigs fit.
   At landing the four rigs and the two gate flows then run side by side,
   and the package's time falls toward its longest test:
   about 20 s as B04's holds stand, 25 s as B12's do.
   Light tests, which start nothing heavy, could also be served past a waiting rig.
3. **`TestFarmWorktreeFlowsOnOneLiveFarm` is cut.**
   It runs three local `go test` calls to compare their logs with the farm's,
   and it polls `lym gate status` in a new process before each farm call.
   Comparing the farm's log with a recorded one, and waiting on the listener's state file in process, removes both.
   Its 15.6 s first step is the target; no figure for the saving exists until it is tried.
   Lost: the check that a local and a farm run of the same commit print the same log today.
   A recording that can go stale replaces it.
4. **The non-farm waits shrink.**
   The 4 s join cap, the 3 s tier timeout and the 1 s timeout are injected values that the tests wait out.
   Shorter ones cut `TestGateTest_DetachedRun_FrontLifeCycle` and `TestGateTest_LiveFlowsOverOneHub` by up to 4 and 3 s.
   The package then goes from 11.5 toward 8 s, bounded by `TestGateTest_ScopeFlows`.

With the first step the tier1 target is met.
The tier2 target of 30 s is at its edge already when read as the landing gate runs it, 29.7 s alone,
and the second step brings it under.

## internal/loomcli

### Where the time goes

The package's time is its serial tests one after another, then its parallel tests.
Alone, at tier1: 13.0 and 13.1 s serial, and 18.4 and 19.6 s for the rest (A02, A08).

**The serial phase is one wait.**
`TestHubEvents_WritingVerbsRecordOneEventEach` ran 10.5 to 10.9 s in every call that held it.
It is serial because it sets an environment variable.
It runs three `lym` verbs over a hub, and its fixture's cleanup, `waitForFixtureProcessesToExit`,
waits up to `fixtureProcessPatience`, 10 s, for the processes under its temporary directories to exit.
One never does: every call logged `lym loom pusher --worktree … --board` still running after 10 s, and killed it.
The test's own work is under 1 s.
Without the test the package ran 24.5 s alone (B11), against 31.5 and 32.6 s.
In the 2026-12-07 calls the slowest test of one run took 9.0 s, so this test did not take 10 s then;
the pusher changes of 2026-12-09 (`e49384891`, `549548d92`) came between.

**The parallel phase is git processes.**
One tier1 run started 34,104 git processes (B02): 25,421 at top level and the rest their children.
The test binary started 25,171 of them itself.
A call uses about 102 CPU seconds, 47 of them system time, for 33 to 34 s of wall.

| Tests | Git processes | Share |
|---|---|---|
| The fourteen `TestFinalizeQueue_*` and `TestFinalize_IndexRow*` tests | 21,137 | 62% |
| `TestParentPush_*` (three) and `TestLocalLanding_FlowOverOneHub` | 4,554 | 13% |
| Processes in no test's directory, most of them the hub templates built once per binary | 3,912 | 11% |
| The other 73 tests that start git | 4,501 | 13% |

The landing flows, with what each builds, from the code:

| Test | Git processes | Alone (B07) | Runs added | Finalize calls |
|---|---|---|---|---|
| `TestFinalizeQueue_LandsABatch` | 3,099 | 11.8 | 17 | 12 |
| `TestFinalizeQueue_BatchLeavesOutRuns` | 2,213 | 6.7 | 17 | 2 |
| `TestFinalizeQueue_SingleRunFlow` | 1,819 | 7.9 | 6 | 6 |
| `TestFinalizeQueue_BatchRecordsAndGuards` | 1,763 | 7.9 | 9 | 7 |
| `TestFinalizeQueue_BisectsAFailedBatch` | 1,681 | 7.6 | 8 | 4 |
| `TestFinalizeQueue_BisectionStops` | 1,588 | 7.1 | 11 | 4 |
| `TestFinalizeQueue_SingleRunLockAndBackstop` | 1,554 | 7.0 | 6 | 5 |
| `TestFinalizeQueue_ActsOnItsOutcome` | 1,497 | 6.7 | 8 | 6 |
| `TestParentPush_BeamRunsOnThePrime` | 1,346 | 6.1 | 5 and a template's 2 | 0 |
| `TestParentPush_PlainRunsOnThePrime` | 1,344 | 8.0 | 1 and a template's 13 | 0 |
| `TestFinalize_IndexRowOverRealParents` | 1,312 | 5.8 | 4 | 5 |
| `TestFinalizeQueue_FailureFlow` | 1,184 | 5.3 | 8 | 7 |
| `TestLocalLanding_FlowOverOneHub` | 1,166 | 6.4 | a template's 4 | 9 |
| `TestFinalizeQueue_BatchGivenUpForItsLeader` | 1,146 | 4.8 | 4 | 3 |
| `TestFinalizeQueue_BatchMeetsAMovingParent` | 1,104 | 3.9 | 6 | 3 |
| `TestFinalize_IndexRowOfHandLandings` | 823 | 3.8 | 4 | 5 |
| `TestParentPush_ABeamParentsLandings` | 698 | 3.2 | 5 | 0 |
| `TestFinalizeQueue_AFlakyBatchGateLandsTheBatchWithNoFlakySection` | 354 | 1.3 | 2 | 1 |

- The fourteen queue tests add 115 runs while they run and make 70 Finalize calls.
  Adding one run is a pair add through fabric, two pushes, a board write and push, and a commit,
  and each of those verbs starts tens of git processes:
  [fabric-engine-redesign-2026-12](../fabric-engine-redesign-2026-12.md) counts 28 to 30 for an add
  and up to 41 for a push.
- No wait hides in them: lock polls are injected at 10 ms and the batch waits are off.
- Each of the fourteen also reconciles the stencil registry into a new directory.
  Another helper of the package caches that reconcile per binary.
- The parallel phase follows the process count, about 0.5 to 0.6 s per thousand git processes:
  the landing flows alone, 25,691 processes, took 12.5 s after their serial test (B07),
  and the whole package, 34,104, took 18.4 to 21.3 s (A02, A08, B11).
- The other tests copy 85 hubs, from the code, at two git commands and a tree rewrite each.
  The slowest of them is `TestLoomVerbsOverABadReedPair`, 4.2 and 5.9 s in the two calls alone.
  They set no floor:
  without the landing flows the package ran 28.9 s (B08), 16.6 s of it serial, beside another gate run.

**tier2** adds four tests.
Alone as a group they ran 19.8 s (B03).
`TestIntegrationParkedRun_DownWaitsForTheMarkThenResumeReopens` took 14.0 to 16.5 s in every call:
its cleanup waits out the same 10 s patience on two `lym loom pusher` processes.
The whole package took 46.5 s at tier2 alone (A11) and 56.4 s beside a whole-tree tier2 run (A05).

### Why the earlier cuts gained little

| Commit | What it did | What it gained | Cause |
|---|---|---|---|
| `5a63afc8b` | More tests in parallel over copied pairs | 17.8 and 7.4 s before, 5.4 and 8.2 s after | The spread hid it; builder calls fell from 293 to 273. |
| `4fe2c185e` | Twelve serial tier2 tests made parallel | Package 92.7 to 55.8 s; serial tests 46.8 to 4.0 s | It worked: a serial phase adds its whole length to the package. |
| `fae477c70` | Folded smoke tests | Not timed | Three tests fewer; the process count stayed. |
| `fdc4b4775` | Landing tests copy prebuilt hubs and share batch calls | Median 82.8 to 48.7 s | It worked: a copied template replaces the verbs that build runs. |
| `7a25dac71` | Verb decisions into `internal/loomcore`; one hub per flow | Not timed | Tier1 tests fell from 98 to 83 and builder calls from 526 to 520. `internal/loomcore` took seven decisions in 250 lines, none of them a landing decision, so the flows that start the git processes stayed. |
| `83b144d63` | Skipped push backoff and lock poll waits; split five flows into ten tests | Package 16.8 to 26.5 s after, 27.2 to 33.3 s before; summed test time unchanged | The backoff cut was real, 7 s off two steps. Each split half got a hub of its own, which added git processes. |

- Since `83b144d63` the package gained 9 tier1 tests and 21 builder calls, and the pusher wait.
  Its tier1 time alone is now 31.5 and 32.6 s, above every after figure of 2026-12-07.
- [loomcli-tier1-remeasure-2026-12-07](../loomcli-tier1-remeasure-2026-12-07/report.md)
  named fixture work as the next cut.
  The process counts here confirm it and say which fixtures: the runs the queue tests add one by one.

### What the tests check

From the code; the tier1 and tier2 tests in groups.

| Group | Tests | Where its decisions are | What needs a live hub |
|---|---|---|---|
| Queued Finalize: batches, leave-out causes, bisection, gate verdicts, guards | The fourteen queue and index-row tests | `internal/landingshed`, whose own tests cover join order, each leave-out cause, verdict routing, bisection steps, the flaky re-run and the owner checks. Thirteen overlaps were found between the two packages' tests. | That `lym loom`'s wiring hands Finalize real deps over a real hub: one single landing, one batch, one failed batch and one index row. |
| Parent push | `TestParentPush_*` | `internal/runpusher`'s `TestDecideParentPush` | One flow that a landing on a real origin is pushed and a refused one is not. |
| Local landing and landing seams | `TestLocalLanding_FlowOverOneHub`, `TestLandingDeps_*` | `internal/landingshed` | Real merges and a real origin. |
| Wiring: one seam reads config or records from a real hub | About 18 tests, 19 hub copies | Three have a decision core left in `internal/loomcli` | The read from real paths; six of them could be steps over one hub. |
| Records written to the records repository | About 12 tests, 22 hub copies | The row tables of the approve and seed verbs are pure | Real commits; two tests copy 13 hubs for rows that differ in a few files. |
| Decision, peer and project reads | 8 tests, 13 hub copies | Partly in `internal/loomcore`; `TestRaddleRunFiling` copies 6 hubs to read a board file | A diff against a merge base. |
| Git history reads | 9 tests, 8 hub copies | Path classification rules are pure and still in `internal/loomcli` | Rename detection and merge bases. |
| Await and parked rows | 5 tests, 7 hubs | `internal/runfsm` and `internal/loomshed` | Real merges. |
| Hub events, notices and mail | 4 tests | Text assembly is pure | Three spawned `lym` verbs; a creel daemon. |
| A run's life over tmux, tier2 | 4 tests | Tested at tier0 already | Live tmux, panes and detached drivers. |

`internal/loomcore` is small because the decisions that cost test time were never in `internal/loomcli`:
they are in `internal/landingshed`, and `internal/loomcli`'s queue tests prove them a second time through the verb.

### Redesign

1. **The fixtures end the pusher.**
   A fixture that runs `lym` verbs ends the hub's `lym loom pusher` before it waits for the rest,
   or the wait kills a process whose arguments name the pusher at once.
   tier1 goes from 31.5 and 32.6 s to about 24.5 s, as measured without the test.
   tier2 loses up to 10 s of `TestIntegrationParkedRun_…`, which no call measured.
   No coverage is lost.
   Whether a verb should leave a pusher behind in a hub with no run is a separate question this study did not read.
2. **The queue tests keep the wiring and give the decisions back.**
   Four flows stay in `internal/loomcli`:
   one run that lands alone, one batch, one failed batch that bisects, and one index row.
   Each takes its runs from a registered template, as the landing tests have since `fdc4b4775`,
   and reconciles the stencils once per binary.
   The phases that walk every leave-out cause, every bisection stop and every guard go,
   since `internal/landingshed`'s tests hold those rules.
   At the present 1,500 git processes per queue test, four flows start about 6,000 where fourteen start 21,137.
   That is 15,000 fewer, or 7 to 9 s of the parallel phase at the rate measured above.
   With the first step tier1 reaches about 16 to 17 s.
   Lost: the proof over real git of each of the eleven leave-out causes and of each bisection stop.
   Whether `internal/landingshed`'s tests of those rules drive its real collaborators was not read.
   That decides how much is lost.
3. **The parent push flows shrink the same way.**
   `TestParentPush_PlainRunsOnThePrime` copies a template of 13 pairs and uses 12.
   One flow over a template of three or four pairs, with the decision rows left to `internal/runpusher`,
   takes about 2,000 more git processes out, or 1 s.
4. **The single-seam tests share hubs.**
   Three sets of tests become steps over a few hubs:
   the seven that copy a hub for one seam check, the three that repeat one merge setup,
   and the approve and seed rows with their 13 hub copies.
   From the code this removes about 30 hub copies; their share of the time was not measured and is small.

Steps 1 to 3 together bring tier1 to about 15 to 16 s against its 15 s target, at this load and alone.
tier2 then reads about 30 s, from 46.5 s less the same 16 to 17 s, at its target's edge.
The lever under all of it is outside this package: a fabric verb starts tens of git processes,
and every test that adds a run or lands one pays that.

## cmd/lym

### Where the time goes

A tier1 call with no `--gate`, A09, 20.0 s:

| Tests | Count | Serial | Parallel | Longest parallel test |
|---|---|---|---|---|
| No marker: a task's gate runs them | 72 | 1.7 | 5.4 | 2.2 |
| `//lym:only parent-align finalize` | 27 | 9.8 | 4.8 | 3.0 |
| `//lym:only upkeep` | 2 | 0 | 7.5 | 7.3 |

- A task's gate runs the first row alone: 3.5 s of test time and 6.3 s of wall (B06).
- The landing-only guards hold the time.
  Twenty of them are serial,
  led by `TestCrossCompileLinux` (3.7 s) and `TestTierPurity_UntaggedTestsSpawnNothing` (2.1 s).
- From the code, no two guards share a walk or a parse.
  `scankit.Walk` reads every file again on each call and keeps a parse only within one walk.
  Fourteen sites walk and parse the whole module, so one run parses each production file about ten times
  and each test file seven or eight times, and walks the tree 27 times.
- The call uses 54 to 57 CPU seconds for 22 s of wall:
  the cross-compile, `go list` and the dead-code analysis run beside the serial guards.
- The 33.6 to 36.3 s of [test-time-remeasure-2026-12-06](../test-time-remeasure-2026-12-06/report.md)
  held three tests of 11.6 to 14.5 s.
  `TestAreaHubRefusal` was one of them and now runs 1.2 to 3.2 s;
  the other two are the upkeep-only ones, which no task or landing gate runs.

### Why the earlier cuts gained little

Nothing cut this package's tests; its count stayed between 95 and 102.

| Commit | What it did | Effect |
|---|---|---|
| `2326ef4da` | Marked the whole-repository guards for the landing keys and the dead-code and .NET tests for `upkeep` | It is why a task's gate now takes 3.5 s. The guards' own cost stayed, paid once per landing. |
| `f2016b86c` | Watch patterns on guards | A narrowed gate skips guards no changed file concerns. |
| `687d3580a`, `77320b323` | Moved two guards into small packages of their own | The binary every task builds got smaller. |

A reading without `--gate` shows 20 s, which is the cost of a call no gate makes.

### What the tests check

From the code.

| Group | Tests | Needs |
|---|---|---|
| Repository-wide rules: about 40 guards over the module's Go files, stencils and docs | Landing-only, bar 13 watched guards a task's gate also runs | File reads and `go/parser`; three start the Go toolchain and one runs `dotnet build`. |
| The `lym` binary's wiring: root command, dispatch, exit codes, help | Tier0 tests of `main.go` and the command tree | Nothing. |
| The built binary over a hub | 12 tier1 tests, 17 spawned `lym` processes, 10 hub fixtures | A built `lym` and a hub; no wait. |

There is no decision to move: the guards are checks over source text, and the wiring tests are already at tier0.

### Redesign

The package needs none for a task's gate.
At landing, an estimated 15 s of test time, from the serial tests and the longest parallel one above:

1. **One parse serves every guard.**
   `scankit` keeps the module's files and their parsed form for the life of the test binary, built once on first use.
   The guards read it and change nothing, so they can call `t.Parallel`.
2. The landing figure then falls toward the Go toolchain tests, 3 to 4 s, which no parse helps.

The saving is about 10 s per landing and nothing per task gate.
No coverage is lost.
No target was set for this package, and none is needed below the default package budget of 60 s.

## Ranked redesigns

By test time saved in a task's own gate when the task touches the package.
Of the 650 first-parent commits on `main` since 2026-11-26,
144 touch `internal/gatecli`, 142 `internal/loomcli` and 129 `cmd/lym`.

| Rank | Redesign | Task gate saving | Landing gate saving | Basis | Size |
|---|---|---|---|---|---|
| 1 | `internal/gatecli`: the four farm-rig tests run at landing only | 18 s, to about 12 s | none | B04 against B05 | darn |
| 2 | `internal/loomcli`: fixtures end the pusher | 7 to 8 s, to 24.5 s | 7 to 8 s, and up to 10 s more of the tier2 test | A02 and A08 against B11 | darn |
| 3 | `internal/loomcli`: four queue flows over run templates, the decisions left to `internal/landingshed` | an estimated 7 to 9 s | the same | 0.5 to 0.6 s per thousand git processes | motif: the templates, the phases that go, and the check of what `internal/landingshed` already proves |
| 4 | `internal/gatecli`: shorter injected waits in the non-farm flows | up to 3 s, after rank 1 | up to 3 s | step times in B05 | darn |
| 5 | `internal/loomcli`: one parent push flow; single-seam tests share hubs | an estimated 1 to 2 s | the same | process counts | darn |
| 6 | `internal/gatecli`: the heavy-tree bound sized from measured memory; `TestFarmWorktreeFlowsOnOneLiveFarm` cut | none after rank 1 | an estimated 5 to 10 s | holds in B04 and B12 | darn |
| 7 | `cmd/lym`: one parse for every guard, guards in parallel | none | an estimated 10 s | A09's split | darn |

- Ranks 1 and 2 are measured, need no design and together take 25 s off the two packages' task gates.
- Rank 3 is the only one whose saving is a model, and the only one that gives up coverage at tier1.
- After ranks 1 to 3: `internal/gatecli` about 12 s against 20,
  `internal/loomcli` about 16 to 17 s against 15, and `cmd/lym` 3.5 s.
  Rank 5 takes `internal/loomcli` to about 15 to 16 s.
- A before-and-after pair for any of them should run with the gate key whose tests it means to cut, alone,
  with the hub's gate status read before each call:
  a whole-tree run beside a call raised these figures by up to 2.4 times.

## Limits

- Two calls a side at most, on a machine at a load of 11 to 36; a difference under a few seconds says nothing.
- B04, B05, B06, B11 and B12 are single calls.
- The split of a package's time into a serial and a parallel phase is arithmetic over the tests' own times;
  the binary's start and end are in neither.
- The landing gate was not run: its figures are tier1 calls over the tests that gate's key would run.
- The readings of the code were made by other readers and checked only where a figure here rests on them.
- The saving per thousand git processes rests on three calls, and the traced counts on one run each.
