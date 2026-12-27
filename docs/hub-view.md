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

Beside the `lym config` child of its [autonomy switch](#switches),
the view runs only the verbs of its action table, with the arguments its checks let through,
and each verb keeps every refusal it has.
A process that holds the token runs each of them as the operator's own unnamed shell,
since a verb's child is started without the session variables,
the strand name among them, which a run's agent may not set or read.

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
| `POST /h/<shortname>/autonomy` | sets the autonomy level of the hub's prime to the form field `level` |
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
The top bar of a page has its layout tabs and one link per hub.

A layout has a `name` and `tiles`.
Its name, lower-cased, is its URL segment, of `a-z`, `0-9` and `-`, and differs from every earlier layout's.
A tile names a `panel`, its `col` and `row` counted from 0,
and its `width` and `height` in cells of a grid of 12 columns.
A layout whose name gives no segment of its own has no tab,
and the page of a layout that opens says why.
A layout is refused when it is opened if a tile has another key, names an unknown panel,
lies outside the grid or is smaller than its panel.
The other layouts still open.

The shipped `Now` layout tiles the inbox, the hubs, the gate runs and the farm.
The shipped `Runs` layout tiles the run list over the selected run's rows, halts and records.
The shipped `Board` layout tiles the board panel over the whole grid.
The shipped `Cost` layout tiles the daily cost chart beside the costs of the runs in flight,
over the landed runs beside the breakdown of the one selected.
A hub with a `view.yaml` of its own keeps its own list, so it adds `Board` and `Cost` itself.

## Header

Every layout's page shows its hub's header above the tiles, read again every 5 seconds:

- the hub's run counts by state, each a link to the run list of its `Runs` layout filtered to that state;
  these and the inbox's run links go to the layout named `Runs`, and stay plain text on a hub whose layouts have none;
- one square per gate slot, filled when held, the runs waiting for one,
  and the farm's state as the [farm panel](#farm) reads it;
- a dot for the dobby and for the orch of the prime and of each local beam, lit while it runs, with the beam count;
  a root-driven beam is counted and has no dots;
- a bar for each usage window of each account, with its used share and reset time,
  and no bar when no engine keeps accounts;
  a bar turns amber past 80 % and red at 100 % or while the account is blocked,
  and its tooltip then names the block's end;
- the count of inbox items the operator settles, linked to the hub's `Now` layout;
- the autonomy switch.

When the facts of the prime cannot be read, the header shows why in place of the dots, the bars and the switches.

### Switches

The autonomy switch shows the prime's `beam.autonomy`, `off` or `on`.
It writes the level as the `auto` toggle of reed's bar does, under the same lock,
so a click on the level already set writes nothing.
A write that outlasts the request's wait shows as still running with the process id of its `lym config` child.
That child has no end action, so end the process if it hangs.
While it runs, a second write of the hub answers 422 naming the process id.

The switch redraws from the setting,
and a refusal shows under it.
Every setting the view writes carries a why naming the hub view.

## Panels

A panel refreshes itself every 5 seconds,
and its filter is part of the page's URL.

| Panel | Smallest tile | Shows |
|---|---|---|
| `hubs` | 4×2 | every hub of the machine with its path, its run counts by state, one line per run in flight with halted runs in red, and the count of inbox items the operator settles, linked to the hub's `Now` layout; why a hub cannot be read; filters to the unreadable ones. A tile of two rows keeps one line per hub with its counts, drops the run lines and shows the path only on hover |
| `gate-runs` | 4×2 | the tier runs of the page's hub, waiting or running here or on the farm, and up to ten that ended in the last two hours, failed and blocked ones first and then the latest, with their progress; on every hub's page, one group of the runs this machine runs for its peers; filters by state. A tile of two rows shows only the runs in flight |
| `inbox` | 4×2 | the attention inbox of the page's hub, grouped by kind, oldest first; filters by kind. A tile smaller than 8×4 shows one line per item, which filters the tile to its kind |
| `farm` | 4×2 | the farm of the page's hub: up, idle or down, its switches, its queue, and every farm machine of this machine, with its throttle when paired with the hub and how to pair it when not; the connected farm's slots and holders; below them this machine's peers. A tile of two rows shows the state, the farm switch, one line per machine and one line per peer |
| `runs` | 6×2 | the runs of the page's hub: state, name, title, recipe, beam, row strip, current row, time at that row and owner machine; filters by state, in flight by default, by recipe and by beam, and sorts by a column, time at row by default. A tile narrower than the grid or of two rows drops title, beam and machine and folds the state filter into a picker |
| `run-rows` | 6×3 | the selected run's actions, its row strip, and one line per row it reached on a time axis from its start to now; the rows it has not reached. A tile smaller than 8×4 drops the time axis, folds all but the last four rows and folds the actions into a menu |
| `run-halts` | 4×2 | the selected run's halts, newest first, with class, settler and how each ended |
| `run-records` | 3×2 | the selected run's tracked records by kind, each opening as rendered markdown, and those a row of its recipe has yet to write, greyed with that row. A tile narrower than four columns shows one line per kind |
| `board` | 6×4 | the page hub's actions in one table, then its open projects in README order, each under the project it stands in and the root's own entries last; a heading with the handle and title, the count of open members, the design file link, a beam mark, a goal mark, lane, age, owner and park, and the goal with its progress and the brief under it; one table per occupied section with that section's columns. A tile narrower than the grid or lower than six rows leaves out labels, recipe, owner, account, age and briefs; it also writes the board, see [Board writes](#board-writes) |
| `cost-daily` | 4×2 | one stacked bar per UTC day of the window, a model to each segment, a day with no session left empty; each bar's tooltip gives the date, the total and the split, and links to the page with the day selected; today's bar is faded and outlined; chips pick the window; the subtitle gives the sum and says costs are API list prices; the legend names the models, the sessions of unknown cost and the sessions with no day. A tile narrower than eight columns or lower than three rows leaves out the totals over the bars and the legend |
| `cost-live` | 3×2 | one line per run in flight, longest bar first, with its known cost so far and a dot while a session of the run lives; below them the window's sessions of unknown cost by engine and model, with their count and reason, each opening its sessions by run, row, role and day. A tile narrower than four columns or lower than three rows shows those sessions as their count alone |
| `cost-landed` | 5×2 | the window's landed runs, newest first: run, recipe and profile, landing time, cost, active hours, changed lines and dollars per 100 changed lines; a head sorts the table, a picker keeps one recipe, and the selected day keeps the runs landed on it, with a link that clears it; the subtitle gives the count and the sum of the known costs; a run costing more than 1.5 times the window's median per 100 lines is bold orange. A cost with a session of unknown cost shows its known sum with a `+`, and one with no known session a dash. A tile narrower than seven columns or lower than three rows leaves out recipe and lines and the picker |
| `cost-run` | 4×2 | the run the page selects: its slug, linked to the run on a hub with a `Runs` layout, known cost, sessions, active hours, changed lines and sessions of unknown cost; one line per row with a bar split into input, output, cache write and cache read tokens, each part's tooltip giving its count, the bar's length the row's share of the run's dearest row; a row opens its sessions by role, model, the four counts, cost and time. A tile narrower than five columns or lower than three rows leaves out the split and the sessions |

A run is read from this machine's records.
A run another machine owns is read from its pushed records, as this machine last fetched them,
whether or not its task worktree stands here.
When those do not read or hold no child run, this machine's copy shows.
Its inbox line shows the owner and how long ago the records were pushed.
Its actions are disabled, with a tooltip that names the owner and `lym adopt`, which takes the run over to this machine.
Its parent asks, pull request, dobby notices and asking sessions are not read, so its halt is its one inbox item.

The `hubs` and `runs` panels show a running run with an asking session as `waits on a dialog`,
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
It lists every farm machine of this machine by its machine name.
A machine not paired with the hub shows how the hub becomes paired with it,
and one whose record does not read shows why.
A run of another hub's worktree, holding or waiting, shows without its name.
For a hub no farm machine is paired with, the panel shows its machines alone, with no state or switch.
For a machine with no farm machine, it says how to pair one and shows no state or switch.
Below these, every hub's panel lists the peers of this machine's peer record:
whether each farms for this machine, and as which user, and whether this machine farms for it,
and the pool of run slots they share.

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
the decision record and support log, the plan and its parts, each review round's findings, the friction notes,
the change description and the dossier.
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

### Board

The panel reads the hub's board as a write would see it, and shows why when it does not read.
An open project's heading has the handle and title, the count of its open members, the link to its design file,
a beam mark, its lane, age, owner and park, and its brief under it.
A goal project's heading also has a mark that says where its goal stands.
Under the heading stand the goal, the count of the checks passed, each check with its latest answer
and what is used of the budget, or what is wrong with a goal form that cannot be read.
A folded project keeps the mark alone, and a done one has it after its title.
Below that stands one table for each section that holds an entry, with the columns of that section:

| Section | Columns |
|---|---|
| Running | handle, task, labels, slug, recipe and profile, at, owner, account, age and revised |
| Ready, Layer, Independent, Draft | handle, task, labels, slug, recipe and profile, after, queue, age and revised |
| note sections | handle, priority, note, labels, slug, after, age and revised |
| Chores, the last note section | handle, priority, note, when it files, labels, slug, after, age and revised |
| Done | handle, entry, slug, age and revised |
| Actions | handle, action, slug, script, after, waited on by, status, age and revised |

The Actions table stands above the projects and outside them all, and holds every action, done ones included.
Its status is one plain word: `draft`, `released`, `running`, `failed` or `done`.
Under the word stands how the last run of the script ended: the commit it ran at, when it settled and why it failed.
Its `waited on by` cell marks each task whose landing the action holds, as in `T4 (held)`.
A done project is a row of the Done section of the project it stands under.
A title leads with `draft` or `parked` as tags,
and a parked entry is greyed with its reason or the parking project under the title.
A note's brief is a bullet under its title, and its priority the letter `H` or `L`.
The slug links to the design file, and `Sketch` to the decision record, which open at `/h/<shortname>/b/<file>`.
A running task's `at` cell links to its run on the `Runs` layout when the hub has that layout.

The `board-fold` parameter holds the slugs of the folded projects
and `board-open` those of the expanded entries, comma-separated.
An expanded entry shows its brief, facts, file links and body.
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
A released task that is no front task has the buttons `first`, `up`, `down` and `last` in its queue cell,
and `Queue before…`.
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

A refresh of a panel waits while a form of it holds a draft, a message stays, a `⋯` menu is open
or a field has the focus.
A draft is a field that differs from the value it was drawn with,
and a form drawn from refused text always counts.
A link or filter that would replace the panel, or a page that holds it,
asks to confirm while a form other than the one sent holds a draft.
A message has a `dismiss` link.
The slug of a new entry follows its title until it is edited by hand.

### Costs

The cost panels read the cost report of the hub's prime, as `lym report cost` does, over a window of whole UTC days.
The page's `cost-days` picks the window, 7, 14, 30 or 90 days, 14 for any other value.
The window ends with today and opens at midnight UTC, so a window of 7 days is today and the six days before it.
A session falls on the UTC day it ended, or started when its record has no end,
and a session with neither has no day.
The panels count every session of every run, landed or not, and each run in flight by its sessions so far.
A run another machine owns is not counted live.
A run that has its archive tag is not shown as live, so a landing run shows no bar in `cost-live`.

A cost is the API list price of the session's messages.
A session whose engine prices no message, or whose model is not in the engine's price table, is of unknown cost.
It is counted with its reason and never drawn,
and a run's dollars are then only what is known.
A dot in `cost-live` marks a run with a session that still lives, whose cost is not yet recorded.

The report asks origin for archive tags, may fetch and walks the window's history, so the server keeps each answer.
A figure can be up to two minutes old, per hub and window;
a failed read is kept for 15 seconds.
The panels of one page wait for one read,
and while it runs an open page keeps what it shows.
When the costs do not read, each panel shows the cause with no chart.
`lym report cost` from the prime shows the same cause.

The page's `cost-day` selects a day,
and a click on the selected day clears it.
The page's `cost-unknown` opens the sessions of unknown cost of one engine and model, written `<engine>/<model>`.
The page's `cost-sort` picks the column the landed runs sort by, `landed` by default,
and `cost-recipe` keeps one recipe's runs.
The page's `cost-day` also keeps the landed runs of that day.
The page's `cost-run` selects a landed run by its archive tag, since a slug can land more than once,
and `cost-row` opens the sessions of one of its rows.
A tag outside the window shows a notice naming the window chips.

A session record holds a start and an end and no active time,
so a session's time is its span from start to end,
and a session with either missing shows a dash.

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

The count beside a hub in the `hubs` panel counts every item but the halts others settle.
A run is named in plain text, but on a dobby notice or a session asking, where it links to the run on the `Runs` layout.
A panel does not refresh while one of its forms holds something typed or picked.

## Actions

An inbox tile of at least 8×4 offers the actions above the `run-` ones on its items,
and the `run-rows` panel the `run-` ones on its run.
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
