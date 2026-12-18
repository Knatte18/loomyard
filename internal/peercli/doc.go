// Package peercli builds the `lym peer` group with its verbs.
// They are `offer`, `approve`, `revoke`, `list`, `keep-off` and `serve on|off`.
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
// `approve` prints the farm server's pool, the sum of the approved peers' caps, as `pool_slots`.
// Beside it are `default_slots`, the count that suits the machine's `threads`,
// and a `pool_note` when the sum passes the threads; such a sum is the operator's choice and never refused.
//
// `approve` and `revoke` also keep the operator's own `authorized_keys` matching the record:
// an approved peer whose offer names own-user mode has one relay key line there, and no other peer has any.
// A failure to write it is a refusal that says the record did change.
// The refusal names the file and tells the operator to run the command again.
// `serve on --own-user` on a machine that served otherwise names, for each peer, the two commands of its new offer.
//
// `keep-off <row>|all` records a language row of the language table, or every row, whose gates never run on this machine.
// It keeps them off for this machine's own hubs and its peers' alike, in the record and the policy file.
// `--remove` lifts it.
// `list` shows the rows as `kept_off`.
// While a row is kept off, `list` also names each live hub of that row whose runs stay here.
// It names them under `keep_off_does_not_move`.
// Such a hub has no farm to send a run to.
// Its farm is off, it has no listen address or no farm language, or no approved, live peer is listed for it.
// Each line names the one cause that holds, with its way forward.
// It names each beam of another hub of that row whose `beam.gate_host` is local.
// It names that hub's root too when the root's `beam.gate_host` is local, and the `localBeams` seam reads them.
// A hub whose beams cannot be read is named in `keep_off_does_not_move_error`, and the other hubs are still listed.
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
// `approve` and `serve on` grant a peer access to this machine, and `keep-off` changes which work this machine hands out.
// All three are the operator's to decide.
// They refuse inside a tent and in a process whose environment names a lym strand.
// `keep-off` refuses in both forms, since `--remove` lets a row run here again.
// `offer`, `list`, `revoke` and `serve off` grant nothing and refuse neither.
//
// # Seams
//
// Every outside effect goes through a deps value that the command closes over, never a package-level variable.
// Tests build a deps by hand, so none reads or writes the developer's peer record, machine name or hubs.
package peercli
