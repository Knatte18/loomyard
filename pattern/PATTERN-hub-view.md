# PATTERN-hub-view

Serving a browser page: only `lym view`'s one machine-wide loopback server, cookie token, own-origin CSP;
its actions run lym verbs as children from its action table, board writes in process. (test)

- No package but `internal/hubview` starts an HTTP server:
  `TestBrowserServer_OnlyTheHubViewStartsOne` in `cmd/lym`.
  Bound: it sees only the named constructors of `net/http`, so review must find a server built another way.
- Loopback, cookie token, Host and Origin checks, and a policy that admits the server's own origin alone:
  `TestServer` in `internal/hubview`.
- An action runs a lym verb as a child from `actionTable`, with checked arguments and no session variable:
  the action tests in `internal/hubview`, such as `TestCheckRunAction`.
- Board writes run in process through `Board.Expecting` and the board's exported methods, under the server's action hold:
  `TestBoardWrites` in `internal/hubview`.
- A setting is written by an action that runs `lym config` in the hub's prime,
  and only when the key's module marks it writable in its `ConfigSpec`: `TestCheckSettingAction` in `internal/hubview`.
  A list of keys in the view itself decides nothing.
  The farm panel's two switches are actions of their own.
- The one other write is `beam.autonomy` of the prime or of a local beam, written through the hub's own function.
  The operator's away is shown and never written.
  Review holds that no more writes are added.
