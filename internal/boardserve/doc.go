// Package boardserve is the board server's HTTP handler, which serves one hub's board over loopback.
// It serves the viewer page and the page's writes.
// It also serves the board's view projection, with a long poll for its changes.
// It serves the design and decision files that the projection lists.
// Every request must name the server's Host.
// Every /api and file request must carry the server's token, which the page itself needs none of.
// A write must also carry its content type, and the server's origin when it sends an Origin.
// GET / answers the page and GET /api/board the projection.
// GET /file/<name> answers a file and POST /api/write takes one page operation.
// It writes the board only through boardengine's exported board methods.
// Each write therefore runs the same path the CLI's verb runs, with the entry revision check added.
//
// Run serves one hub's board for as long as it runs.
// It takes the state directory's lock, writes the state file with a token, and serves on loopback.
// A second server finds the lock held and returns ErrRunning, so at most one server serves a hub.
// The server exits when its binary is replaced, or when no /api request has arrived for the idle bound.
// On exit it releases the lock, answers waiting polls unchanged, and drains the requests in flight.
// Live reads whether a server holds the lock, and Probe whether a server answers a token.
package boardserve
