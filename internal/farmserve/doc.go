// doc.go carries the package-level doc comment for internal/farmserve.

// Package farmserve is the farm side's serve mode:
// the server on the farm machine that dials each paired hub's listener and holds a connection to it.
//
// # Lock and pid file
//
// One server runs per install directory.
// Run takes an exclusive lock there before it reads anything, and then writes its pid to a file beside the lock.
// A start that finds the lock held reads no pairing and returns ErrRunning.
// The error names the holder's pid and the command that stops it.
//
// # Pairing store
//
// A start reads one pairing and stores it as `<hub>.json` in the pairings directory under the install directory.
// The file is readable by its owner alone and replaces that hub's earlier pairing.
// It then serves every stored pairing; one it cannot read is warned about and left out.
// A caller that sends a new candidate list replaces the stored pairing's candidates,
// so the next dial reaches a caller whose address or port changed.
//
// # Dial loop
//
// Each pairing has one dial loop, which holds at most one connection to its caller.
// A pass dials the candidates in order and ends at the first one that completes the handshake;
// a candidate that refuses the dial or fails the handshake is closed, and the pass goes on.
// The farm then says Hello and serves the connection until it ends.
// A lost connection is redialled at once, but never within a second of the previous dial's start.
// A pass in which no candidate completes the handshake waits out a doubling backoff.
package farmserve
