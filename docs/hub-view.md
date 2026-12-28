# The hub view

The hub view shows every hub of the machine in the browser, served by lym's own Go server.

## The server

One server runs per machine and user, whatever number of hubs the machine holds.

- `lym view open`, run from a worktree of a hub, starts the server when none runs,
  hands it that hub's path and opens the browser at the hub's first layout.
  An open that names a layout, such as the Board's, lands the browser on it instead;
  a hub whose `view.layouts` lacks that layout gets a refusal naming its first layout and `lym config view` to add one.
- `lym view serve` is the server.
  `open` starts it, so run it by hand only to watch it.
- `lym board open` is `lym view open` landing on the Board layout.

All three verbs are refused in a run agent's session.

The server keeps its files in the `hub-view` directory under the per-user lym state directory:

| File | Holds |
|---|---|
| `state.json` | the server's pid, token, port, the hub paths handed to it, how each item's latest action ended and the actions in flight; in [dev mode](#dev-mode) also the dev directory and the dev server's port, and always the ports dev-mode servers have bound; readable by its owner alone |
| `server.lock` | held for as long as a server runs |
| `launcher.html` | the page that sends the browser to the server; readable by its owner alone |
| `server.log` | the log of every server `open` started |

It binds `127.0.0.1`, on the port its state file names when that port is free, otherwise on a free one.
A newly started [dev-mode](#dev-mode) server takes a free one.
A new server draws a new token and keeps each handed hub that still resolves.
When its binary is replaced, the server replaces itself with the new one and keeps its port and token,
so open pages go on refreshing.
The port stays bound throughout, so no other process can take it.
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
A run's agent is such a process.
The token also reaches the browser's history through the `/auth` URL.
A web page of another site cannot act as the operator.

The view writes the board in its own process, beside the action table, through the [Board panel](#board-writes).
A process that holds the token can so create, change and release any board entry as the operator.
The bound is the one above: the token cookie, the Host check and the Origin check of every POST,
which run before the route.
A [dev-mode](#dev-mode) server answers the route 403.

Beside the `lym config` child of its [auto switches](#levels-and-switches),
the view runs only the verbs of its action table, with the arguments its checks let through,
and each verb keeps every refusal it has.
A process that holds the token runs each of them as the operator's own unnamed shell,
since a verb's child is started without the session variables,
the strand name among them, which a run's agent may not set or read.

Such a process can also write the hub's config through the [Settings panel](#settings),
but only the keys their modules mark as writable there.
A key whose value widens what an agent may reach or decide is shown only.
Two such keys have a switch of their own: `beam.autonomy` in the [header](#levels-and-switches)
and `gate.farm.enabled` in the [farm panel](#farm).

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
| `/h/<shortname>/b/<file>` | one design file or decision record the board's view lists, rendered from its markdown; any other name answers 404 and names the `Board` layout |
| `/static/<file>` | the served scripts and styles |
| `POST /h/<shortname>/autonomy` | sets `beam.autonomy` of the local beam in the form field `worktree`, or of the hub's prime when it is empty, to the field `level`: `off`, `on` or, for a beam, `inherit` |
| `POST /h/<shortname>/board/<op>` | one [board write](#board-writes) of the form posted, answered with the Board panel drawn anew; the query is the panel's own |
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
in place of the copies built into it,
and an open page reloads when a file there changes.
A link that leaves the directory, or that names an absolute path, is not followed.
The `layouts` of that `view.yaml` serve every hub, in place of each hub's `view.layouts`.
The header of every page marks dev mode, as a refusal page does.
A server that replaces itself with its new binary keeps the directory and its port.

`open` asked for another mode or another directory than the running server's ends that server first,
once no action is in flight, naming each action it waits for.
An open without `--dev` ends a dev-mode server the same way.
A named agent session waits only as long as its keep-warm cap,
and `open` then refuses.
The old pages show the line naming `lym view open`.

Bound: whoever can write the directory, such as a run's agent editing its own worktree,
serves script on the dev-mode server's origin, which the operator's browser runs with the cookie.
So a dev-mode server answers every POST but `/hubs` 403,
and no action and no board write runs.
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
The top bar of a page has its layout tabs and the hub's name;
the `Hubs` layout links to the other hubs.

A layout has a `name` and `tiles`.
Its name, lower-cased, is its URL segment, of `a-z`, `0-9` and `-`, and differs from every earlier layout's.
A tile names a `panel`, its `col` and `row` counted from 0,
and its `width` and `height` in cells of a grid of 12 columns.
A layout whose name gives no segment of its own has no tab,
and the page of a layout that opens says why.
A layout is refused when it is opened if a tile has another key, names an unknown panel,
lies outside the grid or is smaller than its panel.
A tile that names a panel the view no longer has is refused with a text that says the panel is gone.
The other layouts still open.

The shipped `Now` layout says what of this hub needs the operator and what is going on:
the inbox first, then the run list, then the gate runs and the farm.
The shipped `Runs` layout tiles the run list over the selected run's rows, halts and records.
The shipped `Board` layout tiles the board panel over the whole grid, and the shipped `Hubs` layout the hubs panel.
The shipped `Settings` layout tiles the settings panel over the whole grid.
A hub with a `view.yaml` of its own keeps its own list, so it adds a layout it lacks, such as `Settings`, itself.

## Header

Every layout's page shows its hub's header above the tiles, read again every 5 seconds:

- the hub's run counts by state, each a link to the run list of its `Runs` layout filtered to that state;
  these and the inbox's run links go to the layout named `Runs`, and stay plain text on a hub whose layouts have none;
- one square per gate slot, filled when held, the runs waiting for one,
  and the farm's state as the [farm panel](#farm) reads it;
- the beam count, and for the prime and each local beam a dot for its dobby and for its orch, lit while it runs,
  with its [level and auto switch](#levels-and-switches);
  a root-driven beam has no orch of its own, so it is counted and shows none of these;
- a bar for each usage window of each account, with its used share and reset time,
  and no bar when no engine keeps accounts;
  a bar turns amber past 80 % and red at 100 % or while the account is blocked,
  and its tooltip then names the block's end;
- the count of inbox items the operator settles, linked to the hub's `Now` layout.

When the facts of the prime and its beams cannot be read, the header shows why in place of the dots, the levels, the bars and the switches.

### Levels and switches

Every button of the view has one dark style.
The chosen button of a switch, the farm's included, is filled blue and leads with a check mark.

The prime and each local beam with an orch show their level, manual, auto or full auto,
which `lym board policy levels` explains.
Beside it stand the auto and the away it follows from:
an inherited auto names the beam, project or prime it comes from, and an inherited away is marked as inherited.
An auto or away that does not read says so, and the level is left out when it depends on it.

The auto switch sets the worktree's `beam.autonomy` to `off` or `on`.
A beam's switch also has `inherit`, which takes the beam's own value away.
The view sets no away, since `lym slack away` and `lym slack inherit` are for the operator's own terminal:
a tooltip on the away names the commands.
So a worktree goes to full auto in the view only while the operator is already away from it.

A switch writes as the `auto` toggle of reed's bar does, under the same lock,
so a click on the value already set writes nothing.
A write that outlasts the request's wait shows as still running with the process id of its `lym config` child.
That child has no end action, so end the process if it hangs.
While it runs, a second write of the same switch answers 422 naming the process id.

A switch redraws from the setting,
and a refusal shows beside it.
Every setting the view writes carries a why naming the hub view.

## Panels

A panel refreshes itself every 5 seconds,
and its filter is part of the page's URL.

| Panel | Smallest tile | Shows |
|---|---|---|
| `hubs` | 4×2 | every hub of the machine as one row: its name, linked to its page and with its path on hover, its runs in flight, the halted ones among them, the count of inbox items the operator settles, linked to the hub's `Now` layout, and the [level](#levels-and-switches) of its prime; why a hub or its runs cannot be read, in place of the figures; filters to the unreadable ones |
| `gate-runs` | 4×2 | the tier runs of the page's hub, waiting or running here or on the farm, with their progress, and the gate failures that still stand; on every hub's page, one group of the runs this machine runs for its peers; filters by state, where `ended` lists every run that ended, newest first. A tile of two rows shows only the runs in flight |
| `inbox` | 4×2 | the attention inbox of the page's hub, grouped by kind, oldest first; filters by kind. A tile smaller than 8×4 shows one line per item, which filters the tile to its kind |
| `farm` | 4×2 | the farm of the page's hub: up, idle or down, its switches, its queue, and every farm machine of this machine, with its throttle when paired with the hub and how to pair it when not; the connected farm's slots, holders, threads, disk and RAM root; where the hub asks a farm to keep its files; below them this machine's peers with their links. A tile of two rows shows the state, the farm switch, one line per machine and one line per peer |
| `runs` | 6×2 | the runs of the page's hub: state, name, title, recipe, beam, row strip, current row, time at that row and owner machine; filters by state, in flight by default, by recipe and by beam, and sorts by a column, time at row by default. A tile narrower than the grid or of two rows drops title, beam and machine and folds the state filter into a picker |
| `run-rows` | 6×3 | the selected run's actions, its row strip, and one line per row it reached on a time axis from its start to now; the rows it has not reached. A tile smaller than 8×4 drops the time axis, folds all but the last four rows and folds the actions into a menu |
| `run-halts` | 4×2 | the selected run's halts, newest first, with class, settler and how each ended |
| `run-records` | 3×2 | the selected run's tracked records by kind, each opening as rendered markdown, and those a row of its recipe has yet to write, greyed with that row. A tile narrower than four columns shows one line per kind |
| `board` | 6×4 | the page hub's board as [one table](#board): a heading row per open project in README order, with the root's own entries last, and one line per entry with the same columns; filters by state, where done entries are hidden by default, and by type. A tile of the full grid width grows with its rows, and a narrower one scrolls by itself; it also writes the board, see [Board writes](#board-writes) |
| `settings` | 6×4 | the [settings](#settings) of the page's hub, by config module, with a search and a filter of the changed keys over every module; it also sets them |

A run is read from this machine's records.
A slug that has a seed left there and that no run holds is in neither the counts nor the run list.
A run another machine owns is read from its pushed records, as this machine last fetched them,
whether or not its task worktree stands here.
When those do not read or hold no child run, this machine's copy shows.
Its inbox line shows the owner and how long ago the records were pushed.
Its actions are disabled, with a tooltip that names the owner and `lym adopt`, which takes the run over to this machine.
Its parent asks, pull request, dobby notices and asking sessions are not read, so its halt is its one inbox item.

The `runs` panel shows a running run with an asking session as `waits on a dialog`,
and so does the current row of the run's row table;
the counts, the filters and the sort still take it as `running`.

### Gate runs

A local run waiting for a slot or holding one is read from the hub's slot pool.
A holder's record counts only while its lock is held, so a crashed run's leftover record shows nothing.
A waiter shows its worktree, or its pid when an older `lym` wrote its queue ticket.
A farm run is read from the queue report the hub's farm listener mirrors, and shows only while the listener runs.
A farm run of another hub's worktree is left out, since that hub lists it.
A run whose wait moves between this machine and the farm shows once, as the farm's.
A run that ended is read from the hub's tier-run records;
a carried tier and the build step ran no tier and are left out,
and a tier a failed build blocked shows as blocked.

With no filter, the panel shows of the ended runs only the failures that still stand, however old.
A failure stands while the latest gate call of its worktree, tier and gate key failed that tier.
A later pass of the three clears it, a carried one included,
and so does the removal of the worktree.
A call with no `--gate` is no run of a gate, and neither is one whose words after `--` pick the tests,
one whose targets name a pytest test by its node id or a vitest test by its file and line,
or one that runs `--copies` over targets:
its failure never stands, and its pass clears none.
Without `--copies`, a call over whole packages named by hand as targets counts as a run of its gate key.
A record from before `lym` marked such calls counts by its gate key alone.
A cancelled run and one with no verdict change nothing.
The `ended` filter lists every ended run on record, those included, in pages the `gate-page` parameter counts from 1.

A running tier run shows its elapsed time against its expected time, as a bar and as `elapsed / expected`.
A farm run's expected time is the one its caller sent the farm;
a local run's is the median of the past wall times of its tier and gate key that the gate's choice of machine reads.
A run past its expected time shows a full amber bar with its overrun,
and one with no expected time its elapsed time alone.
A waiting run shows how long it has waited.

The runs this machine runs for its peers belong to no hub here.
Every hub's page therefore shows them, as one group below its own.
Each is labelled with the sending machine and its hub,
and its expected time is the one its sender named.
They are read from the farm server's status record, the one `lym farm watch` shows, and only while that server lives.

### Farm

The panel reads the farm's state from the hub's farm listener record.
The farm is idle while no listener runs, which the hub's next `lym gate test` starts.
It is down while a listener runs and its farm takes no run, or when the last listener's bind failed,
and up otherwise.
While `gate.farm.enabled` is on, an idle farm says the next `lym gate test` starts its listener,
and a down farm shows why, with the way forward.
The slots and holders it shows are those of this hub's peer:
the slots it can take now and the runs of its own that hold them.
Under the connected machine it shows what the farm last reported of itself, leaving out what the farm does not report:
its hardware threads, what its disk root holds against its bound with the disk's free space,
and its RAM root's free space with the bound on the caches there.
These are the `disk_root` and `ram_root` of `lym gate status`.
It shows `gate.farm.storage`, where the hub asks a farm to keep its files: `disk` or `ram`.
A farm machine that allows no disk keeps them in RAM all the same, and then reports no disk root.
It lists every farm machine of this machine by its machine name.
A machine not paired with the hub shows how the hub becomes paired with it,
and one whose record does not read shows why.
A run of another hub's worktree, holding or waiting, shows without its name.
For a hub no farm machine is paired with, the panel shows its machines alone, with no state or switch.
For a machine with no farm machine, it says how to pair one and shows no state or switch.
Below these, every hub's panel lists the peers of this machine's peer record:
whether each is linked now, directly or through which machine, or why not where a cause is known,
whether mail goes over the link,
whether it farms for this machine, and as which user,
whether this machine farms for it, and then whether it may send runs here,
and the pool of run slots they share.
The link is the one the peer service last recorded, as in `lym peer list`, which also names the way forward.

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
On a layout with none of them, such as `Now`, the click opens the run on the `Runs` layout when the hub has one.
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
the decision record and support log, the plan and its parts, each review round's findings, the friction notes,
the change description and the dossier.
A record opens on a page of its own, rendered from its markdown by goldmark, which drops raw HTML.
A run another machine owns shows no records.

The title bar offers `pause` before or after a row, `resume`, `goto`, `decision` and `cancel`, which asks to confirm.
A button is disabled, with the refusal as its tooltip, in these cases of the run's state:
`resume` when the act rule refuses it;
`pause` and `goto` while the run has no loom run yet;
`goto` while the loom run is running, unless the run is parked, or once it is done;
and `decision` while `Discussion-Write` or `Goal-Approval` runs.
A refusal that depends on what is entered, such as of a decision once Code-Review has closed the scope,
shows when the verb answers.
Every action but `cancel` is disabled while the run's task worktree does not stand on this machine,
or its recipe rows do not read.

### Board

The panel reads the hub's board as a write would see it, and shows why when it does not read.
The whole board is one table, whose column heads stay visible while the page scrolls.
In a tile narrower than the grid, they stay visible while the tile scrolls.
Every entry takes one line of it, and a cell too long for its column is cut and shown whole on hover:

| Column | Shows |
|---|---|
| Handle | the entry's handle |
| Type | its first type label; `action` for an action and `project` for a done project |
| Title | its title |
| State | one word, and for a task a run holds also the recipe row it is at, which links to the run on the `Runs` layout when the hub has that layout |
| Waits on | the handles of what it still waits on |
| Recipe | a task's recipe, with its profile |
| Revised | how long ago it was revised |
| Actions | its next step and the `⋯` menu, see [Board writes](#board-writes) |

The state is the first of these that fits:

| State | Entry |
|---|---|
| `done` | a done one |
| the run's state, such as `running` or `halted` | a task a run holds, or an action whose script runs |
| `parked` | a parked one, greyed, with the park reason on hover |
| the stored status, such as `draft` or `failed` | one with any other status |
| when it files next | a chore; the filter names it `scheduled` |
| `waiting` | one that waits on another |
| `ready` | every other one |

A project is a heading row that a click folds, with its handle and title, the count of its open members,
a beam mark, its lane, a park mark and, for a goal project, where its goal stands.
The rows under it stand in the order of the README's sections, with the done ones last.
The root's own entries come last on the board, the actions first among them.
A done project is a row of the project it stands under, with its goal mark after its title.

A click on a row opens the entry's detail under it:
its brief, slug, labels, priority, status, park reason, owner, account, age and other facts,
its place in the release queue with the buttons that move it, its body,
and the links to its design file and decision record, which open at `/h/<shortname>/b/<file>`.
An action's detail also has its script, what waits on it, with each task whose landing it holds marked as in `T4 (held)`,
and how the last run of the script ended: the commit it ran at, when it settled and why it failed.
The `details` link of a project's heading opens its brief, facts and design file link.
For a goal project that detail also holds the goal, the count of the checks passed, each check with its latest answer
and what is used of the budget, or what is wrong with a goal form that cannot be read.

Above the table, the state filter offers the states the board holds,
and the type filter the types of the entries the state filter shows.
An entry matches each of its type labels.
With none picked, the table shows every entry that is not done and every open project.
The state `all` adds the done entries.
One state or one type shows only the entries that match and the projects that hold any.
An entry whose form is open, or that a write just changed, shows whatever the filter.

The parameters `board-state` and `board-type` hold the filters;
`board-state` takes a state or `all`.
`board-fold` holds the slugs of the folded projects
and `board-open` those of the expanded entries and projects, comma-separated.
The links swap the panel alone and push the page's URL, so the scroll place and the state stay.

#### Board writes

The panel writes the board in the server's own process.
Each write is one call of the board, run on a board that expects the entry revision the form was opened on,
so the board checks it under its write lock and every rule of its own runs:
the run lock, labels, parks and task creation.
`POST /h/<shortname>/board/<op>` takes a form, and its query is the panel's own,
so the answer is the panel as the page shows it.
A form over 1 MiB answers 422 naming the cap.

| Op | Board call | Form |
|---|---|---|
| `create` | upsert | kind, type, title, slug, project, brief; labels, body, depends_on |
| `edit` | upsert | any of title, brief, body, labels, type, project, depends_on, and priority for a note |
| `release`, `draft` | set status | none |
| `promote` | promote | none |
| `queue` | move in queue | `place` of `first`, `last`, `before` or `after`, with `anchor` for the last two |
| `park` | upsert | `reason`, which parks the entry itself, or `parking`, a parked project to stand under |
| `unpark` | upsert | none |
| `priority` | upsert | `priority` |
| `remove` | remove | none |

Every op but `create` carries the entry's `slug` and `revision`.
A release of a task a run holds, a status write on a note,
a draft of a task with a status and a promote of a task are refused.
`release` and `draft` take an action too,
and `remove` takes an action alone.
A release from the panel is the operator's own, so it also releases an action whose script has `operator_release`.
The panel creates no action and changes no action's script or `holds`;
`lym board upsert` does all three.
A `release` of a task with no status answers that nothing is to be released.
An edit sends only the fields changed since the form was opened, and refuses an edit that changes none:
beside each field the form posts `was-<field>`, a digest of the value the field opened with.
A field absent from the form is not sent,
and a field present and empty clears it.
A `type` swaps the type label and keeps the other labels.

The forms open from the page's `board-form` parameter: `new`, or `<kind>:<slug>` of `edit`, `labels`, `type`, `project`,
`after`, `park`, `queue` or `priority`.
A row ends with its next step, `Unpark`, `Release`, `Draft` or `Promote`,
and a `⋯` menu with the other forms and steps and `Copy slug`.
`Release` is disabled while the project the task stands under is parked.
A task a run holds offers `Edit…`, `Labels…` and `Copy slug`, and a done entry `Copy slug` alone.
An action offers `Unpark`, `Release` or `Draft`, `Edit…`, `After…`, `Park…` with a reason, `Remove` and `Copy slug`;
one whose script runs offers `Edit…` and `Copy slug`.
A released task that is no front task has the buttons `first`, `up`, `down` and `last` in its detail,
and `Queue before…` in its menu.
A [dev-mode](#dev-mode) panel draws no write control.

Answers:

- A write that landed answers 200, with the form closed, a created entry expanded, and the entry marked as just written.
- A stale refusal answers 409 with the fresh entry beside the edit.
  The form takes the fresh revision and offers `save over it`, which sends the operator's changed fields alone,
  and `drop my edit`.
  An entry removed in the meantime shows the edit with no save.
- A `create` on a slug an entry holds answers 409
  in a create form that asks for another slug and links to the existing entry.
- Any other refusal answers 422, with the posted text kept under it.
  A board that cannot be read before the write answers 422 with nothing written
  and the posted text in a form that sends it again.
  A board that cannot be read after a landed write answers 200 saying that it landed.

A write runs between the server's begin and end of an action, so no restart, idle exit or stop cuts it.
A closing server answers 409 and keeps the text in the form.

A refresh of a panel waits while a form of it holds a draft, a message stays, a `⋯` menu or a folded text is open
or a field has the focus.
A draft is a field that differs from the value it was drawn with,
and a form drawn from refused text always counts.
A link or filter that would replace the panel, or a page that holds it,
asks to confirm while a form other than the one sent holds a draft.
A message has a `dismiss` link.
The slug of a new entry follows its title until it is edited by hand.

### Settings

The panel has a menu with one entry per config module and shows the keys of the chosen one.
It opens on `Common`, the few keys of several modules an operator changes from day to day.
Each module's `ConfigSpec` names its common keys.

A key stands with its explanation from the module's template, its value and the layer the value comes from:
`template` for the shipped value, `default` for the hub's own file, `machine` for this machine's override.
Keys in a row with the same explanation show it once.
The value is the hub's own, as its file spells it;
one that holds an environment marker also shows what it reads as.
The value of a beam or a task is neither shown nor set here,
and a key the prime's own local layer overrides says so.
A module whose config does not read shows why.

A value that differs from the shipped one is marked `changed` and shows the shipped one.
The button beside it takes the value away: `back to shipped`, or `drop this machine's value` for one of the machine layer,
which leaves the hub's.
An entry the operator named, such as a batch profile, has no shipped value, and its button is `remove`.

The search takes words that a key's name or explanation must all hold.
The search and the filter of the changed keys look through every module, and combine.
Picking a module clears both.
The parameters `settings-module`, `settings-search` and `settings-changed` hold them.

A write is an [action](#actions) that runs `lym config` in the hub's prime, so every check and refusal of that verb holds.
It writes the machine layer when the value comes from there, else the hub's file.
A list is written as `[a, b]` and a mapping as `{a: b}`, each on one line.

A key is writable here only when its module marks it so in its `ConfigSpec`;
[Classifying a key](../pattern/PATTERN-config-layers.md#classifying-a-key) says which are.
Every other key is marked `shown only` and names the command that sets it in a shell.
Among these are every guard key and every key that names a command or a script,
the review budgets, whose 0 runs no review round, the keys that skip a review round, the regression check, the guard pass, the no-change check,
the goal approval or an ask to the run's parent,
the reviewer of a change description,
the trust between hubs and machines, the run profiles, and any model alias the operator added.
A new entry of a map the operator names the entries of, such as a batch profile, is also added in a shell.

### Inbox

A landed, cancelled or queued run gives no item.

| Kind | Items |
|---|---|
| Halts you settle | halted runs whose settlement verdict, at the autonomy level of the run's own beam, is the operator's |
| Parent asks | asks of a run to its parent that wait for an answer, with the deadline, red under ten minutes away |
| Dobby notices | `driver-dead`, `quiet`, `api-error` and `usage-limit` notices whose episode still lasts, aged by the time since the run's notices last changed |
| Pull requests | runs whose pull request waits for the operator's word, read from the run's record with no GitHub call |
| Sessions asking | sessions of a run or of the hub's prime that ask a question no one has answered; a session idle at its prompt asks nothing |
| Halts others settle | halted runs the orch or lym settles, in muted type, with `beam.halt_chase_min`; an awaiting run whose halt records no class shows as `waits`, with no chase time |

The inbox count of a hub in the `hubs` panel counts every item but the halts others settle.
A run is named in plain text, but on a dobby notice or a session asking, where it links to the run on the `Runs` layout.
A panel does not refresh while one of its forms holds something typed or picked.

## Actions

An inbox tile of at least 8×4 offers the actions above the `run-` ones on its items,
the `run-rows` panel the `run-` ones on its run,
and the `settings` panel the `setting-` ones on its keys.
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
| `open-pane` | a session asking | `lym reed window .`, a terminal window on the session's worktree | the run's task worktree, or the hub's prime for a session of the prime |
| `run-pause` | the selected run, before or after a row of its recipe | `lym loom pause --by operator --before <row>` or `--after <row>` | the run's task worktree |
| `run-resume` | the selected run | `lym loom resume` | the run's task worktree |
| `run-goto` | the selected run, with a row of its recipe | `lym loom goto --to <row>` | the run's task worktree |
| `run-decision` | the selected run, with a title, decision and rationale | `lym loom decision add --by operator` | the run's task worktree |
| `run-cancel` | the selected run, once confirmed | `lym batten cancel <slug>` | the hub's prime |
| `setting-set` | a key that is writable here | `lym config <module> --set <key>=<value>` | the hub's prime |
| `setting-reset` | such a key with a value to take away | `lym config <module> --unset <key>`, or `--set` with the shipped value in `models` | the hub's prime |

`goto` leaves the run paused, so its item leaves the inbox;
`lym loom resume` in the task worktree runs it on.
The other kinds of item offer no action.
An item leaves the inbox only when the record it is built from changes.
An action on a run another machine owns answers 422 with the tooltip's text and starts no child.

An argument the hub's records do not bear out, an empty text or a verb's refusal answers 422 and shows under the item.
While an item's child runs, its actions are disabled.
A request waits on the child for 10 seconds;
past that the item shows the action as still running,
and the child runs on, so no write of the verb is cut.
A running item offers an end action, which ends that one child.
On Windows, where `lym` ends no process, it answers 422 naming the `taskkill` line that does.

While the server is closing, to restart onto its new binary or to stop, a new action answers 409,
naming the actions it waits for;
take it again once the page refreshes.
