# Hub view: sketches and spec

Static SVG sketches of lym's interactive hub view, one file per page, with dummy data.
They fix layout, hierarchy and where each figure sits;
this spec holds what a drawing cannot show:
the frame around the panels, interaction, and each panel's smallest size.
Item ids such as H1 or A3 are those of [What an interactive hub view should hold](../../research/gui-contents-research.md),
and each sketch marks them in small grey type.

| Sketch | Page | Items |
|---|---|---|
| [01-header-inbox.svg](01-header-inbox.svg) | Now: header, attention inbox and farm | H1–H5, A1–A6, farm |
| [02-runs.svg](02-runs.svg) | Runs: run list and the selected run's rows, halts and records | R1–R5, R8, part of T1 |
| [03-board.svg](03-board.svg) | Board: every project, laid out as the board README | B1–B5 |
| [04-cost.svg](04-cost.svg) | Cost: by day and model, runs in flight, landed runs, one run's breakdown | C1, C2, C3, C5, C6 |
| [05-small-tiles.svg](05-small-tiles.svg) | Every panel but the inbox and farm at its smallest tile | as their pages |

## Stack

The view is part of lym, served by lym's Go server, with Go templates, htmx, and SVG charts drawn in Go.
A small amount of JavaScript or TypeScript is allowed where htmx falls short, such as dragging or resizing tiles,
served as plain files with no Node build step.

## Frame: tiles of panels

- **Header.**
  A fixed strip on every page, outside the tile grid.
  It holds the layout tabs and the hub-wide figures H1–H5.
- **Layouts.**
  A page is a named layout with its own URL, `/h/<shortname>/l/<layout>`;
  [the hub view](../../hub-view.md#urls) holds the URL scheme.
  The header shows one tab per layout, a plain link to that URL.
  So two browser windows on one server can each show their own layout,
  and nothing in one window's state follows the other.
  A layout is a grid of 12 columns and rows of fixed height, 100 px in the sketches.
  A tile names a panel, its column and row, and its width and height in grid cells.
  The sketches give a tile's size as columns × rows, such as `8×7`.
  A cell no tile covers stays empty.
- **Layout file.**
  The layouts live in a config file, such as a `lym config` module, never in code.
  A sketch of its shape:

  ```yaml
  layouts:
    - name: Now
      tiles:
        - {panel: inbox, col: 0, row: 0, width: 8, height: 4}
        - {panel: inbox, col: 8, row: 0, width: 4, height: 2}
  ```

- **Panels.**
  A panel is one Go template and one data handler, and knows nothing of the others.
  The server passes each panel its tile's size, and the panel picks its rendering from it;
  the same panel may sit in two tiles of one layout.
  A new panel is one template and one handler.
  A panel refreshes itself with `hx-get` on its own route, so one slow reader holds up no other tile.
- **Dark theme.**
  The view has no light theme: a near-black page, slightly lighter panels, and light text.
  The sketches name the palette in their style blocks:
  page `#0d1117`, panels `#161b22`, borders `#30363d`, text `#e6edf3` and `#c9d1d9`, muted text `#8b949e`,
  links `#58a6ff`.
  State colours keep their hue, as dark tints behind chips and as full colour in strips, dots and bars.
- **Density.**
  A list item takes one line, two at most, with its actions on its first line;
  a form an action needs opens under its item on click.
  A table row is about 20 px high.
- **Smallest size.**
  Each panel names the smallest tile it renders in, listed in [Panel sizes](#panel-sizes).
  A layout that gives a panel less is refused when the file is read.
- **Development mode.**
  The server reads the layout file and the templates from disk on each request,
  and the page reloads when either changes, so a layout or a panel can change while the page is open.
- **Filters in the URL.**
  A panel's filter and sort go into the URL with `hx-push-url`, so a bookmark is a saved view.

## Header

- H1: each state count links to the run list filtered to that state.
  States with no runs are left out.
- H2: one square per gate slot, filled when held; waiters and the farm's state follow.
- H3: a dot per daemon, green when alive and red when not; `beams 2/2` counts beams whose dobby and orch are both alive.
  A click opens the beam list.
- Autonomy: a switch in the top row between `off` and `on`, the root orch's `beam.autonomy`.
  A click writes the level as reed's status-bar buttons do, then redraws the switch from the setting.
  A beam's own level is set in the beam list.
- H4: per Claude account, a bar for the five-hour and the seven-day window.
  The bar turns amber past 80 % and red at 100 % or while the account is blocked.
  Hovering it shows its percentage, `resets_at` and `blocked_until`.
- H5: the count of inbox items the operator settles; halts another settler holds are not counted.
  The badge links to the inbox and is red while the count is above zero.

## Attention inbox

Items group by kind, in the order the sketch shows, oldest first within a group.
An item leaves the inbox when its source record changes, never on the click alone,
so an action that fails leaves the item in place with the refusal shown under it.

- A1: the buttons are the settling actions open for the halt's class and row:
  `circling continue` and `circling accept` for a review escalation, `resume` for the rest,
  and `goto`, which opens a row picker.
- A3: the buttons write the parent report, as `lym loom parent-review answer` does.
  `satisfied` answers at once; `findings…` opens a form under the item for one or more findings,
  each a change with a severity.
  The deadline turns red once it is under ten minutes away.
- A5: `pr-continue` runs `lym loom pr-continue`; the pull request opens in a new tab.
- A4, A6: static, each with a link to the run.
- A2: shown under the others in muted type, with the time since the halt against `beam.halt_chase_min`.
  Not counted in H5.
- The kind filter narrows the list and goes into the URL.

At its smallest size the inbox shows one line per item, its dot colour the item's kind, with no actions;
a line opens the item in the full inbox.

## Farm

The farm panel shows the gate farm and holds its switches.
Each switch posts its change and redraws from the setting it wrote.

- The farm switch writes `gate.farm.enabled`:
  off places every tier run on this machine, and on returns to the placement the picker shows.
- The placement picker chooses `auto` or `farm-first` for `beam.gate_host`.
- One row per farm machine: up or down, hardware threads, a square per run slot filled when held,
  and the `{parallel}` count per tier with any `gate.farm.tier_parallel` override.
  Under it, one line per held slot: run, tier and time, or a run of another hub without its name.
- The throttle switch takes a farm machine out of new placements for a while, picked from the button beside it.
  While on, the row shows when it ends; the machine's runs finish, and a click ends the throttle at once.
- The queue lists the tier runs waiting for a slot, in order, with tier, wait and where each may run.

At its smallest size the panel keeps the farm switch, one line per machine with its slots and throttle switch,
one line per peer and the queue's runs; parallelism per tier, slot holders and the placement picker drop out.

## Runs

The Runs layout pairs the run list with three panels on the selected run.
The selected run is a URL parameter, so the run panels need no knowledge of the list:
a click on a list row sets the parameter, and each run panel reloads from it.
The same panels make a run's own page when the layout gives them the whole grid.

- R1: the state chips filter the list, `in flight` by default, which leaves out queued, parked and landed runs.
  The recipe and beam pickers narrow it further.
  Each column head sorts; the default is time at row, longest first.
  A run owned by another machine shows its pushed records only, with the age of its last push.
- R2: one box per recipe row, in recipe order, coloured done, current, halted or not reached.
  The current box takes the run state's colour: blue running, red halted, amber paused, green landing.
  Hovering a box shows the row's name, outcome and time.
- R3: one line per row the run reached, with its start, time taken, outcome, `repeats`, gate attempts and review round,
  and a bar on a shared time axis from the run's start to now.
  Gate spans sit inside a row's bar and halts as red ticks; hovering either shows its facts.
  Rows not reached are named in one line under the table.
- R8: the title bar's actions.
  `pause` opens a picker of before or after a row, `goto` a row picker,
  and `decision` a form for `lym loom decision add`.
  `cancel` asks for confirmation and runs `lym batten cancel`.
  A button whose verb the run's state refuses is disabled, with the refusal as its tooltip.
- R4: every halt, newest first, with its class, settler and how it ended.
- R5: each record opens as markdown the server renders from the run's tracked `_lym/` files.
  A record the run has not reached yet is listed greyed with the row that writes it.

## Board

The Board layout is one panel the full width of the grid, laid out as the board README:
projects in README order, each a heading with its brief and facts,
and under it one table per README section with that section's own columns.
It has no filter, search or sort; a project heading folds and unfolds the project.

- B1: a task row shows its title in bold, its slug, recipe and profile,
  its current row, owner and account while it runs, or what it waits on and its queue place.
  A note row shows its priority and title, with its brief as a bullet under the title.
  The slug opens the design file and `Sketch` the decision record, each rendered as markdown;
  a running task's row opens the run on the Runs page.
  A click on a title expands the entry's body, links, facts and buttons in place; a second click folds it.
- B2: `+ New` is for quick entries; a longer talk about an entry happens with the orch, which reads it by its slug.
  It opens a short form under the button: note or task (note by default), project, title and an optional brief.
  The slug is suggested from the title and can be edited; body, labels and `depends_on` sit behind a fold.
  Enter creates the entry, which then shows highlighted in its section with its slug.
  `Edit` opens the entry's form in place.
  Every row ends in its actions, so the operator changes an entry on the board without the orch.
  The entry's next step is a button of its own, named as the board's own steps:
  `Release` on a draft, `Draft` on a released task that has not started, which takes it back,
  `Promote` on a note and `Unpark` on a parked entry.
  The `⋯` menu holds the rest that fit the entry's kind and status:
  `Edit…`, `Labels…`, `Type`, `Project`, `After…`, `Park…`, `Priority` on a note, and `Copy slug`.
  `Labels…` edits the labels as chips, each with a remove cross, and a field that completes the labels the hub knows.
  `Type` swaps the entry's type label, which moves a note to that type's section.
  A running task's menu offers only what leaves its run alone: `Edit…`, `Labels…` and `Copy slug`.
  A write refused for a stale revision shows the entry as it now stands beside the operator's edit, to keep or drop.
- B3: a note's priority shows as a letter before its title.
  A parked entry is greyed with a `parked` tag and its park reason under the title.
- B4: a released task carries buttons that move it to first, up, down or last in its parent's release queue;
  `Queue before…` picks the entry to sit before.
  A button that cannot move the task is disabled.
  Each is an `hx-post` of one queue move, and the section redraws from the board's answer.
  Dragging rows to reorder is a later step, as a small script file over the same writes.
- B5: `Park…` asks for a reason or a parking project; a parked entry shows `Unpark` instead.
  A note's priority is a picker in its edit form.

Where the built view differs from the sketch:

- The board is one table with the same columns for every entry, not one table per section,
  since the columns of separate tables never lined up.
  [The hub view](../../hub-view.md#board) lists the columns, the states and the filters by state and type.
- An entry takes one line.
  Its slug, labels, brief, owner, account, priority, park reason and queue buttons stand in its detail,
  and a project's brief and facts in the project's.
- A tile of the full grid width grows with its rows, so the page scrolls and the column heads stay in view;
  a narrower tile keeps its configured height and scrolls by itself.
- One form is open at a time; opening another closes the first.
- `Release` covers a draft and an entry whose status was set by hand.
- A click anywhere on a row expands and folds an entry, and the title is not bold.
- The `⋯` menu also holds `Queue before…`,
  and its `Type…`, `Project…` and `Priority…` each open a form of their own,
  so priority is no field of the edit form.
- A queue move redraws the whole panel.

## Cost

The built view has no Cost page and none of its panels: the operator did not want them.

Every dollar figure is priced at API list prices, which the daily chart's subtitle says;
what runs out on the hub is the account windows in the header.
The landed-runs panel selects a run into the URL, and the breakdown panel reads it from there.

- C3: one stacked bar per day, split by model, over the window the chips pick;
  a new window re-renders the chart on the server.
  Today's bar is drawn faded and outlined while the day runs.
  Hovering a bar shows its split; a click filters the landed runs to that day.
  Sessions of unknown cost are counted in the legend and never drawn.
- C5: each live run's cost so far, from its ended sessions only, longest bar first.
  A dot marks a run with a live session the figure leaves out.
- C6: sessions with a null cost, by engine and model, with the reason:
  no pricer, or a model missing from the price table.
  A line opens the sessions it counts.
- C1: landed runs in the window, newest first; each column head sorts and the recipe picker filters.
  Dollars per 100 changed lines is bold orange when above 1.5 times the window's median.
- C2: the run's cost rolled up by row, each row's bar split by the four token kinds.
  A row expands to its sessions with role, model, token counts and time from start to end.
  The run's title links to its rows on the Runs page.

A day is a UTC day.
A session shows its time from start to end in place of its active time, since a usage record holds the two stamps alone.

## Panel sizes

| Panel | Smallest tile | Sketched at |
|---|---|---|
| hubs | 4×2, its only form | not sketched |
| gate-runs | 4×2, with the runs in flight alone | not sketched |
| inbox | 4×2 | 8×4, 4×2 |
| farm | 4×2 | 8×3, 4×2 |
| runs | 6×2, without title, beam and machine; the state chips fold into a picker | 12×3, 6×2 |
| run-rows | 6×3, without the time axis; earlier rows fold, actions fold into `⋯` | 8×4, 6×3 |
| run-halts | 4×2, its only size | 4×2 |
| run-records | 3×2, without part and round counts | 4×2, 3×2 |
| board | 6×4, with every column | 12×11, 6×4 |
| cost-daily | 4×2, without totals over the bars and the legend | 8×3, 4×2 |
| cost-live | 3×2, without the unknown-cost list | 4×3, 3×2 |
| cost-landed | 5×2, without recipe and lines | 7×3, 5×2 |
| cost-run | 4×2, without the token split and session rows | 5×3, 4×2 |
