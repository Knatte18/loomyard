// Package peercli builds the `lym peer` group with its verbs.
// They are `start`, `offer`, `approve`, `slots`, `ram-root`, `revoke`, `list`, `keep-off` and `serve on|off`.
// A peer is a machine approved on both sides; the verbs keep this machine's side of that approval in the peer record.
// Every verb is a thin call into peerengine, which owns the record, the offer token and the policy file.
//
// The module is not standalone-capable.
// It resolves no `--target-dir`, repository root or mode-derived state, so internal/cliwire does not serve it.
// Every verb but `link` carries the operator audience, and the result goes in the envelope under `peer`.
// A refusal goes through output.Err with a message that names its way forward.
//
// `start` readies the machine to link and serve, and it is the one start step.
// On its first run it records the serving mode: own-user when the machine has no farm user, farm-user otherwise.
// It records the SSH port its offers name, which is `--ssh-port` when given and the recorded port otherwise.
// With neither, the port is 2222 in a WSL distribution with a farm user or with neither a farm user nor a mode.
// Elsewhere it is 22.
// It writes the root-step scripts and keeps lingering.
// It keeps the systemd user units of the peer service and, in own-user mode, of the farm server.
// It starts each process through its unit or directly.
// It prints the mode, the port, the scripts' paths, the units and what started,
// and each root step the machine still lacks with its command, or that there is nothing else to do.
// A WSL distribution with neither a farm user nor a recorded mode records no mode and starts nothing:
// it prints the Windows script as the missing root step, whose last step runs `start` again.
// Run again it changes nothing that holds, and it never changes a recorded mode or `serve off`.
// It refuses inside a tent; it runs under a strand.
// It also refuses in WSL when the session sets no distribution name, except on a machine in own-user mode.
// It grants nothing: it approves no peer, hub or slot.
//
// `offer` on a machine that serves names its destination as `ssh://<user>@<host>:<port>`.
// The user is the farm user in farm-user mode and the operator's login name in own-user mode.
// An own-user machine names a destination only while an sshd answers on the port.
// The host is the tailnet address when the machine has one, else its host name, and the port is the one `start` recorded.
// A WSL distribution cannot read its host's tailnet address, so its token holds the user and port and no host.
// Its `note` says so and names `--ssh`.
// A serving machine with no recorded port is refused, naming `start`; a machine in no mode names no destination.
// `--ssh` names a destination instead, and on a machine with the farm user a port other than the recorded one is refused.
// The token also names each live hub with the farm on whose `gate.farm.peers` names the peer.
// It gives each hub's origin and packages.
// The packages are `gate.farm.packages` and the system packages of the hub's farm toolchains.
//
// `approve`, `keep-off`, `serve on|off` and `ram-root` name the root steps a machine lags in,
// and `start` as the way forward.
// Their notes, and the `root_steps` of `list`, hold each step with its command.
// `revoke` says the peer's ports stay parked until the next boot after the drop-in's root step,
// and that a forward the peer holds ends within a minute.
// Run in the production seams, the verbs hand peerengine the running lym as the one the scripts install.
//
// `approve <machine>` approves the `--offer` token, else the offer discovery left pending for that machine.
// With neither, it changes the hubs and slots of a peer already approved.
// Every form shows the pairing code both machines derive, each hub by origin with its OS packages, and the slot cap.
// For a change, the code is derived from this machine's offer and the peer's key in the record.
// When this machine trusts no release key and the offer names one, it shows that key, which the same yes pins.
// It asks for one yes on the terminal; any other answer changes nothing.
// Without `--hubs` it first lists the candidate hubs by number and asks which to admit.
// The candidates are the offer's hubs and those accepted already, or for a change the accepted and declined ones.
// An empty answer takes all but those the record lists as declined with unchanged packages.
// For a change it takes the accepted hubs.
// A declined hub the operator then picks gets back the packages it was declined with.
// Without `--slots` it shows the machine's slot capacity and its source, which Enter keeps and a typed count replaces.
// The capacity is the retired `gate.farm.slots` a live hub's machine file still sets, the count the farm ran on before.
// With none it is the largest `gate.slots` of the live hubs.
// With no live hub it is the count that suits the hardware threads.
// With no terminal the refusal names `--hubs` and `--slots` when the command line lacks them.
// It refuses with no terminal, with no pending offer of an unapproved machine and while two pending offers name it.
// It also refuses when the approval would leave the peer with no hub.
// Each refusal names `--hubs`, `--offer` or `lym peer start` as the way forward.
// Only the operator's yes at a terminal approves, and the strand and tent refusals stay.
//
// `approve` prints the farm server's pool, the sum of the approved peers' caps, as `pool_slots`.
// Beside it are `default_slots`, the slot capacity an approval with no `--slots` takes, the machine's `threads`,
// and a `pool_note` when the sum passes the threads; such a sum is the operator's choice and never refused.
// With `--slots`, a capacity that cannot be read refuses nothing, and `default_slots` is left out.
//
// `slots <machine> <count>` changes the slot cap of a peer already approved, and keeps its hubs, key and relay key line.
// It shows the old and the new cap, the pool before and after and the machine's threads.
// It asks for one yes at a terminal.
// `--yes` answers that question, so the operator's own login with no terminal can run it.
// It refuses a count below 1, and a machine the record does not approve with `approve` as the way forward.
// Its result holds `previous_slots`, `slots`, `pool_slots`, `threads`, and a `pool_note` when the sum passes the threads.
// With no terminal, `approve` names `slots` for a peer approved already that has no offer pending.
// It does so when no `--offer` token is given, `--hubs` is left out or names the hubs accepted already,
// and `--slots` is left out or differs from the cap held.
//
// `ram-root` shows the size of the farm's RAM root as `ram_root_mb`.
// Beside it are the `memory_mb`, `slots` and `set_mb` the size follows.
// `ram-root <MB>` records a size of the least size or more, and `ram-root auto` drops it.
// It refuses a size above the memory the run slots and the machine's own processes leave.
// The least size is never refused by that bound.
// That upper bound does not hold on a WSL machine outside own-user mode, whose Windows script raises WSL's memory.
// That script fails instead at a set size above the memory WSL then has, the least size excepted.
// After a change its `note` names the root steps the machine lacks, such as a Windows script whose RAM root differs.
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
// `list` shows each approved peer with the meeting record's `linked` and `mail` state of the link to it.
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
// `join <machine>` is the orchs' verb for the groundwork of a pairing.
// It reads the record, the machine's pending offers, the peer service's meetings and the lacking root steps.
// It names what this machine and the other lack, and ends with the approvals the operator gives on each machine.
// It starts the peer service here only when the record shows a `start` has started it before;
// otherwise it names `start` as the lack.
// It names the token flow in place of a meeting where this machine does not discover.
// It approves nothing and writes no record, policy, pending offer or meeting.
// It refuses inside a tent and runs under a strand.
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
// `approve`, `slots` and `serve on` grant a peer access to this machine.
// `keep-off` changes which work this machine hands out.
// All four are the operator's to decide.
// They refuse inside a tent and in a process whose environment names a lym strand.
// `keep-off` refuses in both forms, since `--remove` lets a row run here again, and `slots` refuses with `--yes` too.
// `offer`, `list`, `ram-root`, `revoke` and `serve off` grant nothing and refuse neither.
//
// # Seams
//
// Every outside effect goes through a deps value that the command closes over, never a package-level variable.
// The approval's questions go through the `terminal`, `ask` and `confirm` seams.
// The production deps wire both to the real terminal.
// Tests build a deps by hand, so none reads or writes the developer's peer record, machine name or hubs.
package peercli
