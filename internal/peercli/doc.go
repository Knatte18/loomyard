// Package peercli builds the `lym peer` group with its verbs: `offer`, `approve`, `revoke`, `list` and `serve on|off`.
// A peer is a machine approved on both sides; the verbs keep this machine's side of that approval in the peer record.
// Every verb is a thin call into peerengine, which owns the record, the offer token and the policy file.
//
// The module is not standalone-capable.
// It resolves no `--target-dir`, repository root or mode-derived state, so internal/cliwire does not serve it.
// Every verb carries the operator audience, and the result goes in the envelope under `peer`.
// A refusal goes through output.Err with a message that names its way forward.
//
// # Granting verbs
//
// `approve` and `serve on` grant, so they refuse inside a tent and in a process whose environment names a lym strand.
// `offer`, `list`, `revoke` and `serve off` grant nothing and refuse neither.
//
// # Seams
//
// Every outside effect goes through a deps value that the command closes over, never a package-level variable.
// Tests build a deps by hand, so none reads or writes the developer's peer record, machine name or hubs.
package peercli
