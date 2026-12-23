# Dobby process starts, CPU and memory after in-process passes

```yaml
date: 2026-12-19
commit: efe698cce
by: dobby-pass-wave-followup-004f87, darn writer on claude-opus-5-5
status: acted-on
outcome: >-
  the dobby runs its pushers in its own process (`dobby-pass-wave-c21aa2-decisions`); profiling the dobby's own CPU is still open.
```

This study measures the prime dobby on Neve after three changes were deployed:
no probe-tick pass for a run whose child is driving (`be979889c`),
batten passes run inside the dobby's own process (`0dbcebed4`),
and the bounded git object cache and lower heap growth target for waiting processes (`5b909d441`).
It compares the figures with the before figures taken on Neve on 2026-12-18.

## Method

- **Build.** The installed `lym` was built from `efe698cce`, which holds all three changes.
  The dobby, PID 3353, ran that binary: its `/proc/<pid>/exe` had the same inode as the installed file.
- **Load.** The dobby drove 13 to 15 runs during the sample, more than the nine or ten the comparison asks for.
  Batten step chains of 13 distinct runs started during the sample.
- **Sample.** A shell loop ran `ps` over every `lym` process about every 0.55 seconds for 3,087 seconds, from 19:51:49 to 20:43:16 UTC.
  A pause cut it short of the planned 3,300 seconds.
  The loop recorded each new `lym` PID with its parent and arguments,
  and per sample the count of `lym` processes, the dobby's children and the resident memory of the dobby and of those children.
- **CPU.** The dobby's `utime`, `stime`, `cutime` and `cstime` from `/proc/3353/stat` were read at the start and 3,143 seconds later.
  `cutime` and `cstime` hold only descendants that were waited for;
  a grandchild a double fork hands to init is missed, so the children's figure is a lower bound.
- **Counts.** A process that lived less than one sample interval is missed, so every process count is a lower bound.
  Per-hour figures scale the sample's span to 3,600 seconds.

## Results

### CPU

| Share | CPU seconds in 3,143 s | CPU seconds per hour |
|---|---|---|
| Dobby, own threads | 1,242 | 1,423 (23.7 minutes) |
| Dobby's waited descendants | 2,025 | 2,320 (38.7 minutes) |
| Total | 3,268 | 3,743 (62.4 minutes) |

The dobby and its descendants used about 31 seconds of CPU per 30 seconds of wall time,
against the before figure of about a minute per 30 seconds: about half.
The dobby's own threads, which now run the batten passes, kept about 0.4 of a core busy.

### Process starts

| Processes started | In 3,087 s | Per hour |
|---|---|---|
| `lym batten run`, the old pass process | 0 | 0 |
| Direct children of the dobby | 231 | 269 |
| of which `lym loom pusher` | 138 | 161 |
| of which `lym batten step --loop-keeper` | 80 | 93 |
| of which other verbs (`board`, `fabric`, `creel daemon`) | 13 | 15 |
| `lym batten step`, keeper, detached and stepping processes | 286 | 334 |
| Every `lym` process on the machine | 3,897 | 4,545 |
| of which `lym claude statusline` | 1,233 | 1,438 |
| of which `lym shuttle hook-batching` | 549 | 640 |
| of which `lym gate test` | 374 | 436 |

No `lym batten run` process started: every pass ran in the dobby.
The before figure, about 30 processes every 30 seconds, is about 3,600 per hour;
the dobby's direct children are now 269 per hour, under a tenth of it.
Most of the machine's `lym` process starts come from agent sessions' status line and hooks and from gates, none of them started by the dobby.
The number of the dobby's children started per five minutes held between 18 and 32 until the last ten minutes, when runs went quiet and it fell to 3 and 4.

### Memory

| Reading | Median | 95th percentile | Maximum |
|---|---|---|---|
| Dobby resident memory | 264 MiB | 339 MiB | 365 MiB |
| Dobby with its children | 454 MiB | 826 MiB | 1,262 MiB |
| Children of the dobby at once | 2 | 5 | 7 |

The before figure was the dobby at about 361 MiB and four `lym batten run` children at about 287 to 313 MiB each, about 1,536 MiB in five processes.
The dobby's median is now about 100 MiB below its before reading and its maximum about the same,
though it holds every pass.
Its children are now pushers and batten step keepers, not passes, and the total's median is under a third of the before total.
`5b909d441` lowered the heap growth target of waiting processes, the dobby included,
so the memory difference is not due to in-process passes alone.

## Findings

1. **CPU halved, yet the dobby still keeps about a core busy.**
   The dobby and its descendants used about 62 CPU minutes per hour driving 13 to 15 runs, against about 120 before.
   The dobby's own threads took 24 of those minutes.
   Decision asked: whether to profile the dobby's own CPU, now that the passes run in it, for a further cut.
2. **The pass process wave is gone.**
   No pass process started, and the dobby's direct children fell from about 3,600 starts per hour to about 270.
   Of those, 161 per hour are `lym loom pusher` processes, one per round window per run.
   Decision asked: whether the pusher's starts are worth folding into the dobby too.
3. **Memory fell.**
   The dobby with its children had a median of 454 MiB and a maximum of 1,262 MiB, against about 1,536 MiB before for the dobby and four passes.
   No decision is asked.

## Limits

- The load was 13 to 15 runs, not nine or ten, so the per-hour figures are higher than at the load the comparison names.
- Process counts and the descendants' CPU are lower bounds, as the method says.
- The sample ran 3,087 seconds of a planned 3,300.
