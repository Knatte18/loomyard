// Package boardserve serves a board to a browser page on the loopback interface.
//
// # Routes
//
// GET / serves the viewer page, boardengine.ViewerPage, under a Content-Security-Policy.
// The policy admits only the page's own inline script and style, by hash.
// GET /api/board serves the board's view projection and its revision.
// With after=<revision> equal to the current revision it is a long poll:
// it answers once the revision changes, and with "unchanged" once its bound passes or the server drains.
// POST /api/write applies one of the page's writes: create, edit, release, promote, draft and undraft.
// GET /file/<name> serves a design file or decision record the current projection names, as plain text.
//
// # Checks
//
// Every request must name the server's own 127.0.0.1 address as its Host, which stops DNS rebinding.
// The /api routes need the server's token as a bearer token, and the file route as its t query parameter.
// GET / needs none, since the page holds no board data.
// A write also needs a JSON content type, no foreign Origin and a bounded body.
// No response is cached or carries a CORS header.
//
// # Writes
//
// The package writes the board only through boardengine's exported Board methods,
// so the board's own write checks all run.
// Every write states the entry revision the page read, and a stale one writes nothing and answers the fresh entry.
// A create states that the entry does not exist.
// On top of the board's checks, release, draft and undraft take a task alone,
// and a release of an entry a run holds is refused.
// Holding the token lets a process write as the operator;
// the token and the loopback address bound that to the user's own processes.
//
// # Lifecycle
//
// A hub has at most one server: Run holds the server lock for as long as it takes connections,
// and a second Run returns ErrRunning without touching the first one's files.
// The state directory holds the lock and the log, which opens with the holder's pid.
// It also holds the state record with the server's pid, port and token.
// The launcher page there carries the token to a browser.
// The record and the launcher are readable by their owner alone.
// A record outlives its server, so a caller reads the lock for liveness and probes the port the record names.
// The server watches the board, so a change made by any writer wakes the waiting long polls.
// It has no stop verb: it exits when its binary is replaced or when no request has reached it for the idle bound.
// On the way out it first stops taking connections and releases the lock.
// It then answers the waiting long polls and lets every request in flight finish.
package boardserve
