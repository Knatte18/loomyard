// Package hubview is the engine of the hub view, a set of pages over every hub on the machine.
// The package is handed each hub, resolved, as a Hub value, and never resolves a hub's paths itself.
// The caller builds the readers, openers and setters a Hub carries.
//
// A page is a layout of tiles on a grid of 12 columns, and each tile shows a panel.
// A panel is one template and one handler.
// A lym process that serves no page holds no template and no markdown renderer.
// A panel states the smallest tile it fits and renders itself into a tile of a given size.
// Its filter and sort are read from the page's query.
//
// A run's records are found from the hub's prime.
// The hubs panel is one table of every hub: its runs in flight, its halted runs, its inbox count and its prime's level.
// InboxItems builds a hub's attention inbox from its runs, and OperatorCount counts the items the operator settles.
// The gate-runs panel lists the page hub's tier runs in flight and the gate failures no later run has cleared.
// Its filter lists every run that ended, newest first.
// The server decodes each run record once and holds the few fields the panel shows, so a refresh decodes only new ones.
// The header reads no run record.
// On every hub's page it adds one group of the runs this machine's farm server runs for its peers.
// Those belong to no hub here, so each is labelled with the sending machine and hub.
// The farm panel shows the page hub's farm: up, idle while no listener runs, or down, and its queue.
// It lists every farm machine of this machine with its throttle.
// Of the connected farm it shows the threads, the disk root and the RAM root, as far as the farm reports them.
// It also shows where the hub asks a farm to keep its files.
// Beside them it lists this machine's peers and the pool of run slots they share.
// Of each peer it says whether it farms for this machine and this machine for it.
// It also says whether the peer is linked now, which way and with mail.
// The panel's switches throttle a machine, turn the farm on or off and pick where tier runs go.
//
// The run list lists the page hub's runs, filtered by state, recipe and beam and sorted by a column.
// On a layout with no run panel, a line of the list opens its run on the Runs layout.
// The run panels show the run the page's run parameter selects.
// They show its row strip, its rows on a time axis with its actions, its halts and its tracked records.
// A written record opens as a page of its own, rendered from its markdown with no raw HTML let through.
//
// The Board layout's board panel is one table of the page hub's open projects and their entries.
// Every entry is one line with the same columns, filtered by state and type.
// A done entry shows only when asked for, unless it is an action with a failure.
// The filters, the folded projects and the expanded entries are part of the page's query, so a refresh keeps them.
// A design file, decision record or dossier report in the board's view opens as its own page, rendered from markdown.
//
// The board panel also writes the board, in the server's own process beside the action table.
// A write is POST /h/<shortname>/board/<op>.
// A write is held to the entry revision its form was opened on, and to the board's own checks.
// A write that landed answers the panel drawn anew.
// Only a field changed since the form opened is sent.
// Which form is open is part of the page's query, and a refresh of the panel waits while a form holds a draft.
//
// The Settings layout's settings panel shows the page hub's config one module at a time.
// It writes a key through the action table.
// A key whose module does not mark it as writable there is shown only.
//
// The Profiles layout's profiles panel is one table of the page hub's run profiles, a row each, and changes none of them.
// A cell says in plain words what the profile sets for one recipe.
// A review setting or darn outcome the profile leaves out shows as the hub's own.
// Below the table stand the hub's rules for choosing a profile, rendered from the text that holds them.
//
// Every layout's page has a header with the hub's run counts, gate slots and farm, dobbies and orchs.
// Each run count links to the run list filtered to its state.
// It also shows the account windows and the inbox count.
// Of the prime and of each local beam with an orch it shows the level, and whether its auto and away are inherited.
// A switch beside each sets the auto; the away is shown alone.
// These switches are the one write the server makes by calling its Hub rather than the action table.
//
// The inbox's items, the selected run, the farm panel's switches and the settings offer actions from a fixed table.
// Each action runs one lym verb as a child process, in the run's task worktree or the hub's prime.
// Every argument is checked against the hub's records,
// and every session variable is dropped from the child's environment.
// The child is registered as a run process.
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
// The listening socket stays open across the exec, so no other process can take the port in between.
// The new process inherits it as a descriptor that an environment variable names.
//
// In dev mode the server reads its templates, static files and layouts from a directory on each request,
// and an open page reloads when a file there changes.
// Whoever writes that directory serves script on the server's origin,
// so a dev-mode server takes no POST but the one that hands it a hub.
// It serves on a port that a server without dev mode never binds,
// and a server without dev mode drops the hubs a dev-mode one took.
//
// # What a change here keeps
//
// Every browser page is served by this one machine-wide loopback server:
// no other package starts an HTTP server.
// The test that holds this sees only the named constructors of net/http, so review must find a server built another way.
//
//   - The Content-Security-Policy admits the server's own origin alone.
//   - An action runs a lym verb as a child from the action table, with checked arguments and no session variable.
//   - A board write runs in process through Board.Expecting and the board's exported methods,
//     under the server's action hold.
//   - A setting is written by an action that runs `lym config` in the hub's prime,
//     and only when the key's module marks it writable in its ConfigSpec.
//     A list of keys in this package decides nothing.
//     The farm panel's two switches are actions of their own.
//   - The one other write is `beam.autonomy` of the prime or of a local beam.
//     Review holds that no more writes are added.
package hubview
