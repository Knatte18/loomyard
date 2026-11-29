// Package boardserve is the board server's HTTP handler: the board page, its data, its live changes and its writes.
// GET / serves the page.
// GET /api/board serves the projection, with a long poll.
// GET /file/<name> serves a design or decision file.
// POST /api/write runs one board operation.
// A request must name the server's own loopback address;
// each API request and file request must carry the server's token.
// The package writes the board only through the exported methods of boardengine's Board,
// so every write runs the rules the CLI's verb runs.
//
// The server's lifecycle holds one lock per hub.
// Run takes the lock in the state directory and writes the state file that names its port and token.
// It then serves until its watch loop ends.
// The loop ends when the binary is replaced or when no API request has come for the idle bound;
// Run then releases the lock, waits for the requests in flight and returns.
// Live reads whether a server holds the lock, and ReadState reads the state file a client needs to reach the server.
package boardserve
