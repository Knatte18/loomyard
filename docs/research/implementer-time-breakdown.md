# Where a run's implementer phase goes, 2026-12-03

```yaml
date: 2026-12-03
commit: f13f83fdd
by: implementer-time-breakdown, darn writer on claude-sonnet-5-5
status: acted-on
outcome: >-
  `lym report timing` counts code review and the description apart from the implementer row,
  and a batch recorded `waiting` as a wait (`9eb2daaea`).
  An entry can wait on an operator step before its run starts (`029e760bb`),
  and a run agent's question that needs one files a note for the operator (`020debf4a`).
  Webster, whose batch gates also ran tier1, is removed, and Weaver builds every plan (`317a2bdcd`).
  `farm-first` sends tier0 to the farm too, where slots are free (`2ac5ac4ff`).
  The implementer phase was not measured again as here.
```

Why does a Weaver or Webster phase take over two hours,
and what stalled `kde-window-placement-build` for 14h47m awake over three batches?
The figures record the landed runs below and are not claiming to stay true.
No model was run and no code was changed.

All times are minutes with machine sleep left out, and clock times are UTC.
The **row** is the implementer row itself, Webster or Weave.
The **review part** is everything else `lym report timing` counts in the same phase.

## Findings

- **The phase `lym report timing` reports as `webster` is not the implementer alone.**
  It also counts code review, the Drift rows after it and the change description
  (`jacquardPhaseTable` and `loomPhases` in `internal/reportengine/timingspans.go`).
  Over the seven jacquard runs below the reported median is 150.7 min.
  The median row is 82.9 min, and the median of each row's time per batch is 11.6 min.
- **Outside the stalled run, the row is mostly agent turns and gate runs.**
  Over nine rows (851.8 min): agent 42.1%, gate runs 39.5%, gate-slot waits 11.8%, gate fixers 5.5%, other 1.1%.
  Agent turns are the largest single part; gate runs and slot waits together are 51.3%.
- **`kde-window-placement-build` waited on the operator.**
  506.2 of its 698.7 row minutes passed in its first batch, waiting for desktop probes only the operator could run.
  `lym report timing` shows none of it as a wait.
- **The review part is 41% of the reported phase** in the other nine runs, 594.2 of 1446.0 min.
- **No usage-limit block and no lock wait fell in any of the ten phases.**

## Runs

The cap is the ten latest landed runs that ran Weaver or Webster, `kde-window-placement-build` among them.
It is the twelfth latest by its last stamp, so it takes the tenth place.
Every run used had all the records read here.

| Run | Implementer | Recipe | Used | Reason |
|---|---|---|---|---|
| `motif-jacquard-config` | Weaver | jacquard | yes | |
| `keep-landed-run-records` | Weaver | jacquard | yes | |
| `fabric-core-records-guards` | Weaver | jacquard | yes | |
| `farm-tier-run` | Weaver | jacquard | yes | |
| `fabric-core-add-clone` | Webster | jacquard | yes | |
| `fabric-core-pull-replay` | Webster | jacquard | yes | |
| `farm-core-connect` | Webster | jacquard | yes | |
| `fabric-core-merge-landing` | Webster | tapestry | yes | |
| `fabric-core-teardown` | Webster | tapestry | yes | |
| `landing-queue-batch` | Webster | tapestry | no | over the cap |
| `fabric-core-push-origin` | Webster | tapestry | no | over the cap |
| `kde-window-placement-build` | Webster | tapestry | yes | named for the cap |
| the Weaver bench runs | Weaver | | no | never landed |

## Method

- **Row and review part.** The row runs from its first start to its last end in the run's loom history.
  The review part is the intervals of the code review, Drift-Verify, Drift-Recheck and Describe rows,
  cut as `lym report timing` cuts them.
  Row and review part add up to the reported phase.
- **Batches.** A Webster batch runs from its `webster: begin-batch` records commit to its `record-batch` commit;
  an attempt recorded `waiting` runs on to the next commit.
  A Weaver batch runs from the previous batch's last `weaver: batch` commit, or the row's start, to its own last one.
- **Gate runs and slot waits** come from the hub's tier run records, which are deleted after 14 days.
- **Sessions** come from the Claude transcripts of each run's worktree, told apart by their prompt's heading.
- **Sleep** comes from the systemd journal.
- **Each instant counts once**, as the first of these that holds:

| Part | What it is |
|---|---|
| Waits | the run stopped between two row entries, a hub pause, or a Webster batch recorded `waiting` |
| Fixers | a cold gate fixer's session, its own gate runs and slot waits included |
| Gates | a tier run: card gate, batch gate, plan-level verify or another test call |
| Slot wait | a tier run waiting for its gate slot |
| Gates | gate call time that none of the above covers |
| Agent | an implementer session or its subagent with no silence over five minutes |
| Other | the rest: other sessions, spawns, steps between sessions |

`lym report fixers --since 2026-11-27` lists only runs that keep gate fixer records,
and no implementer row of this sample.
The fixers here are counted from the transcripts.

## Per run

| Run | Implementer | Batches | Row | Agent | Gates | Slot wait | Fixers | Waits | Other | Review part | Phase |
|---|---|---|---|---|---|---|---|---|---|---|---|
| `motif-jacquard-config` | Weaver | 6 | 73.3 | 27.4 | 29.9 | 5.9 | 8.4 | 0.0 | 1.7 | 17.3 | 90.6 |
| `keep-landed-run-records` | Weaver | 6 | 49.5 | 24.0 | 18.8 | 1.1 | 3.9 | 0.0 | 1.7 | 8.7 | 58.2 |
| `fabric-core-records-guards` | Weaver | 8 | 92.5 | 37.6 | 42.0 | 7.6 | 3.3 | 0.0 | 2.0 | 100.7 | 193.2 |
| `farm-tier-run` | Weaver | 9 | 80.1 | 48.6 | 19.3 | 6.4 | 4.5 | 0.0 | 1.2 | 120.5 | 200.6 |
| `fabric-core-add-clone` | Webster | 9 | 99.4 | 53.9 | 35.8 | 3.6 | 5.9 | 0.0 | 0.2 | 51.3 | 150.7 |
| `fabric-core-pull-replay` | Webster | 8 | 150.9 | 47.8 | 76.2 | 22.7 | 3.7 | 0.0 | 0.4 | 112.4 | 263.2 |
| `farm-core-connect` | Webster | 5 | 82.9 | 28.5 | 26.7 | 18.9 | 8.5 | 0.0 | 0.3 | 50.0 | 132.8 |
| `fabric-core-merge-landing` | Webster | 7 | 106.9 | 48.7 | 45.0 | 7.4 | 5.4 | 0.0 | 0.4 | 72.4 | 179.2 |
| `fabric-core-teardown` | Webster | 6 | 116.3 | 41.8 | 42.7 | 27.0 | 3.0 | 0.0 | 1.8 | 60.9 | 177.2 |
| `kde-window-placement-build` | Webster | 3 | 698.7 | 31.0 | 64.0 | 43.3 | 50.3 | 509.3 | 0.8 | 188.1 | 886.8 |

### Inside the gates and fixers of the row

"Own calls" are test calls outside the three gates.
"Outside runs" is gate call time that no tier run covers.

| Run | Card gates | Batch gates | Plan verify | Own calls | Outside runs | Tier run records | Not passed | Fixer sessions |
|---|---|---|---|---|---|---|---|---|
| `motif-jacquard-config` | 6.7 | 0.0 | 17.2 | 3.0 | 3.0 | 81 | 14 | 8 |
| `keep-landed-run-records` | 7.7 | 0.0 | 6.1 | 3.0 | 2.0 | 63 | 7 | 8 |
| `fabric-core-records-guards` | 1.2 | 0.0 | 5.0 | 17.2 | 18.7 | 41 | 5 | 7 |
| `farm-tier-run` | 1.9 | 0.0 | 3.6 | 11.1 | 2.8 | 75 | 9 | 11 |
| `fabric-core-add-clone` | 2.5 | 25.4 | 2.6 | 1.9 | 3.5 | 82 | 12 | 12 |
| `fabric-core-pull-replay` | 4.0 | 56.1 | 5.5 | 4.3 | 6.3 | 75 | 12 | 9 |
| `farm-core-connect` | 2.4 | 13.1 | 6.1 | 0.6 | 4.6 | 56 | 2 | 13 |
| `fabric-core-merge-landing` | 4.0 | 27.6 | 4.9 | 4.3 | 4.2 | 56 | 3 | 9 |
| `fabric-core-teardown` | 2.9 | 25.9 | 7.4 | 2.7 | 3.8 | 52 | 5 | 7 |
| `kde-window-placement-build` | 22.4 | 20.4 | 13.3 | 0.9 | 7.1 | 102 | 1 | 12 |

`fabric-core-records-guards` held a card that measured test times, partly in a checkout outside the hub.
That explains much of its own calls and its gate call time outside runs.

### Shares of the row

| Rows | Minutes | Agent | Gates | Slot wait | Fixers | Waits | Other |
|---|---|---|---|---|---|---|---|
| Weaver, 4 | 295.5 | 46.6% | 37.3% | 7.1% | 6.8% | 0.0% | 2.3% |
| Webster without the stalled run, 5 | 556.3 | 39.7% | 40.7% | 14.3% | 4.8% | 0.0% | 0.6% |
| All but the stalled run, 9 | 851.8 | 42.1% | 39.5% | 11.8% | 5.5% | 0.0% | 1.1% |
| All, 10 | 1550.5 | 25.1% | 25.8% | 9.3% | 6.2% | 32.8% | 0.7% |

## Medians per implementer

Medians of the parts do not add up to the median of the whole.

Per run:

| Implementer | Runs | Batches | Row | Agent | Gates | Slot wait | Fixers | Waits | Other | Review part | Phase |
|---|---|---|---|---|---|---|---|---|---|---|---|
| Weaver | 4 | 7 | 76.7 | 32.5 | 24.6 | 6.2 | 4.2 | 0.0 | 1.7 | 59.0 | 141.9 |
| Webster | 6 | 6.5 | 111.6 | 44.8 | 43.9 | 20.8 | 5.7 | 0.0 | 0.4 | 66.6 | 178.2 |
| Both | 10 | 6.5 | 96.0 | 39.7 | 38.9 | 7.5 | 5.0 | 0.0 | 1.0 | 66.6 | 178.2 |

Per batch, the plan-level verify and the time between batches left out:

| Implementer | Batches | Wall | Agent | Gates | Slot wait | Fixers | Waits | Other |
|---|---|---|---|---|---|---|---|---|
| Weaver | 29 | 6.4 | 4.0 | 1.5 | 0.0 | 0.5 | 0.0 | 0.2 |
| Webster | 38 | 14.4 | 6.4 | 5.3 | 1.3 | 0.6 | 0.0 | 0.0 |
| Both | 67 | 11.2 | 5.2 | 3.6 | 0.1 | 0.5 | 0.0 | 0.0 |

The two implementers ran different plans on different days, so the columns are not a controlled comparison.
One difference is structural:
a Weaver batch gate is one `card` call over the batch's cards, which ran tier0 only,
while the Webster `batch` gate also ran tier1.
The Weaver batches' wall times agree to within 0.2 min with those of
[the parallel-batch study](weaver-parallel-study.md), which also lists each batch's test time.

## The review part

| Run | Review part | Review sessions | Gates | Slot wait | Hub pause | No session active |
|---|---|---|---|---|---|---|
| `motif-jacquard-config` | 17.3 | 11.0 | 4.1 | 0.8 | 0.0 | 1.3 |
| `keep-landed-run-records` | 8.7 | 7.0 | 1.3 | 0.0 | 0.0 | 0.4 |
| `fabric-core-records-guards` | 100.7 | 32.5 | 36.4 | 27.2 | 0.0 | 4.5 |
| `farm-tier-run` | 120.5 | 55.9 | 57.0 | 2.2 | 0.0 | 5.4 |
| `fabric-core-add-clone` | 51.3 | 37.4 | 10.3 | 3.0 | 0.0 | 0.6 |
| `fabric-core-pull-replay` | 112.4 | 32.9 | 27.2 | 2.8 | 0.0 | 49.4 |
| `farm-core-connect` | 50.0 | 25.0 | 12.3 | 11.9 | 0.0 | 0.8 |
| `fabric-core-merge-landing` | 72.4 | 37.8 | 32.6 | 0.0 | 0.0 | 1.9 |
| `fabric-core-teardown` | 60.9 | 28.7 | 11.9 | 19.6 | 0.0 | 0.7 |
| `kde-window-placement-build` | 188.1 | 37.0 | 31.5 | 83.6 | 33.7 | 2.3 |

- A review session's time includes its own tool calls other than gate runs.
- Most of the 49.4 min with no session in `fabric-core-pull-replay` is a Code-Bouncer escalation awaiting an answer,
  from 12:11 until the machine slept at 12:58.

Over the nine runs without the stalled one, the whole reported phase (1446.0 min) splits so:
implementer and review sessions 43.3%, gates 36.6%, slot waits 11.6%, fixers 3.2%, the rest 5.2%.

## What stalled `kde-window-placement-build`

Its first card ran read-only and window-moving KWin probes.
A decision added to the run's record on 2026-11-27 put every probe in that card,
ahead of any card resting on its results,
and said the probes were not run before the plan was approved.
Sessions may not use the session bus, so the operator had to run the probe script by hand,
and the parent relayed the output.
The first batch also held cards 2 to 4, and the later batches waited for it.

The batch took nine attempts.
Eight ended `status: NEEDS_PARENT` (the reports under `_lym/webster/reports/` in the run's archive tag):

| Waiting from | to | Min awake | What it waited for |
|---|---|---|---|
| 11-27 15:56 | 20:55 | 298.3 | the first probe run; at 20:47 the parent reported no second screen, and a one-screen decision followed |
| 11-27 20:56 | 20:56 | 0.4 | a fork to delete recordings that held a personal address |
| 11-27 20:57 | 11-28 07:56 | 55.0 | the one-screen run; the operator could not test, and the machine hibernated 21:47 to 07:52 |
| 11-28 07:58 | 08:06 | 7.7 | the probes on two screens, under a new decision |
| 11-28 08:07 | 08:24 | 17.1 | a rerun without captions that held a mail address |
| 11-28 08:26 | 08:26 | 0.6 | the decision on a probe result that contradicted a design decision |
| 11-28 08:27 | 08:38 | 10.5 | a further probe for that decision |
| 11-28 08:40 | 10:36 | 116.6 | a rerun of the two moving probes after the script changed |
| **Total** | | **506.2** | |

The ninth attempt started at 10:36 and finished the batch at 11:18.

The rest of the 886.8 min:

- **Row, outside the operator waits (192.5 min).**
  Gates 64.0, fixers 50.3, slot waits 43.3, agent 31.0, a halt 3.2, other 0.8.
  30.4 of the fixer minutes were a fixer waiting for a gate slot.
  The halt was the row's exit audit refusing a friction note the Webster Master had written.
- **Review part (188.1 min).**
  Most of it is one review fix, 15:08 to 17:37,
  which repeated its `code-burler-fix` gate call while other runs held the slots.
  The review part holds 83.6 min of slot wait.
  The kernel's OOM killer acted at 16:46:25, and a hub pause stopped the session from 16:47 to 17:20.
  The records read here do not say who paused the hub.

The row ran before the card and batch gates were narrowed on the evening of 2026-11-28
(`af3813927`, `4e1ec297b`; see [the gate-time study](webster/gate-time-2026-11-28.md)),
so its gate minutes are higher than a run of the same plan would pay after that change.

## Where the time can be cut

Each figure is what these runs spent, so it bounds a saving; none of the changes was tried.

1. **Operator steps inside the implementer row: 506.2 min, one run of ten.**
   Run an operator-only probe before the row starts, as a step the plan's approval waits on,
   or keep it out of the run and give the run its recordings.
2. **Gate runs and slot waits: 51.3% of a row outside the stall, and 48.2% of the whole phase.**
   - **Slot waits** were 100.6 min in nine rows and 67.5 min in their review parts, about 19 min a run.
     More slots, the farm's among them, can take at most that.
     This sample barely used the farm: five tier runs, all in `motif-jacquard-config`.
   - **Batch gates** were 148.1 of the 556.3 Webster row minutes outside the stall.
     The Weaver rows have no tier1 batch gate, so there is nothing further to take there.
   - **Review gates** were 193.1 min in the nine review parts.
     The gate scope `own`, which the `code-burler-fix` key takes by default, landed on 2026-12-01 (`d18cbab21`).
     The two runs after it spent 4.1 and 1.3 min in review gates, the seven others 10.3 to 57.0.
     Two small runs do not show how much of that is the scope.
   - **Plan-level verify** was 58.4 min in nine rows; the longest, 17.2 min, ran again after fixes.
   - **Own test calls** were 48.1 min, of which 17.2 in the run with the measurement card.
3. **Gate fixers are a small part** outside the stall: 46.6 min in nine rows.
4. **Agent turns, 42.1% of a row outside the stall,** are not split further here.

Two changes to `lym report timing` would make the next reading right without saving any time:

- report code review and the description apart from the implementer row;
- count a batch recorded `waiting` as a wait, which today counts as active implementer time.

## Limits

- Ten runs with different plans, with gate settings that changed during the window.
- "Agent" is inferred from transcript silence:
  a silent stretch of five minutes or less inside a session counts as work.
- A fixer's session counts whole, so the implementer's own waiting beside it counts as fixer time.
- Slot wait is measured from a run record's wait start to its held slots, across repeated calls of one gate.
- The tier run records behind these figures are deleted after 14 days, so the split cannot be recomputed later.

## Per batch

A batch is named by its first card.
"Verify" is the plan-level verify with its fixers; "between" is row time in no batch.

| Run | Batch | Wall | Agent | Gates | Slot wait | Fixers | Waits | Other |
|---|---|---|---|---|---|---|---|---|
| `motif-jacquard-config` | 1 | 5.3 | 2.8 | 1.6 | 0.1 | 0.5 | 0.0 | 0.3 |
| | 4 | 24.1 | 11.6 | 5.2 | 5.2 | 1.4 | 0.0 | 0.6 |
| | 5 | 2.4 | 1.6 | 0.5 | 0.0 | 0.0 | 0.0 | 0.2 |
| | 6 | 12.0 | 4.2 | 3.1 | 0.2 | 4.2 | 0.0 | 0.1 |
| | 7 | 6.4 | 4.7 | 1.1 | 0.1 | 0.4 | 0.0 | 0.1 |
| | 8 | 4.4 | 2.5 | 1.1 | 0.1 | 0.5 | 0.0 | 0.1 |
| | between | 0.2 | 0.0 | 0.0 | 0.0 | 0.1 | 0.0 | 0.1 |
| | verify | 18.6 | 0.0 | 17.2 | 0.1 | 1.2 | 0.0 | 0.2 |
| `keep-landed-run-records` | 1 | 6.1 | 1.7 | 2.2 | 1.0 | 0.9 | 0.0 | 0.4 |
| | 2 | 6.6 | 3.2 | 2.0 | 0.0 | 1.2 | 0.0 | 0.3 |
| | 3 | 9.7 | 5.1 | 3.8 | 0.1 | 0.4 | 0.0 | 0.2 |
| | 5 | 3.9 | 1.9 | 1.5 | 0.0 | 0.2 | 0.0 | 0.2 |
| | 7 | 11.8 | 8.3 | 2.6 | 0.0 | 0.6 | 0.0 | 0.3 |
| | 9 | 5.2 | 4.0 | 0.6 | 0.0 | 0.5 | 0.0 | 0.1 |
| | verify | 6.2 | 0.0 | 6.1 | 0.0 | 0.0 | 0.0 | 0.1 |
| `fabric-core-records-guards` | 1 | 5.6 | 4.0 | 0.8 | 0.0 | 0.5 | 0.0 | 0.3 |
| | 2 | 6.7 | 5.6 | 0.7 | 0.0 | 0.3 | 0.0 | 0.2 |
| | 3 | 5.9 | 2.8 | 1.0 | 1.5 | 0.4 | 0.0 | 0.3 |
| | 4 | 8.1 | 5.7 | 0.7 | 1.1 | 0.5 | 0.0 | 0.3 |
| | 5 | 49.4 | 11.1 | 32.0 | 5.1 | 1.0 | 0.0 | 0.2 |
| | 6 | 4.0 | 2.7 | 0.6 | 0.0 | 0.4 | 0.0 | 0.2 |
| | 7 | 4.0 | 2.9 | 0.7 | 0.0 | 0.0 | 0.0 | 0.3 |
| | 9 | 3.7 | 2.8 | 0.4 | 0.0 | 0.3 | 0.0 | 0.2 |
| | verify | 5.1 | 0.0 | 5.0 | 0.0 | 0.0 | 0.0 | 0.1 |
| `farm-tier-run` | 1 | 3.2 | 1.9 | 0.3 | 0.6 | 0.3 | 0.0 | 0.1 |
| | 2 | 7.0 | 4.1 | 1.6 | 0.3 | 0.9 | 0.0 | 0.1 |
| | 5 | 3.8 | 2.6 | 0.6 | 0.0 | 0.4 | 0.0 | 0.1 |
| | 6 | 8.1 | 6.9 | 0.7 | 0.0 | 0.4 | 0.0 | 0.1 |
| | 7 | 20.6 | 8.9 | 5.5 | 5.5 | 0.5 | 0.0 | 0.2 |
| | 9 | 9.8 | 7.5 | 1.6 | 0.0 | 0.5 | 0.0 | 0.2 |
| | 10 | 7.3 | 5.2 | 1.6 | 0.0 | 0.3 | 0.0 | 0.2 |
| | 12 | 11.2 | 8.7 | 1.7 | 0.0 | 0.8 | 0.0 | 0.1 |
| | 13 | 5.5 | 2.9 | 2.1 | 0.0 | 0.3 | 0.0 | 0.1 |
| | verify | 3.6 | 0.0 | 3.6 | 0.0 | 0.0 | 0.0 | 0.1 |
| `fabric-core-add-clone` | 1 | 8.3 | 2.2 | 4.0 | 1.7 | 0.3 | 0.0 | 0.0 |
| | 2 | 13.5 | 8.4 | 4.6 | 0.0 | 0.5 | 0.0 | 0.0 |
| | 3 | 10.1 | 5.1 | 4.7 | 0.0 | 0.3 | 0.0 | 0.0 |
| | 4 | 6.6 | 2.9 | 3.3 | 0.0 | 0.4 | 0.0 | 0.0 |
| | 5 | 9.2 | 4.1 | 3.0 | 1.8 | 0.4 | 0.0 | 0.0 |
| | 6 | 7.7 | 4.4 | 2.2 | 0.0 | 1.1 | 0.0 | 0.0 |
| | 8 | 14.4 | 9.4 | 4.3 | 0.0 | 0.7 | 0.0 | 0.0 |
| | 9 | 11.4 | 6.8 | 3.9 | 0.0 | 0.7 | 0.0 | 0.0 |
| | 11 | 14.0 | 9.3 | 3.1 | 0.0 | 1.6 | 0.0 | 0.0 |
| | between | 1.5 | 1.2 | 0.1 | 0.0 | 0.0 | 0.0 | 0.2 |
| | verify | 2.6 | 0.0 | 2.6 | 0.0 | 0.0 | 0.0 | 0.1 |
| `fabric-core-pull-replay` | 1 | 17.9 | 4.4 | 10.4 | 2.3 | 0.7 | 0.0 | 0.0 |
| | 3 | 14.3 | 3.9 | 7.6 | 2.4 | 0.3 | 0.0 | 0.0 |
| | 5 | 14.9 | 5.5 | 8.8 | 0.0 | 0.6 | 0.0 | 0.0 |
| | 6 | 20.2 | 10.4 | 9.2 | 0.0 | 0.6 | 0.0 | 0.0 |
| | 7 | 19.8 | 6.4 | 8.5 | 4.8 | 0.0 | 0.0 | 0.0 |
| | 8 | 21.6 | 7.0 | 13.6 | 0.6 | 0.4 | 0.0 | 0.0 |
| | 9 | 11.0 | 2.8 | 5.8 | 1.7 | 0.7 | 0.0 | 0.0 |
| | 11 | 18.7 | 6.0 | 6.7 | 5.6 | 0.5 | 0.0 | 0.0 |
| | between | 1.7 | 1.4 | 0.1 | 0.0 | 0.0 | 0.0 | 0.2 |
| | verify | 10.8 | 0.0 | 5.5 | 5.2 | 0.0 | 0.0 | 0.1 |
| `farm-core-connect` | 1 | 10.5 | 3.7 | 5.3 | 0.1 | 1.4 | 0.0 | 0.0 |
| | 5 | 9.7 | 4.8 | 3.6 | 0.8 | 0.4 | 0.0 | 0.0 |
| | 6 | 16.5 | 5.7 | 3.0 | 6.3 | 1.5 | 0.0 | 0.0 |
| | 10 | 16.3 | 6.7 | 5.9 | 2.6 | 1.1 | 0.0 | 0.0 |
| | 15 | 17.7 | 6.9 | 2.7 | 4.1 | 4.1 | 0.0 | 0.0 |
| | between | 1.0 | 0.8 | 0.1 | 0.0 | 0.0 | 0.0 | 0.2 |
| | verify | 11.1 | 0.0 | 6.1 | 4.9 | 0.0 | 0.0 | 0.1 |
| `fabric-core-merge-landing` | 1 | 10.4 | 3.7 | 3.6 | 2.7 | 0.3 | 0.0 | 0.0 |
| | 4 | 13.2 | 6.3 | 5.0 | 1.5 | 0.4 | 0.0 | 0.0 |
| | 5 | 16.9 | 9.9 | 5.3 | 0.0 | 1.7 | 0.0 | 0.0 |
| | 7 | 12.8 | 5.2 | 7.0 | 0.0 | 0.6 | 0.0 | 0.0 |
| | 9 | 15.2 | 7.0 | 5.2 | 2.0 | 1.0 | 0.0 | 0.0 |
| | 10 | 18.7 | 7.8 | 9.2 | 0.8 | 0.8 | 0.0 | 0.0 |
| | 11 | 13.0 | 7.6 | 4.6 | 0.1 | 0.7 | 0.0 | 0.0 |
| | between | 1.5 | 1.2 | 0.1 | 0.0 | 0.0 | 0.0 | 0.2 |
| | verify | 5.3 | 0.0 | 4.9 | 0.2 | 0.0 | 0.0 | 0.2 |
| `fabric-core-teardown` | 1 | 8.4 | 4.1 | 3.9 | 0.1 | 0.4 | 0.0 | 0.0 |
| | 2 | 14.4 | 9.6 | 3.2 | 1.0 | 0.5 | 0.0 | 0.0 |
| | 3 | 22.6 | 9.5 | 7.5 | 3.9 | 0.4 | 0.0 | 1.2 |
| | 4 | 25.9 | 9.9 | 9.5 | 6.0 | 0.5 | 0.0 | 0.0 |
| | 6 | 14.2 | 5.1 | 6.1 | 2.5 | 0.4 | 0.0 | 0.0 |
| | 8 | 13.9 | 2.6 | 5.1 | 5.6 | 0.7 | 0.0 | 0.0 |
| | between | 1.3 | 1.0 | 0.1 | 0.0 | 0.0 | 0.0 | 0.2 |
| | verify | 15.7 | 0.0 | 7.4 | 7.9 | 0.0 | 0.0 | 0.4 |
| `kde-window-placement-build` | 1 | 561.2 | 13.9 | 16.5 | 19.5 | 5.2 | 506.2 | 0.0 |
| | 5 | 70.3 | 7.8 | 18.2 | 23.4 | 21.0 | 0.0 | 0.0 |
| | 11 | 48.7 | 8.0 | 16.0 | 0.5 | 24.2 | 0.0 | 0.0 |
| | between | 5.1 | 1.4 | 0.0 | 0.0 | 0.0 | 3.2 | 0.6 |
| | verify | 13.5 | 0.0 | 13.3 | 0.0 | 0.0 | 0.0 | 0.2 |
