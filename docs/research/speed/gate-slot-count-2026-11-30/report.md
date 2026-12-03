# The gate slot count for this hub, 2026-11-30

```yaml
date: 2026-11-30
commit: c3edbf915
by: darn-gate-time-cut, darn writer on claude-opus-5-5
status: acted-on
outcome: >-
  the hub's `gate.slots` was set to 2 the same day, in a config edit outside this repository;
  the report's landing left the setting unchanged (`d193c1ae0`, `darn-gate-time-cut`).
```

A measurement report: it records one analysis on 2026-11-30 and is not kept current.
Clock times are UTC.
It follows [darn-slowdown-study](../../darn-slowdown-study.md), which found slot waits and slower test runs behind most of the W48 rise in darn run time.

## Result

Set the hub's `gate.slots` to 2; it stands at 3.

- With 2 slots, a tier1 run of `darn-write` or `finalize` took 172 s at the median from the start of its slot wait to its end.
  It took 242 s with 3 slots and 341 s with 4.
- A third slot cut the waiting of some runs.
  With 3 slots the tier1 runs of `darn-write` and `finalize` waited 12 s on average, against 49 s with 2,
  and fewer tier runs waited over 30 s, 14 % against 22 %.
  The mean wait over every tier run still rose from 53 s to 59 s.
  The case for 2 slots rests on the shorter median of wait and run together, 172 s against 242 s.
- Tier1 runs complete about as fast with 2 side by side as with 3, and slower with 4.
  A third run beside two others adds no throughput and makes each run take longer.

## Throughput by runs side by side

Median wall seconds of a tier1 run, by how many tier runs ran side by side with it, it included.
Throughput is that count divided by the median wall, in runs per hour.
The last column is that throughput over the throughput of a run alone.
A row of 4 or more counts its runs as 4.

From 11-23 to 11-28 14:08, with 3 and then 4 slots and no `GOMAXPROCS` set per tier, the largest sample:

| Key | Side by side | Median wall, s | Runs | Throughput per hour | Against alone |
| --- | --- | --- | --- | --- | --- |
| `darn-write` | 1 | 95 | 41 | 37.9 | 1.00 |
| `darn-write` | 2 | 120 | 64 | 60.1 | 1.58 |
| `darn-write` | 3 | 188 | 81 | 57.4 | 1.51 |
| `darn-write` | 4 or more | 325 | 68 | 44.3 | 1.17 |
| `finalize` | 1 | 103 | 31 | 35.0 | 1.00 |
| `finalize` | 2 | 151 | 37 | 47.8 | 1.37 |
| `finalize` | 3 | 232 | 37 | 46.5 | 1.33 |
| `finalize` | 4 or more | 372 | 67 | 38.7 | 1.11 |

From 11-29 10:20, with 3 slots and `GOMAXPROCS` 4 per tier, the current settings:

| Key | Side by side | Median wall, s | Runs | Throughput per hour | Against alone |
| --- | --- | --- | --- | --- | --- |
| `darn-write` | 1 | 103 | 6 | 34.9 | 1.00 |
| `darn-write` | 2 | 188 | 18 | 38.4 | 1.10 |
| `darn-write` | 3 | 261 | 64 | 41.4 | 1.19 |
| `finalize` | 1 | 143 | 5 | 25.2 | 1.00 |
| `finalize` | 2 | 169 | 10 | 42.7 | 1.69 |
| `finalize` | 3 | 274 | 38 | 39.4 | 1.57 |

In the larger sample, two runs side by side do 1.58 and 1.37 times the work of one alone, and three do no more.
Each of three runs takes 57 and 54 percent longer than each of two.
Under the current settings the curve is flatter and its first rows hold few runs;
2 and 3 again come out within a tenth of each other.

## Per slot period

Records hold the slot wait from 11-28 00:00 on, so the periods start there.
The rows are tier1 runs of `darn-write` and `finalize` of at least 10 s.

| Slots | From | To | Runs | Mean wait, s | Median wall, s | Median wait and wall, s | Other runs beside, mean |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 4 | 11-28 00:00 | 11-28 14:08 | 80 | 12 | 336 | 341 | 2.85 |
| 2 | 11-28 14:08 | 11-29 10:20 | 118 | 49 | 165 | 172 | 0.98 |
| 3 | 11-29 10:20 | 11-30 16:30 | 142 | 12 | 239 | 242 | 1.71 |

Every tier run of every key in the same periods:

| Slots | Tier runs | Mean wait, s | Waited over 30 s |
| --- | --- | --- | --- |
| 4 | 592 | 45 | 18 % |
| 2 | 1666 | 53 | 22 % |
| 3 | 1577 | 59 | 14 % |

With 2 slots a tier1 run waited 37 s longer than with 3 and ran 74 s shorter, 70 s less at the median of the two together.

## Limits

- The periods differ in more than the slot count.
  `GOMAXPROCS` per tier was unset until 11-28 17:34, 6 until 11-29 10:20 and 4 after.
  The machine's load was highest on 11-28, in the 4-slot and 2-slot periods, as the study's load table shows.
  The records do not separate these shares.
- The 2-slot period is 20 hours long.
- A run beside others counts every tier run holding a slot, nested ones included,
  so the count can pass the slot count: a verify command's own gate call runs inside its caller's slot.
- The rows for 1 and 2 runs side by side under the current settings hold under 20 runs each.
- No trial was run; the figures come from the gate run records alone.

## Method

- Records: the gate run records in `_bolt/.lym/gate/runs/` on 11-30 at 16:30, 14 608 of them.
  `extract.jq` turns each into one tab-separated row.
- `overlap.awk` reads those rows twice.
  It leaves out carried, abandoned and zero-wall runs.
  It counts the runs holding a slot in each 5-second bin, from the slot hold, or the start for a record without one, to the end.
  It writes each run with the mean count of other runs in its bins and its wait, the slot hold less the wait start.
- `curve.awk` gives the throughput tables over a time window.
  It takes tier1 runs of `darn-write` and `finalize`, no guard or build run, of at least 10 s;
  the floor leaves out runs whose scope held no test.
  It groups them by the mean count of other runs, rounded.
- `latency.awk` gives the tier1 period table.
- `every_run.awk` gives the every-run table, over every row with a wait.
- Slot counts and `GOMAXPROCS`: the git history of `_bolt/_lym/config/gate.yaml`.

```sh
ls <runs dir>/*.json | xargs jq -r -f extract.jq > runs.tsv
awk -f overlap.awk pass=1 runs.tsv pass=2 runs.tsv > overlap.tsv
awk -v FROM=1795392000 -v TO=1795874893 -f curve.awk overlap.tsv
awk -v FROM=1795947607 -v TO=9999999999 -f curve.awk overlap.tsv
awk -f latency.awk overlap.tsv
awk -f every_run.awk overlap.tsv
```
