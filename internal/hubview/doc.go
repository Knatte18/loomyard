// Package hubview is the engine of the hub view, a set of pages over every hub on the machine.
// The CLI layer resolves each hub and hands it in as a Hub value,
// so the package is told its paths and never imports internal/lymcwd.
//
// A page is a layout of tiles on a grid of 12 columns, and each tile shows a panel.
// A panel is one template and one handler.
// It states the smallest tile it fits and renders itself into a tile of a given size.
// Its filter and sort are read from the page's query.
//
// A Hub carries a reader of its runs, which the CLI layer builds, since a run's records are found from the hub's prime.
// The hubs panel counts each hub's runs by state and lists those in flight.
// InboxItems builds a hub's attention inbox from its runs, and OperatorCount counts the items the operator settles.
// The gate-runs panel reads each hub's slot pool, farm listener record and tier-run records by the hub's path.
//
// Every page belongs to one hub, named by its shortname in the URL.
// A layout's page is at /h/<shortname>/l/<layout>, its stylesheet at /h/<shortname>/s/<layout>.css,
// and each of its tiles loads its panel from /h/<shortname>/p/<panel>.
//
// The server answers only the loopback Host of its own port.
// Its /auth route trades its token for an HttpOnly, Strict cookie that every other route needs.
// A write also needs the Origin of the server's own pages.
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
package hubview
