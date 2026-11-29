// Package boardserve is the board server's HTTP handler: the board page, its data, its live changes and its writes.
// GET / serves the page.
// GET /api/board serves the projection, with a long poll.
// GET /file/<name> serves a design or decision file.
// POST /api/write runs one board operation.
// A request must name the server's own address in its Host header;
// each API request and file request must carry the server's token.
// The package writes the board only through the exported methods of boardengine's Board,
// so every write runs the rules the CLI's verb runs.
package boardserve
