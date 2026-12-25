# Landing gate times on Septim before and after its new CPU

```yaml
date: 2026-12-25
commit: 4efd326e5
by: farm-new-cpu-gate-times and farm-32-threads-gate-times, darn writers on claude-opus-5-6
status: open
outcome: >-
  open; WSL on Septim now has all 32 threads, and nothing has yet acted on the figures measured there.
```

At 32 threads a lone landing gate's `tier2` is 6 to 9 % faster than at 16, and 28 to 39 % faster than on the old CPU.
A pair of gates has no valid time at 32 threads:
both gates of the one pair failed `tier2`, seven tests each, where the pair at 16 threads passed.
Most of those tests need a file watch, so the likely cause is a limit on file watches rather than the CPU.
Until that is settled, two gates at once on Septim can fail on a sound tree.

| `tier2`, wall seconds | Old CPU, 16 threads | New CPU, 16 threads | New CPU, 32 threads |
|---|---|---|---|
| Lone gate, `07eeb1630` | 73.8 | 57.9 | 52.8 |
| Lone gate, `1087ffa43` | 89.4 | 57.7 | 54.4 |
| Pair of gates | not measured | 93.0 | no valid time, both failed |

On 2026-12-25 Septim's Ryzen 7 9800X3D (8 cores, 16 threads) was replaced with a Ryzen 9 9950X3D (16 cores, 32 threads).
WSL2 there first kept `processors=16` in `.wslconfig`, which gave the round at 16 threads.
Later that day it was raised to 32 and WSL restarted, which gave the round at 32.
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
The farm's queue and slots were empty before each lone call and before the pair.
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

Failed tests are counted without the parent tests that fail with them; the gate's own counts include those and are 2, 11 and 11.

The farm offered two run slots and a RAM root of 23,904 MB.
`lym gate status`, read every five seconds during the pair, showed 20,195 MB free each time.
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

At 16 threads the pair took 93 s, against about 116 s one after the other: 20 % less for both, while each one waits 60 % longer.
No pair on the old CPU was measured.

At 32 threads both gates ended after 79 to 80 s, but that is no time for a pair.
Both left out the `lymnet` module and the tests the farm cannot run, and one failing test waited out its 60 s limit in each.
The one sound sign of a gain is `internal/gatecli`, which passed in both and took 57 and 58 s, against 68 and 70 s at 16 threads.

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

## Failures and crashes

No compiler crashed in the 22 calls of the two rounds.
That is about 25 minutes of load and no proof that the machine is stable.

No `tier2` test failed in the twelve calls at 16 threads.
Three of the ten calls at 32 threads failed `tier2`.

**The lone gate of `07eeb1630` at 12:01:43** failed one test:

- `TestRun/DevServeKeepsItsOwnPortAndTheDevMarks` in `internal/hubview`.
  A restarted server did not get its earlier port back.
  The test frees that port and binds it again, so another process on the machine may have taken it in between.

**The pair's gate of `07eeb1630`** failed seven:

- `TestAcquire_WatchThatClosesLeavesTheWaitOnItsPollBackoff` and `TestAcquire_ReleaseEndsThePollDelayAfterTheFloor` in `internal/parentlock`
- `TestWatchFileChanges/AWriteToTheWatchedFileDeliversAChange` in `internal/loomcli`
- `TestRunRelay/OutboundWakesRetryTheOwedWorkAndLeaveTheOutboundReadsBackoffAlone/RefusedOperatorInvite` in `internal/slackengine`
- three rows of `TestRunCheckingGitEntries` in `internal/testkit/testmain`:
  `RunCreatingAnEntryWithAProcessOfItsOwnInTheDirectoryFails`, `RunCreatingAnEntryBesideOtherBinariesKeepsTheCode`
  and `RunCreatingAnEntryWithNoProcessOfItsOwnInTheDirectoryKeepsTheCode`

**The pair's gate of `1087ffa43`** failed seven:

- `TestAcquire_ReleaseEndsThePollDelayAfterTheFloor` in `internal/parentlock`
- `TestRun/FailedReexecEndsTheServerAndAKeptIdentityServesAgain` in `internal/hubview`
- four rows of `TestRunRelay` in `internal/slackengine`:
  `OutboundWakesRetryTheOwedWorkAndLeaveTheOutboundReadsBackoffAlone/RefusedOperatorInvite`, its sibling `OwedReadFailingOnAServerError`,
  `EventArrivingDuringAnOutboundWakeIsDrainedAfterThatWakeEndsNeverBesideIt`
  and `WritesToTheRelaysOwnRecordsAndToTheAwayFileWakeNothingAndAPressOfAButtonWakes`
- `TestRunCheckingGitEntries/RunCreatingAnEntryBesideOtherBinariesKeepsTheCode` in `internal/testkit/testmain`

**The likely cause in the pair is Linux's limit on file watches.**
The packages `parentlock`, `loomcli`, `slackengine` and `testmain` all open watches through `internal/fswatch`,
and hold 13 of the 14 failures.
The `loomcli` test fails directly because no watch could be opened, and the others fail as code does that got no watch and fell back to polling.
Linux caps the watchers one user may hold at once, in `fs.inotify.max_user_instances`,
and two gates at `-p=32` run up to twice as many test packages at once as two at `-p=16`.
This is not proven: Septim's limit was not read, and no log line gives the error.
The `internal/hubview` failure in the pair, a server that never asked for a timer, is unexplained.

`tier4` failed in all 22 calls, with the same two tests:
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

1. Read `/proc/sys/fs/inotify/max_user_instances` on Septim, raise it if it is low, and run the pair again.
   Until a pair passes, two gates at once there risk a false failure;
   one run slot, or a lower `-p` per run, would avoid it at the cost of waiting.
2. Do not go beyond two run slots on these figures.
   The threads have room, since a lone gate's tests use about 11 of 32, but two gates at once do not yet pass.
   Measure a third slot only after a pair does.
3. Find what `internal/gatecli` waits for in its 38 s: it is what now bounds a lone gate.
4. Look at the port that `TestRun/DevServeKeepsItsOwnPortAndTheDevMarks` frees and binds again, since that test failed in a lone gate.
