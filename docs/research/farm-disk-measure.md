# Farm gates with their files on disk and in RAM

```yaml
date: 2026-12-27
commit: 600b648a9
by: farm-disk-measure, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; the farm now keeps the temporary files of a run on disk in its RAM root (`farm-run-temp-in-ram`),
  and one to four gates are measured again in [the study after it](farm-disk-measure-decisions.md) (step 2),
  which finds the wait for the disk gone, proposes a limit of three whole gates and sees no cause for steps 3 and 5;
  the races behind four of the five tests that failed are fixed (step 4), one of them in the hub view's server;
  the likely cause of the fifth failure, in `lymnet/peerservice`, a port held by a forked child,
  is removed but was not proven (step 4);
  steps 1, 3 and 5 are not acted on.
```

**On disk a warm LoomYard gate takes 76 s, against 62 s in RAM, and only two whole gates at once passed there.**
With three at once on disk two of three gates failed a test, and with four at once three of four did.
In RAM three at once passed.
The two pairs on disk both passed, but two green pairs are few.

A C# gate does not feel the disk.
Both C# solutions take about as long on either, and three gates of the large one passed at once on disk.

Recommendations:

1. **Two whole LoomYard gates at once on disk**,
   held by a limit on whole gates that leaves the other slots to short runs.
   In RAM the limit is three.
2. **No more than three whole gates anywhere.**
   Four at once on disk get hardly more done per minute than two or three, and they fail tests.
3. **Reserve memory by the kind of run.**
   Count 3,500 MB of programs for a whole LoomYard gate and 4,700 MB for a C# gate as large as the one tried.
   In RAM, keep 2,048 MB of the root per whole gate and not 1,024.
4. **Do not move the distribution to C: yet.**
   The disk does hold LoomYard gates back, but first try the runs' own files in RAM with the caches on disk.

## Setup

- The farm is Septim, a Ryzen 9 9950X3D with 32,093 MB for WSL, whose distribution lies on its Gen 4 disk F:.
  It offers six run slots, a RAM root of 16,384 MB and a disk root bounded at 204,800 MB.
- The farm was held to 24 of the 32 threads in every round, and no listed game ran.
  Times here therefore do not compare with those of [the earlier study](farm-new-cpu-gate-times.md), made at 32.
- `gate.farm.storage` was `ram` for the first block of rounds and `disk` for the second.
- Every gate ran on the farm alone and carried nothing over from an earlier pass.
  Gates run at once each had a checkout of their own.
- No other gate ran on Septim during a round.
  One ended within the first 3 seconds of the cold LoomYard round in RAM.
- Cold means that the farm held no file of this machine.
  Warm means a repeat with nothing changed.

What ran:

- **LoomYard:** the whole `tier2` at `600b648a9`, which covers `tier0` and `tier1`;
  40,172 tests passed and 57 were skipped.
- **Small C# solution:** the whole gate of the sandbox hub `cs`, 157 tests in two tiers over one build.
- **Large C# solution:** [Roslynator](https://github.com/dotnet/roslynator) 5.1.1, `src/Tests/Tests.sln`,
  3,561 tests in eight test projects, built and tested by one command.
  It is under Apache-2.0.

Roslynator was changed in two ways to run on the farm:

- The 19 project files its test solution does not use were removed.
  One of them needs Visual Studio, and the gate restores every project of a checkout.
- An added `src/Tests/Directory.Build.targets` removes the test projects' reference to the old tool `dotnet-xunit` 2.3.1,
  which was not sent to the farm.

Septim's WSL was read once a second, so a shorter peak can be missed; Windows was not read during the rounds.
Programs are WSL's used memory without file cache and shared memory.
Shared memory holds the RAM root.
The file cache is left out of "in all", since Linux gives it up when programs need the memory.
The peaks of one round need not fall in the same second.
CPU shares are of the 24 threads the farm may use.

## LoomYard

| Round | Wall s, RAM | Wall s, disk | Failed gates, RAM | Failed gates, disk |
|---|---|---|---|---|
| One, cold | 116.0 | 128.2 | 0 | 0 |
| One, warm | 61.4, 61.7 | 76.1, 76.8 | 0 | 0 |
| Two, first | — | 132.0, 131.3 | — | 0 |
| Two, second | — | 129.9, 130.5 | — | 0 |
| Three | 130.6, 133.1, 133.1 | 184.1, 189.8, 195.2 | 0 | 2 of 3 |
| Four | — | 239.1, 239.0, 239.8, 247.6 | — | 3 of 4 |

A dash marks a round that was not run.
A failed gate skips up to about 1,170 tests, so its wall time may be a little too low.

Time per gate, as the round's longest wall divided by its gates:

| At once | RAM, s | Disk, s |
|---|---|---|
| 1 | 62 | 76 |
| 2 | — | 66 |
| 3 | 44 | 65 |
| 4 | — | 62 |

In RAM a round of three saves 28 % over three gates in turn.
On disk a pair saves 14 %, a round of three 15 % and a round of four 19 %, while each gate waits far longer.

### Memory

| Round | Peak programs, MB | Peak shared, MB | Peak in all, MB | Lowest available, MB |
|---|---|---|---|---|
| RAM, one, cold | 4,870 | 4,123 | 8,452 | 22,984 |
| RAM, one, warm | 4,012 and 4,188 | 4,111 and 4,096 | 7,588 and 7,697 | 23,739 |
| RAM, three | 8,819 | 6,603 | 13,935 | 17,502 |
| Disk, one, cold | 3,928 | 3,807 | 7,562 | 23,944 |
| Disk, one, warm | 3,499 and 3,675 | 3,805 and 3,831 | 7,133 and 7,310 | 24,159 |
| Disk, two | 5,758 and 5,487 | 4,012 and 3,986 | 9,392 and 9,121 | 22,089 |
| Disk, three | 8,072 | 4,088 | 11,706 | 19,769 |
| Disk, four | 9,345 | 4,286 | 12,979 | 18,457 |

The RAM root still held 3,634 MB from the first block all through the disk rounds,
and that stands in the shared memory of each.
It took room from the file cache, but at least 18 GB stayed available, so it should not have slowed the gates.

What each whole gate adds, as the peak less the round's start, divided by its gates:

| | Programs, MB | RAM root, MB |
|---|---|---|
| RAM | 2,600 to 3,450 | 1,300 to 1,500 |
| Disk | 2,100 to 3,200 | — |

The RAM root was empty at the start, so its caches were small, about 2,600 MB against 8,500 MB in the earlier study.
With caches of that size three gates bring the root to about 12,500 to 13,000 MB of 16,384.

### Is the disk what holds a gate back

For LoomYard, yes, but not by the amount it can write.

| Round on disk | CPU, average | CPU at 95 % or more | Written, MB | Disk busy | Some program waited for the disk | All waited |
|---|---|---|---|---|---|---|
| One, warm | 62 % | 26 s of 80 | 6,900 | 36 s | 11 s | 2.5 s |
| Two | 77 % | 57 s of 136 | 18,200 | 79 s | 60 s | 8 s |
| Three | 80 % | 93 s of 201 | 31,800 | 125 s | 113 s | 15 s |
| Four | 84 % | 118 s of 253 | 45,900 | 168 s | 168 s | 21 s |

- In RAM a round of three kept the CPU full from second 15 to second 120.
  On disk the CPU dropped to about 75 to 95 % whenever many programs waited for the disk.
- The writes averaged 85 to 180 MB/s and peaked at 1,400 MB/s for a second, far below what a Gen 4 disk takes.
  So gates wait for many small writes to finish, not for bandwidth.
- The same tests also cost more CPU time on disk: 963 CPU seconds in a lone gate against 680 in RAM.
  A faster disk does not give that part back.
- A warm gate writes about 7,000 MB, but what stays on the disk grows by about 10 MB.
  Nearly all of the writes are therefore files the run makes and deletes, such as the tests' temporary repositories.

With no disk wait at all a round of three would take at best the 133 s it takes in RAM, not 190.
A move to C: can save only part of that difference, and how much was not measured.

### The failed tests

Each failed gate failed one test, and no two gates the same one.
No gate lost its verdict, and none failed for lack of memory or space.
The logs give no time for a failure, so each time is a range read from the lines around it.

| Round | Test | What it waited for | Septim at the time |
|---|---|---|---|
| Three | `TestDriveVerb/a_lock_released_within_the_grace_is_taken_and_the_driver_runs`, `internal/sheddriver` | a lock released after 20 ms, within a grace period | CPU 85 to 100 %, some program waiting for the disk 49 to 88 % of the time |
| Three | `TestJoinedMachinesLinkAndNoOtherDoes/AStaleFeedKeepsTheDestinationAMachineNamesToThePeerItDialled`, `lymnet/peerservice` | a record, for 10 s | in the round's last 20 s: CPU under 30 %, disk wait 2 to 8 % |
| Four | `TestListOpenIssues_PausedPageGetsItsOwnDeadline`, `internal/hubissues` | a local server's page, for 400 ms | CPU 77 to 100 %, disk wait up to 90 % |
| Four | `TestRun_ExpiryKillsBackgroundedDescendant/a_descendant_exiting_on_SIGTERM_is_gone_when_run_returns`, `internal/verifyrun` | no limit: a process that should be gone at once still ran | CPU 86 to 98 %, disk wait 75 to 95 % |
| Four | `TestViewFarm_SwitchesRunTheirVerbsAndAHungChildEnds`, `internal/viewcli` | no limit of its own: an earlier child still ran | in the round's last 50 s, as the CPU fell from full to 16 % |

At least 18 GB of memory was available at every one of these times.

Three of the five fell while the CPU and the disk were both busy.
The CPU alone is an unlikely cause: it was full for longer in the round of three in RAM, which passed.
So for those three the likely cause is a short limit, or a race in the test, met by the uneven waits a busy disk adds.
The `peerservice` test failed when the machine was nearly idle, so load did not cause it then.
Another case of the same test failed in the earlier study, in RAM.
The `viewcli` failure is not explained.

Raising those limits may let three gates pass on disk.
It would not make three worth it, since three do as much per minute as two.

Packages also run past their time budget of 60 s when gates share the disk.
`internal/battencli` took 157 s with three gates on disk and 209 to 215 s with four, against 86 s with three in RAM.
A gate passes over that only when its change touches no file of the package.

## C# gates

| Round | Wall s, RAM | Wall s, disk |
|---|---|---|
| Small, cold | 8.6 + 1.6 | 8.6 + 1.7 |
| Small, warm | 5.9 + 1.6 | 6.1 + 1.9 |
| Large, cold | 18.8 with its packages already there | 30.3 |
| Large, warm | 20.3 | 18.8 |
| Large, two | — | 28.6, 30.0 |
| Large, three | — | 40.3, 40.9, 41.1 |

The two parts for the small solution are `tier0`, which holds the build, and `tier1`.

**The large solution has no true cold time in RAM.**
Its first run there failed on `dotnet-xunit`, after the packages had been sent.
Sending them took 10.7 s then and 11.4 s in the cold run on disk.
With that added, a cold run takes about 30 s on either.

| Round | Peak programs, MB | Peak in all, MB | Lowest available, MB |
|---|---|---|---|
| Small, on either | 1,500 to 1,600 | 4,600 to 5,400 | 26,072 |
| Large, RAM, one | 4,539 and 4,743 | 9,398 and 9,648 | 21,909 |
| Large, disk, one | 4,805 and 4,672 | 9,394 and 9,273 | 22,042 |
| Large, disk, two | 8,121 | 13,624 | 17,812 |
| Large, disk, three | 11,104 | 17,439 | 13,997 |

- **The disk holds no C# gate back.**
  Programs waited for it under 0.1 s in every C# round, and the large gate wrote under 1,000 MB.
- **Each large gate adds 3,450 to 3,800 MB of programs.**
  It also adds 900 to 1,000 MB of shared memory with its files on disk; where that comes from was not looked into.
  Together that is 4,300 to 4,700 MB, against 2,300 to 3,350 for a LoomYard gate on disk.
- **Three at once save 27 %** over three in turn, and kept the CPU at 95 % or more for 34 of 42 s.
  A fourth would find little CPU left.

**After the audit was turned off**, all projects of the small solution restore together in about 0.2 s.
[The earlier trial](csharp-farm-trial.md) measured 5.7 to 6.9 s per project with packages,
and `tier0` walls of 13.5 to 18.8 s, against 5.9 to 8.6 s here.
The restore explains most of that; the thread count and the load on the farm may also have differed.

## What stays on the disk

The disk root held 552 MB before the first round, nearly all of it from another machine.

| After | Held, MB | Added, MB |
|---|---|---|
| LoomYard, cold | 3,118 | 2,566 |
| LoomYard, all rounds but the pairs | 3,215 | 97 |
| Small C# solution, cold and warm | 3,564 | 349 |
| Large C# solution, all rounds | 4,200 | 636 |
| LoomYard, the two pairs | 4,243 | 43 |

That is 2 % of the bound, so space on the disk sets no limit on the number of gates.

## The questions

### How many whole gates at once

**Two for LoomYard on disk.**
Two passed twice, and three failed.
The CPU, the memory and the space would all have allowed three; the tests did not.
Three passed in RAM here, as in both rounds of the earlier study.

**A limit on whole gates alone is the right form.**
Fewer slots would also hold back short runs, which need little.
The farm sees no difference between a whole gate and a short run today, so the sender would have to say which a run is.

**For C#, three gates of the large size fit**, with 14 GB of memory left available.
The limit need not tell languages apart to begin with: two is safe for both.

### Whether more than three are worth it

**No.**
On disk four gates take 62 s per gate against 66 s for a pair, make each one wait 248 s, and failed three of four.
In RAM three already keep the CPU full for most of the round.

### What the farm should reserve per run

The farm counts 2,048 MB of programs per slot.
Every whole gate took more, but for that of the small C# solution.

| Run | Programs and shared memory, MB | RAM root as well, for a hub in RAM, MB |
|---|---|---|
| Whole LoomYard gate | 3,500 | 2,048 |
| Whole C# gate of the large size | 4,700 | not measured apart |
| Short run | 2,048, as today | 1,024, as today |

- 2,048 MB of the RAM root covers the 1,300 to 1,500 a gate added here
  and the 1,800 to 2,100 it added in the earlier study.
- On disk no share of the RAM root is needed.
  The farm should weigh free memory there instead; today it weighs only the space and caches of a root.
- Gates that arrive together all get in, since none has written its files yet when the next is weighed.
  A limit on whole gates ends that for the runs that matter.
  Without one, the farm should count the full share of each run it has let in, less what that run has already written.

### Whether to move the distribution to C:

**Not yet.**
The disk holds LoomYard gates back, so a faster one could help, but it cannot give back the extra CPU time.
Keeping the runs' own files in RAM and only the caches on disk aims at the same loss and needs no move.
By the figures above it would cost 1,300 to 1,500 MB of RAM per LoomYard gate
and leave the 2,600 MB or more of caches on disk.
That is worked out, not measured.

## Next steps

1. Limit whole gates to two at once for hubs on disk and three for hubs in RAM.
2. Try the runs' own files in RAM with the caches on disk, and measure one, two and three gates again.
   If three then pass, the limit of two can go up.
3. Correct the farm's shares per run, by the table above.
4. Look at the five tests that failed, also for landing gates that share the farm.
5. Consider C: only if step 2 does not bring the time close to that in RAM.
