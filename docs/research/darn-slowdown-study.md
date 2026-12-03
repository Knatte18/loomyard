# Why darn runs took longer, 2026-W44 to 2026-W48

```yaml
date: 2026-11-30
commit: 37ec24e76
by: darn-slowdown-study, darn writer on claude-sonnet-5-5
status: acted-on
outcome: >-
  Finalize now narrows its gate on an unmoved parent, and the gate slot count was measured
  (`d193c1ae0`, `darn-gate-time-cut`);
  the longer Code-Burler-Review on Opus is still open.
```

A measurement report: it records one analysis on 2026-11-30 and is not kept current.
Times are minutes per run with machine sleep left out, unless a column says otherwise.
Dates are 2026, and clock times are UTC.

## Result

The median landed darn run went from 29 to 64 minutes.
The profile mix does not explain it, and the diffs did not grow.
Test gates are the largest cause, by running time more than by waiting.

| Rank | Cause | Added per run | Read from |
| --- | --- | --- | --- |
| 1 | The verify gates of `Darn-Write` and `Code-Burler-Fix` take longer | +14.2 from W44 to W48 (5.8 to 20.0) | `gate_spans` in each run's status history |
| 2 | `Finalize` takes longer, mostly its full test gate in W48 | +7.0 from W44 to W48, +9.8 from W47 to W48 | status history and gate run records |
| 3 | `Code-Burler-Fix` takes longer outside its verify gate: in W48 mostly its agent's own gate calls (3.4) | +6.1 from W44 to W48 | status history and gate run records |
| 4 | `Code-Burler-Review` takes longer after its reviewer moved from Sonnet to Opus | +6.0 from W44 to W48, +4.5 of it from W46 to W47 | status history, usage records, commit `588ae6c52` |

These are mean minutes over the runs of at most 3 hours, whose mean rose from 32.6 to 68.4 (+35.8).

From W47 to W48 the records split gate time, and that step is all gate:

| Part of a run, mean minutes | W47 | W48 | Change |
| --- | --- | --- | --- |
| Waiting for a gate slot | 0.7 | 8.3 | +7.6 |
| Tests running | 14.4 | 25.8 | +11.4 |
| Verify gate time with no test running | 3.3 | 2.1 | -1.2 |
| Everything else | 31.7 | 32.2 | +0.5 |
| Whole run | 50.1 | 68.4 | +18.3 |

Waiting for a slot is about two fifths of the W48 step.
The larger part is tests that ran longer and more often.

## Weeks

| Week | Runs | Median | Mean | Runs of at most 3 h | Their mean | Other runs in flight, median |
| --- | --- | --- | --- | --- | --- | --- |
| W44 | 121 | 29 | 43 | 120 | 32.6 | 2.1 |
| W45 | 214 | 37 | 80 | 204 | 42.7 | 3.3 |
| W46 | 95 | 39 | 107 | 86 | 44.7 | 3.1 |
| W47 | 129 | 47 | 68 | 126 | 50.1 | 2.9 |
| W48 | 196 | 64 | 77 | 186 | 68.4 | 5.1 |

The overall means are carried by a few runs that sat for hours, so the tables below use the runs of at most 3 hours.

## Profile mix

Median active minutes, with the number of runs.
No run used `wide`.
W44 runs record no profile, and neither do 122 runs of W45.

| Week | `docs` | `speed` | `light` | `solid` | none recorded |
| --- | --- | --- | --- | --- | --- |
| W44 | - | - | - | - | 29 (121) |
| W45 | 14 (21) | 16 (2) | 31 (49) | 48 (20) | 42 (122) |
| W46 | 20 (16) | - | 36 (49) | 60 (30) | - |
| W47 | 20 (29) | - | 45 (72) | 85 (28) | - |
| W48 | 23 (21) | 64 (4) | 63 (147) | 106 (24) | - |

Each profile with many runs got slower.
From W47 to W48 the mix moved toward `light` from both `docs` and `solid`.
The W48 mix applied to the W47 medians gives about the same figure as the W47 mix, so the shift adds nothing.

Diffs of the same size also got slower.
Median minutes by changed lines, with the number of runs; line counts exist from part of W45.

| Week | under 100 | 100 to 299 | 300 to 999 | 1000 or more |
| --- | --- | --- | --- | --- |
| W45 | 16 (18) | 27 (29) | 43 (27) | 39 (20) |
| W46 | 19 (15) | 33 (26) | 40 (27) | 62 (27) |
| W47 | 27 (18) | 33 (33) | 54 (40) | 67 (38) |
| W48 | 45 (39) | 57 (64) | 77 (59) | 99 (33) |

The median diff was 344, 395, 428 and 256 changed lines in W45 to W48.

## Per row

Mean minutes per run.
A row's time includes any idle gap before it.
Rows under half a minute in every week are left out.

| Row | W44 | W45 | W46 | W47 | W48 |
| --- | --- | --- | --- | --- | --- |
| `Preflight` | 0.1 | 0.5 | 0.2 | 1.1 | 0.4 |
| `PR-Review` | 1.0 | 0.1 | 0.1 | 0.3 | 0.1 |
| `Darn-Write` | 16.9 | 20.7 | 22.5 | 23.5 | 26.7 |
| `Code-Bouncer` | 0.7 | 1.2 | 1.0 | 1.0 | 2.7 |
| `Code-Burler-Review` | 1.8 | 2.6 | 2.8 | 7.3 | 7.8 |
| `Code-Burler-Fix` | 5.0 | 8.7 | 9.2 | 10.9 | 15.3 |
| `Describe` | 0.4 | 0.8 | 0.5 | 0.5 | 1.3 |
| `Finalize` | 6.9 | 6.6 | 7.1 | 4.1 | 13.9 |

`Darn-Write` outside its gates did not grow:
the row less its gate spans is 12.7, 12.0, 13.5, 13.6 and 11.8 minutes.

## Gate time: waiting and running

Verify gate spans per run, which every week records.
Passes are the verify spans per run.

| Week | `Darn-Write` minutes | passes | `Code-Burler-Fix` minutes | passes |
| --- | --- | --- | --- | --- |
| W44 | 3.5 | 1.5 | 2.3 | 0.9 |
| W45 | 8.4 | 1.2 | 3.9 | 1.6 |
| W46 | 8.9 | 1.3 | 4.3 | 1.7 |
| W47 | 9.2 | 1.6 | 4.7 | 2.0 |
| W48 | 13.5 | 1.3 | 6.5 | 1.6 |

Gate run records start on 11-16, so waiting is told apart from running in W47 and W48 only.
The jump from W44 to W45, where a `Darn-Write` pass went from about 2 to about 7 minutes, cannot be split.

Mean minutes per run, W47 then W48, over every gate call of the run, the agents' own calls included:

| Row | Waiting for a slot | Tests running | Verify with no test running |
| --- | --- | --- | --- |
| `Darn-Write` | 0.4, 3.7 | 6.8, 10.2 | 2.2, 1.5 |
| `Code-Burler-Fix` | 0.3, 3.3 | 4.5, 6.7 | 1.1, 0.6 |
| `Finalize` | 0.0, 1.1 | 3.0, 8.9 | not recorded as a span |

The other rows wait and run for at most 0.2 minutes.
In `Code-Burler-Fix` the agent's own gate calls, outside the verify gate, took 1.1 minutes in W47 and 3.4 in W48.
In `Darn-Write` they took 0.2 and 1.1.

### Passes, tiers and packages

Gate calls per run went from 7.9 to 11.6, and tier runs from 19.4 to 25.7.

| Tier runs per run | W47 | W48 |
| --- | --- | --- |
| `tier0` | 9.7 | 12.6 |
| `tier1` | 5.4 | 7.7 |
| `tier2` | 4.4 | 5.3 |

| Calls per run, by row and gate key | W47 | W48 |
| --- | --- | --- |
| `Darn-Write`, `darn-write` | 2.1 | 2.3 |
| `Darn-Write`, agent's own, no key | 0.6 | 3.3 |
| `Code-Burler-Fix`, `code-burler-fix` | 1.1 | 1.1 |
| `Code-Burler-Fix`, agent's own, no key | 3.0 | 3.2 |
| `Finalize`, `finalize` | 0.8 | 1.2 |

An agent's own call is small, one package at the median, but it takes a slot and waits for one like any other.

Median packages and tests of a tier run in W48, with W47 in parentheses:

| Gate key | `tier0` | `tier1` | `tier2` |
| --- | --- | --- | --- |
| `darn-write` | 5 packages, 85 tests (5, 78) | 51, 5478 (51, 5282) | 6, 1273 (6, 634) |
| `code-burler-fix` | 7, 102 (9, 475) | 52, 5691 (54, 5755) | 7, 1275 (6, 643) |
| `finalize` | 217, 32430 (208, 30919) | 82, 7801 (78, 7160) | 10, 1657 (8, 994) |

The packages launched most often per run in W48 were `internal/loomcli` (12.4),
`internal/webstercli`, `internal/pairteardown`, `internal/reedcli` and `internal/fabricengine` (about 10.6 each).

## Why the tests ran longer

Concurrent gate runs slow each other down.
Median seconds of a `tier1` run, by the average number of other tier runs holding a slot beside it:

| Other runs beside it | `darn-write` W47 | `darn-write` from W48 | `finalize` W47 | `finalize` from W48 |
| --- | --- | --- | --- | --- |
| under 0.5 | 81 (83) | 95 (76) | 88 (63) | 115 (47) |
| 0.5 to 1.5 | 115 (88) | 140 (148) | 126 (42) | 175 (95) |
| 1.5 to 2.5 | 146 (56) | 205 (150) | 158 (16) | 249 (66) |
| 2.5 or more | - | 325 (65) | - | 382 (64) |

A run alone got somewhat slower, by 17 and 31 percent.
From W48, a run with 1.5 or more others beside it takes over twice as long as a run alone, and such runs became common.
About 25 percent of the `darn-write` `tier1` runs had 1.5 or more others beside them in W47, and 49 percent from W48.

What the records show changing at the same time:

- The other runs in flight beside a darn run rose from about 3 to about 5 at the median, and to 7.5 on 11-28.
- The hub's slot count went from 3 to 4 on 11-27, to 2 on 11-28 at 14:08 and back to 3 on 11-29 at 10:20.
- Each tier's `GOMAXPROCS` was unset until 11-28, then 6, then 4 from 11-29.
- `finalize` `tier0` and `tier1` medians doubled on 11-27 (59 to 106 s and 115 to 200 s against 11-26), the day of the 4 slots.
  Their test counts rose by under 2 percent over the same days.
- `tier2` tests doubled on 11-22, but `finalize` `tier2` took 52 s that day against 53 s before, so the count alone added little.

These changes overlap, and the records do not separate their shares.

## Why runs waited for a slot

| Day | Mean wait per tier run, s | Tier runs that waited over 30 s |
| --- | --- | --- |
| 11-23 | 5 | 4 % |
| 11-26 | 5 | 5 % |
| 11-27 | 3 | 2 % |
| 11-28 | 48 | 18 % |
| 11-29 | 29 | 16 % |
| 11-30 | 30 | 19 % |

The waits start on 11-28, when the slot count dropped to 2.
In the 2-slot period the mean wait was 47 s; with 3 slots again it stayed at 27 s, against 1 s in W47 and 10 s from 11-23 to that drop.
W48 here is 11-23 to 11-29; 11-24 and 11-25 have no gate runs.

## Load

Runs in flight are in the weeks table.
It counts every recipe's runs open beside a darn run, paused ones included, averaged over the darn run's awake time.

The machine has 12 CPUs.
The hub's own records hold no load figure; these are the daily means of the system's `sysstat` samples, which start on 11-21.

| Day | Load, 1 minute | CPU idle |
| --- | --- | --- |
| 11-21 | 10.7 | 53 % |
| 11-22 | 20.6 | 55 % |
| 11-23 | 22.9 | 30 % |
| 11-26 | 16.1 | 46 % |
| 11-27 | 26.6 | 28 % |
| 11-28 | 38.8 | 9 % |
| 11-29 | 28.7 | 11 % |
| 11-30 | 30.1 | 13 % |

## What else grew

**Review.**
Review rounds did not grow: `Code-Burler-Review` ran 0.8, 1.0, 1.1, 1.0 and 1.0 times per run in W44 to W48.
Each review got longer.
The first Opus review is stamped 11-15; commit `588ae6c52` made it the default for darn.
A review session took 137 s at the median on 11-09 on Sonnet, and 227 to 491 s on the days 11-16 to 11-19 on Opus.
The review session's output went from 28 000 to 42 000 tokens per run from W46 to W47.

**Agent work.**
No record read here counts agent turns.
Sessions and tokens per run are the nearest figures, from the usage records, which exist from part of W45.

| Week | Runs with usage | Sessions | Output tokens | Cache-read tokens | `darn` writer output |
| --- | --- | --- | --- | --- | --- |
| W45 | 89 | 5.2 | 102 000 | 8.6 M | 55 000 |
| W46 | 86 | 5.9 | 127 000 | 10.3 M | 63 000 |
| W47 | 126 | 6.1 | 166 000 | 15.4 M | 72 000 |
| W48 | 186 | 7.5 | 143 000 | 13.3 M | 45 000 |

Output and cache-read tokens per run rose to W47 and fell in W48, while run time rose most in W48.
W48 added sessions, among them `describe-review`, whose row is part of the `Describe` growth of 0.8 minutes.

**Landing queue.**
Waits for the parent lock are logged from 11-27, so no earlier week compares.

| Day | Waits | Awake minutes waited |
| --- | --- | --- |
| 11-27 | 3 | 4 |
| 11-28 | 24 | 228 |
| 11-29 | 20 | 99 |
| 11-30 | 17 | 101 |

These are waits of every recipe.
The 47 waits of 11-27 to 11-29 sum to 331 minutes, under 2 minutes per W48 darn run even if all had been darn runs.

**Idle gaps.**
The mean gap between rows was 0, 0, 0.8, 3.3 and 5.1 minutes in W44 to W48, and the median 0.6 in W48.
The mean is a few long stops, and no cause above counts it apart.

## Method

- Runs: every landed darn run in `lym report timing --since 2026-10-26 --by week`, bucketed by the week it started.
  The weekly medians are within a minute of the report's earlier reading of 28, 36, 39, 47 and 63.
- Rows and gate spans: `history` and `gate_spans` of `_lym/shed/<slug>/status.json` at each run's archive tag.
- Profile, diff size and tokens: `_lym/usage/` at the same tag.
- Slot waits and test times: the gate run records in `_bolt/.lym/gate/runs/`.
  A run's waiting is the time one of its calls waited while none of its tests ran.
  Tier run medians leave out the few records over an hour or spanning a sleep.
- Parent lock waits: the `awake=` field of the trace lines in `_bolt/.lym/logs/` and `_bolt/.lym/log-archive/`.
- Slot count and `GOMAXPROCS`: the git history of `_bolt/_lym/config/gate.yaml`.
- Sleep: the `systemd-sleep` entries of the journal.
  The first one read is on 11-17, so a sleep before that day is not taken out.
- No test, trial or bench was run.

Two runs are left out of every table but the record counts: `kde-window-placement` and `rules-read-plan-gated-403`.
The timing report opens their span days after their rows ran.
Its W48 figures hold them, one as 138 minutes spent almost wholly in `publish-finalize`.

Gate run records of early 11-16 are missing, and 23 W47 `docs` runs and 6 others hold no gate record.
