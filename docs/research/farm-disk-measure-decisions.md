# Whole gates on the farm with temporary files in RAM

```yaml
date: 2026-12-27
commit: c7440cbd8
by: farm-disk-measure-decisions, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; the three tests with fixed limits and the watchdog that missed a busy binary on a full CPU are repaired (step 2),
  but four whole gates at once were not measured again;
  the race in `TestPIDsWithEnv_FindsTheProcessCarryingTheEntry` had the likely cause named here, now proven,
  and is fixed in `PIDsWithEnv` itself (step 3, `pids-with-env-test-exec-race`);
  the farm server's log now holds its info lines, a run's fall back to disk among them (step 4); step 1 is not acted on.
```

**Moving a run's temporary files to RAM removed the wait for the disk. Three whole gates at once now work, and four do not.**
A lone gate writes about 150 MB to the disk, against 6,900 MB in [the first study](farm-disk-measure.md),
and programs waited for the disk for at most about a second in any round, against 11 to 168 s.
What stops four gates is the CPU: six of eight failed, each on a test with a fixed limit of 30 or 60 s.

Recommendations:

1. **Limit whole gates to three at once**, for hubs on disk and in RAM alike, and leave the other slots to short runs.
2. **Repair the tests that hit fixed limits** whatever is decided on the limit.
   Three gates at once came within 2 to 4 s of the same limits in one round.
3. **Do not lift the limit to four once they are repaired.**
   Four gates get about as much done per minute as three, and each waits about 30 s longer.
4. **Leave the farm's shares per run as they are**: 2,048 MB for programs and 1,536 MB for temporary files.
5. **Keep the change.**
6. **Drop the move of the distribution to C:.** There is no disk wait left for it to remove.

## Setup

- The farm is Septim, set up as in the first study: storage on disk, six run slots and a RAM root of 16,384 MB.
  It ran the build `3079619e5`, which keeps a run's temporary files in the RAM root while that has room.
- Every gate was a whole `tier2` at `c7440cbd8`, which covers `tier0` and `tier1`, from a checkout of its own.
  A passed gate ran 40,235 tests and skipped 58.
- The farm was held to 24 of the 32 threads, as in the first study, but for the end of one round and the whole of the next.
- The rounds came in two blocks, from 17:37 to 17:57 and from 20:37 to 20:53.
  A game ran on Septim's Windows side during the first block, and may have during the second; none ran in the first study.
- No other gate held a slot on Septim when a round started.
- Every round was warm.
  One gate ran before the first round and is not counted.
- Septim's WSL was read once a second, so a shorter peak can be missed.
  Programs are WSL's used memory without file cache and shared memory; shared memory holds the RAM root.
  The peaks of one round need not fall in the same second.

**The wall times do not compare cleanly with the first study's.**
Between the two lie 28 commits, repairs of the five tests that failed there, 64 more tests, and the game.
No round forced the temporary files back to disk on this build, so how much of the shorter times the change gave is not known.
The writes and the disk wait fell far more than any of that explains.

## Results

| Round | Wall s | Failed gates | First study on disk, wall s | Failed there |
|---|---|---|---|---|
| One | 71.5; 69.7; 66.1 | 0 of 3 | 76.1; 76.8 | 0 of 2 |
| Two, first | 109.6, 112.9 | 0 | 132.0, 131.3 | 0 |
| Two, second | 112.1, 114.3 | 0 | 129.9, 130.5 | 0 |
| Three, first | 160.3, 162.7, 166.4 | 0 | 184.1, 189.8, 195.2 | 2 of 3 |
| Three, second | 143.8, 144.6, 144.4 | 0 | — | — |
| Three, third | 139.8, 165.4, 140.8 | 1 of 3 | — | — |
| Four, first | 173.1, 175.8, 174.5, 184.4 | 3 of 4 | 239.1, 239.0, 239.8, 247.6 | 3 of 4 |
| Four, second | 187.5, 188.2, 186.5, 194.6 | 3 of 4 | — | — |

The third lone gate ran while the sizes of the farm's directories were read every few seconds.
A failed gate skips about 1,180 tests, so its wall time may be too low.
Three at once in RAM took 131 to 133 s in the first study, and a lone gate there 62 s.

Two more rounds of three were disturbed and are left out of the table.
The farm's thread count fell from 24 to 8 at about 17:49:50, during the first of them.
It took 172 to 184 s, and one gate failed; the second ran at 8 threads throughout, took 357 s, and all three failed.

Time per gate, as the round's longest wall divided by its gates:

| At once | Now, s | First study on disk, s | First study in RAM, s |
|---|---|---|---|
| 1 | 66 to 71 | 76 | 62 |
| 2 | 56 to 57 | 66 | — |
| 3 | 48 to 55 | 65 | 44 |
| 4 | 46 to 49 | 62 | — |

### The disk

| Round | Written, MB | First study | Disk busy, s | First study | Some program waited, s | First study |
|---|---|---|---|---|---|---|
| One | 149 to 157 | 6,900 | 0.2 to 0.3 | 36 | 0.0 | 11 |
| Two | 274 and 286 | 18,200 | 0.6 and 1.0 | 79 | 0.0 | 60 |
| Three | 415 to 418 | 31,800 | 1.8 to 5.8 | 125 | 0.1 to 1.1 | 113 |
| Four | 506 and 524 | 45,900 | 1.4 and 1.5 | 168 | 0.1 | 168 |

**Where the files are written now.**
In the third lone gate the run's temporary directory in the RAM root held up to 1,438 MB, and 13 MB at the last reading.
The run's temporary directory on the disk held nothing.
What the run put on the disk was its copy of the source tree, 79 MB, and about 11 MB of new build cache.

**No run fell back to disk.**
The farm's own log cannot show it: it was empty, since the server logs such a run at a level the log leaves out.
The samples do: every round wrote 125 to 160 MB per gate, where a run with its temporary files on disk wrote thousands,
and the RAM root grew with the number of gates.

### Memory

| Round | Peak programs, MB | Peak RAM root, MB | Peak in all, MB | Lowest available, MB |
|---|---|---|---|---|
| One | 3,997 to 4,092 | 1,404 to 1,462 | 4,925 to 5,011 | 26,425 |
| Two | 5,441 and 6,320 | 2,072 and 2,980 | 7,113 and 7,636 | 23,993 |
| Three | 8,410 to 9,144 | 3,995 to 4,375 | 10,564 to 11,471 | 20,103 |
| Four | 11,435 and 10,975 | 3,992 and 5,025 | 13,981 and 14,084 | 17,466 |

The programs held 670 to 980 MB before each round, and the RAM root was empty.
What each gate adds, as the peak less the round's start, divided by its gates:

| At once | Programs, MB | RAM root, MB |
|---|---|---|
| 1 | 3,100 to 3,250 | 1,400 to 1,460 |
| 2 | 2,250 to 2,650 | 1,050 to 1,500 |
| 3 | 2,500 to 2,800 | 1,350 to 1,450 |
| 4 | 2,550 to 2,700 | 1,000 to 1,250 |

### The CPU

The farm used 95 % or more of its 24 threads for 30 to 34 of 74 to 80 s with one gate, 81 to 84 of 120 with two,
113 to 135 of 148 to 169 with three, and 154 to 160 of 191 to 198 with four.

### The failed tests

None of the five tests that failed in the first study failed again.

| Test | Limit | Alone | Three at once | Four at once |
|---|---|---|---|---|
| `TestSmokeProviderlessHubFlows`, two concurrent first bootstraps, `internal/loomcli` | 30 s for `lym loom start` | 6 to 7 s | 13 to 28 s | failed in 4 of 8 gates |
| `TestGateTest_LiveFlowsOverOneHub`, a busy test binary, `internal/gatecli` | 60 s, the tier's timeout | 3 s | 7 to 56 s | failed in 3 of 8 gates |
| `TestSmokeDriverStrand_ReentrantAcrossThreeBootstraps`, `internal/loomcli` | 30 s for the first `lym loom start` | 9 to 10 s | 23 to 37 s | failed in 2 of 8 gates |
| `TestPIDsWithEnv_FindsTheProcessCarryingTheEntry`, `internal/proc` | none | passed | failed in 1 of 9 gates | passed |

The times are those of the whole test or subtest, which holds more than the limited step.

- The first two also failed at 8 threads, so they fail whenever a gate gets too little CPU, not only with four gates.
- The busy test binary spins and is to be quit by the watchdog after 1 s.
  The watchdog counts a binary as busy only while it gets 90 % of a core, which a spinning binary on a full CPU does not get.
  A real hang on a full machine is missed in the same way until the tier's timeout ends the run.
- `TestPIDsWithEnv` reads a child's environment right after its start and found none.
  The likely cause is a read before the kernel has recorded the new program's environment; it was not proven.
  It has nothing to do with a limit, and can fail with any number of gates.

## The questions

### Do three and four at once pass

**Three do, with little margin; four do not.**
Eight of nine gates passed three at once, and the ninth failed on a race in one test.
In the first round of three, though, the limited steps took up to 28 of their 30 s and 56 of their 60.
Two of eight gates passed four at once.

### Is a limit on whole gates needed, and which

**Yes: three.**
Without one, a fourth whole gate makes most of the gates fail on tests their changes do not touch,
and each such failure costs a repeat.
How often four whole gates meet on the farm was not measured; if it is rare, so is the gain.

Repairing the tests may let four pass, but gains little:
the time per gate falls from 48 to 55 s to 46 to 49 s, while each gate waits 173 to 195 s in place of 140 to 166.
The first study's limit of two for hubs on disk no longer has a cause.

The farm sees no difference between a whole gate and a short run, so the sender would have to say which a run is.

### What the farm should reserve per run

**What it reserves today is enough.**

- The first study proposed 3,500 MB per whole LoomYard gate, from the programs and shared memory of a gate on disk.
  A gate adds 2,500 to 2,800 MB of programs three at once, which is more than the 2,048 MB counted per slot.
  The six slots together set 12,288 MB aside, though, and three whole gates used at most 9,144, and four 11,435.
- Three C# gates of the large size took 11,104 MB in the first study, also within that sum.
  They were not measured again.
- The 1,536 MB for a run's temporary files covers the 1,000 to 1,500 MB each gate added.
  The highest use of the RAM root was 5,025 of 16,384 MB, so four gates fit there with room to spare.
- A larger share per slot would be needed only if more than four whole gates were let in at once, which nothing here supports.

### Did the change help

**Yes, for what it was built for: the wait for the disk is gone.**
Of 45,900 MB written by four gates about 500 are left, and of 168 s in which some program waited, 0.1.
That settles the doubt the change was built on: nearly all of the writes were temporary files.

The wall times are shorter too, by about 8 % for a lone gate, 14 % for a pair, 15 to 26 % for three and 21 to 26 % for four,
but those figures hold the other differences named under Setup.
A gate is still slower than one with all its files in RAM was in the first study.
Its tests cost 750 to 850 CPU seconds alone, against 960 on disk and 680 in RAM there.
Whether the game or the build causes that was not looked into.

There is no reason to take the change out again.

## Next steps

1. Decide on the limit of three whole gates at once, and on how a sender marks a run as one.
2. Repair the three tests with fixed limits, and the watchdog that misses a busy binary on a full CPU.
3. Repair the race in `TestPIDsWithEnv_FindsTheProcessCarryingTheEntry`.
4. Let the farm server's log hold what the server logs, so that a run that falls back to disk can be seen there.
