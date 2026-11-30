// doc.go carries the package-level doc comment for internal/farmlisten.

// Package farmlisten is the caller side of the gate farm: the listener that farm servers dial.
//
// A hub has one listener, held by a lock while it serves.
// It proves and checks the farm token on every connection, and a peer that fails the proof is closed.
// A farm then says Hello, is sent the caller's candidate addresses and stays connected until the connection ends.
// One connection is held per farm machine, and a new one from the same machine replaces it.
//
// The listener keeps a state record of its pid, its address and a digest of its token.
// The record also says why the listener could not bind, and lists the farms connected to it.
// The record stays after the listener ends, so only the held lock says that one runs.
// The record, the lock and the log sit in the farm directory of the hub's never-tracked directory,
// and the record is readable by its owner alone.
package farmlisten
