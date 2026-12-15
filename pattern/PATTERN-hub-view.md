# PATTERN-hub-view

A browser page of lym is served by one server, the hub view's, and what a page changes it changes through two routes only.

## Serving a browser page

Rule: Serving a browser page: only `lym view`'s one machine-wide loopback server, cookie token, own-origin CSP; its actions run lym verbs as children from its action table, board writes in process. (test)

Each clause below names what holds it.

- One server: no package but `internal/hubview` starts an HTTP server.
  `TestBrowserServer_OnlyTheHubViewStartsOne` in `cmd/lym` holds it.
- Loopback, cookie token, Host and Origin checks, and a policy that admits the server's own origin alone:
  `TestServer` in `internal/hubview` holds them.
- An action runs a lym verb as a child from `actionTable`, with checked arguments and no session variable:
  the action tests in `internal/hubview` hold it, such as `TestCheckRunAction`.
- Board writes run in process through `Board.Expecting` and the board's exported methods, under the server's action hold:
  `TestBoardWrites` in `internal/hubview` holds it.
- A setting written through the hub's own function, as the autonomy switch does, is the one other write.
  Review holds that no more are added.
- Bound: the scan sees the named constructors of `net/http` only, so a server built another way is review's to find.
