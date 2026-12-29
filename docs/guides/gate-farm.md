# Setting up a gate farm

A gate farm is a second machine that runs the hub's gate tier runs.
It is a Linux machine on the operator's tailnet, one reached over SSH, or a Windows machine running WSL2 with Ubuntu.
The farm server is `lym` itself, as `lym farm serve`.
The farm machine's own peer service starts it, keeps it running and updates it,
and no other machine logs in there for that.

![On the machine you work on, lym picks the machine expected to finish the tests first, this one or a farm machine.
It sends the farm machine the code, without its git history, and the language tools it lacks.
The tests run there, and the result comes back: passed, or what failed.
When the farm is down, the tests run on your own machine.
The farm is off until you turn it on for the project.](../architecture/figures/gate-farm.svg)

## Setting up

Each machine opts in once, from a shell outside any lym session, and each hub then has one switch.

1. On the farm machine, run `lym peer join --farm-for all`.
   - A Linux machine, on the tailnet or not, serves as the operator's own user:
     first give it what Serving peers as your own user below lists.
   - On Windows, run it in the WSL distribution, with the root steps it prints, see A WSL farm below.
2. On the hub's machine, opt in and link the two:
   - with both on the tailnet, a WSL farm's Windows host included, run `lym peer join --send`,
     and they find each other;
   - with SSH alone between them, run `lym peer join --send --ssh <destination>`, see Linking over SSH below.
     When only the farm machine can log in to the other, run `lym peer join --send` on the hub's machine
     and then `lym peer join --ssh <destination>` on the farm machine.
3. On the hub's machine, from a worktree of the hub, turn the farm on:

```
lym config gate --set farm.enabled=true
```

The hub's code may then go to every linked machine that runs tier runs for this one.
The hub's next gate call makes the hub's farm token and starts the hub's listener.
A second hub on the same machine needs step 3 alone.
`lym peer list` shows whether runs may go to the farm machine, with the way forward when they may not.

A gate call may be unable to read the worktree's toolchain of a tier's farm language.
It then names what the worktree lacks and the way forward:
a program on `PATH`, or, for a Python tier's `.venv`, the build command that makes it.
It does so on an `auto` call as on a `farm` one.

### A WSL farm

In a WSL distribution the farm server runs as the unprivileged farm user `lymfarm`,
and nothing of the farm runs as root after the setup,
but for the one command that holds the farm user to fewer CPUs, see Gaming mode on a WSL farm below.
Root there can mount any Windows drive and so reaches the Windows host's files.
The operator runs two root steps on the farm machine:
the Windows script `lym-farm-setup.cmd`, from Windows,
and then the peer setup script, see Peers below, inside the distribution.

Run `lym peer start` in the distribution.
`--ssh-port <port>` optionally sets the SSH port the machine names to its peers.
It refuses, and writes nothing, until `lym peer join` there has opted the machine in, see Peers below.
It records the port and the machine's serving mode, writes both root steps
and prints the command that runs each, a step only when it lags.
The farm machine's Windows host reaches `lym-farm-setup.cmd` at `\\wsl.localhost\<distro>\…`,
the path `lym peer start` prints.
Run it from Windows when `lym peer start` or `lym peer join` asks for it.

The script has two forms.
Both ask for administrator rights and first remove the scheduled tasks `lym farm logon` and `lym tailnet feed`
of an earlier setup, which started WSL unasked.
On a machine that joins with `--send` alone it then registers the task `lym tailnet feed` anew
and ends with `lym peer start`.
Each minute that task looks whether the distribution runs, and does nothing while it is stopped.
While it runs, the task hands it the tailnet status, which Peers below describes,
and points the discovery port, 42099, at WSL's address when that has changed.
It also listens on the local network for the distribution, see Finding machines on the local network below.
It appends an error, with its time, to `%ProgramData%\lymfarm\farm.log`,
once until the same step fails in another way.
This form creates no farm user and changes no memory, SSH port or window.
For a machine that runs tier runs the script registers no task, and:

- in `%UserProfile%\.wslconfig`, under `[wsl2]`,
  adds `networkingMode=nat`, `vmIdleTimeout=-1` and `swap=0` where the key is missing;
- where `memory` is missing there, sets it to the host's memory less 8 GB for Windows,
  and never under what the farm needs,
  unless WSL's default of half the host's memory is as much, see RAM root size below;
- keeps a `memory` that is set, and says what the farm would like when that is more or the value cannot be read;
- in `/etc/wsl.conf`,
  turns on systemd and adds `[automount] enabled=false` and `[interop] enabled=false` where the section is missing;
- restarts WSL when it changed either file;
- installs no package: the peer setup script installs them;
- creates the farm user `lymfarm`, with a home and a bash login shell and no password;
- creates the farm user's install directory `/var/lib/lymfarm`, which also holds the farm's disk root,
  and toolchain directory `/var/lib/lymfarm-toolchains`;
- writes the farm's RAM root into `/etc/fstab`: a tmpfs at `/srv/lf`, of the size RAM root size below names,
  owned by the farm user and mounted at every start of the distribution,
  and mounts it, or mounts it again at that size when it is mounted already;
- stops a farm server still running as root from an earlier setup, drops the RAM root it mounted,
  and hands its install directory to the farm user;
- removes what earlier setups left: every scheduled task whose action runs a `lymfarm-setup.cmd`,
  the boot task `lymfarm SSH` with the keeper it ran, and the proxy and firewall rule of its ports,
  and names each task it removed;
- writes `%ProgramFiles%\lym-farm\farm.ps1` and makes the desktop shortcut `Farm on-off`, which runs it as administrator,
  see Turning a WSL farm on and off below;
- turns the farm on once itself;
- turns hibernation off, which also turns fast startup off;
- closes the windows `lymfarm SSH` and `lymfarm watch` of an earlier setup,
  once the window that replaces both is open;
- records its revision and port in a root-owned file under `/var/lib/lymfarm-setup`, only when every step succeeded;
- runs `lym peer start` as the operator's user, as its last step,
  which takes up the farm user the script made, starts the peer service and prints the peer setup script to run;
  in a distribution that has not joined it refuses, and `lym peer join` there does the step.

Before that last step it prints `Ready` when every step succeeded,
and otherwise `Setup failed at` with the name of each step that failed, below the messages of those steps.
It writes no SSH key, no sshd setting and no package:
the peer setup script, run inside the distribution, installs the packages and opens the login.

The scripts never hold the farm token, so they may be copied over any channel.

### Turning a WSL farm on and off

Double-click the desktop shortcut `Farm on-off` on the Windows host and accept the administrator prompt.
Nothing else starts WSL or the farm: neither a logon, a start of Windows nor a timer does.
After a reboot the farm is off until the operator turns it on.

While the farm is off, the shortcut turns it on:

- it starts the distribution and waits up to 30 seconds for its NAT address;
- it points the SSH port, on every Windows address, at that address
  and allows it inbound in the Windows firewall;
- it points the discovery port, 42099, at WSL's address too.
  That port listens on the host's tailnet address alone, with its firewall rule scoped to that address.
  The shortcut waits up to 30 seconds for the host's `tailscale` to name it, and skips the port on a host with no `tailscale`;
- once the SSH port is set, it opens the window `lym farm - keep open`,
  which keeps the distribution running and shows the farm's state,
  see Watching what a machine runs for its peers below;
- it hands WSL the host's tailnet status each minute for as long as that window is open,
  and points the discovery port at WSL's address again when that has changed;
- for as long as that window is open it also announces the farm on the local network and listens there for WSL,
  see Finding machines on the local network below.

It runs nothing inside the distribution as root, except that it sets the CPUs of the farm user's processes so:
for the farm's thread count and gaming mode,
and to give them all back when the window's script first reads settings that name no limit.
Its own window closes once every step succeeded, and otherwise stays and shows the failed step.
When the SSH port could not be set, the farm window does not open: mend the cause shown and double-click the shortcut again.
When the discovery port could not be set, as while `tailscale` is not connected, the farm window opens all the same,
and the port is set once `tailscale` names an address.
It appends its errors, each with its time, to `%ProgramData%\lymfarm\farm.log`.

While the farm is on, which is while the window `lym farm - keep open` is open,
the shortcut asks and then runs `wsl --shutdown`.
That stops every WSL distribution of the machine, and the farm stays off until the shortcut turns it on again.
Starting the distribution another way, as with a WSL terminal, starts its peer service but points no port at it.

### How many threads a WSL farm may use

The farm has one thread count, which the operator changes in the farm window at any time:

| Key | Count | With 32 threads and two caches of 16 |
| --- | --- | --- |
| `a` | every thread | 32, every CPU |
| `t` | three quarters | 24, CPUs 8-31 |
| `f` | five eighths | 20, CPUs 12-31 |
| `h` | half | 16, CPUs 16-31 |
| `l` | a quarter | 8, CPUs 24-31 |
| digits, then Enter | the number typed | |

A key pressed together with Alt chooses and types nothing.
Like Escape alone, it drops the digits typed.

The choice takes effect within a few seconds, also for runs already going.
The machine remembers it, so it is in force again each time the farm starts, until it is changed.
A machine where none was ever chosen gives the farm every thread.
`lym peer gaming --threads 24` sets the same count, and 0 means every thread.
The verb and the window's keys refuse a lym strand.

Which CPUs a count means follows from what Windows reports of the machine.
The farm takes whole cores, both threads of each, from the highest CPU number down.
It fills one group of cores that share a last-level cache before it takes from the next,
and starts with the group that holds the highest CPU number.
A count that would split a core is stored without that core, and the window and the verb say so.
`lym peer gaming --cpu-order 0-15,16-31` has the farm take those groups in that order instead,
and `--cpu-order ""` goes back to the caches.

Below the farm's runs the window shows:

- the remembered count, and whether gaming mode has lowered it or moved it to other CPUs, and for which program;
- the CPUs the farm has right now, as read back from Windows, and the CPUs left to everything else;
- the number of threads its runs may use in Linux, read from the farm user's cgroup;
- a line that opens with `THIS DIFFERS` when what was read back is not what the farm is to have,
  as for the few seconds a change takes, or the cause when it cannot be read;
- about how many threads the farm uses, and the run slots in use out of those offered;
- the keys, with the remembered count marked `*`.

A farm set up by an earlier `lym` first needs its Windows script run again:
until then the window cannot read the share and its keys do nothing.

### Gaming mode on a WSL farm

On a farm machine that is also used for games, the farm can go down to fewer CPUs and offer fewer run slots
while a chosen program runs.
Gaming mode never gives the farm more threads than its count.
The operator sets it on the farm machine, in the distribution, from a shell outside any lym session:

```
lym peer gaming --program game.exe --program 'D:\Games' --cpus 16-31 --slots 1
```

- `--program` names a program by its file name, or a folder for every program under it.
  Gaming mode is on while one of them runs.
  The flags of one call replace the list, and `--program ""` empties it.
- `--cpus` are the CPUs the farm keeps to meanwhile, as Windows numbers them; `""`, the default, means no limit.
  A list of more CPUs than the farm's count changes nothing.
  A list naming a CPU the machine does not have is not applied at all,
  and the script then writes the cause to `%ProgramData%\lymfarm\farm.log`.
- `--slots` is the most run slots the farm offers meanwhile; 0, the default, changes nothing.

`lym peer gaming` alone shows the settings and the program that has gaming mode on.
A farm set up by an earlier `lym` first needs its Windows script run again, which the verb then names.

A thread count chosen while a listed program runs is in force at once,
in place of gaming mode's CPUs until that program ends.
Gaming mode's slot limit stays.

The script behind the shortcut `Farm on-off` keeps the count and gaming mode for as long as the farm window is open.
It learns of a change at once, through a `lym farm gaming-follow` it keeps running in the distribution.
It looks at the running programs every 5 seconds, and with an empty list looks at none.
Runs that hold a slot when gaming mode starts finish.
Once no listed program runs, the farm gets the CPUs of its count and its slots back.
When the script stops without a word, the farm's slots come back after three minutes.

The CPUs are a preference on the Windows process `vmmemWSL`, so they hold for every WSL distribution of the machine.
Linux does not see that preference and still counts every CPU,
so the script also holds the farm user's processes to as many CPUs in Linux:
it sets `AllowedCPUs` of that user's systemd slice, as root, until the distribution stops,
and lifts it once the farm may use every CPU.
A script that starts also lifts a hold that a stopped one left,
and so replaces an `AllowedCPUs` limit set on that slice by hand.
It likewise clears a CPU preference left on `vmmemWSL`, or replaces it with the one in force.
Without that hold, tests spread over more CPUs than the farm gets and cost several times the CPU seconds.
When setting it fails, the script writes the cause to `farm.log` and tries again each minute.
Another tool with a CPU rule on `vmmemWSL`, such as Process Lasso, overrides the preference,
and nothing in Linux follows such a rule.

### The farm machine's peer service keeps the server

While the machine has joined with `--farm-for`, its peer service keeps the farm server running.
Once the role drops that half,
the service stops the server as soon as no run is active and its disk root holds no peer's files.
On a machine that serves as the operator's own user it does both through the server's user unit.
On a farm-user machine it logs in to the farm user over the machine's own loopback sshd,
with a key made for that alone.
No other machine's key reaches the farm user, and the key works from a loopback address only.
A step that fails is tried again after a wait that grows from a minute to fifteen, and at once after `lym peer start`.
One server serves every peer.
On a Linux machine with systemd, `lym peer start` writes and enables a user unit for the peer service
and, in own-user mode with a farm role, one for the farm server,
and enables lingering for the operator's user, so both come back at boot with no login.
A machine where lingering is refused names `loginctl enable-linger <user>` as a root step, once.
The peer service starts a farm user's server once it runs.
A farm user's server writes the output of its starts to `/var/lib/lymfarm/start.log`.

The farm user cannot install a package, since that needs root.
The packages of every linked hub reach the farm machine over the link,
and `lym peer start` and `lym peer list` there name the peer setup script while one is lacking.

## Peers

A hub's tier runs leave its machine only for a peer: a machine linked with this one after both were opted in.
`gate.farm.enabled` is the hub's one switch, and the machines' roles decide where its runs may go.

The operator opts a machine in from a shell outside any lym session.
`lym peer join` runs once on each machine: it opts the machine in, records its role,
does what `lym peer start` does and restarts a running peer service, on one yes at a terminal.
The root steps it prints run on the farm machine.
The peer service finds the other joined machines on the tailnet and links with them, with no further step,
keeps the policy in step with the peer record and carries releases between linked machines.

The role is set then or by a later join, which changes only what its flags name:

- `--send`: the machine's hubs may send tier runs to farms.
- `--farm-for all` or `--farm-for <machine>,…`: the machine runs tier runs for every linked sender,
  or for those named.
- `--relay`: the machine connects two of its peers that have no link of their own,
  see Relaying between two peers below.
- `--slots <count>`: the run slots the machine offers.
- `--trust-orch <machine>,…`: mail from those machines' orchs carries an orch's authority.
  A link carries mail from the orch of every linked machine,
  and from a machine not named it arrives marked untrusted.
  Mail over the Slack relay is trusted from any orch whose machine `%lym approve` let through.
  A message keeps the mark of the copy that arrived first, so name a machine that both routes reach.
- `--own-user`: the machine serves under the operator's own user.

`--send=false`, `--relay=false`, `--farm-for none` and `--trust-orch none` drop a part.
Both lists name machines already linked, or found on the tailnet by that same join.
`lym peer list` shows whether the machine joined, its role, pool, blocks and kept-off rows.
For each peer it shows the peer's role, the link as `tailnet`, `ssh`, `via <relay>` or `away`,
and whether runs may go there (`runs_there`) and run here (`runs_here`).
A direction that is not possible names its cause, the machine to change and the command to run on it.

Before its question a join asks every machine it can dial on the tailnet who it is, for up to ten seconds.
It shows the machines that answered,
and the machines approved over Slack among them and the linked ones
whose orch it does not leave trusted.
A name neither linked nor found is refused: run `lym peer join` on that machine with its lym on, then join again.
Where two machines answer under one name neither can be named, until `lym machine name <name>` renames one.
A round that fails or finds no one refuses nothing.

A machine that trusts no release key pins one in this way:

- one key among all answers is shown with the machines that name it, and the join's yes pins it;
- two different keys pin none, and `lym machine release trust` pins the one the operator chooses;
- with no key, runs work with peers of the same build, and a later join pins one.

On a farm-user machine a pin makes the peer setup script a step to run again, since the farm user's login holds the key.

The role decides which runs leave and reach a machine:

- a tier run leaves only a machine that joined with `--send`;
- a machine runs tier runs only for the senders its `--farm-for` covers;
- a machine that has not joined sends and runs nothing, and its peer service does not run.

Three verbs take a link away again:

- `lym peer leave` opts the machine out: it ends every link, removes their key lines,
  and stops and disables the units of the peer service and the farm server.
  Blocks and kept-off rows stay, and a new `lym peer join` opts the machine in again.
  On a farm-user machine it names the root command that ends the farm server.
- `lym peer block <machine>` drops the machine and keeps it out,
  and `lym peer block <machine> --remove` lifts that.
- `lym peer forget <machine>` drops it with no block, for a machine that was reinstalled.

`block` and `forget` say what the machine's entry held of `--farm-for` and `--trust-orch`,
and name the step that serves it again.
`forget` and `block --remove` let a machine in again, so both refuse under a lym strand.
This machine keeps its own key for the other one through all three.

A machine whose peers an earlier build recorded is not joined.
Its first join forgets those peers, with their keys and key lines, and the two link again after it.

The peer service reads `tailscale status` every minute, and every ten seconds after a failed read.
It listens on the discovery port, 42099, on this machine's tailnet addresses alone.
It dials that port on each online peer of the operator's own tailnet user, skips tagged nodes,
and answers only a connection from an address the status lists for such a peer.

A WSL distribution with no `tailscale` of its own reads its Windows host's status from the feed,
and dials its peers as any machine does.
The host writes the feed each minute while the distribution runs, and never starts it for that:
on a farm while the farm window is open, and on another machine through the task `lym tailnet feed`.
It listens behind the Windows host's port proxy, which hands it every connection from the host's address,
so no connection it accepts tells it who called:
it serves a caller whose key it holds, and over the tailnet learns a peer only by dialling it.
A connection through a relay is learned on either side, on the relay's introduction.
While the feed is older than three minutes no discovery round dials a peer of the status, and it keeps the peers it knows.

On a new WSL machine `lym peer join` records the role on its yes, writes the Windows script and starts nothing.
The role takes effect once the scripts it names have run:
the Windows script starts the peer service, and no second join is needed.
Such a join asks no machine who it is, since the distribution reads no tailnet status yet, so it pins no release key:
on a machine that trusts none, `lym machine release trust` or a later join pins one.
A `--farm-for` or `--trust-orch` that names a machine not linked yet cannot bind the name to a key there.
That join records nothing and asks for the same join after the script; `--farm-for all` needs no such name.
To check the feed, run `lym peer list` in the distribution, which names a missing or stale one and the way forward.
An own-user WSL machine gets no Windows script: install `tailscale` in it, or link it with `--ssh`.
A distribution with its own `tailscale` needs no feed and behaves as any other machine.

Two services that meet first exchange fresh shares, and each proves with a signature its key for the other.
Every later frame, on the exchange and on the link, is encrypted and authenticated with keys from that exchange,
so a process that relays the proofs can neither read nor change what follows.
Two services of which one has an earlier `lym` fail this handshake and do not talk.
A machine links with every other joined, untagged machine of the operator's tailnet user, and asks for no yes.
On the tailnet, the link adds a peer only for a key the connection proved,
from an address the machine's tailnet status lists.
A peer a relay introduces is added for the key its connection proved, see Relaying between two peers below.
A name stays with the key it was first proved with, and a peer that proves its key keeps its entry under a new name.
A machine holds at most 64 peers.
Over the link each side says what it is: how it serves, the SSH destination it takes logins at, its role halves,
and each of its hubs with the farm on, with the OS packages that hub needs.
A join, a block, a forget, a keep-off and a change of role need no root step of their own.

A tagged node and a machine off a tailnet find no one on the tailnet.
They link over the local network, over SSH or through a relay, as the next parts describe.

### Finding machines on the local network

A joined machine announces itself by multicast every minute on each interface with a private IPv4 address,
to the group 239.255.42.99 on UDP port 42100, and listens there for others.
The tailnet's interface is left out, and a machine that has not joined neither announces nor listens.

A join by name does not wait for that minute.
When this machine has not heard the name, the join asks the network for up to ten seconds, and joined machines answer at once.
It asks too when the machine it heard shows no host key at that address any more.
It asks the multicast group, and each machine this one already knows on the network directly on UDP port 42100.
An answer goes back to the address and port that asked, so a firewall that lets in answers to this machine's own traffic
does not stop it.
The question says only that someone at that address runs lym.

Anyone on that network can read an announcement.
It shows a protocol label, the machine's lym name, its SSH port and the fingerprint of its SSH host key,
so it tells that a machine of that name runs lym.
It names no user, hub, role or repository.
Anyone there can also forge one, so hearing an announcement links nothing:
a forged one gets a line in the list and an SSH connection at most, which the host key then stops.
Someone who forges announcements from many addresses or from a machine's own, or copies a machine's announcement,
can still hide that machine from a join by name; `--ssh` links it then.

- `lym peer list` shows each machine heard within the last five minutes under `found`, with its address,
  until it is linked.
  A machine that claims a linked peer's name under another host key is listed too.
  It says under `local_network` why this machine cannot announce itself or hear others.
- `lym peer join <machine>` links with it over SSH at that address,
  and `lym peer join <user>@<machine>` names the login there.
  The other machine must have joined before, and this one may join by the same command.
  The join shows the host key for a yes, and refuses one that differs from the announced fingerprint.
  The rest is the join over SSH below.
- After that one join the two connect by themselves whenever they share a network.
  The machine that joined logs in where the other one announces itself now,
  and only the recorded host key and peer key count, so a new address needs no new join.
  The same holds for a join with `--ssh`, when the other machine showed an ed25519 host key.
  A destination that is a host name without a user does not follow.
  A link made with `--ssh` by an earlier `lym` follows once the same join has run again.
- Where two machines claim one name, both are listed with their addresses and a join by that name is refused:
  run `lym peer join --ssh <destination>` with the address of the right one.

A machine with no SSH server has no host key and is not announced, but it hears others and can join them.
When a join by name finds no one, a firewall is the likely cause: let UDP port 42100 in on both machines.
Some networks stop multicast; use `--ssh` there.

A WSL distribution is not on the local network itself, so its Windows host announces and listens for it.
What the host announces is what any machine does, at the host's own address.

- On a farm this lasts while the farm window is open, and the announced port is the SSH port the host points at WSL.
  `lym peer join <user>@<machine>` on another machine links with it as with any other.
- On a machine that joins with `--send` alone the task `lym tailnet feed` does it while the distribution runs.
  No SSH port of that host leads to WSL, so it hears others and is not announced:
  run `lym peer join <machine>` there to link it.
- An own-user WSL machine gets no Windows script, so it neither announces nor hears; use `--ssh` there.

The host needs no `tailscale` for this.
It hands over what it heard once a minute, so a machine shows up within some minutes.
A join by name inside WSL asks nothing itself, so it finds only a machine that `lym peer list` shows there,
and it needs an earlier `lym peer join`.
On a farm the host answers the join of another machine by itself, within about five seconds.
The Windows script of an earlier `lym` does none of this: run the new one when `lym peer list` names it.
The host's script adds the firewall rule `lym local network`,
which lets UDP port 42100 in from the local subnet.

### Linking over SSH

`lym peer join --ssh <destination>` links a machine over the operator's own SSH login.
Both machines then exchange releases and mail, and gate runs go either way, though one of them alone can log in.

- The join opens one `ssh` session to the destination, with the operator's own SSH config, agent and password prompt.
  `ssh` shows the host key and asks to confirm it, and the join keeps the confirmed key for this link.
- The other machine needs `lym` on the `PATH` of the operator's login shell.
  One that has not joined is refused; run `lym peer join` on it first.
- The join shows the other machine's release key and role beside the machines found on the tailnet,
  and its one yes records both sides; an answer of no records nothing on either.
- The other machine adds a key line for this one to the operator's `~/.ssh/authorized_keys`,
  `restrict,command="PATH=<path> <lym> peer link <machine>"`.
- This machine's peer service then logs in there, with its own key for that machine, and asks for nothing.
- A refused login or host key shows in `lym peer list`, and the same join run again links the two anew.
  A peer whose host key is recorded, and that is recorded at an address of a local network,
  shows as away when a host key is refused there,
  since another machine may hold its earlier address by then.
- `lym peer block`, `forget` and `leave` remove the key line and the confirmed host key.
  A lifted block relinks such a machine only through a new join that names it or its destination.

### What a link carries and allows

Each machine has a key of its own for each peer, made when it first meets that peer.
The private half lies in `lym-credentials` under the per-user lym state directory.
A hub also has its farm token, which proves the hub's listener and the farm's server to each other.

A link limits what the peer may run here to the hubs it names, by origin repository.
`lym peer join --slots` sets this machine's pool of run slots, which every peer's runs share.
While no pool is set, a join takes this machine's slot capacity:
the farm slot count an earlier build's machine file still sets,
or else the largest `gate.slots` of the machine's live hubs,
or, while it has no live hub, the count that suits its hardware threads, two per 16 and at least one.
`lym peer slots` changes the pool alone, see Parallel settings on the farm below.
`lym peer join --farm-for none` stops new runs of every peer, and `lym peer block <machine>` ends one peer's link;
a run that was granted before either still finishes.

On a farm-user machine the farm user takes one key, the machine's own,
and its login runs one forced command, whatever it asks for: `/usr/local/lib/lymfarm/login`.
The peer setup script writes it, owned by root, so neither the farm user nor its `lym` can change it.
sshd finds the key through a keys command, `lym farm keys`,
which a root-owned wrapper runs as the farm user for the farm user alone, and which reads the key from the policy.
The login serves the word `release-install` itself, see Releases over the peer links below.
It hands every other word to `lym farm entry`, which serves `start` and `stop`.
The key line admits loopback addresses only, and allows no port forwarding, shell, terminal or agent forwarding.
A machine that serves as its own user takes no such login, see Serving peers as your own user below.

The farm's server takes a run only from a sender its farm role covers,
and only for a hub origin it accepts from that sender.
The sender is the machine whose key the link proved, whatever name it gives itself.
The server reads the policy at every lease and on a recheck, so a blocked or forgotten peer gets no new lease.
The hub's listener holds the farm server of every live peer, the chosen peer first,
and drains once the live peers change.
Every linked peer that runs tier runs for this machine is live.
A gate call weighs this machine and every connected live peer for each tier run.
A tie between peers inside the move margin goes by the order of their machine names.

`lym peer keep-off <row>|all` keeps a language row, or every row, off this machine, and `--remove` lifts it.
It covers this machine's own hubs and its peers' alike, tier by tier:
a hub sends the runs of its tiers of that row to its live peers alone,
and this machine's farm server takes no lease of a peer for a tier of the row.
The tiers of the hub's other rows run as before, here and there.
A caller of an earlier lym names no tier's row, so its hub is judged by the first row its pairing names,
and so is a hub whose farm server is of an earlier lym.
For a hub that lists its languages in `gate.languages` that is the one the language table holds first.
Such runs have no fallback here:
they wait for a connected peer and fail, naming each peer's cause and the way forward, when none can take them.
A tier a bar keeps here, `beam.gate_host: local`, and a hub with the farm off or no peer still run here,
which `lym peer list` names.
The verb is the operator's: it refuses under a strand, in both forms.

A machine with the farm user keeps a peer setup script beside the peer record,
as `peers/peer-setup.sh` under the per-user lym state directory.
`lym peer start` writes it and prints its path.
The operator runs it as root inside the distribution that serves: `sudo sh <path>`.
It refuses when `runuser` or the farm user is missing.
It installs `openssh-server`, git and tmux, when the distribution lacks one.
It makes the policy directory, the release share `/var/lib/lymfarm-release`
and the status directory `/var/lib/lymfarm-status`, and installs this machine's `lym` as the farm server.
It writes the policy file's directory but no peer:
the policy holds each covered sender's hubs and the machine's own login key, written by every verb that changes them.
It writes the login and the keys command wrapper, owned by root,
leaves the farm user's `authorized_keys` empty and root-owned,
and writes the sshd drop-in with the SSH port, then restarts sshd.
The drop-in turns root login off, asks the keys command for the farm user's keys,
and ends a session whose client stops answering within a minute.
It allows no forwarding for any user, so the operator's own `ssh -R` and `ssh -L` through that sshd stop working too.
The script also removes the key an earlier setup authorized for root.
Other users' password login stays as the distribution's sshd sets it, and the opened port reaches it.
Its last step records its revision and port in a root-owned file under `/var/lib/lymfarm-setup`.
Installing a changed `lym` first ends the running farm server, which ends its runs.
The script fails when the server does not end within a minute, naming the server's process to end.

The root steps run once per machine: for a new or changed peer they never run again,
since the script holds the packages of every accepted hub.
They run again only for a package a hub adds later, a changed SSH port, or a later `lym` whose root step changed:
`lym peer start` names the step as lacking then, and `--ssh-port <port>` changes the port.
When the machine or its distribution starts, the peer service comes back through its user unit
and has the farm server run again.
A WSL farm's distribution starts only when the operator turns the farm on, see Turning a WSL farm on and off above.
The farm connections of a dropped peer end with its link.

In WSL, a distribution with neither a farm user nor a recorded mode records no mode:
a join with `--send` alone works there, and its peer service starts.
`lym peer join --own-user` records an own-user machine, which then serves as that user,
see Serving peers as your own user below.

While the machine has not joined or may not send, or no linked peer runs tier runs for it,
a tier run stays on this machine, and its line names the cause and the operator's way forward.
A hub whose prime has no origin remote cannot use a farm, since the machines name a hub by its origin;
the refusal names `git -C <prime> remote add origin <url>`.

The server keeps each peer's runs and caches in directories of that peer's own.
A run sees its own directory and its peer's caches, and no other run or peer.
Once a peer is dropped, the server's next start removes its directories.
Those on disk go within about an hour, once no run holds slots there.

### Relaying between two peers

A machine that cannot join the tailnet reaches a farm there through a machine that both are linked with.
`lym peer join --relay` on that middle machine turns it on, and `--relay=false` turns it off again.
It is off until then, since it opens a way between two networks.

- The relay introduces each of its peers to the others: the name, the key and the role.
  It introduces only peers it is linked with directly, so no connection passes two relays.
- Two peers with no link of their own then open one through the relay, with no step of the operator's.
  It carries what any link does: gate runs, releases and mail.
- Each end holds its own role, so a run needs `--send` on the one and `--farm-for` on the other.
  The relay's own role changes nothing, and the relay runs nothing and lends no run slot.
- `lym peer list` shows such a peer as `via <relay>`.
- A direct link takes over once one comes up: the next run goes over it, and an active run finishes where it is.
- When the relay goes away, the runs through it end with no verdict and go the way of any failed farm attempt.
  `lym peer list` and the next gate call that asks for the farm name the relay that is away.

The relay sees which two machines talk, when and how much.
It can neither read nor change what passes:
the two ends prove their keys to each other and encrypt end to end, and a changed byte ends the connection.

Both ends take the relay's word for who the other one is,
and hold the other to the introduced name and key from then on.
An introduction never replaces a name or a key already recorded.
A farm whose `--farm-for` names machines runs nothing for an introduced one until it is named there too;
one that farms for `all` runs the tier runs of every machine its relays introduce.

`lym peer block <relay>` and `lym peer forget <relay>` also drop the peers known through that relay alone.
`lym peer block <machine>` keeps an introduced machine out, whichever relay introduces it.

### How a run reaches the farm

Two linked machines talk only through their peer services, and no hub's listener or farm server opens a TCP port.
A hub's runs to one peer travel over one farm connection:

- The hub's listener takes farm connections on a unix socket in the hub, `.lym/farm/farms.sock`,
  from this machine's peer service.
- The peer service proves both machines' keys on the connection, as on a link, and encrypts every byte that follows.
- The farm machine's peer service hands the connection to its farm server
  over a unix socket in the server's status directory.
  The server takes one only from the user that machine's peer service runs as.
- The hub's farm token travels over the link,
  and the listener and the server prove it to each other over the farm connection.
  The farm machine keeps it in memory alone.

On one tailnet the hub's machine dials the other's discovery port,
so a machine that reaches the tailnet reaches its farms from anywhere.
Over SSH the machine that holds the login opens every session, for the runs of either machine.
So a machine that takes no inbound connection, such as a work laptop whose firewall the operator cannot open,
sends runs and takes them once it links over SSH to a machine that it can log in to.
A link names only the hubs whose `gate.farm.enabled` is true.

The peer service keeps a hub's farm connection open while the hub's listener runs.
It tries a lost one again after a wait that starts at a second and doubles to half a minute.
A listener that starts signals the peer service, which then reads the machine's hubs anew and connects at once.
A peer service restarts by itself once the installed `lym` is another build than the one it runs,
whatever installed it.
It first takes no new run, from a peer or from a hub of its own machine,
waits until no run of this machine's own hubs is active and its own farm server runs none,
and then closes its connections.
A relay does not wait for the runs it relays between two other machines, which it cannot tell from other traffic,
so they end with no verdict and go the way of any failed farm attempt.
A gate call of such a hub is refused meanwhile, with a refusal that names the restart.
A hub's listener of an earlier build takes calls on, and the service waits until it records no active run.
It waits on the record in the same way for a listener that does not answer, such as a stopped one, and its log then says so.
A peer service that ends in any other way cuts the runs it carries.
Such a run ends with no verdict and goes the way of any failed farm attempt.
`lym gate status` shows whether the farm is connected, and `lym peer list` whether the two machines are linked.

A farm server that starts removes the pairings an earlier build stored.

## Watching what a machine runs for its peers

`lym farm watch`, run on the serving machine, says in its first line whether the farm runs.
Below that it names the connected machines and shows what the farm server runs for them, one row per run:
the sending machine, its hub, the tier, the run slot, the start,
and the time run against the time the sender expects.
On a WSL farm it also shows the farm's share of the threads, see How many threads a WSL farm may use above;
the farm window alone takes the keys.
It draws a key or a change of the share at once, otherwise redraws at most once a second,
and ends with Ctrl-C.

The hub view shows the same runs on every hub's page, as one group of its `gate-runs` panel,
and its `farm` panel lists this machine's peers, see [hub-view.md](hub-view.md).

On a WSL farm machine, turning the farm on opens one window, titled `lym farm - keep open`.
It holds WSL up and shows the same view, and its first line also says that closing the window stops the farm.
While the farm does not run, the view names the step that is missing:
the join, the farm role or the setup script to run.
When the view fails, the window shows the cause and tries again, and it holds WSL up all the while.
Ctrl-C in it only draws the view anew.
Neither a click nor Ctrl-S stops it from drawing:
the window opens with QuickEdit off, for itself alone.
Where its title bar has an Edit menu, text can still be selected through it,
and the window then stands still until that selection ends.
A farm set up by an earlier `lym` needs its Windows script run again for this,
and a window that is open then keeps its QuickEdit until the farm is turned off and on.
After the window was closed, the desktop shortcut `Farm on-off` opens it again.
The window runs `peers/farm-window.sh` under the per-user lym state directory,
which `lym peer start` writes, with the operator's `lym`.
On a machine set up by an earlier `lym`, `lym peer start` names the Windows script as lacking,
and running it brings the window.

The server keeps its connected machines and these runs in a status record, `peer-runs.json`,
which it rewrites at every change.
On a farm-user machine the record lies in `/var/lib/lymfarm-status`, which the peer setup script makes.
On a farm whose peer setup script ran before that directory was one of its steps, the server writes no record,
so the view says that the farm is not running, also while it runs, until the script runs again.
On a machine that serves as its own user it lies in `farm-own-user-status` under the per-user lym state directory.
No peer's run sees the record.
A server that was killed leaves its record behind, and every view drops the runs of a server that no longer lives.

## Releases over the peer links

Every peer link carries signed `lym` releases both ways, so one deploy reaches every linked machine,
directly or through a peer that holds the release.
The peer service carries them, so a farm-user machine with no hub takes the operator's deploys.
No release travels until both machines trust one key.
When a link connects, the side with the newer release sends it:
the sender's listener pushes the release its machine holds, and the farm's server offers the one it runs.
The receiver installs only a release signed by the key it trusts and newer than its own.
The release's `lym` must first pass a probe there.
A machine passes on a release it installed:
its listeners restart as the new `lym` once their runs have ended, and connect again.
A farm server that serves as the operator's own user restarts the same way.
A farm user's server takes a new `lym` from a caller's push over the link, the release its own machine shares,
or the next run of the peer setup script.

### A farm user's server follows its machine's release

On a farm-user machine the operator's peer service shares the release the machine holds with the farm user's server.
At each of its syncs, once a minute and at each change of the peer record,
it copies that release and its `lym` into `/var/lib/lymfarm-release`,
which the peer setup script makes owned by the operator and readable by the farm user.
It shares only a release that verifies against the key the machine trusts and whose `lym` is the installed one,
so a dev build or a hand deploy shares nothing.

A production deploy on a machine that holds the release key runs the hub's `release` gate key,
`lym gate test --wait --gate release`, before it installs anything.
The `lym` already installed makes that call, or the newly built one when none is installed,
and the release tests build the `lym` they test from the checkout.
Only when that call passes does the deploy sync the plugins, install `lym` and sign a release;
when it fails, the machine keeps its old `lym`, plugins and release.
It also installs nothing, and succeeds, when the checkout's HEAD moved while it built and tested `lym`.
That release, or one the machine's peer service installs, so reaches the farm user's server within a minute.
A deploy on a machine without the key signs no release,
so the `lym` it installs is shared only when it matches a release the machine already holds.

The server reads the share at its start, at each change there and on a timer that backs off to a minute.
It takes the release there as a caller's push:
verified against its pin, newer than the release it stores, runs or takes,
refused neither by build nor by serial,
its plugin tar matching the manifest and its `lym` probed before the swap.
A release whose `lym` the server runs already, as after a run of the peer setup script,
is stored and offered to every caller.
So a machine that only sends runs to the farm takes the new release from the farm's offer at its next connection.
A machine whose peer setup script ran before the share was one of its steps shares nothing until the script runs again,
which `lym peer start` names as lacking.

### A release the server does not take itself

The farm machine's peer service puts the shared release in through its login to the farm user in two cases:
no farm server runs, or one that has held no run for ten minutes has neither taken nor refused the release.
A server with an active run is never stopped for a release.
One that refused the release serves on with the `lym` it has, and `lym peer list` names the release and the cause.

1. The service asks the login for `release-install` and sends the release on its stdin.
   The farm user's login checks that the key the farm machine trusts signed the release,
   that the release is built for the machine's platform, and that its `lym` hashes to the value its manifest names.
   The peer setup script writes that key into the login, and the signature check needs `openssl` on the farm machine.
   The login then stops a running farm server and puts the release in place last.
   It runs no `lym` for any of this, so a `lym` there that cannot serve never blocks the next release.
2. The service starts the server on that release.

When that server does not start, the farm stays down and nothing is swapped back.
The service records the release as failed and puts it in no more.
A `lym peer start` run while that start is still failing keeps the failure from being recorded,
and the service tries the release again.
`lym peer list` on the farm machine names the failed release with its cause and two ways forward:

- deploy a newer release;
- mend a cause that lies on the machine, and run `lym peer start` there,
  which lifts the record and has the service try again.

The service also lifts the record once a server serves that release or a newer one after all.

A server that took a release itself still falls back to its own previous `lym` when the new one's start probes fail.

A peer whose `lym` is another build than the sender's takes none of its runs until a release has made the two alike.
The sender's gate runs then go to another peer or stay on its own machine, and `lym gate status` names both builds.
Under `beam.gate_host: farm` they fail when no peer takes them, bar while a deploy carries the sender's own `lym` to the peers.

The release gate runs before the deploy installs anything, so the peers take its runs as any other call's.
Where the installed `lym` has no signed release, or none was installed, every live peer may lack only that release.
The release gate then runs on the sender's machine,
since its pass lets the deploy sign a release, which the listeners the deploy restarts carry to the peers.
With no `lym` installed, the deploy runs the release gate under `--host local`, whatever the peers can take.

Every other call that waits on peers alone waits for a release:
one placed by `--host farm` or `beam.gate_host: farm`, or of a language row this machine keeps off.
It waits while a peer lacks only it and a production deploy installs and signs on the sender's machine,
up to `farmcore.ReleaseWait` from when the peer's cause was set.
Past that bound the deploy counts as stuck, and the call fails naming it.
With no deploy installing and signing, the lack is waited out no longer than any other cause.
A call with no local candidate, bar the release gate, then waits out the peer's update to the signed release,
up to `farmcore.ReleaseWait` from the update's start.
A farm-first run that may run on the sender's machine waits at most two minutes for the release and then runs there;
a `--gate finalize` call under `auto` or `farm-first` waits that long once, over all its runs.

On a farm-user machine the peer service installs a release for the operator's own `lym`
and then shares it with the farm user's server.

## Serving peers as your own user

A machine with no farm user can serve its peers as the operator's own user, with no root step of its own.
Outside WSL the first `lym peer join` or `lym peer start` records that; in WSL `lym peer join --own-user` does.
While the machine has a farm role, `lym peer start` then writes and enables the farm server's user unit,
with `Restart=on-failure`
and `RestartPreventExitStatus=` naming the exit statuses of a failed start probe and of a server already running,
so the unit restarts a crash and nothing else.
Where an own-user server started before the unit existed still serves,
`lym peer start` enables the unit without starting it and says so:
the peer service starts the unit once that server has ended.
With no farm role it disables that unit,
and the peer service stops the server once no run is active and its disk root is empty.
`lym machine start` starts the farm server through its unit while the machine has a farm role,
and leaves one that serves already alone.
A machine that served otherwise before says its new mode over the link, and each peer records it.

The server runs in a user and mount namespace of its own.
Each peer's runs run there as one of the operator's subordinate ids, with no supplementary group.
An empty directory covers the operator's home for them.
So a run reads its own tree, its peer's caches and the toolchains.
Of the machine's other files it reads those outside that home that every user may read.
This confines the runs, not the server, which is lym itself.

The machine needs these, and changing any of them is a root step:

- unprivileged user namespaces: `kernel.unprivileged_userns_clone` is 1 where the kernel has it,
  and `kernel.apparmor_restrict_unprivileged_userns` is 0 where it has it;
- an entry for the operator's user in `/etc/subuid` and in `/etc/subgid`;
- `newuidmap` and `newgidmap`, from the `uidmap` package.

The server tries a runner's start before it serves, beside the other start probes the last section lists.
When that fails it serves no peer, and the result of `lym machine start` names what to check.

It keeps its files in `farm-own-user` and `farm-own-user-toolchains` under the per-user lym state directory.
The log is `farm-own-user/lymfarm.log`, and `farm-own-user/start.log` holds the output of its starts.
The disk root is `farm-own-user/disk`, and a peer's caches in it belong to that peer's subordinate id.
The operator's user cannot remove them by hand: `lym peer disk-root empty` does, see Disk or RAM below.
`farm-own-user/stores` holds an empty directory per peer, whose owner is the record of that id.

The server runs the installed `lym` and trusts the release key this machine trusts.
A newer signed release a peer brings is installed as any release is on this machine,
and the server restarts on the new `lym` once its runs have ended.
It restarts so too after a release this machine installed by another way, such as a deploy here,
and then offers that release to each sender it serves.

### Swap on a machine that serves as your own user

The machine may keep its swap when systemd starts the farm server.
The unit `lym peer start` writes sets `MemorySwapMax=0`,
so the server, its runs and the files they write in the RAM root stay out of swap,
and the rest of the machine uses it as before.
The user's systemd manager must hold the memory controller for that:
`cat /sys/fs/cgroup/user.slice/user-$(id -u).slice/user@$(id -u).service/cgroup.controllers`
lists `memory` when it does.
Where it does not, and for a server started without its unit, the start is refused while swap is on.
The way forward is then a user manager that holds the controller, or turning swap off as the last section says.

The farm's memory can then not be paged out, so a full RAM root presses on the machine's other programs.
`lym peer ram-root 16384` lowers the root to its least size, and it goes no lower,
so a laptop with little more memory than that is a poor farm for a hub on `ram`.
The root takes memory only for the files in it, so one that serves hubs on disk alone holds little more than the temporary files of the runs under way.
A laptop that hibernates writes the RAM root to disk with the rest of its memory.

## Moving machines an earlier build linked

A farm whose machines were linked before `lym peer join` existed moves in one round on each machine:

1. Install the new `lym` there.
2. Run `lym peer join` with the role wanted, `--send` or `--farm-for all`, from a shell outside any lym session.
   It forgets the peers of the earlier build, with their keys and key lines,
   and restarts a running peer service through its unit.
   For a service outside its unit it names the process to end.
   A WSL machine that reads no tailnet status until its Windows script has run restarts nothing at the join.
3. On a farm with a farm user, run the peer setup script the join prints.
   On a WSL farm, first run the Windows script when the join names it, which ends with `lym peer start`.
   The peer setup script installs the new `lym` for the farm user, with the login the peer service uses.
   The join and `lym peer list` name the script as lacking until it has run.

The farm is down from the first machine's upgrade until both ends have joined.
Every later release travels over the links.

On a farm machine with swap on, check after one run that the farm server uses none.
Both files must read 0:

```
cgroup=/sys/fs/cgroup$(systemctl --user show -p ControlGroup --value lym-farm-server.service)
cat "$cgroup/memory.swap.max" "$cgroup/memory.swap.current"
```

## Settings the Windows script leaves alone

The Windows script adds a missing setting and never changes one that is present.
Beside a `memory` that is smaller than its target, or that it cannot read,
such as one with a `G` unit, a decimal or plain bytes, it prints the target RAM root size below names.
The server's start probe names a wrong one, as the last section lists.

- `networkingMode=nat` is required.
  The server probes that a connect to a closed loopback port is refused within a second,
  which mirrored networking hangs.
- `vmIdleTimeout=-1` keeps the WSL2 VM, and the RAM root in it, from being shut down while no terminal is open.
- `swap=0` keeps a run's memory, and the files of a hub on `ram`, out of WSL's swap file.
  The farm user's server refuses to start while any swap is on.
- `[automount] enabled=false` mounts no Windows drive in the distribution.
  The server refuses to start while a drvfs or 9p mount whose source is a Windows drive is present.
  Remove any `/etc/fstab` line that mounts a drive as well.
- `[interop] enabled=false` keeps a run from starting Windows programs.
  The server refuses to start while the file lacks the setting.

A `memory` that is set stays the operator's own, larger or smaller than the target.
The RAM root follows it and never goes below its least size.
`guiApplications=false` stays the operator's own too; it leaves out the GUI layer a farm never uses.

Run `wsl --shutdown` from Windows after a change, so the next start reads the file,
and then turn the farm on with the desktop shortcut `Farm on-off`.

A sleeping Windows host also suspends the VM, so the farm is unreachable until it wakes.
A farm machine that is shut down when not in use needs no other handling:
gate runs stay on the hub's machine until it answers again,
bar those placed by `--host farm` or `beam.gate_host: farm`, which fail.

## What a run sends

The farm keeps a store of tree objects for each hub in the root the hub uses,
and a grant names the trees the store holds.
A run sends the tree of the worktree's commit as a pack of the objects the store lacks,
and then the files that differ from that commit as a tar stream.
A hub's first run sends its whole tree once, packed,
and a later run sends what changed since a tree the store holds.
No commit or history travels.
The stores count toward the farm's cache bound, and a trim removes a hub's store whole.
A kept build counts toward the same bound, and a trim removes it whole.
A worktree is sent whole as a tar stream when its pack cannot be made or is over the farm's bound,
or when the paths it removed make the run request too large.
Either way, a file with a secret's name, such as `.env`, stays on the hub's machine while it is not committed.
The names are those a push refuses, the shipped patterns and those of `fabric.secret_paths`,
and those of the settings files that may hold a registry's token: `.npmrc`, `.yarnrc.yml` and `nuget.config`.
A stderr line, also in a failed run's report, names each file left behind;
a tier whose tests need one runs with `--host local`.
A file the farm run writes under one of those names is not copied back, so the hub's own stays as it is,
and a cause of a failed run names it.

A tier whose tests read files outside the worktree lists their directories in `gate.tiers.<tier>.farm_data`,
such as `["~/.local/share/recordings"]`, and by default none is sent:

- Each entry is a directory below the user's home, written `~/<path>`.
  The home itself, a path outside it, an entry inside another and a directory reached through a link are refused.
- A farm run of the tier finds each directory, with its files, at the same place below its own home.
  The files are copies: what a run writes to them reaches neither the next run nor the hub's machine.
- The farm keeps each file by its content, under `disk` and `ram` alike.
  A later run sends only the contents the farm lacks, and the run's record lists those files in `sent_data`.
  The kept files count toward the farm's cache bound, and a trim removes the longest unused ones.
- A link in a directory must lead to something inside it, by a relative path.
  An empty subdirectory does not travel.
- A file with a secret's name stays on the hub's machine, also here, and the same stderr line names it.
  A pattern of `fabric.secret_paths` that holds a slash is held against the file's path below the home,
  such as `.local/share/recordings/key.bin`.
- The list must be in the hub's committed gate config.
  A list that differs from the last commit fails the farm run, and so does a directory that is missing or unreadable.
  The refusal names the way forward, and no command of the tier runs.
  A tier whose config now lists no directory is sent none, whatever the last commit lists.
- The request that names every file has a size cap, which allows a few hundred files.
  A tier over it runs on the hub's machine and says so.
- A farm of an earlier build that knows no such directories gets no run of the tier.

A run on the hub's machine reads the directories where they are, and the key changes nothing there.

The farm runs nothing from a worktree whose commit or changes git cannot read, such as one with no commit yet:
its tier runs on this machine instead, at times after a try on another peer.
A tier placed by `--host farm` or `beam.gate_host: farm`, or of a language row this machine keeps off,
fails once no peer can run it.
A hub whose fabric config cannot be read sends no run either, since its secret names are then unknown,
and such a tier runs on this machine.

A farm run whose packages ran over the package budget is run once more alone under the same lease, on the farm,
before the lease is released.
The farm reads how busy the CPUs its runs may use are, just before that re-run and just after it.
When other work kept them at least half busy, a time still over the budget is unconfirmed:
the package gets a notice instead of a budget finding, and the run's pass is not carried to a later call.
A farm of an earlier build reads no load, so there the time still makes a finding.
A re-run the farm cannot start, such as one a draining listener refuses,
gives the lease up and runs on this machine in slots of its own.
So does one that ends with no verdict on the farm.
A call placed by `--host farm` or `beam.gate_host: farm` and a language row this machine keeps off never run the re-run here, so their farm time is unconfirmed.
When it cannot run on this machine either, the farm time is unconfirmed:
the package gets a notice naming both causes instead of a budget finding,
and the run's pass is not carried to a later call.
A build that fails on this machine for the re-run still fails the run.

## What the farm installs itself

The farm installs no OS package itself, since an install needs root.
Nothing is installed there by hand beyond what the peer setup script does.
The OS packages `gate.farm.packages` names, and the libraries the toolchains of the hub's farm languages load,
travel over the peer link into the peer setup script, which `lym peer start` prints.
`lym peer list` on the farm machine names that script while the machine lacks one of them.
A farm that lacks one of those packages serves without it, and names it in its log;
a git or tmux below lym's floor keeps the farm from taking the hub's runs until it is upgraded on the farm machine.

A tier run goes to the farm in the language of its tier, whatever the hub's other languages are:
the row `gate.tiers.<tier>.scoper` names, or the only one `gate.languages` lists.
The farm installs its own toolchain of each language the hub lists,
which the hub's listener sends when the farm lacks the version a run needs:

- for go, the Go distribution of the hub's `go env GOVERSION`;
- for dotnet, the .NET distribution of the hub's `dotnet --version`, with that one SDK and the installed workloads;
- for python, the uv-managed CPython the anchor worktree's `.venv` was made from;
- for typescript, the official Node.js Linux distribution, the `node-dist` toolchain kind;
- for rust, a rustup toolchain directory, the `rustup` toolchain kind.

The .NET root may be `~/.dotnet`, where .NET also keeps the user's own state, such as certificates with their private keys.
So the farm is sent only the entries a .NET install consists of, and any other entry of the root stays on the hub's machine.

The Python toolchain travels with the hub machine's `uv`.
Its version is the interpreter's with uv's appended, such as `3.12.7+uv0.13.9`.

For Node the listener reads the `node` program on the `PATH` of the hub's gate calls, followed through its links,
and takes the distribution two levels above it.
It accepts a root laid out as nodejs.org's tarball, with `bin/node`, npm's package under `lib/node_modules/npm`
and `LICENSE`.
A system node under `/usr` or `/usr/local`, a version manager's shim and any other layout
keep the tier on the hub's machine, and the line names the way forward:
put an official tarball's `bin` directory, or the node nvm or fnm installs from one, on that `PATH`.
The version is what `node --version` prints, such as `v20.11.1`.
The farm is sent `node` and npm's package alone, with `npm` and `npx` written as scripts
that run npm's own files with that `node`.
Bound: the layout does not prove the node self-contained,
so a build laid out alike that links libraries the farm lacks fails on the farm.

The Rust toolchain is the sysroot `rustc --print sysroot` names in the anchor worktree,
so a `rust-toolchain.toml` there picks it.
The listener accepts a sysroot that holds `bin/rustc`, `bin/cargo` and `lib/rustlib`,
outside `/usr` and `/usr/local`.
A system rustc keeps the tier on the hub's machine,
and the line names rustup and `cargo install --locked cargo-nextest` as the way forward.
It travels without `share` and `lib/rustlib/src`, with the hub machine's `cargo-nextest` in its `bin`.
Its version is rustc's release with cargo-nextest's appended, such as `1.83.0+nextest0.9.85`;
a pre-release adds its commit date, such as `1.85.0-nightly.2024-12-18+nextest0.9.85`.

The listener reads each language's toolchain once, as it starts, in the hub's anchor worktree.
It drains once the anchor's toolchain of one of them resolves to another version,
so the next gate call provisions the new one.
A toolchain that cannot be read keeps the tiers of its own language on the hub's machine, and no other tier.
A version of a form no farm keeps, such as a development build's, counts as one that cannot be read.
A farm names the languages it runs, and is sent no toolchain of another.

The hub's machine reads its whole distribution at each connection and names it by a digest of its content.
A farm that holds another distribution of the same version is sent this one, and keeps the two side by side.
It computes the digest of what arrives itself, and refuses a distribution that has another than the one named.
So a hub's runs use the compiler its own machine has, whichever a farm got first.
After a refusal the farm closes the connection a minute later, and the next one sends the distribution again.
Each further refusal in a row makes that wait four times as long, up to six hours,
and the farm's down cause names the time.
A distribution that cannot be read at a connection is not sent,
and the runs of its language alone stay on the hub's machine;
the farm's next connection reads it again.
Bound: a worktree whose version is not the anchor's, but one the farm holds, runs the first distribution held of that version,
since the hub's machine names no digest for it.

A farm removes a distribution of any language once no run has used it for a week, at the server's start and while it runs.
The distribution a connected hub's machine provisioned counts as used for as long as the connection lasts.
One of another version stays past the week while a hub that was told of it has a run granted or under way.
A hub's machine that needs a removed distribution it provisions sends it again at its next connection.
A worktree of another version whose distribution was removed runs its tiers on the hub's machine until the farm holds that version again.
While the server runs, it removes one within about three hours past the week,
and first closes each idle connection whose hub was told of it, so the hub's machine connects again and reads what is held.

A worktree whose toolchain the listener neither provisions nor finds on the farm runs its tiers on the hub's machine.
The line names both versions and the way forward:
remake the worktree's toolchain as the anchor's, or rebuild the anchor's.

A run sends the dependencies the farm lacks from the hub machine's own cache:
Go modules from its module cache, and NuGet packages from its global packages folder,
those the projects' `packages.lock.json` or `obj/project.assets.json` files name.

The farm gets the worktree alone, so a run that takes a dependency from a path outside it stays on the hub's machine.
The line names the entry and its path, which is one of these:

- for Go, a `replace` in `go.mod` or `go.work`, or a `use` in `go.work`;
- for .NET, a project that a `ProjectReference` or a solution names;
- for Python, a package of `uv.lock` with a path source;
- for TypeScript, a link in `package-lock.json`;
- for Rust, a path dependency, a `[patch]`, a `[replace]` or a workspace member in `Cargo.toml`.

A Go `replace` to a path outside the worktree keeps the run on the hub's machine also when a `vendor` directory holds the module.
Bound: a source that `.cargo/config.toml` names, and a `go.work` above the worktree, are not read.

A Go run sends the module versions of the `go.sum` of every Go module in the worktree,
with or without a `go.mod` at its root.
A module under a `testdata`, `vendor`, `node_modules` or dot directory is left out,
unless the root's `go.mod` replaces a module with it.

A .NET run sends the packages of the projects its commands reach:
those of the solution or project file the tier's command, its build or its targets name,
and every project these reference.
A project outside them is neither restored nor read, so one this machine cannot restore keeps no run from the farm.
Every project of the worktree counts instead when the files do not tell:
for a command that is no plain `dotnet` call,
for one that names no file in a directory with several,
for a directory that may be an option's value,
and for a project reference that holds a wildcard or an MSBuild property other than the file's or project's own directory.
The packages of a project's `DotNetCliToolReference` items are sent too,
with those the tool's own restore resolved on the hub's machine, for a reference that writes out its version.
A tool whose package the hub's folder lacks after a restore newer than the file naming it is left out.
A restore with no lock file, a tool's included, also reads package versions that lose to a higher one, and what those depend on.
So the run sends the lowest version each dependency of a package of such a restore admits, and what that version depends on in turn.
One that only a package's `.nuspec` names is left out when the hub's folder lacks it.
The hub's folder is the one the restore used, as `packagesPath` in the project's `obj/project.assets.json` names it,
so projects of one solution may have different ones.
A package no such folder holds is read from the folder `dotnet nuget locals global-packages --list` prints.
On the farm every project restores from the farm's one global packages folder, also one that sets `RestorePackagesPath`:
the run's environment holds a `RestorePackagesPath` of its own, which NuGet's restore targets let win over the project's.
Bound: a `-p:RestorePackagesPath=` on a command's line still wins over it,
and so may the property of a project restored with `RestoreUseStaticGraphEvaluation`, which skips those targets.
A test that runs a `dotnet` command that restores, with a `NUGET_PACKAGES` of its own,
must set `RestorePackagesPath` to the same folder or to nothing,
since the run's `RestorePackagesPath` otherwise wins and the restore uses the farm's shared folder.

A run's `uv.lock`, `package-lock.json` or `Cargo.lock` is the one of the folder its tier or build runs in,
or else the nearest above that folder in the worktree.

A Python run sends the wheels of the registry packages an install from its `uv.lock` reaches on the farm,
those of the development groups of a workspace root that is no project itself included.
This machine's gate call fetches them from the URLs the lock names and checks them against the lock's SHA-256.
It keeps them in `.lym/farm/fetched/uv-lock`, the `uv-lock` dependency kind's directory of the hub's fetch root.
The farm keeps them in `deps/uv-lock` among the peer's caches, the kind's directory of its dependency root.
The farm holds a package's wheels per CPython, so a farm whose CPython changes is sent them again.
A Python tier with no readable `uv.lock` stays on the hub's machine, naming why.
So does one whose `uv.lock` is of another version than 1.
So does a worktree whose install reaches a package from git, a URL or a local folder of wheels.
So does one whose install reaches a package with no wheel for the farm's CPython and architecture.
So does a run whose command installs from the addresses the lock names, with `uv sync` or `uv run`;
[python-hub.md](../languages/python-hub.md#the-farm) names the commands that install from the sent wheels.
The farm machine's glibc must be at least as new as the `manylinux` level of every wheel a run installs.

A TypeScript run sends the registry tarballs of its `package-lock.json`, of `lockfileVersion` 2 or 3,
that an install on the farm takes.
Those are the entries installed below a `node_modules` directory at any depth, bar links,
packages that another package's tarball bundles,
and packages whose `os`, `cpu` or `libc` excludes Linux with glibc on the hub's architecture.
This machine's gate call fetches them from the URLs the lock names and checks them against the lock's SHA-512.
It keeps them in `.lym/farm/fetched/npm-lock`, the `npm-lock` dependency kind's directory of the hub's fetch root.
The farm keeps them in `deps/npm-lock` among the peer's caches, as an npm cache's content directory,
each tarball under its SHA-512.
Each run gets its own npm cache in its temp directory, named by `npm_config_cache`,
whose content directory links to the farm's.
An offline `npm ci` there reads the tarballs by the integrity the lock names
and writes nothing into the shared directory.
A TypeScript tier with no readable `package-lock.json`, or one of version 1,
stays on the hub's machine, naming why.
So does a lock entry from git, a file or any other source than an `https` registry URL,
and one with no SHA-512 integrity.
So does a registry that refuses a tarball's fetch as unauthorized or forbidden,
since the gate call fetches with no credentials;
the line names the lock entry and the registry's host.
The farm's `npm ci` reads no registry, since the run's npm cache holds the tarballs and `npm_config_offline` is true.

A Rust run sends the crates.io crates of its `Cargo.lock`, from crates.io's git or sparse index alike.
This machine's gate call fetches each from crates.io's download URL, checks it against the lock's SHA-256 checksum,
and unpacks it in `.lym/farm/fetched/cargo-lock`,
the `cargo-lock` dependency kind's directory of the hub's fetch root.
The farm keeps the unpacked crates in `deps/cargo-lock`,
each with a `.cargo-checksum.json` that names the lock's checksum.
A Rust tier with no readable `Cargo.lock` stays on the hub's machine, naming why.
So does a lock package from git or any registry other than crates.io, and a crates.io package with no checksum.
A workspace member or path dependency inside the worktree travels with the tree.

[rust-hub.md](../languages/rust-hub.md) describes a Rust hub's farm in full.
[typescript-hub.md](../languages/typescript-hub.md) describes a TypeScript hub's farm in full.
[python-hub.md](../languages/python-hub.md) describes a Python hub's farm in full.

Each dependency kind keeps its files in a directory of its own, on both ends:
the hub's fetch root, `.lym/farm/fetched/<kind>`, holds what a gate call fetched for the kinds that fetch,
and the farm keeps the cache the run reads among the caches of the caller's peer, which that peer's runs alone share.
Those lie in `peers/<peer>/` in the farm's disk root or RAM root, see Disk or RAM below.
On a machine that serves as the operator's own user they lie in `stores/<peer>/` in that root.
The Go module cache is `gomodcache` and the NuGet global packages folder is `nugetpackages` there.
The `uv-lock`, `npm-lock` and `cargo-lock` kinds keep `deps/<kind>` there.
`deps/uv-lock` is the flat wheel directory, and `deps/npm-lock` is an npm cache holding its content directory alone.
`deps/cargo-lock` holds a directory per crate, `<name>-<version>`, as a cargo directory source lays it out.

A kind that needs more than a shared directory readies each run before its first command,
in the run's own directories.
The farm calls that run preparation for the run's language and for each other language whose toolchain the run gets.
It returns the entries the kind sets over every build and command of the run, beside the row's `run_settings`.
`npm-lock` makes the run's own npm cache in the run's temp directory,
links that cache's content directory to the shared one, and sets `npm_config_cache` at it.
So npm's index, temporary and `npx` files stay in the run, and the shared tarballs are only read.
`cargo-lock` makes a directory source in the run's temp directory,
a link to each crate the run's lease names whose checksum file is in place,
and a cargo home whose `config.toml` replaces crates.io with that source; it sets `CARGO_HOME` at that home.
So a crate the farm is still receiving never reaches a run's cargo, and cargo's own files stay in the run.
Bound: a worktree's own `.cargo/config.toml` outranks the cargo home's,
so one that replaces crates.io itself wins on the farm.

The farm runs no install step of its own for any language.
For a TypeScript hub the install is `gate.languages.typescript.build`:
a tier with `gate.tiers.<tier>.shared_build` set to true runs it in the farm run's tree,
and `npm ci --ignore-scripts` there installs from the run's npm cache.
A package that needs an install script does not work there, as it does not locally.
A tier without `shared_build` gets no `node_modules` on the farm and fails there.
The worktree on the hub's machine gets no `node_modules` from such a run.
The farm never fetches from a feed, so a private feed needs no credentials on the farm.
A package the farm needs and the hub's folder lacks fails the gate call with a refusal that names it,
until `dotnet restore` fetches it there.
For a package that restore does not fetch, remove the `obj` directory whose assets file still names it,
then restore again.
A .NET project the run reaches with neither a lock file nor a successful restore result as new as its project file
is first restored in the worktree, which also fetches a package the hub's folder lacks.
When that restore fails, some calls are refused with the restore's errors:
a call whose host is `farm` and a run of a language this machine is kept off.
Any other call runs on the hub's machine and prints them.
The same calls are refused when a lock or assets file of the worktree cannot be read.
A restore that writes its result outside the project's own `obj` directory,
as under `UseArtifactsOutput`, counts as failed unless it leaves a `packages.lock.json` beside the project;
set `RestorePackagesWithLockFile` to `true` for such a project.
A restore on the farm makes no NuGet vulnerability audit, since the farm reaches no feed;
a project that sets `NuGetAudit` itself still gets what it sets.

For a .NET hub the farm machine needs the libraries the .NET runtime loads: `libunwind8`,
and `libicu-dev`, which brings the release's ICU.
For a Rust hub it needs `gcc` and `libc6-dev`, since rustc links a test binary with the system's C compiler.
The peer setup script installs them once the hub is accepted.

A run's PATH holds its tier's toolchain first and then those of the hub's other languages,
with those languages' settings and libraries.
A run also sends the farm the dependencies of those languages from this machine's cache,
those the lock files of each tier of such a language name.
A tier whose dependencies cannot be sent is left out with a warning, so the other tiers' still go.
When they would take the run's lease request over the farm's cap,
those of a language `gate.farm.toolchains` does not name, other than the run's own, are left out.

A hub whose tests also run the toolchain of a language `gate.languages` does not list names that language in `gate.farm.toolchains`,
such as `lym config gate --set farm.toolchains=[dotnet]` for a Go hub whose tests run `dotnet`.
The farm then gets this machine's toolchain of that language too, as it resolves in the prime.
A language `gate.languages` lists needs no entry.
A python entry sends its CPython alone, with no wheels, while a Python tier's language sends both.
That CPython travels with the hub machine's `uv`, and a typescript entry's Node distribution with `node` and `npm`.
So a Go hub whose tests run `uv` or `node`, as lym's own do, names `python` and `typescript` there.
With no `.venv` in the prime, the python entry is the uv-managed CPython that `uv python find` picks,
so the hub machine needs one, such as `uv python install` makes.
A language whose toolchain this machine lacks is left out.
When this machine cannot send every dependency of a language that the farm needs,
such as a NuGet package its cache lacks, none of that language's is sent.
The tests that need what is left out skip on the farm, even those whose own dependencies this machine holds.

A tier whose tests run only on Windows sets `gate.tiers.<tier>.farm: false`,
which keeps its runs on the hub's machine.

The upkeep checks, `lym gate test --gate upkeep` with no `--host`, go to the farm whenever one is up,
whatever `beam.gate_host` and a tier's `gate.tiers.<tier>.farm` say;
they run on the hub's machine while no farm is up, or when a bar or a failed farm attempt keeps a tier run there.
A test of theirs that skips on the farm for a program or host capability the farm lacks stays skipped there,
named in the call's output, and is not run again on the hub's machine.
A test that skips there for a program the farm run had on PATH fails the run instead:
the toolchain program of the tier's language, or of another language whose toolchain the run got.
The farm's result of the run names those toolchains,
so another language of the hub counts only when the farm listener could read its toolchain
on the hub's machine.
A call's own `--host` replaces that placement.

A `--gate finalize` call with no `--host` prefers the farm under `beam.gate_host: auto` as under `farm-first`,
and a farm that is gone never stops it.
It waits at most two minutes in all, over every tier run, for a peer expected back,
and then runs on the hub's machine.
A farm attempt of it that ran nothing, or that the farm failed, goes to a connected peer within that bound,
or else to the hub's machine.
A rerun that the farm fails too goes to the hub's machine.
One line of the output says that the farm is gone or takes no run, how long the call waited,
and that the run goes to the hub's machine.

A call placed by `--host farm` or `beam.gate_host: farm` waits on peers alone and fails when none can take a run.
A run a bar keeps on the hub's machine still runs there, on a hub with the farm off or no peer too.
So does a run that cannot be sent to any farm,
except a .NET run whose restore failed, and a run that meets an unreadable .NET lock or assets file or Go `go.sum`.
For a run the hub's machine takes for either reason, the exit code is that of the run there,
and a closing line that opens with `gate test: not on the farm:` names each tier run there and why.
The skipped tests of a passing farm run and the tests the farm is expected to skip run on the hub's machine too.
The rerun of a failed farm attempt of a call placed by `--host farm` or `beam.gate_host: farm`,
or of a finalize call that prefers the farm, goes to another peer than the one that failed it while one is up.
A run whose lease a draining listener withdrew waits for the new listener, or goes to another peer.
A peer that refuses runs, as after a build mismatch, is passed over, and the call's output names the peer and the cause.
A refusal names the step no peer could take, such as `guard tier0` or `vet tier0`.

A crash of a Go toolchain program on a farm machine, such as a compiler panic or a fault of `go vet`, judges no code.
The run is repeated before any fixer runs, and the output names the machine and its toolchain.
The repeat goes to another host, or to the same farm machine when no other peer is up
and the call keeps off the hub's machine or is a `--gate finalize` call that prefers the farm.
A crash repeated on that same machine is a farm fault, after which such a finalize call runs on the hub's machine.
A crash that a second farm machine repeats counts as a failed run.

A run that fails on the farm, with no failing test, because the farm lacks a dependency of it judges no code either.
lym reads that from the error of `go`, `dotnet restore`, `npm`, `cargo` or `uv` in the run's output.
A run in which a build also fails of the code itself counts as a failed run.
The output names what the farm lacks, and the run's record lists it in `farm_lacks`.
The run is repeated as one with no verdict is, on the hub's machine unless the call keeps off it.
A dependency the hub's machine lacks too fails a repeat there, which counts as a failed run.
A farm that lacks it in the repeat as well is a farm fault.
A call that keeps off the hub's machine cannot tell a NuGet package the hub's machine lacks too
from one only the farm lacks, so both end as a farm fault.
For a NuGet package, `farm_lacks` holds the restore error,
which names the package, or for `NU1301` the package source.
For an npm package it holds the tarball's URL, and for a crate or a Python package its name or requirement.

A run the farm gave no verdict, in its attempt and its one rerun, is a farm fault and no test failure,
unless the call then runs it on the hub's machine.
So is a run that no peer could take.
A run of a tier with `results: junit` is the exception when its command failed on the farm
and sent back no whole JUnit XML file.
A `--gate finalize` call that prefers the farm runs it on the hub's machine after the rerun, and that run judges it.
For a call that keeps off the hub's machine it counts as a failed run.
A command that a crash signal, a resource shortage, a guard or a cap ended is no such exception.
A call in which no failed run judged the code then closes with a `lym gate test: farm fault:` line.
No fixer runs for such a call.
A landing gate under the parent lock keeps the lock and runs again by itself,
after a wait that grows to fifteen minutes, and the orch gets one notice of it.
A gate after a landing fixer's turn halts as `no-failing-run`, and `lym loom resume` runs the gate again.
So does the run of a failed landing gate's tests on the parent commit.
The verify gate of a loom row, and the red-first gate of a darn writer, also run again by themselves,
after pauses that grow to fifteen minutes and take none of the writer's time.
Once the pauses of one check add up to four hours, the row halts, and `lym loom resume` runs the gate again.
Each later check of the row counts its own four hours.
For any other call, the way forward is to wait until `lym gate status` shows that the farm takes runs,
then to run the same command again.

On any other call, a passing farm run whose tests skipped for a program or host capability the farm lacks
stands for its other tests,
and only the skipped tests run again on the hub's machine, a skipped subtest without its siblings.
The tests the farm skipped in its last passing run of the tier start there beside the farm run,
as soon as the worktree has been sent.
When that last run left a test out with the gate's own `-skip`,
an earlier run that did not leave it out decides whether it starts.
A farm run that does not pass ends them,
and a full slot pool on the hub's machine delays only them, never the farm run.
A skipped test that was not among them runs once the farm run has passed.
A test that ran on both machines fails the tier when it failed on either.

A skip counts so when its reason names Landlock or the user bus, or says one of these:

- a program is not on PATH;
- the test was skipped inside a farm run, whose sandbox keeps the test from judging its code;
- the host has no systemd user manager to cap a scope's memory, or has no uv-managed CPython;
- a host name does not resolve there;
- the host refuses an unprivileged PID namespace;
- its user manager does not hand the cpu controller to a scope;
- the host lists no memory.events or no cgroup v2 path for a process;
- the kernel does not list a process's children in /proc, or the host keeps no dpkg status;
- the host's git is below a version a test needs or cannot create a reftable repository;
- npm's local cache lacks what a test installs, or cargo-nextest is not installed.

The reason is the test's own line in a Go run, and the skip reason in the results file of a tier that reads one.
vitest writes no reason into its file, so a skip of its tests never counts so.

The call's output names every test it moved, and the tier fails when one of them fails, cannot run there
or never runs there.
The tier's run record counts the moved tests in its test counts,
and holds the tests and test binaries started for them in `skipped_rerun`;
`lym gate report` gives their totals per call in `skipped_rerun_tests` and `skipped_rerun_binaries`.
A `tier_runs` row of the report gives their start in `skipped_rerun_start`:
it lies before the farm part's end, `start` plus `wall_seconds`, when they started beside it.
A tier whose counter cannot select tests by name, or whose command takes no targets or no `{args}`,
runs again whole instead.
On a machine that keeps the language row off itself that whole rerun goes to a connected farm,
and the tier fails when tests skip there too.
Only the `go-json` counter selects tests, with `-run`.

A vstest tier that asks for a TRX results file, or runs more than one invocation, stays on the hub's machine too.
So does a tier with `gate.tiers.<tier>.results` junit that runs more than one invocation.
A `nextest` tier's JUnit file path lives in a tool config file,
which the run's request carries and the farm writes beside its JUnit file.
A JUnit file over 32 MiB leaves the farm attempt with no verdict,
and the tier runs again as after any attempt with none.

The files a farm run's tests write in the tree, new or changed and not ignored, come back to the worktree,
and a stderr line names those whose content or executable bits changed.
A file is dropped when the files together pass 32 MiB, when the run writes more files than its result names,
or when the worktree cannot take it.
Deletions and entries that are no regular file never come back.
Nor does a file that could run code on the hub's machine:
a hidden file or one in a hidden directory,
a name that is no clean path below the worktree,
and a source, test runner, build, project or test configuration file of a language lym knows, in any letter case.
A source file in a directory such as Go's `testdata` is no such file, so a golden there comes back.
A stderr line, also a cause of the call, names or counts what was dropped, and one names what was refused.
Another says when the farm could not list the run's files.
The way forward of each is tests that write outside the tree,
or those files made in the worktree without a gate call.
Nor does a file written under the name of an uncommitted secret file that stayed on the hub's machine.
A line of its own, also a cause of the call, names it, and its way forward is `--host local`.
A write to a git-ignored path neither comes back nor shows in any stderr line,
and that covers a tracked file that an ignore pattern matches.
A run on the hub's machine leaves such a write in the worktree.

A call whose farm runs skipped tests closes with a line of its own counting them,
and how many of them did not run on the hub's machine either, which the call's verdict does not cover.

A `shared_build` tier's run goes to the farm.
The first such run there with each build step runs that step first,
and the farm keeps the tree a passing build left,
so the call's later runs there with the same step skip it,
while a run of the build alone, whose scope selected no test class, stays on the hub's machine.

The farm's server updates itself only to a release signed by the key the farm machine trusts
and newer than the one it runs.
A listener whose machine holds such a release sends it,
and the farm takes its `lym` once its active runs end and the probe passes.
The farm takes that key from its own machine and never from a caller.
A start fetches no build:
the farm's `lym` changes by a signed release or by a run of the peer setup script with the operator's `lym`.
The farm takes no run of a hub whose build differs from the farm's and that holds no verified release,
and the farm's down reason names both builds.
A call that never falls back to the hub's machine then fails before it queues for a slot,
and the farm takes the hub's runs again once a signed release has reached it.

## Parallel settings on the farm

A tier run on the farm is sized by the farm machine, not by the caller's tier settings.
The farm names how many CPUs its runs may use with each lease,
fewer than the machine has while its thread count or gaming mode holds it to some of them,
and a run on it renders the tier's `{parallel}` with that count.
It also replaces a `GOMAXPROCS` the tier's env sets with that count;
a tier that sets none keeps Go's default on the farm.

`gate.farm.tier_parallel` sets another count for a tier on one farm, under the farm machine's name,
and it takes a machine override.
The name is the farm's `machine` that `lym gate status` shows;
a farm paired later takes none of another farm's counts.
A layer's entry for a farm replaces that farm's whole tier mapping from the layer below,
so a machine file sets every tier count it wants for that farm:

```
lym config gate --layer machine --set farm.tier_parallel.<farm machine>.tier1=8
```

A run that falls back to the caller's machine, or is rerun there after the farm gave no verdict,
keeps the caller's own settings.

The farm's server offers one pool of run slots, and every peer's and paired hub's runs share it.
No peer has a cap of its own, so one busy sender can fill the pool until its runs end.
The farm machine's operator sets the pool with `lym peer join --slots`, or with `lym peer slots`:

```
lym peer slots 4
```

`lym peer slots` shows the old and the new pool and the machine's hardware threads, and asks for one yes at a terminal.
`--yes` answers that question,
so the operator's own login with no terminal, such as an admin login to the farm machine, can run it.
It refuses under a lym strand, `--yes` or not.

The server reads the pool again at every lease and resizes while it runs,
so a change that raises it takes effect with no restart, and its queue report names the current pool.
A pool that shrinks leaves the runs that hold slots alone, and grants nothing new until enough of them end.
A pool above the machine's threads is named in the output of both verbs and never refused.
Gaming mode lowers the pool for a while, see Gaming mode on a WSL farm above.
No hub's config names a count.

## Disk or RAM

`gate.farm.storage` in a hub's gate config says where a farm keeps that hub's files, `disk` or `ram`.
`disk` is the default.
The files are the caches, the tree stores, the kept builds, the data files and the run directories.

A farm machine has a root for each:

- the disk root is `disk` below the farm server's install directory, so `/var/lib/lymfarm/disk` under a farm user;
- the RAM root is the tmpfs at `/srv/lf`, see RAM root size below.

Nothing of a hub on `ram`, compiled code included, reaches the farm's disk.
The toolchains hold no hub's code and stay on disk for both.
A run sees its files below `/srv/lf` in either case.

The temporary files of a run of a hub on `disk`, all it writes below `TMPDIR`, lie in the RAM root while that has room.
A test suite that makes and deletes many small files then does not wait for the disk,
and the files are gone from RAM once the run ends.
The farm counts 1536 MB for each such run, beside the free space it keeps for hubs on `ram`.
When the RAM root lacks that room, the run has its temporary files on disk;
it neither waits nor fails for it, and the farm server's log says so.
Nothing limits a run to its 1536 MB.
One that fills the RAM root is repeated as any run that ran short of free space.
When such a run's temporary files then hold more than its 1536 MB,
its hub's runs keep their temporary files on disk from then on, until the farm server starts anew.

`TMPDIR` in the RAM root is on another file system than the run's tree and home,
so a rename or hard link from one to the other fails there, and a program must copy instead.

The farm drops from its disk root what no run has used for a day, at the server's start and while it runs.
It keeps what a run under way may use.
A hub that changes to `ram` has what it left on disk removed at its next run on that farm.
The farm cannot tell the caches of one machine's hubs apart,
so the other hubs of that machine then fill their caches on disk anew.

A machine that drops its farm role with `lym peer join --farm-for none` leaves a running farm server up
until its runs have ended and the server has removed the peers' files from its disk root, and then stops it.
A server that is down at the drop, or ends before the files are gone, is not started for them, so they stay.
`lym peer leave` does not wait for that, so files on disk may stay.
Before leaving, run `lym peer join --farm-for none` and wait until the farm server has stopped.

The farm machine has its own say:

```
lym peer disk-root
lym peer disk-root off
lym peer disk-root on
lym peer disk-root 100000
lym peer disk-root auto
lym peer disk-root empty
```

- With no argument it shows whether the machine allows disk, and the bound.
- `off` allows no disk: a hub on `disk` then runs in the RAM root there and the gate call says so,
  and the disk root is emptied.
  `on` allows it again.
- A number sets the bound in MB, and `auto` goes back to the default:
  204800 MB, or half of the disk's free space, with what the root holds counted as free, where that is less.
- `empty` has the running server empty the disk root within a minute or so.
  What a run under way may use goes once that run has ended.

The bound covers the files of running runs as well as the caches.
Past it, or with too little of the disk free, the farm removes the least recently used items and lets new runs wait,
by the same rules as for the RAM root.
In WSL the free space is that of the distribution's virtual disk, not of the Windows disk that holds it,
so set a bound that the Windows disk has room for.

A tmpfs takes memory only for the files in it.
So a machine that allows disk needs no other size for its RAM root:
an hour after the last run of a hub on `ram` the server removes the caches there.
Only the temporary files of runs on disk then take memory there, until a hub on `ram` runs again.

A farm or a hub of an earlier build knows no such setting, and its runs use the RAM root.
A gate call of a hub on `disk` says so when the farm put the run in RAM.

`lym gate status` shows `ram_root` and `disk_root` as of the farm's last queue report,
each with its `size_mb`, `free_mb` and `bound_mb`, and for the disk root also `held_mb`, about what it holds.

## RAM root size

The farm's RAM root at `/srv/lf` takes the memory the farm machine has,
less 2 GB per run slot for the slots' test processes and 4 GB for the machine's own processes,
and never less than 16 GB.
The slots are the machine's pool, or two per 16 hardware threads while none is set.
In WSL the memory is what WSL has, which `memory` in `.wslconfig` sets.
The Windows script's target for it is the host's memory less 8 GB for Windows,
and never less than the farm needs: the least or set root size beside the slots' and the machine's own memory.
It sets that target only where `memory` is missing, and keeps a value the operator set.
An own-user machine in WSL gets no Windows script:
WSL's memory, which `.wslconfig` `memory` sets and which defaults to half the host's, bounds the root,
and a larger memory there grows it.

`lym peer ram-root` shows the size with the memory and slots it follows.
`lym peer ram-root <MB>` sets a size of 16384 MB or more in place of that,
and `lym peer ram-root auto` drops it again:

```
lym peer ram-root 32768
```

Except on a farm-user machine in WSL,
it refuses a size above the machine's memory less the slots' and the machine's own, though never 16384 MB.
On a farm-user machine in WSL the Windows script fails instead at a set size above the memory WSL has,
16384 MB excepted, and the RAM root keeps its size.

An own-user farm server reads the size before each grant and mounts its RAM root again when the size changed,
whether the set size, the slots or the memory changed it.
A size below what the root's files hold is not taken, and the server logs it and keeps the size it has.
A farm-user machine in WSL mounts its RAM root from the Windows script, which a farm server without root cannot redo:
`lym peer start`, and every peer verb that names root steps, names the Windows script as lacking
while the RAM root it mounted differs from a set size, or by more than 256 MB from the size the memory calls for.
Run `lym peer start`, which writes the script anew, and then the script.

A hold or busy refusal for low free space names the root's size beside its free space.
The farm grants a run only while the RAM root has 4096 MB free,
and 1024 MB more for each run that already holds slots.
The share for running runs never raises that past half the root's size.
What runs on disk may still write of their 1536 MB for temporary files comes on top of that, with no such cap.
Short of that it removes the least recently used cache items and lets new runs wait until the space is there.

## Throttling a farm machine for a while

A farm machine that is also a desktop lags under the farm's full load.
`lym gate farm throttle on` holds it at one run slot and `-p=2` for a while, and ends by itself:

```
lym gate farm throttle on --for 2h
lym gate farm throttle off
lym gate farm throttle status
```

`on` holds the farm machine at one slot and a parallel of 2 for every tier this machine sends there,
from every hub on this machine, until `--for` runs out, 4h when it is left out, or `off` ends it.
The parallel replaces the tier's `{parallel}` and the `GOMAXPROCS` its env sets, as `gate.farm.tier_parallel` would,
and this machine's runs there wait for one another, so one runs there at a time.
Under a throttle, this machine's runs reach the farm machine in the order they take its slot, not by priority,
and a run that chooses between this machine and the farm does not count the runs that wait for that slot.
A run already on the farm keeps its settings.
The farm machine is named by its machine name, as `lym gate farm throttle status` lists it;
with one farm machine paired the name may be left out.
The paired farm machines are the linked peers that run tier runs for this machine,
so one that is no longer linked leaves the list.
`status` prints, for each paired farm machine, whether a throttle is on and when it ends.
A machine whose throttle record cannot be read is listed with the cause, and `off` rewrites the record.
A farm machine that serves as the operator's own user takes no throttle and is not listed;
`lym peer slots` on that machine lowers its run slots instead.

The throttle is machine state in the farm machine's directory under the per-user lym state directory,
`farm-machines/<farm machine>/throttle.json`, never a config edit, so ending it leaves no config behind.
It names the farm machine by its public key, so it holds on when the machine is renamed.
While the directory of a name holds another linked farm machine's throttle,
the machine that now has the name uses `farm-machines/<farm machine>-<hash>`,
where the hash is the first 12 hex digits of the SHA-256 of its public key.
While no throttle is on, the farm machine's pool of slots and `gate.farm.tier_parallel` apply.
A gate call placed while a throttle is on records its end as `throttled_until` in its placement record,
and its summary line says `farm-throttled` after its host.
The farm field of reed's status bar shows the throttle and its end, and a click on the field turns it on for 4h, or off.
The click works with one farm machine paired;
with several it is refused, and the verb is run with a name.

## When the server refuses to start

The server probes the machine before it starts and refuses while any probe fails:

- the server runs as root;
- swap is on, and no systemd unit keeps the server out of it,
  see Swap on a machine that serves as your own user above;
- in a WSL distribution, a Windows drive is mounted in it;
- in a WSL distribution, `/etc/wsl.conf` lacks `[interop] enabled=false`;
- a connect to a closed loopback port is not refused within a second, as under mirrored networking;
- a runner cannot make its namespaces or install its filter, which `wsl --update` repairs.
  A runner's namespaces sit in a user namespace of its own, which the farm user makes without root,
  so a distribution that refuses unprivileged user namespaces fails this probe too.

The server takes a machine for a WSL distribution when the kernel's release names Microsoft,
or when `/proc/sys/fs/binfmt_misc/WSLInterop` exists.

A server with no tmpfs at `/srv/lf` serves without a RAM root and grants no run:
run the Windows script once more, which mounts it, and end the farm server, which the peer service then starts again.

The cause and its way forward print in the start's log, `/var/lib/lymfarm/start.log` in the distribution,
or `farm-own-user/start.log` under the per-user lym state directory on a machine that serves as your own user.
Fix each cause named there.
When the cause is a `.wslconfig` or `wsl.conf` setting, run `wsl --shutdown` from Windows
and then turn the farm on with the desktop shortcut `Farm on-off`.
On a machine outside WSL, turn swap off with `sudo swapoff -a`,
and remove what turns each swap on at boot: its line in `/etc/fstab`, or its systemd swap or zram unit.
Then run `lym peer start` on the farm machine, which has its peer service start the server at once.
