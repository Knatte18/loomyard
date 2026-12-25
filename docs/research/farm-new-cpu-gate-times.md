# Landing gate times on Septim before and after its new CPU

```yaml
date: 2026-12-25
commit: 4efd326e5
by: farm-new-cpu-gate-times, farm-32-threads-gate-times and farm-pair-watch-limit, darn writers on claude-opus-5-6
status: open
outcome: >-
  open; WSL on Septim now has all 32 threads and a file-watch limit of 512, up from 128;
  the farm tests' toolchain directory is filled in advance and the race in `TestUntilStop_EnvelopeCurrency` is fixed
  (`farm-pair-watch-limit-decisions`);
  the hub view's two restart tests now hold their port across a restart (step 5);
  the number of run slots, the limit of 12 units and the policy reread are not acted on.
```

At 32 threads a lone landing gate's `tier2` is 6 to 9 % faster than at 16, and 28 to 39 % faster than on the old CPU.
Two gates at once take 78 s at 32 threads, against 93 s at 16.

The limit on file watches was the cause of the first pair's failures at 32 threads:
with the limit raised from 128 to 512, none of those 14 tests failed in three more pairs.
One of the six gates still failed, on a test that opens no file watch and races with its own loop.
So the watches no longer stand against two run slots, but the three pairs were not free of failures.

What bounds a lone gate is `internal/gatecli`, and there one test, `TestPeerLinkFlows`.
It waits 14 to 19 s for other tests to free their share of a limit, and then works for 12.6 s, mostly on one-second timers.
More threads help with neither.

| `tier2`, wall seconds | Old CPU, 16 threads | New CPU, 16 threads | New CPU, 32 threads |
|---|---|---|---|
| Lone gate, `07eeb1630` | 73.8 | 57.9 | 52.8 |
| Lone gate, `1087ffa43` | 89.4 | 57.7 | 54.4 |
| Pair of gates | not measured | 93.0 | 77.6 |

On 2026-12-25 Septim's Ryzen 7 9800X3D (8 cores, 16 threads) was replaced with a Ryzen 9 9950X3D (16 cores, 32 threads).
WSL2 there first kept `processors=16` in `.wslconfig`, which gave the round at 16 threads.
Later that day it was raised to 32 and WSL restarted, which gave the round at 32.
At about 12:15 `fs.inotify.max_user_instances` there was raised from 128 to 512, with no restart, and three more pairs ran.
Go built with `-p=32` in every run of that round and `-p=16` in every earlier one, so the farm did give the runs all 32 threads.
Both rounds ran at most 12 tests at once within a package, through `-parallel=12`.

## Results

Each call was `lym gate test --gate finalize --no-carry --host farm` in a checkout of the commit.
Only `tier2` is compared; it covers `tier0` and `tier1`.

| Commit | CPU and threads | Wall s | CPU s | Passed | Skipped | Failed |
|---|---|---|---|---|---|---|
| `07eeb1630` | old, 16, 1 run | 73.8 | 535 | 39,734 | 59 | 0 |
| `07eeb1630` | new, 16, median of 3 | 57.9 | 412 | 39,741 | 56 | 0 |
| `07eeb1630` | new, 32, mean of 2 | 52.8 | 587 | 39,741 | 56 | 0 |
| `1087ffa43` | old, 16, 1 run | 89.4 | 529 | 39,764 | 57 | 0 |
| `1087ffa43` | new, 16, median of 3 | 57.7 | 410 | 39,764 | 57 | 0 |
| `1087ffa43` | new, 32, median of 3 | 54.4 | 594 | 39,764 | 57 | 0 |

`07eeb1630` has two runs at 32 threads, since its first measured run failed one test.
A failed run skips the `lymnet` module and the tests the farm cannot run, so its wall time does not compare.

CPU seconds are those `lym gate report` sums over the test packages, so they leave out builds and vet.
They rose by 42 and 45 % from 16 to 32 threads for the same tests.
Two threads that share a core each run slower, which probably explains most of the rise.
CPU time therefore compares only between rounds at the same thread count.

**The old CPU's noise.**
From 2026-12-24 to the swap, 22 `finalize` runs on Septim passed `tier2`:
median 95.7 s, middle half 78.0 to 110.6 s, range 67.9 to 163.5 s.
They ran on different trees, and some shared the farm with other runs, so this spread is wider than that of one commit on an idle farm.
Every passed measured run on the new CPU was faster than the fastest of them.

**The gain from 16 to 32 threads is small but outside the noise.**
The lone runs after warm-up took 57.4 to 58.4 s at 16 threads and 51.7 to 54.6 s at 32.

### Every run at 32 threads

In the order they ran, all on 2026-12-25.
The farm's queue and slots were empty before each lone call and before each pair.
The last six ran with the raised file-watch limit.
The load is Neve's one-minute average just before the call; Septim's own load was not read.

| Start (+01:00) | Commit | Use | Wall s | CPU s | Failed | Neve load | Free RAM root, MB |
|---|---|---|---|---|---|---|---|
| 11:59:52 | `07eeb1630` | warm-up | 90.8 | 624 | 0 | 0.84 | 23,904 |
| 12:01:43 | `07eeb1630` | measured, failed | 48.2 | 589 | 1 | 0.68 | 21,468 |
| 12:02:41 | `07eeb1630` | measured | 53.9 | 593 | 0 | 0.89 | 21,457 |
| 12:03:45 | `07eeb1630` | measured | 51.7 | 580 | 0 | 1.68 | 21,446 |
| 12:04:47 | `1087ffa43` | warm-up | 72.6 | 601 | 0 | 1.85 | 21,435 |
| 12:06:10 | `1087ffa43` | measured | 54.6 | 596 | 0 | 1.58 | 20,228 |
| 12:07:15 | `1087ffa43` | measured | 54.4 | 594 | 0 | 1.46 | 20,217 |
| 12:08:19 | `1087ffa43` | measured | 53.3 | 589 | 0 | 1.45 | 20,206 |
| 12:09:32 | `07eeb1630` | pair, failed | 79.1 | 565 | 7 | 1.22 | 20,195 |
| 12:09:32 | `1087ffa43` | pair, failed | 79.6 | 629 | 7 | 1.22 | 20,195 |
| 12:15:50 | `07eeb1630` | pair 1 | 76.9 | 614 | 0 | 1.37 | 19,845 |
| 12:15:50 | `1087ffa43` | pair 1, failed | 73.4 | 616 | 1 | 1.37 | 19,845 |
| 12:17:24 | `07eeb1630` | pair 2 | 77.8 | 628 | 0 | 2.63 | 19,823 |
| 12:17:24 | `1087ffa43` | pair 2 | 77.2 | 622 | 0 | 2.63 | 19,823 |
| 12:19:00 | `07eeb1630` | pair 3 | 77.6 | 622 | 0 | 2.08 | 19,801 |
| 12:19:00 | `1087ffa43` | pair 3 | 77.8 | 624 | 0 | 2.08 | 19,801 |

Failed tests are counted without the parent tests that fail with them; the gate's own counts include those and are 2, 11, 11 and 2.

The farm offered two run slots and a RAM root of 23,904 MB.
`lym gate status`, read every five seconds during the first pair, showed 20,195 MB free each time.
A figure that never moves while two gates run is probably not refreshed during a run, so what the pair used is unknown.

### Every run at 16 threads

In the order they ran, all on 2026-12-25.
The farm's queue and slots were empty before each of the first eight calls and before the last pair.
Between 20,173 and 23,904 MB of the RAM root was free before the calls.

| Start (+01:00) | Commit | Use | Wall s | CPU s | Neve load |
|---|---|---|---|---|---|
| 11:36:03 | `07eeb1630` | warm-up | 98.0 | 422 | 0.71 |
| 11:37:59 | `07eeb1630` | measured | 57.7 | 412 | 0.90 |
| 11:39:10 | `07eeb1630` | measured | 58.4 | 416 | 1.48 |
| 11:40:21 | `07eeb1630` | measured | 57.9 | 410 | 1.61 |
| 11:41:33 | `1087ffa43` | warm-up | 78.0 | 410 | 2.36 |
| 11:43:05 | `1087ffa43` | measured | 57.9 | 412 | 1.21 |
| 11:44:16 | `1087ffa43` | measured | 57.7 | 403 | 1.01 |
| 11:45:26 | `1087ffa43` | measured | 57.4 | 410 | 1.59 |
| 11:46:38 | `07eeb1630` | extra, alone | 58.0 | 407 | 1.31 |
| 11:47:47 | `1087ffa43` | extra, alone | 58.0 | 416 | 0.97 |
| 11:51:10 | `07eeb1630` | pair | 93.0 | 434 | 0.77 |
| 11:51:10 | `1087ffa43` | pair | 92.7 | 439 | 0.77 |

The two extra runs were meant as the pair but ran one after the other, so the pair was run again.
They are left out of the medians.

### Two at once

| Pair | File-watch limit | Wall s, `07eeb1630` | Wall s, `1087ffa43` | CPU s | Failed tests |
|---|---|---|---|---|---|
| 16 threads | 128 | 93.0 | 92.7 | 434 and 439 | none |
| 32 threads, first | 128 | 79.1, failed | 79.6, failed | 565 and 629 | 7 and 7 |
| 32 threads, 1 | 512 | 76.9 | 73.4, failed | 614 and 616 | 0 and 1 |
| 32 threads, 2 | 512 | 77.8 | 77.2 | 628 and 622 | none |
| 32 threads, 3 | 512 | 77.6 | 77.8 | 622 and 624 | none |

At 32 threads the five gates that passed took 76.9 to 77.8 s, median 77.6 s, or 16 % less than at 16 threads.
One after the other, the two commits take about 107 s, so a pair saves 28 % for both, while each one waits 45 % longer.
At 16 threads the pair saved 20 %, and each one waited 60 % longer.
No pair on the old CPU was measured.

The times of the failed gates do not compare:
such a gate leaves out the `lymnet` module and the tests the farm cannot run,
and in the first pair one failing test waited out its 60 s limit in each.

In a pair `internal/gatecli` takes 57 to 61 s, close to its budget of 60 s.
It took 60.6 s in one gate, which passed over it only because the change under test touched no file of the package.
A change to that package can therefore fail on time alone when its gate shares Septim with another.

## The longest packages

Seconds of wall time per package on Septim.
The figure at 16 threads is the median of the six measured runs, and the one at 32 that of the five that passed.
A dash marks a figure that was not recorded.

| Package | Old, `07eeb1630` | Old, `1087ffa43` | New, 16 threads | New, 32 threads |
|---|---|---|---|---|
| `internal/gatecli` | 52.6 | 47.7 | 39.2 | 38.4 |
| `internal/loomcli` | 32.4 | 33.3 | 25.6 | 27.2 |
| `internal/battencli` | 19.5 | 18.4 | 14.6 | 19.7 |
| `internal/viewcli` | 17.3 | 16.9 | 16.7 | 16.9 |
| `cmd/lym` | 13.9 | 14.3 | 8.9 | 16.1 |
| `internal/boardengine` | 14.7 | 14.4 | 13.3 | 14.8 |
| `internal/beamcli` | — | — | 8.2 | 11.7 |
| `internal/fabricengine` | — | — | 8.0 | 11.5 |
| `internal/fabriccli` | 10.1 | 9.9 | 8.4 | 11.1 |
| `internal/reedcli` | 11.7 | 12.7 | 9.7 | 10.8 |

`internal/reedengine` and `internal/shuttleengine/claudeengine` were among the ten longest at 16 threads and now come just after them, at 10.2 and 10.1 s.

`internal/gatecli` still holds a lone gate up, and more clearly than before.
It runs for 38 of the 52 to 54 s and gained under a second from the other 16 threads.
Nine of the ten packages take longer than at 16 threads:
more of them run side by side, so each gets a slower share, and the gate ends sooner only because less waits in line.
The tests used about 590 CPU seconds in 54 s, or 11 of 32 threads on average, though builds and vet add to that by an amount not recorded.
More threads alone will therefore shorten a lone gate little.

When each package started was not read, so the share of the other 15 s that goes to vet, build and transfer is unknown.

## What `internal/gatecli` waits for

The times below come from the test output of the five lone gates that passed after warm-up at 32 threads.
The causes come from the code, which is the same in both commits; no run was made to test them.

### The chain that sets the package's time

`TestPeerLinkFlows/PeerLinkDecidesWhichRunsReachAFarm` ended last in all five, and its time splits the same way each time:

| Part of the 36 to 39 s | Seconds | What it waits for |
|---|---|---|
| Before the test starts | 7 to 10 | tests that do not run in parallel, then a free place among the 12 parallel tests |
| Waiting inside the test | 14 to 19 | units of the package's own limit on heavy process trees |
| Working | 12.5 to 12.7 | mostly timers of a second |

**Before it starts.**
Three tests run alone for about 4 s, of which `TestFrontRun_HoldsNoPackIndexWhileItWaits` takes 2.6 s and
`TestGateTest_CheckoutRootMovesTheBuildAndTierDirs` 1.2 s.
The first measures the heap of the whole process, and the second sets environment variables.
The rest of the time goes to the parallel places, since a test that waits for units keeps its place.

**The wait for units.**
`internal/gatecli/heavytree_test.go` hands out 12 units, and serves the tests in the order they ask.
A test with a live farm takes 4, and there are four such tests, so the fourth must wait until another ends.
The tests that ask after it wait as well, even for a single unit.
In a pair this wait grows to 25 to 33 s.

**The work.**
It took 12.5 to 12.7 s alone and 12.7 to 13.0 s in the pairs, and 11.8 to 12.8 s at 16 threads.
Work that takes as long under twice the load is waiting for a clock.
The test changes the farm's policy nine times and waits each time until the farm has reread it.
The farm rereads at most once a second, a floor that `minPolicyRecheck` in `lymnet/farmserve/connection.go` sets.

This also explains why 16 more threads gained under a second.
The wait for units fell from 21 to 23 s to 14 to 19 s, but the test started 3 to 4 s later, and its work did not change.

### The longest tests

Mean seconds over the five gates.
Work is the time left after the wait for units; a wait under a second is not logged and counts as work.

| Test | Total | Wait for units | What the work waits for |
|---|---|---|---|
| `TestPeerLinkFlows/PeerLinkDecidesWhichRunsReachAFarm` | 29.6 | 17.0 | one-second timers |
| `TestGateTest_DetachedRun_FrontLifeCycle` | 23.1 | 0 to 19 | processes it starts, and 4 s in one step that joins a held run |
| `TestGateTest_LiveFlowsOverOneHub` | 22.5 | 0 to 19 | processes it starts one after another, and a time limit of 3 s it lets pass |
| `TestFarmListenerLifeCycle` | 21.6 | 0 to 15 | the first send of the Go toolchain, then processes |
| `TestGateTest_PackageBudget` | 21.1 | 17 to 19 | a test that sleeps 1.1 s, and processes |
| `TestGateTest_ScopeFlows` | 19.7 | 0 to 19 | processes it starts one after another |
| `TestFarmWorktreeFlowsOnOneLiveFarm` | 19.7 | 0 to 3 | the first send of the Go toolchain, then processes |
| `TestFarmLeaseFlowsOnOneLiveFarm` | 19.0 | 0 to 10 | the first send of the Go toolchain, then processes |

**The first send of the toolchain** is why the wait for units is so long.
The farms of one test run share a toolchain directory, and the first of them must fill it before any run starts.
One step of `TestFarmLeaseFlowsOnOneLiveFarm`, which only copies a small file, shows the cost:
it took 8.4 to 9.9 s when its farm was among the first, and 0.3 s when the toolchain was already there.
`TestFarmListenerLifeCycle` likewise worked 17 to 19 s among the first and 10 s when it came later.

### Three changes that could shorten it

None of them is made, and the seconds are worked out from the times above, not measured.
They do not add up: without `TestPeerLinkFlows` the package would still take 29 to 32 s, because of the tests that wait beside it.
`internal/loomcli`, at 27 s, is the next longest package, so the gate gains nothing once `internal/gatecli` ends before it.

| Change | Could save, seconds of 38 |
|---|---|
| Give the farms of a test run a toolchain directory that is filled in advance, such as by links to the installed Go | 7 to 9 |
| Raise the limit from 12 to 16 units, so all four farms run at once | up to 7 |
| Let a test set the farm's policy reread below one second | up to 7 |

1. **The toolchain** shortens the farm tests, and so every wait behind them.
   One test must still send a toolchain for real, or that path loses its coverage.
2. **The limit** costs memory.
   It was set after the memory guard had killed the package's tests, and neither its size nor its weights were ever measured.
   Measure the peak memory of a run before raising it: the guard now stops a run at 4,096 MB.
3. **The timer** needs a test-only setting in `lymnet`, whose floor of a second also covers its test flags today.
   Nine changes at up to a second each are at most 9 of the 12.6 s.

## Failures and crashes

No compiler crash showed in the 28 calls.
That is about 30 minutes of load and no proof that the machine is stable.

No `tier2` test failed in the twelve calls at 16 threads.
Four of the 16 calls at 32 threads failed `tier2`, three of them before the file-watch limit was raised.

**The lone gate of `07eeb1630` at 12:01:43** failed one test:

- `TestRun/DevServeKeepsItsOwnPortAndTheDevMarks` in `internal/hubview`.
  A restarted server did not get its earlier port back.
  The test frees that port and binds it again, so another process on the machine may have taken it in between.

**The first pair's gate of `07eeb1630`** failed seven:

- `TestAcquire_WatchThatClosesLeavesTheWaitOnItsPollBackoff` and `TestAcquire_ReleaseEndsThePollDelayAfterTheFloor` in `internal/parentlock`
- `TestWatchFileChanges/AWriteToTheWatchedFileDeliversAChange` in `internal/loomcli`
- `TestRunRelay/OutboundWakesRetryTheOwedWorkAndLeaveTheOutboundReadsBackoffAlone/RefusedOperatorInvite` in `internal/slackengine`
- three rows of `TestRunCheckingGitEntries` in `internal/testkit/testmain`:
  `RunCreatingAnEntryWithAProcessOfItsOwnInTheDirectoryFails`, `RunCreatingAnEntryBesideOtherBinariesKeepsTheCode`
  and `RunCreatingAnEntryWithNoProcessOfItsOwnInTheDirectoryKeepsTheCode`

**The first pair's gate of `1087ffa43`** failed seven:

- `TestAcquire_ReleaseEndsThePollDelayAfterTheFloor` in `internal/parentlock`
- `TestRun/FailedReexecEndsTheServerAndAKeptIdentityServesAgain` in `internal/hubview`
- four rows of `TestRunRelay` in `internal/slackengine`:
  `OutboundWakesRetryTheOwedWorkAndLeaveTheOutboundReadsBackoffAlone/RefusedOperatorInvite`, its sibling `OwedReadFailingOnAServerError`,
  `EventArrivingDuringAnOutboundWakeIsDrainedAfterThatWakeEndsNeverBesideIt`
  and `WritesToTheRelaysOwnRecordsAndToTheAwayFileWakeNothingAndAPressOfAButtonWakes`
- `TestRunCheckingGitEntries/RunCreatingAnEntryBesideOtherBinariesKeepsTheCode` in `internal/testkit/testmain`

**The cause in the first pair was Linux's limit on file watches.**
The packages `parentlock`, `loomcli`, `slackengine` and `testmain` all open watches through `internal/fswatch`,
and hold 13 of the 14 failures.
The `loomcli` test fails directly because no watch could be opened, and the others fail as code does that got no watch and fell back to polling.
Linux caps the watchers one user may hold at once, in `fs.inotify.max_user_instances`,
and two gates at `-p=32` run up to twice as many test packages at once as two at `-p=16`.
The limit on Septim was then 128, against 512 on Neve.
After it was raised to 512, all 13 passed in each of the six gates of three pairs, on the same commits and with the same settings.
No log line gives the error itself, so the evidence is that the failures ended with the raise.
The `internal/hubview` failure in the first pair, a server that never asked for a timer, did not return either, but is unexplained.

**The gate of `1087ffa43` in pair 1, after the raise,** failed one:

- `TestUntilStop_EnvelopeCurrency/an envelope the run has moved past is retired and a fresh loop spawned` in `internal/shedverbs`.
  It found a pid file that should have been gone.
  The test replaces the file watch with a stand-in, so the limit cannot be the cause.
  From the code, the likely cause is a race in the test:
  the loop writes its result first and removes its pid file after that, while the test checks for the file as soon as it has the result.
  It failed in one of the 28 calls.

`tier4` failed in all 28 calls, with the same two tests:
`TestRepo_ReadsRealGitHub` in `internal/hubissues` and `TestHead_RealGitHub` in `internal/reviewtask`.
They ran on Septim, where a run could not look up `api.github.com`.
The cause is the forced `--host farm`, not the CPU: in both old landing gates `tier4` ran on Neve.

## Are the trees the same

Both rounds on the new CPU ran the same two commits, and their passed runs have the same test counts.

The gate records of the two runs on the old CPU hold no commit or tree, so the trees cannot be confirmed from them.
The tests, compared with those of the round at 16 threads, agree:

- **`1087ffa43`:** the old and new runs passed and skipped exactly the same tests by name.
- **`07eeb1630`:** the only difference is three tests skipped in the old run that now run,
  `TestDeriveDiff_ReadsTheWorkspaceFromCargo`, `TestNextestJUnitContract` and one Rust row of `TestFormat`.
  With their subtests they are the 7 extra passes.

The old gate of `07eeb1630` was alone on Septim when it was placed, but two short `tier0` runs, of 18 and 6 s, started there while it ran.
No other run is recorded on Septim during the old gate of `1087ffa43`, although that was the slower of the two.

## Next steps

1. Decide whether Septim keeps two run slots.
   The figures speak for it: a pair saves 28 %, and the file-watch failures are gone.
   Against it stands one failure in six gates, from a test race that more load may bring out.
2. Fix that race in `TestUntilStop_EnvelopeCurrency`, by letting the test wait until the loop has ended before it looks for the pid file.
3. Decide which of the three changes to `internal/gatecli` to make.
   The toolchain directory comes first: it could save the most, and needs neither more memory nor a change to the farm's own code.
4. Do not go to three run slots on these figures: they say nothing about a third.
5. Look at the port that `TestRun/DevServeKeepsItsOwnPortAndTheDevMarks` frees and binds again, since that test failed in a lone gate.
