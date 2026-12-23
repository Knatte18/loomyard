// Package hubview is the engine of the hub view, a set of pages over every hub on the machine.
// The CLI layer resolves each hub and hands it in as a Hub value,
// so the package is told its paths and never imports internal/lymcwd.
//
// A page is a layout of tiles on a grid of 12 columns, and each tile shows a panel.
// A panel is one template and one handler.
// Each template, and the markdown renderer, is built at its first use, so a lym process that serves no page holds none.
// A panel states the smallest tile it fits and renders itself into a tile of a given size.
// Its filter and sort are read from the page's query.
//
// A Hub carries a reader of its runs, which the CLI layer builds, since a run's records are found from the hub's prime.
// The hubs panel counts each hub's runs by state and lists those in flight.
// InboxItems builds a hub's attention inbox from its runs, and OperatorCount counts the items the operator settles.
// The gate-runs panel reads the page hub's slot pool, farm listener record and tier-run records by the hub's path.
// It lists the runs in flight and the latest that ended, failed and blocked ones first.
// On every hub's page it adds one group of the runs this machine's farm server runs for its peers.
// Those belong to no hub here, so each is labelled with the sending machine and hub.
// A Hub carries a reader of them, which the CLI layer builds.
// The farm panel shows the page hub's farm: up, idle while no listener runs, or down, and its queue.
// It lists every farm machine of this machine, with the pair command for the hub on one not paired with it.
// Beside them it lists this machine's peers, with whether each farms for this machine and this machine for it,
// and the pool of run slots they share.
// A Hub carries a reader of its farm settings and machines, which the CLI layer builds.
// The panel's switches throttle a machine, turn the farm on or off and pick where tier runs go.
//
// The Runs layout's run list lists the page hub's runs, filtered by state, recipe and beam and sorted by a column.
// The run panels show the run the page's run parameter selects.
// They show its row strip, its rows on a time axis with its actions, its halts and its tracked records.
// A Hub carries a reader of a run's records, which the CLI layer builds.
// A written record opens as a page of its own, rendered from its markdown with no raw HTML let through.
//
// The Board layout's board panel shows the page hub's open projects and their entries, one table per occupied section.
// A Hub carries an opener of its board, which the CLI layer builds.
// Which projects are folded and which entries are expanded is part of the page's query, so a refresh keeps them.
// A design file or decision record the board's view lists opens as a page of its own, rendered from its markdown.
//
// The board panel also writes the board, in the server's own process beside the action table.
// A write is POST /h/<shortname>/board/<op>.
// It is one call of the board that expects the entry revision the form was opened on.
// The board checks that revision under its write lock, and its own rules all run.
// A write that landed answers the panel drawn anew, a stale refusal answers 409 with the fresh entry beside the edit,
// and any other refusal answers 422 with the posted text kept in its form.
// A form posts the opening digest of each field beside it, and only a field changed since the form opened is sent.
// Which form is open is part of the page's query, and a refresh of the panel waits while a form holds a draft.
//
// The Cost layout's daily panel draws the window's cost per UTC day as stacked bars, a model to each segment,
// and its live panel draws the cost so far of each run in flight beside the sessions of unknown cost.
// A Hub carries a reader of its costs, which the CLI layer builds, and a panel shows its cause when it does not read.
// Costs are API list prices, and a session of unknown cost is counted and never drawn.
// The window and the selected day are part of the page's query.
//
// Its landed panel lists the window's landed runs with their cost,
// and its run panel breaks the selected run's cost down by row.
// A run is selected by its archive tag, and the sort, recipe and opened row are part of the page's query.
// A session's time is its span from start to end, as its record holds no active time.
//
// Every layout's page has a header with the hub's run counts, gate slots and farm, dobbies and orchs.
// Each run count links to the run list filtered to its state.
// It also shows the account windows, the inbox count and the autonomy switch.
// A Hub carries a reader of the header's facts of its prime and a setter of its autonomy level.
// The CLI layer builds both.
// The autonomy switch is the one write the server makes by calling its Hub rather than the action table.
//
// The inbox's items, the selected run and the farm panel's switches offer actions from a fixed table.
// Each action runs one lym verb as a child process, in the run's task worktree or the hub's prime.
// Every argument is checked against the hub's records,
// and every session variable is dropped from the child's environment.
// The child is registered as a run process, and one goroutine waits on it until it ends.
// A request waits on it only up to a bound, and the item then shows the action as running and offers to end it.
// While any action is in flight the server neither replaces itself, exits when idle nor stops,
// and a closing server starts no new action.
//
// Every page belongs to one hub, named by its shortname in the URL.
// A layout's page is at /h/<shortname>/l/<layout>, its stylesheet at /h/<shortname>/s/<layout>.css,
// and each of its tiles loads its panel from /h/<shortname>/p/<panel>.
//
// The server answers only the loopback Host of its own port.
// Its /auth route trades its token for an HttpOnly, Strict cookie that every other route needs.
// It then moves on to the hub's page, or to the layout its query names.
// A layout the hub lacks is refused with the hub's first layout and where to add one.
// A write also needs the Origin of the server's own pages.
// A holder of the token can therefore change any board entry as the operator.
// Its Content-Security-Policy admits no inline script or style, so tiles are placed by a generated stylesheet.
// A browser sends a loopback cookie to every port.
// A process of the same user that can read the token can therefore act as the operator.
//
// One server runs per machine and user, held by a lock in its directory under the per-user state directory.
// Its owner-only state record there holds its process id, token, port and the hubs handed to it by path.
// A new server keeps the handed hubs that still pass their check.
// It keeps the port when it is free, and draws a new token.
// It exits once no authorized request has come within its idle bound.
// When its binary is replaced it replaces itself, and the new process keeps the port and token.
//
// In dev mode the server reads its templates, static files and layouts from a directory on each request,
// and an open page reloads when a file there changes.
// Whoever writes that directory serves script on the server's origin,
// so a dev-mode server takes no POST but the one that hands it a hub.
// It serves on a port that a server without dev mode never binds,
// and a server without dev mode drops the hubs a dev-mode one took.
package hubview
