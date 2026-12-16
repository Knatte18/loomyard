// Package farmcore holds the hub side's decisions about the gate farm as functions from plain facts to a result.
// It decides whether a tier run may go to the farm and when a gate call may start the farm listener or the farm's server.
// It decides too when a gate call pairs its hub with a farm machine.
// That machine is the hub's chosen peer, or the one the calling machine is paired with.
// It also decides whether `lym gate farm listen` serves and whether a running listener drains.
// It decides as well what the end of a farm attempt makes of its tier run.
// It decides what a replacing start of the listener does: start it, end and start it, or leave it to drain.
// It decides which approved peers are live for a hub, the first of them being the one its farm paths go to.
// A peer that serves as its own user can be live.
// It decides whether a server admits a peer's lease.
// It runs no git, starts no process, touches no filesystem and takes no lock,
// so each decision is tested as table rows that build their facts by hand.
// It imports only the standard library.
// The verb that reads the hub converts what it read into a decision's facts, and renders and acts on the result.
package farmcore
