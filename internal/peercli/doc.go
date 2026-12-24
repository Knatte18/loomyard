// Package peercli builds the `lym peer` group with its verbs.
// The operator's verbs are `join`, `start`, `slots`, `ram-root`, `leave`, `block`, `forget`, `list` and `keep-off`.
// An SSH login runs `admit` and `link`.
// A peer is a machine linked with this one after both were opted in;
// the verbs keep this machine's side in the peer record.
// Every verb is a thin call into peerengine, which owns the record and the policy file.
//
// The module is not standalone-capable.
// It resolves no `--target-dir`, repository root or mode-derived state, so internal/cliwire does not serve it.
// Every verb but `admit` and `link` carries the operator audience, and the result goes in the envelope under `peer`.
// A refusal goes through output.Err with a message that names its way forward.
//
// `start` readies the machine to link and serve, and it is the one start step.
// Before `join` it refuses, writing and starting nothing.
// On its first run it records the serving mode: own-user when the machine has no farm user, farm-user otherwise.
// It records the SSH port it names to its peers, which is `--ssh-port` when given and the recorded port otherwise.
// With neither, the port is 2222 in a WSL distribution with a farm user or with neither a farm user nor a mode.
// Elsewhere it is 22.
// It writes the root-step scripts and keeps lingering.
// It keeps the systemd user units of the peer service.
// On an own-user machine that runs tier runs it keeps those of the farm server too.
// On a machine that runs none it stops and disables the farm server's unit.
// It starts each process through its unit or directly.
// It prints the mode, the port, the scripts' paths, the units and what started,
// and each root step the machine still lacks with its command, or that there is nothing else to do.
// A WSL distribution with neither a farm user nor a recorded mode records no mode.
// Once joined it starts its processes as any machine does.
// The Windows script ends by running `start`, which refuses there until the distribution has joined.
// Run again it changes nothing that holds, and it never changes a recorded mode or role.
// It runs under a strand.
// It also refuses in WSL when the session sets no distribution name, except on a machine in own-user mode.
// It grants nothing: it sets no role and no slot.
// It lifts the record of a release whose farm server failed to start, so the peer service tries that release again.
//
// `keep-off` and `ram-root` name the root steps a machine lags in,
// and `start` as the way forward.
// Their notes, and the `root_steps` of `list`, hold each step with its command.
// Run in the production seams, the verbs hand peerengine the running lym as the one the scripts install.
//
// `slots <count>` changes the machine's pool.
// It shows the old and the new pool and the machine's threads.
// It asks for one yes at a terminal.
// `--yes` answers that question, so the operator's own login with no terminal can run it.
// It refuses a count below 1.
// Its result holds `previous_slots`, `slots`, `threads`, and a `pool_note` when the pool passes the threads.
//
// `ram-root` shows the size of the farm's RAM root as `ram_root_mb`.
// Beside it are the `memory_mb`, `slots` and `set_mb` the size follows.
// `ram-root <MB>` records a size of the least size or more, and `ram-root auto` drops it.
// It refuses a size above the memory the run slots and the machine's own processes leave.
// The least size is never refused by that bound.
// That upper bound does not hold on a WSL machine outside own-user mode, whose Windows script may raise WSL's memory.
// That script fails instead at a set size above the memory WSL then has, the least size excepted.
// After a change its `note` names the root steps the machine lacks, such as a Windows script whose RAM root differs.
//
// `leave`, `block` and `forget` also keep the operator's own `authorized_keys` matching the record:
// a peer this machine admitted over SSH has one relay key line there, and no other has any.
// A failure to write it is a refusal that says the record did change.
// The refusal names the file and tells the operator to run the command again.
// `keep-off <row>|all` records a language row of the language table, or every row, whose gates never run on this machine.
// It keeps them off for this machine's own hubs and its peers' alike, in the record and the policy file.
// `--remove` lifts it.
// `list` shows at its top whether the machine joined, its role, pool, blocks and kept-off rows.
// A machine that has not joined lists no peer of its record, and its role names the approvals an earlier build left.
// `list` shows each peer with its role, its link as `tailnet`, `ssh`, `via <relay>` or `away`,
// and the meeting record's `linked` and `mail` state.
// It shows the runs possible each way as `runs_there` and `runs_here`.
// Each is `possible` or its cause with the machine to change and the command to run on it.
// No run passes to or from a peer that is away, and one whose relays are away names them.
// For a peer and for a machine refused a link, it shows why no link stands, with the way forward.
// It shows which join flags a peer lost with a key it never proved.
// It names the release whose farm server failed to start here as `farm_release_failed`.
// The releases the running farm server refused stand in `farm_releases_refused`.
// Each comes with its cause and ways forward.
// A record of them that cannot be read is named in `farm_release_error` or `farm_status_error`.
// `list` shows the rows as `kept_off`.
// While a row is kept off, `list` also names each live hub of that row whose runs stay here.
// It names them under `keep_off_does_not_move`.
// Such a hub has no farm to send a run to.
// Its farm is off, it has no farm token or no farm language, or no linked peer runs tier runs for this machine.
// Each line names the one cause that holds, with its way forward.
// It names each beam of another hub of that row whose `beam.gate_host` is local.
// It names that hub's root too when the root's `beam.gate_host` is local, and the `localBeams` seam reads them.
// A hub whose beams cannot be read is named in `keep_off_does_not_move_error`, and the other hubs are still listed.
//
// `join` is the operator's verb that opts the machine in and records its role.
// `--send` lets the machine's hubs send tier runs, and `--farm-for all|none|<machine>,…` says whose it runs.
// `--relay` has it connect two of its peers that have no link of their own.
// `--slots` sets the pool, `--trust-orch` names the machines whose orch it trusts and `--own-user` sets the mode.
// A later join changes only what its flags name, and each list flag replaces its whole list.
// A list names linked machines and machines the join finds, and a machine that has not joined has no linked one.
// It refuses under a strand and with no terminal.
// Before its question the `askRound` seam asks the machines of the tailnet who they are.
// A round that fails or finds no one is shown as such and refuses nothing.
// A name a list holds that is neither linked nor found is refused, and so is one two machines answered with.
// A found machine a list names takes an entry on the yes, bound to the key it answered with.
// On a machine that trusts no release key the one key the found machines name is shown, and the yes pins it.
// Two different keys pin none.
// The machines approved over Slack, linked or found and not trusted, are listed with `--trust-orch`.
// Before its one yes it shows the role after the change and the pool.
// It also shows the names a list drops and the machines an earlier build linked that go.
// On the yes it records the join, does all `start` does and restarts a running peer service through its unit.
// For a service outside its unit it names `pkill -f 'lym farm peer-service'` and `start`.
// A WSL distribution with no tailscale of its own, which the `ownTailscale` seam answers, reads its host's status.
// Outside own-user mode it reads none until a Windows script that feeds that status has run.
// A join before that asks no machine, records the role on the yes, writes the script and starts nothing.
// The script then starts the peer service, so no second join is needed.
// Only a list that names a machine not linked yet has the join record nothing and ask for the same join after the script.
// An own-user one gets no script, and the join names `--ssh` as its way to link.
// `list` says there when the feed is missing or stale, and how to get it back.
//
// `join --ssh <destination>` also links a machine over the operator's own SSH login.
// The `openAdmission` seam opens one ssh session there that runs `admit <this machine>` through the login shell.
// The session has a known-hosts file of its own, so ssh shows the host key and asks the operator to confirm it.
// The far end sends what it says of itself and records nothing.
// The join shows it beside the machines of the tailnet, and its release key counts with theirs.
// The machine behind the destination counts as found, and the list flags bind to the entry the link leaves.
// After the one yes the join sends what this machine says of itself, the far end records it and answers,
// and the join records the far machine with the confirmed host key.
// Releases, mail and tier runs then pass both ways over sessions this machine opens.
// An answer of no records nothing on either side.
//
// `join <machine>` and `join <user>@<machine>` do the same for a machine found on the local network.
// The `localFinding` seam gives the machines found, and `hostKeyOf` reads the host key such a machine shows.
// The join shows that key for a yes of its own, and its session then takes no other.
// It refuses a name no machine or more than one claims, a host key that differs from the announced one,
// and a machine that says it has another name than it announces.
// `list` shows the machines found and not linked as `found`, each with the join that links it.
// It shows why this machine cannot be found or hear others as `local_network`.
//
// `admit` refuses under a strand, outside an SSH login and on a machine that has not joined.
// It also refuses a blocked machine and a word that names another machine than its argument.
//
// `list` shows the role as `role`.
// It names the blocked machines as `blocked`, each with the command that lifts the block.
// The role decides whether the machine sends and whom it runs tier runs for,
// and the hubs each sender names decide which hubs those are.
// A join that drops an own-user machine's last sender says before its yes that the farm server stops with its runs.
//
// `leave` opts the machine out: it clears the join, the roles and every peer, and keeps blocks and kept-off rows.
// It stops and disables the units of the peer service and the farm server.
// It names the command that ends a process outside its unit, which on a farm-user machine is a root command.
// It works on a machine that has not joined, and run again it finishes a stop that failed.
// `block <machine>` drops the entry and keeps the machine out, and `block --remove` lifts that.
// `forget <machine>` drops the entry with no block, and refuses a machine with none.
// Both say what the entry had bound to it and name the steps that serve the machine again.
// They also name the peers known through the machine alone, which go with it.
// When the entry was the last one the farm role named, they disable the farm server's unit without stopping it.
//
// # Link
//
// `link <peer>` is not a verb an operator runs.
// It is the forced command of the key of a machine admitted over SSH, in the operator's `authorized_keys`.
// sshd runs it with the command the login asked for, which is `peer`.
// It copies the session to the peer service's socket and back, and that service tells the link from a farm connection.
// It refuses outside a login, any other command, and a peer that this machine did not admit.
// Each refusal is the error envelope on stdout and names its way forward.
//
// # Granting verbs
//
// `join` opts the machine in and sets what it grants, and `slots` sets how much.
// `admit` lets a machine in.
// `keep-off` changes which work this machine hands out.
// `forget` and `block --remove` let a machine in again.
// All of these are the operator's to decide.
// They refuse in a process whose environment names a lym strand.
// `keep-off` refuses in both forms, since `--remove` lets a row run here again, and `slots` refuses with `--yes` too.
// `list`, `ram-root`, `leave` and a plain `block` grant nothing and refuse neither.
//
// # Seams
//
// Every outside effect goes through a deps value that the command closes over, never a package-level variable.
// A verb's question goes through the `terminal` and `confirm` seams.
// The production deps wire both to the real terminal.
// Tests build a deps by hand, so none reads or writes the developer's peer record, machine name or hubs.
package peercli
