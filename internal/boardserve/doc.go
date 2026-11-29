// Package boardserve is the HTTP handler of the board's loopback server:
// it serves the viewer page, the board it shows and the writes made from it.
//
// # Routes
//
//   - GET / serves the viewer page with a Content-Security-Policy that allows its own inline script and style by hash.
//   - GET /api/board answers the board's view projection with the board's revision.
//     With after=<revision> equal to the current one, it first waits, bounded, for another revision.
//   - POST /api/write applies one of the page's writes: create, edit, release, promote, draft or undraft.
//   - GET /file/<name> serves a design or decision file the projection lists, as plain text.
//
// # Checks
//
// A request whose Host is not 127.0.0.1:<port> is refused, which stops DNS rebinding.
// A request under /api carries the token as a bearer credential, and the file route as its t query parameter;
// the page itself needs none, since it holds no board data.
// A write is JSON, comes from the server's own origin when it names one, and is bounded in size.
// No response carries a CORS header, and none may be cached or content-sniffed.
//
// # Writes
//
// The package writes the board only through the exported board methods of boardengine,
// so every rule the board holds a write to applies here too.
// A write carries the revision of the entry the page read, and a stale one is refused with the entry as it is now.
// On top of the board's rules, release, draft and undraft take a task only.
// Release also refuses a task a run holds.
package boardserve
