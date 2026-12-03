# What running Weaver's batches in parallel would save, 2026-12-03

```yaml
date: 2026-12-03
commit: d0df3467c
by: weaver-parallel-study, darn writer on claude-sonnet-5-5
status: declined
outcome: >-
  declined; parallel batches are not built, as the study advised;
  a way for a plan to say that a card runs after all others is still open.
```

How much wall time would Weaver save by running independent batches in parallel, each in its own worktree,
and how much more with a batcher that packs for width instead of context?
The figures record the landed runs below and are not claiming to stay true.
No model was run and no code was changed.

## Verdict

**Parallel batches are not worth building now.**

- With the batches the `dag` profile already makes, the best possible gain is 27.7 min over four runs:
  10.6% of the serial batch time and 9.4% of the implementer row.
  One run holds 14.8 of those minutes; the other three gain 4% to 9% of their batch time.
- A width-packing batcher is bounded at 47.2 min (18.1%), about 5 min per run above `dag`.
  That bound charges nothing for the extra sessions and test runs that narrower batches need.
- Both bounds assume free merges, an unloaded machine and an immediate test slot.
  The serial batches already spent 23.8 min waiting for a slot.
- If it is built anyway, keep the `dag` batcher and cap it at two batches at once:
  that reaches the batch-level floor in all four runs.
- Before any parallel run, a plan needs a way to say that a card runs after all others.
  The card graph let a closing measurement card run before cards 6 to 10, which it was meant to measure.

Revisit when landed plans show wider batch graphs than these, or when batches stop competing for test slots.

## Runs

The sample was to be the ten latest landed runs that ran Weaver.
Four exist with their batch timings: every ref of the records repository that holds `_lym/weaver/` was checked.

| Run | Used | Reason |
|---|---|---|
| `farm-tier-run` | yes | |
| `fabric-core-records-guards` | yes | |
| `keep-landed-run-records` | yes | |
| `motif-jacquard-config` | yes | |
| `weaver-bench-b1`, `-b3`, `-b4`, `wbr-b1` | no | bench runs, never landed (no `_lym/usage/landed.json`) |
| `weaver-bench-revised-b2`, `-b3`, `-b4` | no | the same |
| `weaver-bench-tuned`, `weaver-bench-quality-b1` | no | the same |

## Method

- **Batches** are the partition in each run's final `_lym/weaver/state.json`.
- **A batch's time** runs from an attempt's `beganAt` to the `weaver: batch` commit that ends it, summed over its attempts.
  The batch's gate is inside it; the plan-level verify after the last batch is not.
- **Serial** is the sum of the batch times.
- **The card graph** is the one `internal/batcher/dag.go` derives,
  read by calling `batcher.UnmetDependency` on every pair of cards.
  It was run with this date's code over each plan as committed when the implementer row started.
  Every recorded partition respects it.
- **A batch depends on another** when any of its cards depends on any card of the other.
- **Batch floor** is the longest chain of dependent batches.
- **Card floor** is the longest chain of dependent cards.
  A card's time is an estimate: its batch's time shared equally over the batch's cards.
- **Gain** is serial minus floor. Both floors assume unlimited parallel width.
- **Test and slot-wait time** come from this machine's tier run records under the hub's gate directory,
  clipped to each batch's window.
  They include the implementer's own test calls, and they are deleted after 14 days.

## Result per run

Minutes; shares are of serial time.

| Run | Cards | Batches | Serial | Batch floor | Gain | Card floor | Gain |
|---|---|---|---|---|---|---|---|
| `farm-tier-run` | 13 | 9 | 76.3 | 69.4 | 7.0 (9%) | 62.2 | 14.2 (19%) |
| `fabric-core-records-guards` | 11 | 8 | 87.0 | 83.4 | 3.7 (4%) | 58.7 | 28.3 (33%) |
| `keep-landed-run-records` | 10 | 6 | 42.9 | 28.1 | 14.8 (34%) | 25.5 | 17.3 (40%) |
| `motif-jacquard-config` | 10 | 6 | 54.2 | 51.8 | 2.4 (4%) | 42.1 | 12.0 (22%) |
| **Total** | 44 | 29 | **260.4** | **232.7** | **27.7 (10.6%)** | **188.5** | **71.9 (27.6%)** |
| Total, corrected as below | | | 260.4 | 232.7 | 27.7 (10.6%) | 213.2 | 47.2 (18.1%) |

### The correction

24.6 min of the card-level gain in `fabric-core-records-guards` is false.
Its batch 5 held card 5, a code move, and card 11, which measures the finished branch's test time.
Card 11 targets only a research document, so the graph gives it no dependency,
and the card floor runs it beside the code it measures, at half the batch's 49.4 min.

The [measurement it wrote](speed/fabric-core-remeasure-2026-12-01.md) shows six whole `tier1` runs
spanning about 32 of those minutes, and records a tree that was not the final one.
With card 11 placed after every other card, at either its equal share or those 32 min,
the run's card floor is about 83.4 and its gain about 3.6 (4%), the same as its batch floor.

### Against the whole implementer row

| Run | Row | of which batches | plan-level verify and its fixer | Batch-floor gain, share of row |
|---|---|---|---|---|
| `farm-tier-run` | 80.1 | 76.3 | 3.6 | 9% |
| `fabric-core-records-guards` | 92.5 | 87.0 | 5.1 | 4% |
| `keep-landed-run-records` | 49.5 | 42.9 | 6.2 | 30% |
| `motif-jacquard-config` | 73.3 | 54.2 | 18.6 | 3% |
| **Total** | **295.4** | **260.4** | **33.5** | **9.4%** |

### How much width the floors use

| Run | Batches at once at the batch floor | Cards at once at the card floor | Card floor capped at 2 | capped at 3 |
|---|---|---|---|---|
| `farm-tier-run` | 3 | 5 | 66.8 | 64.5 |
| `fabric-core-records-guards`, uncorrected | 2 | 2 | 58.7 | 58.7 |
| `keep-landed-run-records` | 2 | 4 | 27.3 | 25.5 |
| `motif-jacquard-config` | 2 | 3 | 42.1 | 42.1 |

A cap of two batches reaches the batch floor in every run.
The capped figures come from placing each ready item on the first free worker, in plan order on a tie.

### If a split card kept its batch's tests

The equal share assumes that a card run alone takes its fraction of the batch's test runs and slot waits.
Here every card instead keeps all of its batch's test and wait time, and only the rest is shared.
This is pessimistic for chains inside one batch, which then pay the tests once per card.

| Run | Card floor | Gain |
|---|---|---|
| `farm-tier-run` | 63.7 | 12.6 (17%) |
| `fabric-core-records-guards`, uncorrected | 69.4 | 17.6 (20%) |
| `keep-landed-run-records` | 28.2 | 14.7 (34%) |
| `motif-jacquard-config` | 47.6 | 6.6 (12%) |
| **Total** | **208.9** | **51.6 (19.8%)** |

In `keep-landed-run-records` the width packing then adds nothing to what the `dag` batches give.
[Weaver on one card per batch](weaver-bench-revised.md) saw the same cost from the other side:
one card per batch gave each card its own batch-level tests.

## What the floors leave out

Each of these lowers the real gain.

- **The merge of parallel worktrees.**
  In `keep-landed-run-records` and `motif-jacquard-config`,
  none of the 9 batch pairs the graph leaves independent changed a common file.
  The code commits of the other two runs are no longer in the repository, so their overlap is unmeasured.
  An [earlier study](webster/parallel-batches-2026-10-17/report.md) found a common file in 14% to 18% of such pairs.
  Even a clean merge gives a tree no batch gate has run on,
  and a sibling batch cannot read the journal of one still running.
- **Dependencies the refs do not show.**
  Card 11 above is one case.
- **Parallel gates on the gate slots.**
  Of the serial batch time, 52.4 min (20%) were test runs and a further 23.8 min (9%) waits for a slot.
  Parallel batches ask for the same slots at the same moment,
  and a batch on the longest chain that waits lengthens the run by its wait.
- **CPU load.**
  Sessions and test runs side by side slow each other, and every batch time here was measured with no sibling batch running.
- **Session overhead of narrower batches**, for the card floor only:
  each new batch starts a session, loads its context and runs its own gate.

## Per batch

Minutes. "Tests" and "Slot wait" are parts of "Time".
"After" lists the batches a batch depends on; a batch is named by its first card.

### `farm-tier-run`

| Batch | Cards | Time | Tests | Slot wait | After |
|---|---|---|---|---|---|
| 1 | 1 | 3.2 | 0.0 | 0.6 | |
| 2 | 2, 3, 4 | 7.0 | 1.1 | 0.3 | |
| 5 | 5 | 3.8 | 0.5 | 0.0 | |
| 6 | 6, 8 | 8.1 | 0.4 | 0.0 | 1, 2, 5 |
| 7 | 7 | 20.6 | 5.0 | 5.5 | 1, 2, 5, 6 |
| 9 | 9 | 9.8 | 1.3 | 0.0 | 2, 6, 7 |
| 10 | 10, 11 | 7.3 | 1.3 | 0.0 | 2, 6, 9 |
| 12 | 12 | 11.2 | 1.5 | 0.0 | 2, 5, 6, 7, 9, 10 |
| 13 | 13 | 5.5 | 1.9 | 0.0 | 2, 6, 9, 10, 12 |

Longest batch chain: 2, 6, 7, 9, 10, 12, 13.
Longest card chain: 5, 6, 7, 9, 10, 11, 12, 13.

Card dependencies: 1–5 none; 6: 3–5; 7: 1, 2, 5, 6; 8: 1, 4; 9: 4, 6–8; 10: 4, 6, 8, 9; 11: 2, 8–10;
12: 3–5, 7–11; 13: 4, 8–12.

### `fabric-core-records-guards`

| Batch | Cards | Time | Tests | Slot wait | After |
|---|---|---|---|---|---|
| 1 | 1 | 5.5 | 0.5 | 0.0 | |
| 2 | 2 | 6.7 | 0.4 | 0.0 | 1 |
| 3 | 3 | 5.9 | 0.8 | 1.5 | 1, 2 |
| 4 | 4 | 8.1 | 0.6 | 1.1 | 1–3 |
| 5 | 5, 11 | 49.4 | 15.2 | 5.1 | 1–4 |
| 6 | 6 | 4.0 | 0.4 | 0.0 | 1–5 |
| 7 | 7, 8 | 3.9 | 0.6 | 0.0 | 1–6 |
| 9 | 9, 10 | 3.7 | 0.1 | 0.0 | 1–6 |

Batch 5's test column leaves out card 11's runs on the old tree, made in a checkout outside the hub.

Longest batch chain: 1–7. Longest card chain: 1–8.

Card dependencies: 1: none; 2–6: every earlier card from 1; 7: 1–6; 8: 1–7; 9: 1–6; 10: 1–6, 9; 11: none.

### `keep-landed-run-records`

| Batch | Cards | Time | Tests | Slot wait | After |
|---|---|---|---|---|---|
| 1 | 1 | 6.1 | 2.1 | 1.0 | |
| 2 | 2, 4 | 6.5 | 1.8 | 0.0 | 1 |
| 3 | 3, 6 | 9.6 | 3.3 | 0.1 | 1 |
| 5 | 5, 8, 10 | 3.9 | 1.2 | 0.0 | 2 |
| 7 | 7 | 11.7 | 2.2 | 0.0 | 1, 2, 3, 5 |
| 9 | 9 | 5.2 | 0.4 | 0.0 | 1, 2, 5 |

Longest batch chain: 1, 2, 5, 7. Longest card chain: 1, 2, 4, 5, 7.

Card dependencies: 1, 8, 10: none; 2, 3, 6: 1; 4: 1, 2; 5: 4; 7: 1, 2, 4–6; 9: 1, 2, 8.

### `motif-jacquard-config`

| Batch | Cards | Time | Tests | Slot wait | After |
|---|---|---|---|---|---|
| 1 | 1, 2, 3 | 5.2 | 1.2 | 0.1 | |
| 4 | 4 | 24.0 | 3.9 | 5.2 | 1 |
| 5 | 5 | 2.4 | 0.5 | 0.0 | |
| 6 | 6, 9, 10 | 11.9 | 2.5 | 3.0 | 1, 4 |
| 7 | 7 | 6.3 | 0.8 | 0.1 | 1, 4, 6 |
| 8 | 8 | 4.4 | 0.9 | 0.1 | 1, 4, 6, 7 |

Batch 4 took two attempts.
The first, 21.7 min, failed because its report did not parse; the second took 2.3 min.

Longest batch chain: 1, 4, 6, 7, 8. Longest card chain: 1, 3, 4, 6, 7, 8.

Card dependencies: 1, 2, 5: none; 3: 1, 2; 4: 1–3; 6: 2, 4; 7: 1–4, 6; 8: 1, 2, 4, 6, 7; 9: 2–4, 6; 10: 4, 6.
