// doc.go carries the package-level doc comment for internal/peerengine.

// Package peerengine keeps a machine's record of the peers it is linked with.
// A peer is a machine approved on both sides: a machine runs another machine's work only while each names the other.
//
// The record lives in one machine-wide file under the per-user lym state directory.
// Per peer it holds the peer's offer facts and the name of this machine's key for that peer.
// It also holds the hubs this machine accepts from the peer, with a loopback port pinned for each, and the slot cap.
// It also holds the switch that stops this machine taking new work and the serving mode.
// Ports are pinned from one range, lowest free first, distinct across every peer.
//
// An offer token carries the public facts a machine needs to approve another.
// Those are its name, its public key for that peer, its SSH destination, the release key it trusts and its serving mode.
// It holds no secret and grants nothing until the receiving machine approves it.
//
// The policy file is what a serving process reads to decide which peer it takes work from.
// Every change to the record rewrites it in the same locked step, where the machine keeps one apart from the record.
// A machine that serves under its own user reads the record itself as the policy.
package peerengine
