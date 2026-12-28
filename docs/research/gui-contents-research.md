# What an interactive hub view should hold

```yaml
date: 2026-12-13
commit: 3f489b06d
by: gui-contents-research, darn writer on claude-opus-5-5
status: acted-on
outcome: >-
  `lym view` and `docs/guides/hub-view.md` are built on the study,
  in `hub-view-frame`, `hub-view-now`, `hub-view-actions` and `hub-view-runs`, then `hub-view-board-cost`;
  the Now, Runs, Board and Hubs layouts stand, and the Cost layout was built and later taken out.
```

A study of code and docs on 2026-12-13, with a web search of comparable tools.
Nothing was run or tried, and no code changed.
It lists what an interactive HTML view of a hub should show and let the operator do,
as the input for static sketches of those views.
The stack is set: lym's Go server, Go templates, htmx, and SVG charts drawn in Go,
with no hand-written JavaScript, no TypeScript and no Node.
The study does not weigh the stack; it marks each item the stack makes hard.

## Result

The view the operator lacks most is not the board, which `board.html` already shows,
but one page of what needs them now.
That page holds halted runs a verdict sends to the operator, unanswered parent asks, dobby notices,
and pull requests that wait on the operator's word.
Every fact it needs exists today, spread over tracked run records and untracked machine-local files;
no new data is needed, only one reader that gathers it.

The order of value:

1. An attention inbox, with the action that settles each item next to it.
2. A list of runs in flight, each with a strip of its recipe rows.
3. A run's detail page: rows, halts, gate attempts, review rounds and its records.
4. A hub header: run counts by state, gate slots, dobby and orch liveness, and the Claude accounts' usage windows.
5. The board, ported from `board.html`, with the fields that page leaves out.

Cost and timing come after these.
A run's dollar figure is priced at API list prices,
while the hub's sessions run on Claude accounts whose five-hour and seven-day windows are what runs out.
The windows belong in the header, and dollars in a cost view of their own.

The full list, marked must, should or later, is under [The list](#the-list).

## What exists

- `board.html`, embedded by `internal/boardengine/viewer.go`, renders the `BoardView` projection
  from `board-data.js` or from `/api/board`.
  It shows the project tree, entries grouped by README section, a kind, type and area filter, a text search,
  and an expandable detail with links to the design file and decision record.
  When served live it creates and edits entries, releases, drafts, undrafts and promotes.
  It has no sort, no park, no priority and no queue move.
  The projection carries neither `priority` nor `parked` nor the met part of `depends_on`.
- `internal/boardserve` serves it on `127.0.0.1` with a 128-bit token.
  `/` is the page, `/api/board` a long poll on the SHA-256 of `board.json`, and `/api/write` takes six write kinds;
  `/file/` serves the design and decision files the projection names.
  Writes carry no strand name, so they are the operator's own.
- Run state is in each run's tracked `_lym/shed/<run>/status.json`:
  `current_producer`, `state`, `halt_kind`, `parent_notice`, `activity`,
  and `history[]` with each row's `started_at`, `at`, `outcome`, `gate_spans`, `repeats`
  and halt facts (`class`, `settle`, `halts_at_row`).
  `internal/runfsm` derives the run state from those records and the board:
  `queued`, `starting`, `running`, `halted`, `parked`, `paused`, `landing`, `cancelling`, `cancelled` or `landed`.
- The dobby's run-watch lines, its notices (`driver-dead`, `quiet`, `api-error`, `usage-limit`) and its run memory
  are in `.lym/beam/state.json` and its log, untracked.
  The autonomy module's forwards are under `.lym/autonomy/`, untracked.
- Cost is in `_lym/usage/`, kept in each run's archive tag.
  `session-*.json` holds per session `row`, `role`, `model`, `engine`, four token kinds, `cost_usd`, `started` and `ended`;
  `run.json` holds `recipe`, `profile` and `stored_record`, and `landed.json` the lines and files changed.
  A session's record is written when the session ends.
  `cost_usd` is null for Codex, which has no pricer, and for any session with a model missing from the price table.
- `lym report` already computes most aggregates a cost or timing view needs:
  `cost` per recipe and profile cell, `timing` per run with phases, waits and day or week buckets,
  `convergence`, `fixers`, `raddle`, `replies`, `landed` and `digest`.
- Gate: `lym gate status` gives slots, holders, waiters and the farm.
  Tier-run records sit under `<Bolt>/.lym/gate/runs/` for 14 days, machine-local.
- The hub event record `<Bolt>/.lym/events/hub-events.jsonl` and `digest.md` hold halts, landings, chases, settles,
  config changes and run notices, for `report.event_retention_days`.
- Sessions: `lym reed list` names each strand and its pane.
  `lym shuttle state` and `lym tender status` give each session's state,
  such as `busy`, `asking`, `idle-*` or `dead`, and since when;
  the shuttle run record holds its role, model and engine.
- Claude account usage: per account, the `five_hour` and `seven_day` windows with `used_percentage` and `resets_at`,
  in the machine-wide account store.

## Views and their items

Each item gives what it shows, where lym holds the data,
whether it needs new data, and whether it is interactive.
"Untracked" means a file under `.lym/` of one machine.
A server on one machine sees only that machine's copy,
so a run owned by another machine shows only its pushed, tracked records.

### Header, on every page

- **H1 Run counts by state.** Runs per `runfsm` state, each count a link to the run list filtered to it.
  Data: `runfsm.Derive` over the board and each run's status records.
  New data: none. Static numbers, linked.
- **H2 Gate slots.** Slots held of `gate.slots`, waiters, farm up or down.
  Data: `lym gate status`. New data: none. Static.
- **H3 Dobby and orch liveness.** Whether the dobby and orch of the prime and each beam are alive,
  with the autonomy level.
  Data: `lym beam status`, `lym beam autonomy`. New data: none. Static.
- **H4 Account usage windows.** Per Claude account, the five-hour and seven-day `used_percentage`,
  `resets_at` and `blocked_until`.
  Data: the account store, as `lym claude account show` prints it. New data: none. Static.
- **H5 Attention count.** The number of inbox items, linked to the inbox.

### Attention inbox

- **A1 Halts the operator settles.** Halted runs whose `stopclass` verdict at the hub's autonomy level is `operator`,
  each with its class, row, halt count at that row, `stuck_cause` and time halted.
  Data: `status.json` halt facts and `stopclass.Settle`. New data: none.
  Interactive: the settling action beside it,
  such as `lym loom resume`, `circling accept`, `circling continue` or `goto`.
- **A2 Halts the orch or lym is settling.** The same, for halts another settler holds,
  with the time since the halt against `beam.halt_chase_min`.
  Static, so the operator sees a slow settle before it is chased.
- **A3 Parent asks awaiting an answer.** Each open ask with its reason, deadline and report link.
  Data: the parent-review ask record, untracked. New data: none.
  Interactive: answer, as `lym loom parent-review answer` does.
- **A4 Dobby notices.** `driver-dead`, `quiet`, `api-error` and `usage-limit` notices for live runs.
  Data: the dobby's `RunState.notice` and `noticed[]`, untracked. New data: none.
  Static, with a link to the run.
- **A5 Pull requests on the operator's word.** A run at PR-Review or a beam whose pull request waits for the operator.
  Data: the untracked pull-request record and `lym beam pr status`. New data: none.
  Interactive: `lym loom pr-continue`, and a link to the pull request.
- **A6 Sessions asking.** A session in state `asking`, which waits on a dialog no one answers.
  Data: `lym shuttle state`. New data: none. Static, with the strand name.

### Runs in flight

- **R1 Run list.** One row per run: handle, title, recipe, profile, run state, current row,
  time at that row since the last `history[]` entry, and owner machine.
  Data: board, `status.json`, `lym loom peers`. New data: none.
  Interactive: filter by state, recipe and beam; sort by time at row.
- **R2 Row strip in the list row.** The recipe's rows as small boxes, done, current, halted or not reached,
  like a CI pipeline's mini graph.
  Data: the recipe's rows and `history[]`. New data: none. Static SVG.
- **R3 Run detail: rows.** Each row of the run with its start, end, outcome, `repeats`, gate attempts,
  and the round it reached.
  Data: `history[]`. New data: none. Static.
- **R4 Run detail: halts.** Every halt of the run, its class, settler and how it ended.
  Data: `history[]` halt facts, the halt note under `_lym/loom/friction/`. New data: none. Static.
- **R5 Run detail: records.** Links to the decision record, plan, review findings, change description and friction notes.
  Data: the run's tracked `_lym/` files. New data: none.
  Interactive: open each as rendered markdown.
  The server needs a reader of a run's `_lym/` files, as `/file/` reads the board's.
- **R6 Run detail: run-watch lines.** The run's run-watch lines and dobby notices in time order.
  Data: the dobby log, untracked. New data: none. Static.
- **R7 Run detail: changed paths.** The files the run's branch changes.
  Data: `lym loom peers` `changed_paths`. New data: none. Static.
- **R8 Run actions.** Pause before or after a row, resume, cancel, `goto`, and recording a decision.
  Data: the verbs `lym loom pause`, `resume`, `goto`, `decision add` and `lym batten cancel`. New data: none.
  Interactive, each a form; cancel asks for confirmation.
- **R9 Live session view.** The current session's pane text, refreshed.
  Data: the pane through reed.
  New data: none, but reading a pane from the server is a new path through reed's guarded routes.
  Interactive, polling.

### Board

- **B1 The board as `board.html` shows it.** Project tree, sections, filters, search, detail, links.
  Data: `BoardView`. New data: none. Interactive: filter, search, expand.
- **B2 Board writes `board.html` has.** Create, edit, release, draft, undraft, promote, with the stale-revision panel.
  Data: `/api/write`. New data: none. Interactive.
- **B3 Priority and park.** A note's priority and an entry's park reason or parking project.
  Data: `board.json`; the README shows both, the projection does not.
  New data: two fields in `BoardView`. Static first.
- **B4 Queue move.** Move a released task in its parent's release queue: first, last, before or after another.
  Data: `lym board queue`. New data: a write kind in `/api/write`. Interactive.
- **B5 Park and priority writes.** Set or clear a park, set a note's priority.
  Data: `upsert` with `parked` or `priority`. New data: write kinds. Interactive.
- **B6 Dependency graph.** Entries as nodes and `depends_on` as edges, per project.
  Data: `board.json`. New data: none. Static SVG.
- **B7 Sort.** Order a section by age, revision or queue place.
  Data: `BoardView`. New data: none. Interactive.

### Beams

- **M1 Beam list.** Each beam with its parent branch, pull request, ready state and members' run states.
  Data: `lym beam status`, `lym beam pr status`, board. New data: none. Static.
- **M2 Beam actions.** `ready` and `land`. Interactive, each confirmed, since `ready` is final.

### Cost

- **C1 Cost per landed run.** Dollars, active hours and changed lines per landed run.
  Data: archive tags' `_lym/usage/`, as `lym report cost` reads them. New data: none.
  Interactive: sort, filter by recipe.
- **C2 Cost breakdown of one run.** Run, then row, then session, each with model and the four token kinds, rolled up.
  Data: `session-*.json`. New data: none. Static table with an SVG bar per row.
- **C3 Cost by day and by model.** Dollars per day, split by model, over a window.
  Data: archive tags' session records.
  New data: no record, but no aggregate exists, since `lym report cost` keys by recipe and profile only.
  Static SVG chart.
- **C4 Recipe and profile cells.** `lym report cost`'s cells with mean dollars, mean hours,
  and the fit per 100 changed lines.
  Data: `reportengine`. New data: none. Static table.
- **C5 Cost of runs in flight.** The ended sessions' cost of each live run so far.
  Data: the run worktree's `_lym/usage/`.
  New data: none for ended sessions; a live session's cost needs a mid-session transcript read. Static.
- **C6 Unknown cost.** Sessions whose cost is null, by engine and model, so a missing price shows.
  Data: session records. New data: none. Static.
- **C7 Budgets.** A dollar budget per day or per run, and a warning past it.
  Data: none; no config key caps spend. New data: config keys and a check.

### Timing

- **T1 Run timeline.** A run's rows as bars on a time axis, gate spans inside them, pauses and waits shaded.
  Data: `history[]` `started_at`, `at` and `gate_spans`; `lym report timing` waits. New data: none. Static SVG.
- **T2 Phase medians per recipe.** `lym report timing`'s phase medians and day or week buckets.
  Data: `reportengine`. New data: none. Static table and SVG.
- **T3 Waits.** Time spent in parent review, escalation, halts, batch waiting and the landing waits,
  per run and per week.
  Data: `lym report timing`. New data: none. Static.

### Gate

- **G1 Slots and queue.** Each slot's holder, its gate key, tier and run; each waiter.
  Data: `lym gate status`. New data: none. Static, refreshed.
- **G2 Recent tier runs.** Per run: slug, tier, host, wall time, slot wait, outcome, failed tests.
  Data: `.lym/gate/runs/*.json`, untracked, 14 days. New data: none.
  Interactive: filter by slug and outcome; drill into the failures and the log.
- **G3 Tests that failed and then passed.** Failures whose rerun passed, by test, over a window,
  like a CI tool's flaky-test list.
  Data: tier-run records' `failures` and `rerun`.
  New data: no record, but nothing lists them across runs. Static.
- **G4 Fixer episodes.** Per run and row, fixer episodes and verdicts, as `lym report fixers` gives them.
  Data: kept fixer records. New data: none. Static.

### Sessions and mail

- **S1 Live sessions.** Each strand with role, model, engine, state and since when.
  Data: `lym reed list`, `lym shuttle state`, shuttle run records. New data: none. Static, refreshed.
- **S2 Mail log.** creel journal events: sender, receiver, kind, time, read or not, without bodies.
  Data: `lym creel log`, untracked, 7 days. New data: none. Interactive: filter by strand.

### History

- **E1 Event feed.** The hub event record, newest first, grouped by entry, important events marked.
  Data: `hub-events.jsonl`, as `lym report digest` reads it. New data: none.
  Interactive: filter by kind and entry.
- **E2 Landed runs.** Each landed run with its landing commit, time, pull request and drift verdict.
  Data: `index-row.json` in the archive tags, as `lym report landed` lists them. New data: none.
  Static, linked to C2 and T1.
- **E3 Convergence.** Per week: orch wakes, stop classes and settle times, from `lym report convergence`. Static.

### Settings

- **X1 Effective settings.** The root's and each beam's `beam.*` modes,
  and the hub-wide keys the README's `## Settings` section shows.
  Data: `hubgeom.BeamModes`, config layers. New data: none. Static.
- **X2 Autonomy table.** The resolved settlement table of `lym beam autonomy`. Static.

## The list

Ordered by value.
"stack" marks an item the stack makes hard; the reasons follow the table.

| # | Item | View | Mark | Interactive | New data | Stack |
|---|---|---|---|---|---|---|
| 1 | A1 Halts the operator settles, with the settling action | Inbox | must | action | none | |
| 2 | A3 Parent asks, with answer | Inbox | must | action | none | |
| 3 | R1 Run list | Runs | must | filter, sort | none | |
| 4 | H1–H5 Header | All | must | links | none | |
| 5 | R3, R4 Run detail: rows and halts | Runs | must | drill-down | none | |
| 6 | R2 Row strip | Runs | must | static | none | |
| 7 | A4, A5, A6 Notices, pull requests, asking sessions | Inbox | must | links, `pr-continue` | none | |
| 8 | B1, B2 Board as today | Board | must | filter, search, writes | none | stack |
| 9 | R5 Run records, rendered | Runs | must | drill-down | none | |
| 10 | B3 Priority and park shown | Board | should | static | projection fields | |
| 11 | R8 Run actions | Runs | should | writes | none | |
| 12 | E1 Event feed | History | should | filter | none | |
| 13 | A2 Halts others settle | Inbox | should | static | none | |
| 14 | B4 Queue move | Board | should | write | write kind | stack |
| 15 | T1 Run timeline | Timing | should | static | none | stack |
| 16 | C2 Cost of one run | Cost | should | static | none | |
| 17 | C1 Cost per landed run | Cost | should | sort, filter | none | |
| 18 | G1 Slots and queue | Gate | should | static | none | |
| 19 | S1 Live sessions | Sessions | should | static | none | |
| 20 | M1, M2 Beams and their actions | Beams | should | writes | none | |
| 21 | R6, R7 Run-watch lines, changed paths | Runs | should | static | none | |
| 22 | E2 Landed runs | History | should | links | none | |
| 23 | C3 Cost by day and model | Cost | should | static | aggregate | stack |
| 24 | G2 Recent tier runs | Gate | should | filter, drill-down | none | |
| 25 | B5 Park and priority writes | Board | should | writes | write kinds | |
| 26 | C4, C5, C6 Cells, in-flight cost, unknown cost | Cost | later | static | none | |
| 27 | T2, T3 Phase medians, waits | Timing | later | static | none | stack |
| 28 | B6, B7 Dependency graph, sort | Board | later | static, sort | none | stack |
| 29 | G4 Fixer episodes | Gate | later | static | none | |
| 30 | S2 Mail log | Sessions | later | filter | none | |
| 31 | X1 Effective settings | Settings | later | static | none | |
| 32 | R9 Live session view | Runs | later | polling | pane read path | stack |
| 33 | G3 Tests that failed then passed | Gate | later | static | aggregate | |
| 34 | C7 Budgets | Cost | later | write | config keys | |
| 35 | E3, X2 Convergence, autonomy table | History, Settings | later | static | none | |

The inbox and the run views come first:
they replace the operator's reading of mail and of `lym beam status` output, the hub's most frequent need.
The board already has a page, so porting it is must but adds the least.
Cost and timing answer questions asked weekly, not hourly.
No must item needs new data, so a first version can ship on readers alone.

### Items the stack makes hard

- **B1, B2: the token handoff and the open-from-file mode.**
  `board.html` reads the token from the URL fragment into `sessionStorage` with script, and sends it as a bearer header.
  Without hand-written script, the launcher instead hands the token to the server,
  which sets an `HttpOnly`, `SameSite=Strict` cookie and redirects;
  htmx's requests then carry the cookie.
  `board.html` also works opened as a file, from `board-data.js`.
  A server-rendered page has no such mode unless the render also writes a static HTML copy.
  The page's markdown, rendered by script today, moves to Go.
- **B4: queue move by drag and drop.**
  Dragging needs script, and htmx has none of its own.
  Buttons for first, last, up and down, each an `hx-post`, do what `lym board queue`'s `to`, `before` and `after` do.
- **C3, T1, T2: chart interaction.**
  Go-drawn SVG gives a tooltip per mark through `<title>`, and a link per mark.
  Zoom, brush selection and a hover crosshair need script;
  a window picker that re-renders the chart on the server stands in.
- **B6: dependency graph layout.**
  Laying out a graph is Go code with no stack help.
  A layered layout by the board's layers A..Y is simple; a free layout is not.
- **R9: live pane view.**
  Polling with `hx-trigger="every 2s"` works.
  A smooth tail of streamed output needs htmx's server-sent events extension, a script file the CSP must admit.
- **Every live item: the CSP.**
  `boardserve` admits only the hashes of the page's inline script and style.
  htmx adds an inline indicator style unless `htmx.config.includeIndicatorStyles` is off,
  and an `hx-on` attribute runs through `eval`, which the CSP refuses.
  The page uses neither, and serves htmx as a file the CSP names.

## What comparable tools show

Only what shaped the list above.
Sources are search results, not full pages; what was not found is said.

- **An inbox of what waits on a person.**
  LangSmith sends a run to an annotation queue for review.
  Temporal's history filters to pending or failed events and shows a pending step's next retry time.
  Hence the inbox first, each item with its age (A1 to A6).
- **A pipeline graph, small in the list and full on the detail page.**
  GitLab's pipeline index shows a mini stage graph per pipeline.
  GitHub Actions' run page shows one node per job with its status.
  Hence R2 and R3.
- **A Gantt of steps.**
  Airflow's Gantt shows each task's duration and overlap per run, to find the slow one.
  Hence T1.
- **Retry keeps the old attempt.**
  GitLab's retry makes a new job and keeps the failed one, attributed to who retried it;
  Jenkins restarts a run from a stage.
  A run's `history[]` already keeps every attempt with `repeats` and `by`.
  R3 shows them, and R8's `goto` is the restart from a row.
- **Flaky tests as a list.**
  Buildkite flags a test whose result differs on one commit and lists flaky tests in a saved view.
  Hence G3, later, since the gate already reruns a failure.
- **Cost rolled up a tree, by token kind.**
  LangSmith sums tokens and cost from child runs to the trace.
  Langfuse prices input, output and cache read apart, and warns that providers count cached tokens differently.
  Hence C2's run, row and session roll-up with the four token kinds.
- **Cost over time and budgets.**
  Langfuse's default dashboard shows cost by model over time.
  LiteLLM sets dollar budgets with a reset period and soft warnings.
  Hence C3, and C7 as later, since lym has no budget key.
- **Saved views.**
  Linear, Temporal and Buildkite name a filter and layout as a view.
  With htmx, `hx-push-url` keeps each filter in the URL, so a bookmark is a saved view, with no new data.

Not found: how Buildkite, GitLab or Jenkins show agents and queues,
and the session lists of OpenHands, Devin, CrewAI, Claude Code and Codex cloud tasks.

## Sources

- lym: `internal/boardengine/view.go`, `internal/boardengine/board.html`, `internal/boardserve/server.go`,
  `internal/boardserve/write.go`, `internal/runfsm/state.go`, `internal/shedengine/status.go`,
  `internal/stopclass/stopclass.go`, `internal/dobbyengine/runwatch.go`, `internal/shedrun/usage.go`,
  `internal/reportengine/cost.go`, `internal/gateslot/runlog.go`, `internal/hubevents/event.go`,
  `internal/shuttleengine/sessionstate.go`, `internal/shedrun/landing.go`,
  and the `--help` of `lym loom`, `lym beam`, `lym board` and `lym report`.
- [GitHub Actions visualization graph](https://docs.github.com/en/actions/how-tos/monitor-workflows/use-the-visualization-graph)
- [GitLab jobs](https://docs.gitlab.com/ci/jobs/)
- [Jenkins running pipelines](https://docs.jenkins.io/user-docs/2.426.x/pipeline/running-pipelines.html)
- [Buildkite flaky test management](https://buildkite.com/docs/test-engine/flaky-test-management)
- [LangSmith traces](https://docs.langchain.com/langsmith/view-traces)
- [Temporal Web UI](https://docs.temporal.io/web-ui)
- [Airflow UI](https://airflow.apache.org/docs/apache-airflow/2.11.2/ui.html)
- [Langfuse token and cost tracking](https://langfuse.com/docs/observability/features/token-and-cost-tracking)
- [LiteLLM budget alerts](https://docs.litellm.ai/docs/proxy/budget_alerts)
- [Linear display options](https://linear.app/docs/display-options)
