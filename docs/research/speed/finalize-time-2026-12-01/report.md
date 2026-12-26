# Where Finalize time went on 2026-11-30 and 2026-12-01

```yaml
date: 2026-12-01
commit: e088819e9
by: finalize-time-study, darn writer on claude-sonnet-5-5
status: acted-on
outcome: >-
  the batch wait was narrowed, landing waits recorded and the timing report fixed
  (`ae8ad9660`, `finalize-wait-and-timing`);
  guard kills are now recorded (`203a623c9`, `gate-record-guard-kill`);
  failing Finalize gate calls are still open.
```

A measurement report: it records one analysis on 2026-12-01 and is not kept current.
Times are minutes of one run's Finalize with machine sleep left out, unless a figure says otherwise.
Dates are 2026, and clock times are UTC.
It follows [gate-slot-count-2026-11-30](../gate-slot-count-2026-11-30/report.md),
which found two the best gate slot count.

## Result

Finalize did not take about 45 minutes a run on 2026-12-01, and no part of it grew against the window's median.

- The 70 runs that landed on 11-30 and 12-01 spent a median of 10 minutes in Finalize on each day, against 8 on 11-29.
  The slowest took 43 minutes, and the day's mean was 12 minutes on 11-30 and 11 on 12-01.
- The `publish-finalize` figure of 15 h 42 min over 21 runs comes from three runs that show as in flight.
  Their loom run finished, with Finalize taking 5 min 34 s, 15 min 7 s and 18 min 25 s.
  `lym report timing` runs the phase of each to its snapshot instead, to 14 h 5 min, 12 h 45 min and 3 h 13 min.
- What Finalize holds, over the 70 runs, is the gate run at 43 %, then the wait for a landing batch at about 46 %.
  The slot wait is 3 %, a merge and push 2 %, and a memory guard kill none.

## Finalize per day

Finalize runs from the run's `Finalize -> running` record to its `Friction-Reflect -> running` record.
A run counts on the day that end falls on.
Gate records were read from 11-30 on, so the split below starts there.

| Landed on | Runs | Sum of Finalize | Mean | Median | Slowest |
| --- | --- | --- | --- | --- | --- |
| 11-29 | 40 | 419 min | 10 | 8 | 33 |
| 11-30 | 50 | 620 min | 12 | 10 | 43 |
| 12-01 | 20 | 229 min | 11 | 10 | 22 |

The slowest runs of the window held many gate calls:
`severe-halt-post-stall-chase` took 43 minutes with 9 gate calls and 22 minutes of slot wait,
`githubclient-flaky-test` and `webster-batch-budget-gate-record` took 40 minutes with 11 gate calls each.

## The parts

Minutes summed over the runs of the day, from the gate run records and the Finalize window.
"Before the first gate" is the time from the start of Finalize to the first Finalize gate call's wait start.
"No gate" is the whole window of a run that made no Finalize gate call.

| Part | 11-30 | 12-01 | Both days | Share |
| --- | --- | --- | --- | --- |
| Before the first gate, 51 runs that gated | 126 | 74 | 200 | 24 % |
| Whole window, 19 runs with no gate | 155 | 40 | 195 | 23 % |
| Gate slot wait | 20 | 3 | 23 | 3 % |
| Gate run, tier 0 | 67 | 0 | 67 | 8 % |
| Gate run, tier 1 | 137 | 0 | 137 | 16 % |
| Gate run, tier 2 | 68 | 94 | 162 | 19 % |
| Between gate calls | 31 | 16 | 47 | 6 % |
| After the last gate to the end | 15 | 3 | 18 | 2 % |
| Finalize in all | 620 | 229 | 849 | 100 % |

- **The batch wait** sits in the first two rows.
  A run at Finalize waits up to `landing.batch_wait_min` minutes, 10 by the shipped value, for other runs to join its batch.
  The hub file does not set it.
  A live run on 12-01 shows the wait: its Finalize began at 15:01:30, it waited for one run due,
  and the wait ended at 15:10:25 after 8 min 36 s.
  The gap before the first gate was 108 s at the median on 11-30 and 205 s on 12-01, and 9 minutes or more for 7 of the 51 runs.
  A run with no gate has a window of 9.7 minutes on average on 11-30 and 13.4 on 12-01, with a merge and push of seconds in it.
  The records of a landed run do not split the batch wait from the queue and parent lock waits that follow it.
  The run's own log holds the split, and the log goes when its worktree is removed.
- **The gate run** is the largest part by time.
  From 11-30 20:43, Finalize makes one gate call for tiers 0 to 2 instead of three.
  The 19 gated runs after that took 320 s of gate run on average, against 498 s for the 32 before.
- **Failed gate calls** in Finalize were 11 of 137 with 1 781 s of run, 3.5 % of Finalize.
  Finalize itself failed and re-ran 7 times, 3 runs once each on 11-30 and 4 times in `farm-runner-seccomp-env` on 12-01.
- **The gate slot wait** was 23 minutes over 70 runs, 20 on 11-30 and 3 on 12-01.
  The hub ran 3 slots until 11-30 17:35 and 2 after.
- **Merge and push** after the last gate took 9 s at the median on 11-30 and 8 s on 12-01, 187 s at the most.

## Memory guard kills and the farm

- No Finalize gate run was killed by the memory guard.
  The `MemoryPressure` field is false in all 2 049 gate records of the two days.
- The 102 `memory guard killed` lines in the gate logs of 11-29 to 12-01 all come from the tests of the guard,
  each with a limit of 1 MB or 9 MB held, such as `AMemoryGuardKill`.
  The kernel's out-of-memory kills in the journal on 11-30 and 12-01 name `proc.test`, `testcover.test` and `tail`,
  which are the tests of the process and cover packages.
  The `gate.memory_quit_mb` key was added at 6144 on 12-01 at 10:40.
  Its effect cannot be read from these records, as no kill of a real run is in them.
- The farm took no Finalize time: every gate record of the two days has no host.

## Ranked ways to cut Finalize

The shares are of the 849 minutes.

1. **Shorten or end the batch wait**, 46 %.
   Lower `landing.batch_wait_min` from 10, or end the wait when the run due has not entered its row.
   The saving is bounded by the wait itself, about 9 minutes of the 10 for each run that waits it out.
   Whether a smaller window costs batches, which share one gate run, is not measured here.
2. **Make the Finalize gate run shorter**, 43 %.
   The one call for tiers 0 to 2 cut about 3 minutes a run.
   Reusing a result for a tree that already passed, or making the tier 2 run itself shorter, cuts more.
3. **Keep a Finalize gate call from failing**, 3.5 % and the re-runs behind it.
   The 4 failures of one run, `farm-runner-seccomp-env`, took 832 s of run.
4. **The gate slot count and the memory limit** are not levers for Finalize:
   the slot wait is 3 %, and no run was killed.

## Follow-ups this study found

- `lym report timing` reads a run whose shed state is done as in flight, and extends its `publish-finalize` to the snapshot.
  The three runs are `darn-asks-parent-deferred-428132`, `plan-ahead-plan-inputs` and `farm-runner-namespaces`.
  Each has a shed record `Friction-Reflect → done`, and its worktree still stands.
  The phase should end at the run's own `Friction-Reflect` record.
  Why those runs still read as in flight is not found here.
- A landed run's batch wait, queue wait and parent lock wait are not kept after its worktree goes.
  Writing each wait's length to the run's record would let a later study split the first two rows of the table.
- A count of `memory guard killed` lines in gate logs counts the guard's own tests.
  A study of real kills should read a field of the gate run record, which holds none today.

## Limits

- The window of a run is the span of two records.
  It holds PR-Review's tail of a few seconds and the Friction-Reflect start, and nothing before `Finalize -> running`.
- A gate call belongs to a Finalize window when its slug matches and its start falls in the window within 5 s.
- Machine sleep is taken from the journal's hibernate entries, which cut 4 of the 70 windows.
- The 11-29 row has no gate split, as the gate records were read from 11-30.
- No trial was run, and no test.
  The figures come from run records, gate run records, one `lym report timing` call and the systemd journal.

## Method

- Run records: the records branch's history of `_lym/shed/*/status.json`.
  Each `loom: <row> -> running` commit gives a row's start, by its commit time.
  Finalize is the first `Finalize -> running` after the run's last `Describe -> running`, to the next `Friction-Reflect -> running`.
- Gate run records: `_bolt/.lym/gate/runs/` for 11-30 and 12-01, 2 049 records, read as the [gate-slot-count study](../gate-slot-count-2026-11-30/report.md) reads them.
  The slot wait is the slot hold less the wait start, and the run is the end less the start, with sleep taken out.
- Sleep: `systemd-sleep` `Performing sleep operation` and `System returned from sleep operation` entries in the journal.
- `lym report timing --since 2026-11-28 --format markdown` and `--since 2026-11-30`: the phase medians, the day buckets and the three runs.
  The first call's output was cut short by the shell, so the second call gave the runs from 11-30.
- Batch wait: the live run's own `.lym/logs` for the lines `the run waits for others to join its landing batch` and `the batch wait ends`.
- Config: the git history of `_lym/config/gate.yaml` for the slot count, the merged tier call and `memory_quit_mb`.
