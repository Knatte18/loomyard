// Package boardserve serves the board to a browser over HTTP on the loopback interface.
//
// The route `/` serves the viewer page, and `/api/board` serves the board's view and its long poll.
// The entries' design and decision files are under `/file/`, and `/api/write` takes one write at a time.
//
// Every request must name the server's own loopback address as its Host, which stops DNS rebinding.
// The `/api` routes need the server's token as a bearer token, and the file route as the `t` query parameter.
// The page itself needs none, since it holds no board data.
// A write must be JSON within a size cap, and an Origin header, when present, must be the server's own.
// No response carries a CORS header.
//
// The package writes the board only through boardengine's exported board methods,
// so every write runs the checks the board itself makes.
//
// At most one server serves a state directory: it holds a lock there for as long as it takes connections.
// It writes its pid, port and token to a state file that only the user can read, and draws a new token at each start.
// It watches board.json, so a write from anywhere reaches a waiting page.
// It exits when its binary is replaced or when no API request has arrived within its idle bound.
// On exit it releases the lock first and then finishes the requests in flight.
package boardserve
