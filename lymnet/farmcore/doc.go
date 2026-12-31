// Package farmcore holds the hub side's decisions about the gate farm as functions from plain facts to a result.
// It decides which linked peers are live for a hub, the first of them being the one its farm paths go to.
// A machine that has not joined, or may not send, has none.
// Nor is a peer live that blocks the machine or runs no tier run for it.
// A peer that serves as its own user can be live.
// It decides whether a server admits a peer's lease, by the machine's blocks, its farm role and the peers it covers.
// It refuses a lease of a language row the machine keeps off itself.
// It decides the way a tier run goes among this machine and the hub's connected peers:
// weighed among the candidates, waiting for an expected peer, here, or failing when its row is kept off this machine.
// It picks the candidate a run waits on from their expected finishes.
// A farm-first run is weighed by its finish here against its wait for a peer's slots instead.
// The order of the machine names breaks a tie inside the move margin.
// Keep-off never lifts a bar, so a barred tier of a kept-off row runs here.
// It runs no git, starts no process, touches no filesystem and takes no lock.
package farmcore
