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

## Panels

A panel refreshes itself every 5 seconds, and its filter is part of the page's URL.

| Panel | Smallest tile | Shows |
|---|---|---|
| `hubs` | 3×2 | every hub of the machine with its path, and why one cannot be read; filters to the unreadable ones |
