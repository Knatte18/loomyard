// Package peercli builds the `lym peer` group with its verbs: `offer`, `approve`, `revoke`, `list` and `serve on|off`.
// A peer is a machine approved on both sides; the verbs keep this machine's side of that approval in the peer record.
// Every verb is a thin call into peerengine, which owns the record, the offer token and the policy file.
//
// The module is not standalone-capable.
// It resolves no `--target-dir`, repository root or mode-derived state, so internal/cliwire does not serve it.
// Every verb but `link` carries the operator audience, and the result goes in the envelope under `peer`.
// A refusal goes through output.Err with a message that names its way forward.
//
// On a machine with the farm user, `offer --ssh`, `approve`, `revoke` and `serve on|off` rewrite the setup script.
// The notes of `offer --ssh`, `approve` and `revoke` end with the way forward: the operator runs `sudo sh <script path>`.
// Run in the production seams, they hand peerengine the running lym as the one the script installs.
//
// `approve` and `revoke` also keep the operator's own `authorized_keys` matching the record:
// an approved peer whose offer names own-user mode has one relay key line there, and no other peer has any.
// A failure to write it is a refusal that says the record did change.
// The refusal names the file and tells the operator to run the command again.
// `serve on --own-user` on a machine that served otherwise names, for each peer, the two commands of its new offer.
//
// # Link
//
// `link <peer>` is not a verb an operator runs.
// It is the forced command of an own-user runner's key in the operator's `authorized_keys`.
// sshd runs it with the command the login asked for.
// `hubs` lists the live hubs whose `gate.farm.enabled` is on and whose `gate.farm.peers` names the peer.
// `hub <shortname>` prints that hub's pairing and relays the session to the hub's farm listener, through gatecli.
// It refuses inside a tent and outside a login.
// It refuses a peer the record does not approve, and a hub that does not admit the peer.
// Each refusal is the error envelope on stdout and names its way forward.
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
