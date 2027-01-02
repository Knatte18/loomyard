# The hub view

The hub view shows every hub of the machine in the browser, served by lym's own Go server.

## The server

One server runs per machine and user, whatever number of hubs the machine holds.

- `lym view open`, run from a worktree of a hub, starts the server when none runs,
  hands it that hub's path and opens the browser at the hub's first layout.
- `lym board open` does the same, landing on the Board layout.
  A hub whose `view.layouts` lacks that layout gets a refusal that names `lym config view` to add one.
- `lym view serve` is the server.
  `open` starts it, so run it by hand only to watch it.

All three are refused in a run agent's session.

The server keeps its files, the token and `server.log` among them,
in the `hub-view` directory under the per-user lym state directory.
It binds `127.0.0.1` only.
It exits after 30 minutes with no request that carries the token, and on SIGINT or SIGTERM,
but not while an [action](#actions) is in flight.
An open page refreshes itself, which keeps the server running;
a page whose refreshes fail shows a line naming `lym view open`.
When the `lym` binary is replaced, the server replaces itself and open pages go on working;
on Windows it exits instead, so run `lym view open` again.

The hubs listed are those of the machine's record of hubs and those handed to the server by path.

## Trust boundary

- The server listens on the loopback address only.
- `open` writes a launcher page, which sends the browser to `/auth` with the token.
  `/auth` sets an `HttpOnly`, `SameSite=Strict` cookie that holds the token.
- Every other request needs that cookie and the server's own Host, and every POST the server's own Origin.
- The Content-Security-Policy admits no inline script or style and nothing from another origin,
  and lets no page frame the server's pages.

Bound: browsers send a cookie for `127.0.0.1` to every port of that host.
So a process of the same user that reads the state file, and a loopback listener the operator's browser visits,
can act as the operator.
A run's agent is such a process.
The token also reaches the browser's history through the `/auth` URL.
A web page of another site cannot act as the operator.

A process that holds the token can therefore do what the view does:

- create, change and release any board entry as the operator, through the [Board panel](#board-writes);
- run each [action](#actions) as the operator's own unnamed shell,
  since a verb's child is started without the session variables;
- write the config keys that are writable in the [Settings panel](#settings),
  and the [auto switches](#levels-and-switches) and [farm switch](#farm).

A key whose value widens what an agent may reach or decide is shown only,
bar `beam.autonomy` and `gate.farm.enabled`, which have those switches.

## URLs

A layout's page is at `/h/<shortname>/l/<layout>`, so two windows can each show their own.
A panel's filters and sort are part of the URL, so a bookmark is a saved view.
A shortname that two hubs read answers 409, and a hub or a layout that cannot be shown answers 422 with the cause.

## Dev mode

`lym view serve --dev <dir>` and `lym view open --dev <dir>` are for working on the view's own pages.
The server reads `templates/`, `static/` and `view.yaml` from that directory on each request,
and an open page reloads when a file there changes.
The `layouts` of that `view.yaml` serve every hub, in place of each hub's `view.layouts`.

`open` asked for another mode or directory than the running server's ends that server first,
once no action is in flight.

Bound: whoever can write the directory, such as a run's agent editing its own worktree,
serves script on the dev-mode server's origin, which the operator's browser runs with the cookie.
So a dev-mode server answers every POST but `/hubs` 403, and no action and no board write runs.
That script can still read every panel and carry it off by navigating the page, which the policy does not block.
`--dev` is the operator's flag: a run agent's session is refused both verbs.

## Layouts

The layouts are the hub-wide `view.layouts` config, changed with `lym config view` from the prime.
A hub with no file of its own gets the shipped layouts: `Now`, `Runs`, `Board`, `Hubs`, `Profiles` and `Settings`.
A hub with its own file keeps its own list, so it adds a layout it lacks itself.

A layout has a `name` and `tiles`.
Its name, lower-cased, is its URL segment, of `a-z`, `0-9` and `-`, and differs from every earlier layout's.
A tile names a `panel`, its `col` and `row` counted from 0,
and its `width` and `height` in cells of a grid of 12 columns.
A layout is refused when it is opened if a tile has another key, names an unknown or removed panel,
lies outside the grid or is smaller than its panel.
The other layouts still open.

## Header

Every page shows its hub's header above the tiles:

- the run counts by state, which link to the `Runs` layout when the hub has one by that name;
- the gate slots, the runs waiting for one and the farm's state;
- the beam count, and for the prime and each local beam with an orch a dot for its dobby and its orch,
  lit while it runs, with its [level and auto switch](#levels-and-switches);
- a bar for each usage window of each account, with its used share and reset time,
  amber past 80 % and red at 100 % or while the account is blocked;
- the count of inbox items you settle, linked to the `Now` layout.

### Levels and switches

The prime and each local beam with an orch show their level, manual, auto or full auto,
which `lym board policy levels` explains.
Beside it stand the auto and the away it follows from:
an inherited auto names the beam, project or prime it comes from, and an inherited away is only marked as inherited.

The auto switch sets the worktree's `beam.autonomy` to `off` or `on`;
a beam's switch also has `inherit`, which takes the beam's own value away.
The view sets no away: run `lym slack away`, `back` or `inherit` in a terminal of your own.
So a worktree goes to full auto in the view only while you are already away from it.

A write that outlasts the request shows as still running with the process id of its `lym config` child.
It has no end action, so end that process if it hangs.

## Panels

A panel refreshes itself every 5 seconds, but not while a form in it holds something typed or picked.
A small tile shows less of its panel.

| Panel | Smallest tile | Shows |
|---|---|---|
| `hubs` | 4×2 | every hub of the machine, with its runs in flight and halted, its inbox count and its prime's level |
| `gate-runs` | 4×2 | the [tier runs](#gate-runs) in flight and the gate failures that still stand |
| `inbox` | 4×2 | what waits for someone, by [kind](#inbox), oldest first |
| `farm` | 4×2 | the [farm](#farm), its switches, its machines and this machine's peers |
| `runs` | 6×2 | the hub's [runs](#runs), filtered by state, recipe and beam and sorted by a column |
| `run-rows` | 6×3 | the selected run's actions and its rows on a time axis |
| `run-halts` | 4×2 | the selected run's halts, with class, settler and how each ended |
| `run-records` | 3×2 | the selected run's tracked records, each opening as a page |
| `board` | 6×4 | the hub's [board](#board) as one table, which also [writes it](#board-writes) |
| `profiles` | 8×4 | what each of the hub's run profiles does in a `darn`, `motif`, `arras` and `tapestry` run, and when to choose it |
| `settings` | 6×4 | the hub's [settings](#settings) by config module |

A run another machine owns is read from its pushed records, as this machine last fetched them,
and its inbox line shows the owner and how long ago they were pushed.
Its actions are disabled: take it over with `lym adopt`.
It shows no records, and its halt is its one inbox item.

A running run with an asking session shows as `waits on a dialog`, and still filters as `running`.

### Gate runs

The panel lists the tier runs of the page's hub, waiting or running here or on the farm,
and on every hub's page one group of the runs this machine runs for its peers.

With no filter, the only ended runs shown are the failures that still stand, however old;
`ended` lists every ended run.
A failure stands until a later `lym gate test --gate` of the same worktree, tier and gate key passes,
or the worktree is removed.
A call that picks single tests, by words after `--` or a target that names one, or that asks for `--copies`,
clears none and leaves no standing failure.

A running tier shows its elapsed time against its expected time;
past it, the bar turns amber.

### Farm

The farm is idle while no listener runs, which the hub's next `lym gate test` starts.
It is down when its farm takes no run or its listener failed to bind, with the cause and the way forward,
and up otherwise.
The panel also lists this machine's peers, whether each is linked and farms in either direction,
and the pool of run slots they share; `lym peer list` names the way forward for a link.
For a machine with no farm machine, it says how to pair one.

Each switch runs one `lym` verb in the hub's prime:

| Switch | Verb |
|---|---|
| throttle on a machine, for 1, 2, 4 or 8 hours | `lym gate farm throttle on <machine> --for <duration>` |
| throttle off a machine | `lym gate farm throttle off <machine>` |
| farm on or off | `lym config gate --set farm.enabled=<true\|false>` |
| placement, `auto` or `farm-first`, shown while the farm is on | `lym config beam --set gate_host=<placement>` |

Turning the farm off drains the hub's listener.
The placement is the prime's `beam.gate_host`; the panel lists the beams and tasks that override it.

### Runs

A click on a line of the run list selects the run for the `run-` panels,
opening the `Runs` layout when the current one has none of them.
The list shows runs in flight by default, which leaves out queued, parked, landed and cancelled ones.

A run's rows come from its task worktree's recipe;
where that worktree is not on this machine, only the rows the run reached show.

`run-rows` offers `pause` before or after a row, `resume`, `goto`, `decision` and `cancel`, which asks to confirm.
A button the run's state refuses is disabled, with the refusal as its tooltip.
All but `cancel` need the run's task worktree on this machine.

### Board

The table has one line per entry under a heading row per open project, with the root's own entries last.
Its columns are handle, type, title, state, waits on, recipe, revised and actions.

The state is the first of these that fits:

| State | Entry |
|---|---|
| `done` | a done one, or an action whose script succeeded, also while it still holds what waits on it until the dobby runs the new lym |
| the run's state, such as `running` or `halted` | a task a run holds, or an action whose script runs |
| `parked` | a parked one, with the park reason on hover |
| the stored status, such as `draft` or `failed` | one with any other status |
| when it files or mails next, or the open task it waits for | a chore; the filter names it `scheduled` |
| `waiting` | one that waits on another |
| `ready` | every other one |

Filters by state and type narrow the table; done entries show only under `done` or `all`,
except a done action with a failure, which also shows when no state is picked.
A click on a row opens the entry's detail, with its brief, body, facts and links to its documents,
and for a project with a goal, the goal, its checks and its budget.
An action's detail also says how the last run of its script ended:
the commit it ran at, when it succeeded or settled, whether what waits on it is still held, and what failed.

#### Board writes

The panel writes the board under the board's own rules, the run lock and parks among them.
A release from the panel is your own, so it also releases an action whose script has `operator_release`.
The panel creates no action and changes no action's script or `holds`; `lym board upsert` does.

A row ends with its next step, `Unpark`, `Release`, `Draft` or `Promote`,
and a `⋯` menu with the other forms and steps and `Copy slug`.
`+ New` creates a note or a task.
A task with a place in the release queue also has `first`, `up`, `down` and `last` buttons in its detail,
unless it is a front task.
A task a run holds offers only `Edit…`, `Labels…` and `Copy slug`.

When the entry changed since you opened its form, the write is refused and the fresh entry shows beside your edit:
`save over it` sends your changed fields alone, and `drop my edit` discards them.
Any other refusal keeps the posted text in the form.
A link or filter that would discard a form's draft asks you to confirm.

### Settings

The panel shows the keys of one config module at a time, opening on `Common`,
the keys an operator changes from day to day.
Each key shows its explanation, its value and the layer the value comes from:
`template` for the shipped value, `default` for the hub's own file, `machine` for this machine's override.
A value of a beam or a task is neither shown nor set here.
The search and the filter of changed keys look through every module.

A write runs `lym config` in the hub's prime, so every check and refusal of that verb holds.
It writes the machine layer when the value comes from there, else the hub's file.
A list is written as `[a, b]` and a mapping as `{a: b}`, each on one line.

A key is writable here only when its module marks it so, in the `HubView` of its `ConfigSpec`.
A key is not marked so when its value widens what an agent may reach or decide.
Every other key is marked `shown only` and names the command that sets it in a shell.
A new entry of a map you name the entries of, such as a batch profile, is also added in a shell.

### Inbox

| Kind | Items |
|---|---|
| Halts you settle | halted runs whose settlement is yours, at the autonomy level of the run's beam |
| Parent asks | asks of a run to its parent that wait for an answer, with the deadline, red under ten minutes away |
| Dobby notices | `driver-dead`, `quiet`, `api-error` and `usage-limit` notices that still last |
| Pull requests | runs whose pull request waits for your word |
| Sessions asking | sessions of a run or of the hub's prime with an unanswered question |
| Halts others settle | halted runs the orch or lym settles, muted and left out of the inbox count |

## Actions

An inbox tile of at least 8×4 offers actions on its items, `run-rows` on its run and `settings` on its keys.
Each runs one `lym` verb as a child process, in the run's task worktree or the hub's prime.

| Inbox item | Actions | Verbs |
|---|---|---|
| halt you settle | resume, goto, cancel, decision | `lym loom resume`, `lym loom goto --to <row>`, `lym batten cancel <slug>`, `lym loom decision add` |
| such a halt from a review or budget escalation, or a run blocked at `Finalize` | circling continue (not for `Finalize`), circling accept | `lym loom circling continue` or `accept` |
| parent ask | satisfied or findings | `lym loom parent-review answer` |
| pull request | continue | `lym loom pr-continue` |
| session asking | open pane, a terminal window on its worktree | `lym reed window .` |

The other kinds of item offer none.
An item leaves the inbox only when the record it is built from changes, so a refused action leaves it in place.
`goto` leaves the run paused: run `lym loom resume` in the task worktree to run it on.

A verb's refusal shows under the item.
A child still running after 10 seconds shows as still running, with an action that ends it;
on Windows, the view names the `taskkill` line instead.
While the server is closing, a new action is refused, naming the actions it waits for.
