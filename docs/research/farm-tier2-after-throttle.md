# Whole-tree tier2 on the farm after the throttle came off

```yaml
date: 2026-12-14
commit: 00a3da6d1
by: farm-tier2-after-throttle, darn writer on claude-opus-5-5
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

From 2026-12-11 21:33 to 2026-12-13 the hub's gate config held Septim's farm at one slot and `-p=2` for `tier1` and `tier2`,
through `farm.slots` and `farm.tier_parallel.septim`, to keep a game on Septim smooth.
The operator then removed both keys and raised Septim's WSL2 to 16 processors in `.wslconfig`.
This study sets whole-tree `tier2` runs on Septim before the throttle, under it, and after it came off.

## Method

Every figure comes from the gate's run records and logs under `_bolt/.lym/gate/runs`.
A run counts when its record names `host: septim`, its scope is the whole tree (`scope_form` `base` or `all`, every package listed),
and its log's first line names the `-p` the farm built with.
From each run: `wall_seconds`, the slot wait (`slots_held` less `wait_start`),
the farm's queue at placement (`placement.choice.farm_queue`, the other runs holding or waiting for Septim's slots),
and the five slowest packages by their `launches` entries' `elapsed_seconds`.
Medians are over passed runs; a failed or cut-off run stops early and would pull its set's wall down.

- **Before, `-p=16`:** every whole-tree Septim run of 2026-12-11 that built with `-p=16`, all before the throttle.
- **Under the throttle, `-p=2`:** every whole-tree Septim run that built with `-p=2`, started from 2026-12-11T21:49Z to 2026-12-13T19:42Z.
- **After:** the first three whole-tree Septim runs that started after 2026-12-13T19:50:02Z, when the throttle came off,
  and built with `-p` above 2, all from other runs' landing checks;
  the set was to be closed six hours after the study started, with as many runs as had arrived.

The plan was three whole-tree `tier2` calls from this study's own worktree.
Such a call from a run agent is refused before it starts, as it names no package and would start every tmux test,
so the after set is read from other runs' records instead.

## Results

Only one run reached the after set: no `tier2` run started from 2026-12-13T20:00Z until 2026-12-14T07:05Z,
past the six-hour limit, and the runs after that named a few packages each.

| Set | Runs (passed) | Median wall | Wall range | Median slot wait | Five slowest packages, median s |
|---|---|---|---|---|---|
| Before, `-p=16`, 2026-12-11 | 122 (63) | 88 s | 60–255 s | 1.2 s | loomcli 46, gatecli 39, battencli 28, fabriccli 25, landingshed 17 |
| Under the throttle, `-p=2` | 43 (32) | 203 s | 148–264 s | 0.8 s | loomcli 24, gatecli 14, fabriccli 11, battencli 9, boardengine/boardtest 9 |
| After, `-p=16`, `20261213T195849Z-tier2-3427830` | 1 (1) | 87 s | — | 0.7 s | gatecli 43, loomcli 41, battencli 27, fabriccli 23, creelcli 21 |

The after run was the landing check of `triage-agent-bundle-title`, at 2026-12-13 19:56:36Z.
It discovered 43754 tests, passed 43685, skipped 69 and failed none, and its queue at placement was empty.

Load from other runs, as the queue at placement shows it:

| Set | Passed runs with an empty queue: median wall | Passed runs with other runs holding or queued: median wall |
|---|---|---|
| Before, `-p=16` | 45 runs: 84 s | 18 runs: 101 s; seven beside a `tier2`, seven beside a `tier1`, four beside both |
| Under the throttle, `-p=2` | 27 runs: 203 s | 5 runs: 179 s; one waited 162 s for a slot |

## Reading

`-p` explains the whole change.
Under `-p=2` an empty-queue run took a median 203 s against 84 s under `-p=16`, so load from other runs plays no part in that gap:
most throttled runs had Septim to themselves, and the five that shared it were no slower.
Under `-p=16` other runs on Septim cost about 17 s of median wall, small beside the 119 s that `-p=2` added.
With fewer packages building and running at once, each slow package ran faster, `internal/loomcli` 24 s against 46 s,
but the tree's 260-odd packages then ran two at a time.

The one after run, 87 s with an empty queue, lies at the `-p=16` median and inside its range:
the farm is back where it was before the throttle.
Raising WSL2 to 16 processors left the farm's `-p` at 16, the value it built with on 2026-12-11, so no gain from the larger VM shows in this run.
One run is no median; a firmer after figure needs two more whole-tree runs on an idle farm.

Every placement record, under the throttle too, names `slots: 3` for the farm's queue,
so the one-slot throttle does not show in the records this study reads.
