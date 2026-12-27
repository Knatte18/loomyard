// Package peercli builds the `lym peer` group with its verbs.
// The operator's verbs that set up this machine are these:
// `join`, `start`, `slots`, `ram-root`, `disk-root`, `gaming` and `leave`.
// Those for its peers and their work are `block`, `forget`, `list` and `keep-off`.
// An SSH login runs `admit` and `link`.
// A peer is a machine linked with this one after both were opted in;
// the verbs keep this machine's side in the peer record.
//
// The module is not standalone-capable.
// It resolves no `--target-dir`, repository root or mode-derived state.
// Every verb but `admit` and `link` carries the operator audience, and the result goes in the envelope under `peer`.
//
// `start` readies the machine to link and serve, and it is the one start step.
// On its first run it records the serving mode: own-user when the machine has no farm user, farm-user otherwise.
// It records the SSH port it names to its peers, which is `--ssh-port` when given and the recorded port otherwise.
// With neither, the port is 2222 in a WSL distribution with a farm user or with neither a farm user nor a mode.
// Elsewhere it is 22.
// It writes the root-step scripts and keeps lingering.
// It keeps the systemd user units of the peer service.
// On an own-user machine that runs tier runs it keeps those of the farm server too.
// On a machine that runs none it disables the farm server's unit.
// It does not stop an own-user server, which the peer service stops once its runs and its files on disk are gone.
// It starts each process through its unit or directly.
// It prints the mode, the port, the scripts' paths, the units and what started,
// and each root step the machine still lacks with its command, or that there is nothing else to do.
// A WSL distribution with neither a farm user nor a recorded mode records no mode.
// Once joined it starts its processes as any machine does.
// Run again it changes nothing that holds, and it never changes a recorded mode or role.
// It runs under a strand.
// It grants nothing: it sets no role and no slot.
// It lifts the record of a release whose farm server failed to start, so the peer service tries that release again.
//
// `keep-off` and `ram-root` name the root steps a machine lags in,
// and `start` as the way forward.
// Their notes, and the `root_steps` of `list`, hold each step with its command.
// In production the scripts install the running lym.
//
// `slots <count>` changes the machine's pool.
// It shows the old and the new pool and the machine's threads.
// It asks for one yes at a terminal.
// `--yes` answers that question, so the operator's own login with no terminal can run it.
// Its result holds `previous_slots`, `slots`, `threads`, and a `pool_note` when the pool passes the threads.
//
// `ram-root` shows the size of the farm's RAM root as `ram_root_mb`.
// Beside it are the `memory_mb`, `slots` and `set_mb` the size follows.
// `ram-root <MB>` records a size of the least size or more, and `ram-root auto` drops it.
// The upper bound of that size is the memory the run slots and the machine's own processes leave.
// The least size is recorded even above that bound.
// That upper bound does not hold on a WSL machine outside own-user mode, whose Windows script may raise WSL's memory.
// After a change its `note` names the root steps the machine lacks, such as a Windows script whose RAM root differs.
//
// `disk-root` shows what the farm may keep on disk as `allowed`, `set_bound_mb` and `default_bound_mb`.
// `off` and `on` say whether it may at all, `<MB>` sets the bound and `auto` drops it.
// `empty` records a request that the farm server carries out by itself, so the verb never waits for it.
// Each change goes in the record and the policy file.
//
// `gaming` shows what gaming mode means on this machine as `programs`, `cpus` and `slots`.
// Its `running` is the program that has it on, empty while it is off.
// Its `overridden` says a thread count chosen since that program started stands in place of gaming mode's CPUs.
// Gaming mode's slot limit still holds then.
// It also shows the farm's thread count as `threads`, 0 for every thread.
// The order in which that count takes the CPUs is `cpu_order`.
// `--program`, `--cpus`, `--slots`, `--threads` and `--cpu-order` each set their value alone.
// A count that would split a core is stored without that core, which the `note` says.
// It refuses a change on a machine with no Windows script that could keep gaming mode.
//
// `leave`, `block` and `forget` also keep the operator's own `authorized_keys` matching the record:
// a peer this machine admitted over SSH has one relay key line there, and no other has any.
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
// While a row is kept off, `list` also names each live hub with a tier of that row whose runs of it stay here.
// It names them under `keep_off_does_not_move`.
// Such a hub has no farm to send a run of the row to.
// Its farm is off, it has no farm token, the row names no farm language,
// or no linked peer runs tier runs for this machine.
// Each line names the row and the one cause that holds, with its way forward.
// It names each beam of another hub with that row whose `beam.gate_host` is local.
// It names that hub's root too when the root's `beam.gate_host` is local.
// A hub whose beams cannot be read is named in `keep_off_does_not_move_error`, and the other hubs are still listed.
//
// `join` is the operator's verb that opts the machine in and records its role.
// `--send` lets the machine's hubs send tier runs, and `--farm-for all|none|<machine>,…` says whose it runs.
// `--relay` has it connect two of its peers that have no link of their own.
// `--slots` sets the pool, `--trust-orch` names the machines whose orch it trusts and `--own-user` sets the mode.
// A later join changes only what its flags name, and each list flag replaces its whole list.
// A list names linked machines and machines the join finds, and a machine that has not joined has no linked one.
// Before its question it asks the machines of the tailnet who they are.
// A round that fails or finds no one is only shown as such.
// A found machine a list names takes an entry on the yes, bound to the key it answered with.
// On a machine that trusts no release key the one key the found machines name is shown, and the yes pins it.
// Two different keys pin none.
// The machines approved over Slack, linked or found and not trusted, are listed with `--trust-orch`.
// Before its one yes it shows the role after the change and the pool.
// It also shows the names a list drops and the machines an earlier build linked that go.
// On the yes it records the join, does all `start` does and restarts a running peer service through its unit.
// For a service outside its unit it names `pkill -f 'lym farm peer-service'` and `start`.
// A WSL distribution with no tailscale of its own reads its host's status.
// Outside own-user mode it reads none until a Windows script that feeds that status has run.
// A join before that asks no machine, records the role on the yes, writes the script and starts nothing.
// The script then starts the peer service, so no second join is needed.
// Only a list that names a machine not linked yet has the join record nothing and ask for the same join after the script.
// An own-user one gets no script, and the join names `--ssh` as its way to link.
// `list` says there when the feed is missing or stale, and how to get it back.
//
// `join --ssh <destination>` also links a machine over the operator's own SSH login.
// It opens one ssh session there that runs `admit <this machine>` through the login shell.
// ssh shows the host key and asks the operator to confirm it, also when the operator's own files hold the key.
// The far end sends what it says of itself and records nothing.
// The join shows it beside the machines of the tailnet, and its release key counts with theirs.
// The machine behind the destination counts as found, and the list flags bind to the entry the link leaves.
// After the one yes the join sends what this machine says of itself, the far end records it and answers,
// and the join records the far machine with the confirmed host key.
// Releases, mail and tier runs then pass both ways over sessions this machine opens.
// An answer of no records nothing on either side.
//
// `join <machine>` and `join <user>@<machine>` do the same for a machine found on the local network.
// A name this machine has not heard is asked for on the network at once, also by a first join, for some seconds.
// So is a name whose heard machine shows no host key at that address any more.
// The join says so, and a refusal of a name nothing answers to names what was tried and what is likely in the way.
// A WSL distribution asks nothing, since its Windows host listens for it, so a join by name there needs an earlier join.
// The join shows the host key of such a machine for a yes of its own, and its session then takes no other.
// Either join records the fingerprint of an ed25519 host key, by which the link follows the machine to a new address.
// A `--ssh` destination that is a host name without a user does not follow.
// `list` shows the machines found and not linked as `found`, each with the join that links it.
// It shows why this machine cannot be found or hear others as `local_network`.
//
// `list` shows the role as `role`.
// It names the blocked machines as `blocked`, each with the command that lifts the block.
// The role decides whether the machine sends and whom it runs tier runs for,
// and the hubs each sender names decide which hubs those are.
// A join that drops an own-user machine's last sender says before its yes when the farm server stops:
// once its runs have ended and its disk root is empty.
//
// `leave` opts the machine out: it clears the join, the roles and every peer.
// It keeps blocks, kept-off rows and settings.
// It stops and disables the units of the peer service and the farm server.
// It names the command that ends a process outside its unit, which on a farm-user machine is a root command.
// It does not wait for the farm server to empty its disk root.
// On a machine that had a farm role it says that files may stay there, and names the step to take before a leave.
// It works on a machine that has not joined, and run again it finishes a stop that failed.
// `block <machine>` drops the entry and keeps the machine out, and `block --remove` lifts that.
// `forget <machine>` drops the entry with no block.
// Both say what the entry had bound to it and name the steps that serve the machine again.
// They also name the peers known through the machine alone, which go with it.
// When the entry was the last one the farm role named, they disable the farm server's unit without stopping it.
//
// # Link
//
// `link <peer>` is not a verb an operator runs.
// It is the forced command of the key of a machine admitted over SSH, in the operator's `authorized_keys`.
// The command such a login asks for is `peer`.
// It copies the session to the peer service's socket and back.
//
// # Granting verbs
//
// `join` opts the machine in and sets what it grants, and `slots` and a change by `gaming` set how much.
// `admit` lets a machine in.
// `keep-off` changes which work this machine hands out.
// `forget` and `block --remove` let a machine in again.
// All of these are the operator's to decide.
// They refuse in a process whose environment names a lym strand.
// `keep-off` refuses in both forms, since `--remove` lets a row run here again, and `slots` refuses with `--yes` too.
// `list`, `ram-root`, `disk-root`, `leave`, a plain `block` and `gaming` with no flag grant nothing and refuse neither.
//
// # Seams
//
// Never reach an outside effect through a package-level variable, only through the deps value a command closes over.
// A test builds a deps by hand, so it reads or writes none of the developer's peer record, machine name or hubs.
package peercli
