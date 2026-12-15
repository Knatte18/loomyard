# The hub view

The hub view shows every hub of the machine in the browser, served by lym's own Go server.

## The server

One server runs per machine and user, whatever number of hubs the machine holds.

- `lym view open`, run from a worktree of a hub, starts the server when none runs,
  hands it that hub's path and opens the browser at the hub's first layout.
- `lym view serve` is the server.
  `open` starts it, so run it by hand only to watch it.

Both verbs are refused in a run agent's session.

The server keeps its files in the `hub-view` directory under the per-user lym state directory:

| File | Holds |
|---|---|
| `state.json` | the server's pid, token, port, the hub paths handed to it, how each item's latest action ended and the actions in flight; in [dev mode](#dev-mode) also the dev directory and the dev server's port, and always the ports dev-mode servers have bound; readable by its owner alone |
| `server.lock` | held for as long as a server runs |
| `launcher.html` | the page that sends the browser to the server; readable by its owner alone |
| `server.log` | the log of every server `open` started |

It binds `127.0.0.1`, on the port its state file names when that port is free, otherwise on a free one.
A new server draws a new token and keeps each handed hub that still resolves.
When its binary is replaced, the server replaces itself with the new one and keeps its port and token,
so open pages go on refreshing.
It exits after 30 minutes with no request that carries the token, and on SIGINT or SIGTERM.
The re-exec, the idle exit and the stop all wait until no [action](#actions) is in flight.
An open page refreshes its panels, which keeps the server running;
a page whose refreshes fail shows a line naming `lym view open`.

The hubs listed are those of the machine's record of hubs and those handed to the server by path.

## Trust boundary

- The server listens on the loopback address only.
- `open` writes the launcher page, which sends the browser to `/auth` with the token.
  `/auth` sets an `HttpOnly`, `SameSite=Strict` cookie that holds the token.
- Every other request needs that cookie, compared in constant time.
- Every request needs the Host `127.0.0.1:<port>`, and every POST an Origin equal to the server's own.
- Every response forbids caching and content-type guessing and sends no CORS header.
  Its Content-Security-Policy admits scripts, styles and requests of the server's own origin only,
  with no inline script, inline style or `eval`, and lets no page frame the server's pages.
- htmx is vendored and served by the server.

Bound: browsers send a cookie for `127.0.0.1` to every port of that host.
So a process of the same user that reads the state file, and a loopback listener the operator's browser visits,
can act as the operator.
A run's agent outside a tent is such a process.
Only tenting keeps a run's agent from the server, since a tented program reaches no loopback address
(see [the tent's network](tenter-network.md)).
The token also reaches the browser's history through the `/auth` URL.
A web page of another site cannot act as the operator.

The view runs only the verbs of its action table, with the arguments its checks let through,
and each verb keeps every refusal it has.
A process that holds the token runs each of them as the operator's own unnamed shell,
since a verb's child is started without the session variables, the strand name a run's agent may not set or read among them.

## URLs

| URL | Answers |
|---|---|
| `/auth?token=<token>&hub=<shortname>` | sets the token cookie and moves on to the hub |
| `/` | redirects to the first hub that can be read |
| `/h/<shortname>` | redirects to the hub's first layout whose name gives a URL segment |
| `/h/<shortname>/l/<layout>` | the page of one layout |
| `/h/<shortname>/s/<layout>.css` | the stylesheet that places the layout's tiles |
| `/h/<shortname>/p/<panel>?l=<layout>&w=<width>&h=<height>` | one panel at its tile's size |
| `/h/<shortname>/header` | the [header](#header) of the hub's pages |
| `/h/<shortname>/r/<slug>/<record>` | one record the run of `<slug>` wrote under its tracked `_lym/` directory, rendered from its markdown |
| `/static/<file>` | the served scripts and styles |
| `POST /h/<shortname>/autonomy` | sets the autonomy level of the hub's prime to the form field `level` |
| `POST /hubs` | takes a hub's path in the form field `path` |
| `POST /h/<shortname>/a/<action>` | runs one action on the item the form names |
| `POST /h/<shortname>/end` | ends the running action whose key the form field `key` holds |
| `GET /dev/version` | in [dev mode](#dev-mode) only, a digest of the names, sizes and modification times of the dev directory's files |

A shortname no hub reads, or a layout the hub does not have, answers 404.
A shortname that two hubs read answers 409,
and a hub or a layout that cannot be shown answers 422 with the cause.

## Dev mode

`lym view serve --dev <dir>` and `lym view open --dev <dir>` are for working on the view's own pages.
The server reads `templates/`, `static/` and `view.yaml` from that directory on each request,
in place of the copies built into it, and an open page reloads when a file there changes.
A link that leaves the directory, or that names an absolute path, is not followed.
The `layouts` of that `view.yaml` serve every hub, in place of each hub's `view.layouts`.
The header of every page marks dev mode, as a refusal page does.
A server that replaces itself with its new binary keeps the directory and its port.

`open` asked for another mode or another directory than the running server's ends that server first,
once no action is in flight, naming each action it waits for.
An open without `--dev` ends a dev-mode server the same way.
A named agent session waits only as long as its keep-warm cap, and `open` then refuses.
The old pages show the line naming `lym view open`.

Bound: whoever can write the directory, such as a run's agent editing its own worktree, tented or not,
serves script on the dev-mode server's origin, which the operator's browser runs with the cookie.
So a dev-mode server answers every POST but `/hubs` 403, and no action and no board write runs.
That script can still read every panel and carry it off by navigating the page, which the policy does not block.

A dev-mode server and a server without dev mode never share a port,
so a script left in an old dev-mode tab posts to the new server with a foreign Origin, which is refused,
and cannot frame its pages.
A hub path a dev-mode server takes is marked, unless the state file already holds it unmarked,
and a server without dev mode drops every marked path when it starts.
The next `lym view open` from that hub lists it again.

`--dev` is the operator's flag: a run agent's session is refused both verbs.

## Layouts

The layouts are the hub-wide `view.layouts` config, changed with `lym config view` from the prime.
A hub with no file of its own gets the shipped layout.
The top bar of a page has its layout tabs and one link per hub.

A layout has a `name` and `tiles`.
Its name, lower-cased, is its URL segment, of `a-z`, `0-9` and `-`, and differs from every earlier layout's.
A tile names a `panel`, its `col` and `row` counted from 0, and its `width` and `height` in cells of a grid of 12 columns.
A layout whose name gives no segment of its own has no tab, and the page of a layout that opens says why.
A layout is refused when it is opened if a tile has another key, names an unknown panel,
lies outside the grid or is smaller than its panel.
The other layouts still open.

The shipped `Now` layout tiles the inbox, the hubs, the gate runs and the farm.
The shipped `Runs` layout tiles the run list over the selected run's rows, halts and records.

## Header

Every layout's page shows its hub's header above the tiles, read again every 5 seconds:

- the hub's run counts by state, each a link to the run list of its `Runs` layout filtered to that state;
  these and the inbox's run links go to the layout named `Runs`, and stay plain text on a hub whose layouts have none;
- one square per gate slot, filled when held, the runs waiting for one, and whether the farm is up,
  which it is while the farm listener mirrors a queue;
- a dot for the dobby and for the orch of the prime and of each local beam, lit while it runs, with the beam count;
  a root-driven beam is counted and has no dots;
- a bar for each usage window of each account, with its used share and reset time, and no bar when no engine keeps accounts;
  a bar turns amber past 80 % and red at 100 % or while the account is blocked, and its tooltip then names the block's end;
- the count of inbox items the operator settles, linked to the hub's `Now` layout;
- the autonomy switch and the tenting switch.

When the facts of the prime cannot be read, the header shows why in place of the dots, the bars and the switches.

### Switches

The autonomy switch shows the prime's `beam.autonomy`, `off`, `halts` or `full`.
It writes the level as reed's autonomy buttons do, under the same lock, so a click on the level already set writes nothing.
A write that outlasts the request's wait shows as still running with the process id of its `lym config` child.
That child has no end action, so end the process if it hangs.
While it runs, a second write of the hub answers 422 naming the process id.

The tenting switch shows `shuttle.tenting`, `on` or `off`, and writes it in the hub's default layer,
so it is the whole hub's.
On a machine whose kernel cannot enforce tenter it shows a plain `n/a` and offers no write,
and a write posted from a page drawn earlier is refused.
While its write runs, the switch is disabled and offers the end action.

Both switches redraw from the setting, and a refusal shows under the switch.
Every setting the view writes carries a why naming the hub view.

## Panels

A panel refreshes itself every 5 seconds, and its filter is part of the page's URL.

| Panel | Smallest tile | Shows |
|---|---|---|
| `hubs` | 4×2 | every hub of the machine with its path, its run counts by state, one line per run in flight with halted runs in red, and the count of inbox items the operator settles, linked to the hub's `Now` layout; why a hub cannot be read; filters to the unreadable ones. A tile of two rows keeps one line per hub with its counts, drops the run lines and shows the path only on hover |
| `gate-runs` | 4×2 | the tier runs of every hub, waiting or running here or on the farm, and those that ended in the last 24 hours, with their progress; filters by state and hub. A tile of two rows shows only the runs in flight |
| `inbox` | 4×2 | the attention inbox of the page's hub, grouped by kind, oldest first; filters by kind. A tile smaller than 8×4 shows one line per item, which opens its kind in the full inbox |
| `farm` | 4×2 | the farm of the page's hub: up or down, its switches, its paired farm machines with their throttles, slots and holders, and its queue. A tile of two rows shows the state, the farm switch and one line per machine |
| `runs` | 6×2 | the runs of the page's hub: state, name, title, recipe, beam, row strip, current row, time at that row and owner machine; filters by state, in flight by default, by recipe and by beam, and sorts by a column, time at row by default. A tile narrower than the grid or of two rows drops title, beam and machine and folds the state filter into a picker |
| `run-rows` | 6×3 | the selected run's actions, its row strip, and one line per row it reached on a time axis from its start to now; the rows it has not reached. A tile smaller than 8×4 drops the time axis, folds all but the last four rows and folds the actions into a menu |
| `run-halts` | 4×2 | the selected run's halts, newest first, with class, settler and how each ended |
| `run-records` | 3×2 | the selected run's tracked records by kind, each opening as rendered markdown, and those a row of its recipe has yet to write, greyed with that row. A tile narrower than four columns shows one line per kind |

A run is read from this machine's records.
A run another machine owns is read from its pushed records only, as this machine last fetched them,
whether or not its task worktree stands here.
Its inbox line shows the owner and how long ago the records were pushed.
Its actions are disabled, with a tooltip that names the owner and `lym adopt`, which takes the run over to this machine.
Its parent asks, pull request, dobby notices and asking sessions are not read, so its halt is its one inbox item.

### Gate runs

A local run waiting for a slot or holding one is read from the hub's slot pool.
A holder's record counts only while its lock is held, so a crashed run's leftover record shows nothing.
A waiter shows its worktree, or its pid when an older `lym` wrote its queue ticket.
A farm run is read from the queue report the hub's farm listener mirrors, and shows only while the listener runs.
A farm run of another hub's worktree is left out, since that hub lists it.
A run whose wait moves between this machine and the farm shows once, as the farm's.
A run that ended is read from the hub's tier-run records; a carried tier and the build step ran no tier and are left out,
and a tier a failed build blocked shows as blocked.

A running tier run shows its elapsed time against its expected time, as a bar and as `elapsed / expected`.
A farm run's expected time is the one its caller sent the farm;
a local run's is the median of the past wall times of its tier and gate key that the gate's choice of machine reads.
A run past its expected time shows a full amber bar with its overrun, and one with no expected time its elapsed time alone.
A waiting run shows how long it has waited.

### Farm

The panel reads whether the farm is up from the hub's farm listener record.
While `gate.farm.enabled` is on and the farm is down, it shows why, with the way forward;
with no listener that is the hub's next `lym gate test`, or why the last listener's bind failed.
It lists each farm machine paired with the hub by the name `lym gate farm throttle status` lists.
A run of another hub's worktree, holding or waiting, shows without its name.
For a hub no farm machine is paired with, the panel says how to pair one and shows nothing else.

Each switch runs one `lym` verb in the hub's prime, under the [action](#actions) rules:

| Switch | Verb |
|---|---|
| throttle on a machine, for 1, 2, 4 or 8 hours | `lym gate farm throttle on <machine> --for <duration>` |
| throttle off a machine | `lym gate farm throttle off <machine>` |
| farm on or off | `lym config gate --set farm.enabled=<true\|false>` |
| placement, `auto` or `farm-first`, shown while the farm is on | `lym config beam --set gate_host=<placement>` |

Turning the farm off drains the hub's listener.
Turning it on starts none, which the hub's next `lym gate test` does.
The placement is the prime's `beam.gate_host`;
the panel lists the beams and tasks whose own value overrides it, or why that list cannot be read.
A switch redraws from the setting at the next refresh.
While its verb runs, it is disabled and offers the end action.

### Runs

The run panels show the run the page's `run` parameter names, which a click on a line of the run list sets.
The run list's filters and sort are the parameters `runs-state`, `runs-recipe`, `runs-beam` and `runs-sort`;
`runs-state` takes `in-flight`, `all` or one run state.
`in-flight` leaves out queued, parked, landed and cancelled runs.

A run's rows are those of its task worktree's recipe, read only where that worktree stands on this machine;
elsewhere the strip shows the rows the run reached.
A row's line shows its first start, the time from then to its last end, its latest outcome and its halts,
its folded repeats, the gate's re-prompt count of its latest gated call and the review round its findings reached.
Its bar holds its gate spans and a tick per halt, each with its facts as a tooltip.
A halt ends with the first later history entry that is no skipped row:
a goto, a resume that names who resumed it, or the run going on.
A halt with no such entry is open, unless the run is running again, which shows it as resumed.

A run's records are read from its task worktree:
the decision record and support log, the plan and its parts, each review round's findings, the friction notes
and the change description.
A record opens on a page of its own, rendered from its markdown by goldmark, which drops raw HTML.
A run another machine owns shows no records.

The title bar offers `pause` before or after a row, `resume`, `goto`, `decision` and `cancel`, which asks to confirm.
A button is disabled, with the refusal as its tooltip, in these cases of the run's state:
`resume` when the act rule refuses it;
`pause` and `goto` while the run has no loom run yet;
`goto` while the loom run is running, unless the run is parked, or once it is done;
and `decision` while `Discussion-Write` runs.
A refusal that depends on what is entered, such as of a decision once Code-Review has closed the scope,
shows when the verb answers.
Every action but `cancel` is disabled while the run's task worktree does not stand on this machine,
or its recipe rows do not read.

### Inbox

A landed, cancelled or queued run gives no item.

| Kind | Items |
|---|---|
| Halts you settle | halted runs whose settlement verdict, at the autonomy level of the run's own beam, is the operator's |
| Parent asks | asks of a run to its parent that wait for an answer, with the deadline, red under ten minutes away |
| Dobby notices | `driver-dead`, `quiet`, `api-error` and `usage-limit` notices whose episode still lasts, aged by the time since the run's notices last changed |
| Pull requests | runs whose pull request waits for the operator's word, read from the run's record with no GitHub call |
| Sessions asking | sessions of a run or of the hub's prime that wait on a dialog no one answers |
| Halts others settle | halted runs the orch or lym settles, in muted type, with `beam.halt_chase_min`; an awaiting run whose halt records no class shows as `waits`, with no chase time |

The count beside a hub in the `hubs` panel counts every item but the halts others settle.
A run is named in plain text, but on a dobby notice or a session asking, where it links to the run on the `Runs` layout.
A panel does not refresh while one of its forms holds something typed or picked.

## Actions

An inbox tile of at least 8×4 offers the first eight actions on its items, and the `run-rows` panel the `run-` ones on its run.
Each runs one `lym` verb as a child process.

| Action | Offered on | Verb | Runs in |
|---|---|---|---|
| `resume` | a halt you settle | `lym loom resume` | the run's task worktree |
| `circling-continue` | a review or budget escalation | `lym loom circling continue` | the run's task worktree |
| `circling-accept` | a review or budget escalation, or a run blocked at `Finalize` | `lym loom circling accept` | the run's task worktree |
| `goto` | a halt you settle, with a row of its recipe | `lym loom goto --to <row>` | the run's task worktree |
| `cancel` | a halt you settle | `lym batten cancel <slug>` | the hub's prime |
| `decision` | a halt you settle, with a title, decision and rationale | `lym loom decision add --by operator` | the run's task worktree |
| `answer` | a run's latest parent ask, satisfied or with findings | `lym loom parent-review answer` | the run's task worktree |
| `pr-continue` | a pull request | `lym loom pr-continue` | the run's task worktree |
| `run-pause` | the selected run, before or after a row of its recipe | `lym loom pause --by operator --before <row>` or `--after <row>` | the run's task worktree |
| `run-resume` | the selected run | `lym loom resume` | the run's task worktree |
| `run-goto` | the selected run, with a row of its recipe | `lym loom goto --to <row>` | the run's task worktree |
| `run-decision` | the selected run, with a title, decision and rationale | `lym loom decision add --by operator` | the run's task worktree |
| `run-cancel` | the selected run, once confirmed | `lym batten cancel <slug>` | the hub's prime |

`goto` leaves the run paused, so its item leaves the inbox; `lym loom resume` in the task worktree runs it on.
The other kinds of item offer no action.
An item leaves the inbox only when the record it is built from changes.
An action on a run another machine owns answers 422 with the tooltip's text and starts no child.

An argument the hub's records do not bear out, an empty text or a verb's refusal answers 422 and shows under the item.
While an item's child runs, its actions are disabled.
A request waits on the child for 10 seconds; past that the item shows the action as still running,
and the child runs on, so no write of the verb is cut.
A running item offers an end action, which ends that one child.
On Windows, where `lym` ends no process, it answers 422 naming the `taskkill` line that does.

While the server is closing, to restart onto its new binary or to stop, a new action answers 409,
naming the actions it waits for; take it again once the page refreshes.
