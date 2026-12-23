// Package farmcore holds the hub side's decisions about the gate farm as functions from plain facts to a result.
// It decides whether a tier run may go to the farm and when a gate call may start the farm listener or the farm's server.
// It decides too when a gate call pairs its hub with a farm machine.
// That machine is the hub's chosen peer, or the one the calling machine is paired with.
// It also decides whether `lym gate farm listen` serves and whether a running listener drains.
// It decides as well what the end of a farm attempt makes of its tier run.
// It decides what a replacing start of the listener does: start it, end and start it, or leave it as it is.
// It decides which linked peers are live for a hub, the first of them being the one its farm paths go to.
// A machine that has not joined, or may not send, has none.
// Nor is a peer live that blocks the machine, is linked over SSH alone or runs no tier run for it.
// A peer that serves as its own user can be live.
// It decides whether a server admits a peer's lease, by the machine's blocks, its farm role and the peers it covers.
// It refuses a lease of a language row the machine keeps off itself.
// It decides the way a tier run goes among this machine and the hub's connected peers:
// weighed among the candidates, waiting for an expected peer, here, or failing when its row is kept off this machine.
// It picks the candidate a run waits on from their expected finishes.
// The gate.farm.peers order breaks a tie inside the move margin.
// Keep-off never lifts a bar: RunBar reads no keep-off, so a barred tier of a kept-off row runs here.
// It runs no git, starts no process, touches no filesystem and takes no lock,
// so each decision is tested as table rows that build their facts by hand.
// It imports only the standard library and `lymnet/sshdest`.
// The verb that reads the hub converts what it read into a decision's facts, and renders and acts on the result.
package farmcore
