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
| `state.json` | the server's pid, token, port and the hub paths handed to it; readable by its owner alone |
| `server.lock` | held for as long as a server runs |
| `launcher.html` | the page that sends the browser to the server; readable by its owner alone |
| `server.log` | the log of every server `open` started |

It binds `127.0.0.1`, on the port its state file names when that port is free, otherwise on a free one.
A new server draws a new token and keeps each handed hub that still resolves.
When its binary is replaced, the server replaces itself with the new one and keeps its port and token,
so open pages go on refreshing.
It exits after 30 minutes with no request that carries the token, and on SIGINT or SIGTERM.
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

## URLs

| URL | Answers |
|---|---|
| `/auth?token=<token>&hub=<shortname>` | sets the token cookie and moves on to the hub |
| `/` | redirects to the first hub that can be read |
| `/h/<shortname>` | redirects to the hub's first layout whose name gives a URL segment |
| `/h/<shortname>/l/<layout>` | the page of one layout |
| `/h/<shortname>/s/<layout>.css` | the stylesheet that places the layout's tiles |
| `/h/<shortname>/p/<panel>?l=<layout>&w=<width>&h=<height>` | one panel at its tile's size |
| `/static/<file>` | the served scripts and styles |
| `POST /hubs` | takes a hub's path in the form field `path` |

A shortname no hub reads, or a layout the hub does not have, answers 404.
A shortname that two hubs read answers 409,
and a hub or a layout that cannot be shown answers 422 with the cause.

## Layouts

The layouts are the hub-wide `view.layouts` config, changed with `lym config view` from the prime.
A hub with no file of its own gets the shipped layout.
The header of a page has its layout tabs and one link per hub.

A layout has a `name` and `tiles`.
Its name, lower-cased, is its URL segment, of `a-z`, `0-9` and `-`, and differs from every earlier layout's.
A tile names a `panel`, its `col` and `row` counted from 0, and its `width` and `height` in cells of a grid of 12 columns.
A layout whose name gives no segment of its own has no tab, and the page of a layout that opens says why.
A layout is refused when it is opened if a tile has another key, names an unknown panel,
lies outside the grid or is smaller than its panel.
The other layouts still open.

The shipped `Now` layout tiles the inbox, the hubs and the gate runs.

## Panels

A panel refreshes itself every 5 seconds, and its filter is part of the page's URL.

| Panel | Smallest tile | Shows |
|---|---|---|
| `hubs` | 4×2 | every hub of the machine with its path, its run counts by state, one line per run in flight with halted runs in red, and the count of inbox items the operator settles, linked to the hub's `Now` layout; why a hub cannot be read; filters to the unreadable ones. A tile of two rows keeps one line per hub with its counts, drops the run lines and shows the path only on hover |
| `gate-runs` | 4×2 | the tier runs of every hub, waiting or running here or on the farm, and those that ended in the last 24 hours, with their progress; filters by state and hub. A tile of two rows shows only the runs in flight |
| `inbox` | 4×2 | the attention inbox of the page's hub, grouped by kind, oldest first; filters by kind. A tile smaller than 8×4 shows one line per item, which opens its kind in the full inbox |

A run is read from this machine's records.
A run another machine owns shows what this machine's copy of its records holds.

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
The items carry no actions yet, and a run is named in plain text.
