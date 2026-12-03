# Which settings the Bolt README should show

```yaml
date: 2026-11-29
commit: 51f7afe85
by: bolt-readme-settings-study, darn writer on claude-sonnet-5-5
status: acted-on
outcome: >-
  the Bolt README got the `## Settings` section,
  and a `lym config` write that may change a shown value re-renders the board
  (`62f846495`, `board-readme-views`).
```

A study of code and config on 2026-11-29.
The values are this hub's, as read on the machine `neve`.
Nothing was run or tried, and no code changed.
The `beam.autonomy` level `unattended` was later renamed to `full`, and this study uses the new name.

## Result

Show a `## Settings` table in the Bolt README's header, one row for the root and one per open beam,
with `beam.autonomy`, `beam.pull_request`, `beam.window_placement` and `beam.max_runs`.
Under it, show `gate.slots`, `board.default_recipe` and the default run profiles once.
Every value is the effective one, with the place that set it.

Rendering them is not enough on its own: no `lym config` write renders the board,
so the README would show an old value until the next board write.

## What is shown today

`internal/boardengine` renders, from the modes `hubgeom.BeamModes` reads:

- a header line with the hub-wide default of `beam.autonomy` and `beam.pull_request`;
- a mode line under the root and each open beam, in the README and in its project file,
  with both values, bold when set there and italic with the source when inherited;
- on a beam's line, its parent branch and pull request.

Each task row shows its recipe, the profile when the task names one, and its `run_settings`.
`board.html` and `board-data.js` carry no modes.
No other setting is rendered.

## How a value is resolved

Three chains matter here.

- **Per-task beam keys** (`autonomy`, `pull_request`, `land_notice`, `run_watch`, `window_placement`):
  the files of the task's own worktree (`_lym/config/beam.yaml`, then `.lym/config/beam.local.yaml` over it),
  else the nearest worktree above it that sets the key, up to the prime,
  else the hub default `_bolt/_lym/config/beam.yaml`, else the template.
  A task's `run_settings` reach its worktree's local file.
- **Other `beam.*` keys** (`max_runs`): template, hub default, the worktree's own file, its local file.
  The parent worktree is not consulted.
- **Hub-wide modules** (`gate`, `desktop`, `board`, `profiles`): template, then the hub file,
  then, for a machine key, `_bolt/.lym/config/<module>.machine.yaml`.

A worktree's tracked `beam.yaml` starts as a copy of its parent's.
On this hub the task worktrees forked after `window_placement: next` was set on the prime carry their own copy of the line,
and the older ones inherit it through the chain.
A later change on the prime reaches only the second group.
A beam forked the same way would keep its copy, which is why these keys need a row per beam.

## Candidates

A setting belongs when it changes what the operator sees happen, or what the operator has to do,
and its value cannot be read from the board already.

| Setting | Show | Why | Read from | Per beam or once |
| --- | --- | --- | --- | --- |
| `beam.autonomy` | yes (shown) | decides whether a halt reaches the operator; the level (`off`, `on`, `full`) is what matters | per-task chain | per beam |
| `beam.pull_request` | yes (shown) | `review` leaves a landing waiting for the operator; GitHub's branch rules can require a pull request under `off` | per-task chain | per beam |
| `beam.window_placement` | yes | a value of `off` everywhere left the KWin placement doing nothing with no sign of it | per-task chain; `""` hands over to `desktop.window_placement` | per beam |
| `desktop.window_placement` | inside the window column | it decides only where the beam key is `""`, so the effective value is what to show | template, hub `desktop.yaml`, machine file | per machine, folded into each row |
| `beam.max_runs` | yes | caps how many ready tasks start; `0` starts none, and the board shows no reason for a task it holds back | that worktree's own stack | per beam |
| `gate.slots` | yes | runs wait on it across all beams, and the machine may override the hub's count | template, hub `gate.yaml`, machine file | once |
| `board.default_recipe` | yes | what a new task runs when it names none | template, hub `board.yaml` | once |
| default run profiles (`profiles.defaults`) | yes | decide the review rounds of a task naming no profile, and the Recipe cell leaves them out | hub `profiles.yaml` | once |
| `beam.run_watch` | no | changes only which run lines the orch is mailed | per-task chain | per beam |
| `beam.land_notice` | no | one line to the orch per landing | per-task chain | per beam |
| `beam.task_headroom`, `board_tidy_*`, `gate_hold_*`, `adopt_fix_tries` | no | safety bounds and housekeeping, seldom changed | that worktree's own stack | per beam |
| `loom.*` review budgets and models, `shed.*`, `shuttle.engine`, `orch.model` | no | tuning; the profile name and a task's `run_settings` cover what differs per task | their own modules | per worktree |
| `landing.deploy`, `landing.deploy_branches`, `landing.batch_max`, `hibernate.resume_on_wake`, `slack.remind_after_min` | no | set once for the hub, or asked for per request | hub files | once |
| `desktop.window_command`, `creel.trusted_hubs` | no | a local path and a trust list do not belong in a pushed page | hub and machine files | per machine, once |

Pause, hibernate, adopt holds and the Slack switch also change what happens,
but they are run state rather than settings, and this study leaves them out.

## Proposed section

**Place:** in `README.md`, after the `Prime owner` line and before the intro,
replacing the `Hub-wide default` line.

**Layout:**

- A table with a row for the root and each open beam, in section order.
  Cells follow the mode line's convention: bold when that worktree sets the value,
  italic with the source when inherited.
  A window cell holds the mode in force, with `(machine)` as its source when the beam key is `""`.
- One line below it for the values the hub holds once.
- A beam whose worktree is on another machine reads `not read on this machine` in its cells.
- The section names the machine it was read on.
  The machine layer and the local files are untracked, and the rendered README is committed and pushed,
  so it states the values of whichever machine rendered it last.

The mode lines under the README's sections then keep only the parent branch and beam pull request.
A project file keeps its mode line and adds the window mode and `max_runs`.

**Sample** from the current values. No beam is open, so the table has the root's row alone.

> ## Settings
>
> As read on `neve`.
>
> | Beam | Autonomy | PR setting | Window | Max runs |
> | --- | --- | --- | --- | --- |
> | P0 | _on_ (hub-wide) | _off_ (hub-wide) | **next** | **6** |
>
> Gate slots `3` · Default recipe `darn` · Default profiles: darn `light`, jacquard `solid`, motif `solid`, pawl `light`, raddle `light`, tapestry `solid`

Where the sample's values come from:

| Value | Set in |
| --- | --- |
| autonomy `on` | hub default `beam.yaml` (`autonomy: true`) |
| PR setting `off` | hub default `beam.yaml` |
| window `next` | the prime's `beam.yaml`; `desktop.window_placement` on `neve` is the template's `off` |
| max runs `6` | the prime's `beam.yaml`; the template holds 3 |
| gate slots `3` | hub `gate.yaml`; the template holds 2, and `neve` has no machine override of it |
| default recipe `darn` | template |
| default profiles | hub `profiles.yaml` |

## Cost

### What the renderer reads

`boardengine` reads no config; the reader the `lym` root installs does, in `internal/hubgeom`.
The build extends that reader and the type it returns.

| Added read | How | Per render |
| --- | --- | --- |
| `beam.window_placement` | `dobbyengine.LookupWithSource`, over the chain already built | one more walk of the chain's `beam.yaml` files, per row |
| `beam.max_runs` | the beam config loader, plus a source lookup for the bold or italic form | one stack load per row |
| `desktop.window_placement` | `desktophook.LoadConfig` at the prime | one stack load |
| `gate.slots` | `gateslot.LoadConfig` at the prime | one stack load |
| default profiles | `runprofile.Load` | one file read |
| default recipe | already in the board's own config | none |
| machine name | `internal/machinename` | one file read |

All are file reads, and none needs a new process.
They run inside the board lock, on every board write, including each run-status change.
No timing was measured.

A failed read should cost its own cell, not the section.
Today a failed read of the root's settings drops every mode line, and more keys mean more ways to fail.

### When the README is rendered again

A render happens on a board write: an entry change, a run-status or owner write, a replay, or `lym board rerender`.
A run-status write that would change nothing renders nothing.

A config change renders nothing by itself.
`internal/configcli` never calls the board, so:

- while runs move, the next status change picks the new value up;
- on an idle hub the README stays wrong until someone writes the board;
- a hand edit of a config file, or one pulled from another machine, waits the same way.

The build should re-render the board after a `lym config` write that touches a shown key, in any layer.
A failed render should warn and leave the config write standing.
The cost is one board commit and push per such write.
Hand edits and pulled files stay covered only by the next board write.

## Build

Filed as the board note `bolt-readme-settings-section`.
