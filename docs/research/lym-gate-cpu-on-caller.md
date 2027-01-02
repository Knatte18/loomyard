# What a farm-bound gate call costs the machine that asks

```yaml
date: 2026-12-30
commit: 0a2441f06
by: lym-gate-cpu-on-caller, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; changes 1 and 3 are made: a gate process decodes one day of run records, and each file once.
  The exception is a slot holder or waiter of a tier that ran on neither host in the last day,
  for which the newest 200 runs to a verdict of that tier are read once per call.
  A run that waits builds its run times from the records once, not at each weighing.
  Change 2 is made for the package graph, the marker scans and the search for the packages that hold a test of a tier.
  The first two share one listing per module, and each of the last two parses a test file once.
  Of the reads of a dobby tick that were timed, the triage's read of the open notes cost the most:
  2.0 CPU-seconds with no branch moved, 95 % of it the changed paths of the runs in flight.
  Those paths are now kept until a run's branch or its parent moves, which brought that read to 0.16.
  The first read in a process still costs 2.6,
  and a landing makes the next read recompute the paths of every run under that parent.
  Two more causes of the dobby's reads are removed:
  the run relay listed every run on each tick, and each run's listing listed every worktree.
  The dobby's passes, the bytes it reads, how often it ticks and the CPU of a whole dobby on the new code are not measured.
```

Neve, the calling machine, has 12 CPUs, so an hour holds 43 200 CPU-seconds.
"Own" is the CPU of a gate process itself, and "children" that of the processes it started and waited on.

## Result

- **Reading the run records is about 80 % of the gate processes' own CPU.**
  Each placement of a tier run decodes every record of the last 14 days: 34 928 JSON files, 536 MB.
  One such read costs 9 to 10 CPU-seconds, and a farm-bound call makes one to about five of them.
- **Placement uses only the last 24 hours of what it reads**, which were 52 MB, a tenth.
- **Narrowing the targets** comes second: about 14 CPU-seconds per call that narrows, `go list` included.
- **Packing, sending, waiting and reading results cost next to nothing**: under one CPU-second per tier run together.
- In nine sampled minutes the gate processes' own CPU was 1.8 of 12 CPUs, 15 % of the machine.
- Limiting the read to 24 hours is a small change, and would save about 4 700 CPU-seconds in an hour like the one measured.

## CPU per step

### One read of the run records

`ReadRunRecords` (`internal/gateslot/runlog.go`) has three callers in a gate call:

| Caller | When | What it needs |
| --- | --- | --- |
| `placeTier`, `internal/gatecli/farmchoice.go` | each tier run a farm may take, vet and guard steps included | run times of the last 24 hours, and the last hour's overrun |
| `besideFarm`, `internal/gatecli/farmbeside.go` | each farm run of whole packages | the tests the farm skipped in the newest passing run of each package |
| `chooseCap`, `internal/gatecli/detachwait.go` | the front of an agent's call with `--gate` | the key's five latest full calls per host |

Four measurements agree on the price of a read:

| Measured | CPU-seconds |
| --- | --- |
| `lym gate report`, which makes the same read, timed twice | 9.9 and 9.8 |
| The front of a call with `--gate`, which does little else, mean of six | 9.7 |
| The front of a call with no `--gate`, which makes no read, mean of twenty | 0.1 |
| The step that ends in a placement, in four calls with trace logs | 8.8 to 10.1 |

The kernel's count of bytes read confirms it.
Processes that had made one read stood at 536 to 593 MB and 10.1 to 10.4 CPU-seconds.
Those that had made two stood at 1 083 to 1 128 MB and 18.4 to 19.5.

Nearly all of it is decoding.
Reading the 53 MB of the two newest days with no decoding took 0.06 CPU-seconds, which makes about 0.6 for all of them.
In the one large record looked into, package costs, slowest tests and launches were almost all of the size.
Of these the three callers use only the launches' package names, in `besideFarm`.

The price follows the size of the record directory.
The `tenter` hub holds an eighth of the files.
A detached call there had read 46 MB and used 2.6 CPU-seconds after 57 seconds.

### The other steps

From ten calls with trace logs, set against their CPU counters once a second.
Three of the ten had started before the window, so this is a split, not a total per call.

| Step | Own | Children | What the children are |
| --- | --- | --- | --- |
| Record reads, with placement, packing, sending, the farm run and its results | 252 | 86 | one local vet and test run, 78 |
| Narrowing the targets | 49 | 32 | `go list` |
| Tests run on this machine | 5 | 167 | `go vet`, `go test`: tests the farm skips |
| Building `lym` for those tests | 2 | 69 | `go build`, two builds |
| Waiting for a local slot, 153 s | 2 | 1 | |

- **Narrowing.**
  Three calls seen from start to end of the step used 8.4 to 8.7 own and about 6 in children.
  Each ran `go list` over both modules three times.
  Between the listings it parses the module's test files, 26 MB of source, once per kind of marker it looks for.
  By the trace log and the code, the parsing is the own part; no profile was taken.
- **Packing, sending and results.**
  A detached call with one read used 9.8 to 10.7 own and 0.3 to 0.5 in `git` and other children.
  Taking off the read leaves about 0.5 own.
- **Waiting.**
  A front that waited 57 s used 0.1 in all, and a wait for a local slot about 0.01 CPU.
- **The peer service and the two farm listeners** used 27 CPU-seconds in 539 s, 0.4 % of the machine.
- **The children are mostly real test work** that stays here: tests the farm skips, and runs that never go to the farm.

### Per kind of process

All gate processes of the `loomyard` hub seen in the window.
The means are over the processes seen from their start.

| Process | Number | Own | Children | Own per process |
| --- | --- | --- | --- | --- |
| Detached run of an agent's call | 27 | 534 | 282 | 19.8 |
| Call of a run's own gate, `--wait` | 14 | 385 | 1 014 | 32.8 |
| Front of a call with `--gate` | 7 | 67 | 27 | 9.7 |
| Front of a call with no `--gate` | 20 | 2 | 55 | 0.1 |
| Sum | 68 | 987 | 1 378 | |

## Calls at once, and an hour

The cost per call does not depend on the others: every process makes its own reads, one CPU each while they last.
Own CPU of the hub's gate processes in 55 steps of ten seconds:

| Gate processes alive | Steps | Mean CPUs | Most CPUs in a step |
| --- | --- | --- | --- |
| 3 to 5 | 2 | 0.3 | 0.6 |
| 6 to 8 | 28 | 1.4 | 3.3 |
| 9 to 11 | 8 | 2.5 | 3.8 |
| 12 to 14 | 10 | 2.0 | 3.5 |
| 15 to 17 | 7 | 2.6 | 4.0 |

Four calls reading at once take four CPUs.
That fits the 420 % seen on 2026-12-29 at 23:50, which was not itself traced.

The hourly figures below are estimates, not measurements.
Reads are the farm runs, plus the farm runs of whole packages, plus 0.16 fronts with a key per call, the window's share.
Each is counted at 9.6 CPU-seconds, today's price, though the directory was smaller on the earlier days.
Narrowing is counted at 14 per narrowed call, children included.
This is the upper end, since a narrower scope may make fewer passes.

| Hour | Calls | Farm runs | Reads | CPU-s of reads | Share of machine | CPU-s of narrowing |
| --- | --- | --- | --- | --- | --- | --- |
| 12-28 23:00 | 280 | 596 | 730 | 7 000 | 16 % | 1 600 |
| 12-29 17:00 | 234 | 499 | 605 | 5 800 | 13 % | 1 400 |
| 12-29 23:00 | 213 | 348 | 430 | 4 100 | 10 % | 1 000 |
| 12-30 00:00 | 223 | 439 | 546 | 5 200 | 12 % | 1 300 |
| Median hour with farm runs, 14 days | | 132 | 164 | 1 600 | 4 % | 400 |

As a check, the window held 61 farm runs, 14 of them of whole packages, and 7 fronts with a key.
That is 82 reads and 790 CPU-seconds, 80 % of the 987 measured.

## What to do

Savings are for an hour like 12-30 00:00, and for the median hour in brackets.

| Rank | Change | Saves, CPU-s per hour | Cost |
| --- | --- | --- | --- |
| 1 | Read only the last 24 hours of records in the three callers | 4 700 (1 400) | small |
| 2 | List the packages and parse the test files once per call | up to 800 (250) | medium |
| 3 | Read the records once per call and share them | 300 (100) after change 1 | small |

1. **Bound the read.**
   `ReadRunRecordsSince` exists, and picks files by name without opening the others.
   Placement drops older runs already, so its choices stay the same.
   The other two change a little:
   - A key with under three full calls in a day gets the short wait, which costs cache money, never a verdict.
   - A package with no passing farm run in a day has its skipped tests run after the farm run in place of beside it.

   The saving is 90 % at the measured sizes.
   On a day like 12-28, which wrote 146 MB, it would be about 73 %.
2. **Narrow once.**
   The three rounds of `go list` and of parsing read the same tree.
   One listing and one parse per call would save about two thirds, 9 CPU-seconds per narrowed call.
3. **Share the read.**
   The hour's calls made 2.4 reads each on average.
   A shared reading misses the runs that end while the call goes on, unless it adds the newer files.

Not worth doing for CPU: anything in packing, sending, waiting or the peer services.
A smaller record or an index file would also cut the read, but change 1 makes it cheap without a new format.

## What still holds of the November studies

Both are deleted from the tree; `git show 0a2441f06:docs/research/gate-cpu-study.md` reads the first,
and `hub-services-cpu-profile.md` beside it is the second.

- Test runs were 68 % of the busy CPU then.
  The share of the `lym` gate processes themselves was not named, and placement by run records is not in that study.
- `lym` still has no hook that writes a CPU profile.
- **The dobby uses more than it did.**
  This hub's dobby used 302 own and 111 in children in 539 s, against 43 and 50 in 571 s then.
  More runs were in flight now, and the cause was not measured.
  It reads the run records too, but only those since its last read, at most once a minute.

## Method

- Every `lym` process's `/proc/<pid>/stat` once a second for 539 s from 00:59:39, with `/proc/stat`.
  The machine was 98 % busy.
  Children's CPU shows only once they have ended and been waited on.
- `/proc/<pid>/io` beside `stat` for the gate processes, for 60 s some minutes later.
- The step split sets each second's CPU against the trace log lines around it.
  Detached runs write no trace log of their own, so the split covers `--wait` calls alone.
- Runs and calls per hour from `lym gate report`; record sizes and ages from the directory listing.
  No verb reports which fields fill a record, so one record file was opened for that.
- The installed build was `c058bad93`; the three callers and the reader are the same at the commit above.
- No gate call was started for the study, and no profiling build was made, since the counters settled each step's share.
  The split of narrowing between parsing and the rest is therefore read from the code.
