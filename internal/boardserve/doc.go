// Package boardserve is the board's loopback HTTP server.
// It serves the viewer page, the board's view projection and its live changes to the operator's browser,
// and it applies the page's writes.
//
// # Routes
//
// GET / serves the embedded viewer page.
// Its Content-Security-Policy admits only the page's own inline script and style.
// GET /api/board answers the board's view projection and its revision.
// With after=<revision> equal to the current revision it waits, up to the long-poll bound, for the board to change.
// It then answers the new projection, or "unchanged" when the bound passes, the request ends or the server drains.
// GET /file/<name> serves a design file or decision record the projection names, as plain text.
// POST /api/write applies one of six writes: create, edit, release, promote, draft and undraft.
//
// # Checks
//
// Every request must carry the Host 127.0.0.1:<port>, which stops DNS rebinding.
// Every /api request needs the bearer token, and the file route the t query parameter, compared in constant time.
// A write also needs the JSON content type and a body within the cap.
// When it sends an Origin, that must be the server's own.
// Every response carries Cache-Control: no-store and X-Content-Type-Options: nosniff, and none carries a CORS header.
//
// # Writes
//
// A write goes through the board's own exported methods,
// so the run lock, the label rules and the task-creation rule all run.
// The server adds only the entry revision check under the write lock;
// the refusal to release a task a run holds; and the rule that release, draft and undraft take a task.
// A refusal that the entry changed or vanished answers 409 with the fresh entry, and any other refusal answers 422.
// A write that landed answers 200 with the entry as the board holds it.
// Every write that lands answers its warnings under "warning" beside the entry, one per line.
// A warning names, for one, steps the body names that a run's session is refused; the page shows it on the entry.
// Another names board files the saved write failed to write.
// The 200 carries a warning in the entry's place when the board cannot be read back.
// It does too when the board lists the entry apart from its entries, as it does a project.
//
// # Lifecycle
//
// At most one server serves a hub: Run takes an exclusive lock in the hub's board-serve state directory,
// and a second Run returns ErrRunning.
// The server binds 127.0.0.1 on a free port and draws a 128-bit token.
// It writes both, with its pid, to the state file, which only its owner can read.
// A launcher page in the same directory sends a browser to the server with the token in the address fragment.
// The server ends when its binary was replaced or no API request that carried the token came within the idle bound.
// It then finishes the requests in flight, and it closes those still open once the shutdown bound passes.
// Only then does it release the lock so a new server can start.
// A handler still running at the bound, such as one waiting on the board's write lock, may outlive that release.
// A request's read is bounded too, so a client that stalls while it sends a body holds no connection open for good.
package boardserve
