# Setting up a gate farm

A gate farm is a second machine that runs the hub's gate tier runs.
This page is the one-time setup of a farm that is a Windows machine running WSL2 with an Ubuntu distribution.
The farm server is `lym` itself, as `lym farm serve`, and runs inside that distribution as the unprivileged farm user `lymfarm`.
The operator runs two root steps on the farm machine, both written by the farm machine's own `lym`:
the Windows script `lym-farm-setup.cmd`, from Windows, and then the peer setup script, see Peers below, inside the distribution.
`lym peer start`, run in the distribution, writes both and prints the command that runs each.
lym on the hub's machine does the rest over SSH as that user:
it installs or updates `lym` in the distribution and starts its farm server there, and the server dials the hub's listener.

The hub never logs in as root.
Root in a WSL2 distribution can mount any Windows drive and turn interop back on, so root there reaches the Windows host's files,
and every process on the hub's machine that can read its SSH key would get that root.
So every step of the farm that needs root runs on the farm machine, from the operator's two setup scripts,
and the hub's key is authorized for the farm user alone.

## Pairing

On the hub's machine, from a worktree of the hub:

```
lym config gate --set farm.enabled=true
lym gate farm pair --ssh ssh://lymfarm@<farm machine>:2222
```

The verb refuses until this machine has joined with `--send`, see Peers below.
`--ssh` writes `gate.farm.ssh` to the machine layer: the destination the hub's machine reaches the distribution at, as the farm user.
It refuses a destination that logs in as any other user, root above all, and names `ssh://lymfarm@...` as the way forward.
The port is the one the distribution's sshd is to take; it must not be one Windows itself serves.
The verb creates the hub's farm token when there is none, keeps its own `lym` as the farm's server,
and starts the hub's listener.
It writes no script: the farm machine's own `lym` writes both root steps, and the verb names `lym peer start` in the farm machine's distribution.
It starts no farm server until the two machines are linked as peers, see Peers below.
The verb refuses a package of `gate.farm.packages` whose name is no Debian package name.

The verb then logs in to the farm machine over SSH as the farm user, with this machine's key for the hub's chosen peer,
and asks with the word `packages` which of the hub's packages it lacks.
A pairing with no chosen peer, or whose `--ssh` names another machine than that peer's, holds no key to log in with:
it asks nothing, says `lym peer start` is to run on the farm machine, and names the peer cause or the other-peer line.
A chosen peer that serves as its own user is no login target: with no `--ssh`, the verb readies this machine's side alone,
serving this machine's loopback by default, and says that the peer connects by itself once `lym machine start` runs there.
The verb then hands its pairing to every other live farm-user peer of the hub too, so each holds the hub's language row and a changed `gate.scoper`.
A further peer whose hand-off fails gets a line naming it, and the pairing still succeeds.
A farm machine whose peer setup script has not run holds no line for the key, so it refuses the login.
A login whose installed `lym` there is older than the farm entry is refused naming a signed release of this build or later,
or a run of the peer setup script that `lym peer start` writes and prints on the farm machine.

- a farm machine that does not answer, or refuses the hub machine's key, needs `lym peer start` run in its distribution,
  and the root steps it prints run there, and the verb says so;
- one that trusts the key and holds every package needs no step there for this hub;
- one that trusts the key but lacks a package the hub needs, such as one `gate.farm.packages` gained,
  serves without it, and the verb names the packages it lacks and `lym peer start` with the script it prints.

When this machine's toolchain of the hub's farm language cannot be read in the hub's anchor worktree,
the verb says the farm listener reads none, so a tier run whose toolchain the farm does not already hold stays on this machine.
It names what the anchor lacks and the way forward: a program on `PATH`, or, for a Python hub's `.venv`, the `gate.build` command that makes it.
A gate call whose worktree's toolchain cannot be read names it the same way, on an `auto` call as on a `farm` one.

Run `lym peer start` in the distribution, optionally with `--ssh-port <port>`, which sets the SSH port the machine names to its peers.
It refuses, and writes nothing, until `lym peer join` there has opted the machine in, see Peers below.
It records the port and the machine's serving mode, writes both root steps and prints the command that runs each, a step only when it lags.
The Windows script is `lym-farm-setup.cmd`, which the farm machine's Windows host reaches at `\\wsl.localhost\<distro>\…`, the path `lym peer start` prints.
Run it from Windows when `lym peer start` or `lym peer join` asks for it.
It has two forms.
On a machine that joins with `--send` alone it holds only the status feed, which Peers below describes,
and the step that points the discovery port at WSL, at once and at every logon.
It then creates no farm user and changes no memory, SSH port or window.
For a machine that runs tier runs it asks for administrator rights, and then:

- in `%UserProfile%\.wslconfig`, under `[wsl2]`, adds `networkingMode=nat`, `vmIdleTimeout=-1` and `swap=0` where the key is missing;
- raises `memory` there to the host's memory less 8 GB for Windows, and never under what the farm needs,
  where the present value is smaller, a missing key counting as WSL's default of half the host's memory, see RAM root size below;
- in `/etc/wsl.conf`, turns on systemd and adds `[automount] enabled=false` and `[interop] enabled=false` where the section is missing;
- restarts WSL when it changed either file;
- installs no package: the peer setup script installs them;
- creates the farm user `lymfarm`, with a home and a bash login shell and no password;
- creates the farm user's install directory `/var/lib/lymfarm` and toolchain directory `/var/lib/lymfarm-toolchains`;
- writes into `/etc/fstab` the farm's RAM root: a tmpfs at `/srv/lf` of the size RAM root size below names, owned by the farm user and mounted at every start of the distribution,
  and mounts it, or mounts it again at that size when it is mounted already;
- stops a farm server still running as root from an earlier setup, drops the RAM root it mounted, and hands its install directory to the farm user;
- removes what earlier setups left: every scheduled task whose action runs a `lymfarm-setup.cmd`, the boot task `lymfarm SSH`
  with the keeper it ran, and the proxy and firewall rule of its ports, and names each task it removed;
- registers the scheduled task `lym farm logon`, which runs at the operator's logon with the highest privileges.
  The task opens the window `lym farm - keep open`, which keeps the distribution running and shows the farm's state,
  see Watching what a machine runs for its peers below.
  It points the SSH port, on every Windows address, at WSL's current NAT address and allows it inbound in the Windows firewall,
  and points the discovery port, 42099, at that address too.
  The discovery port listens on the host's tailnet address alone, read from the host's `tailscale`, with its firewall rule scoped to that address.
  After the SSH port is up the task retries that read for up to ten minutes, and skips it on a host with no `tailscale`.
  The task runs nothing inside the distribution as root;
- runs the task's steps once itself;
- registers the scheduled task `lym tailnet feed` and starts it once.
  It runs at the operator's logon and then each minute, shows no window, and is stopped after one minute:
  it pipes the host's `tailscale status --json` into `lym farm tailnet-feed` in the distribution;
- turns hibernation off, which also turns fast startup off;
- closes the windows `lymfarm SSH` and `lymfarm watch` of an earlier setup, once the window that replaces both is open;
- records its revision and port in a root-owned file under `/var/lib/lymfarm-setup`, only when every step succeeded;
- runs `lym peer start` as the operator's user, as its last step, which takes up the farm user the script made and prints the peer setup script to run;
  in a distribution that has not joined it refuses, and `lym peer join` there does the step.

It ends with `Ready` when every step succeeded, and otherwise with `Setup failed`, below the messages of the failed step.
It writes no SSH key, no sshd setting and no package:
the peer setup script, run inside the distribution, installs the packages and opens the login.

The farm comes back after a reboot once the operator signs in:
the `lym farm logon` task keeps WSL running and points the ports at WSL's new address.
The task appends its errors, each with its time, to `%ProgramData%\lymfarm\logon.log`.
Should the farm not answer after a reboot, read that log.
A Windows farm that reboots to the sign-in screen serves nothing until the operator signs in.
Whether the task sets the port proxy with no prompt is unobserved:
where it cannot, a hub's farm call finds the farm unreachable that boot until the operator runs `lym-farm-setup.cmd` again as administrator.
On a Linux machine with systemd, `lym peer start` writes and enables a user unit for the peer service
and, in own-user mode with a farm role, one for the farm server,
and enables lingering for the operator's user, so both come back at boot with no login.
A machine where lingering is refused names `loginctl enable-linger <user>` as a root step, once.
A farm user's server starts as before, from the first gate call that finds no farm connected, over SSH.
A machine whose disk asks for a PIN at boot still needs someone at its keyboard to enter it before the task starts.
The scripts never hold the farm token, so they may be copied over any channel.

Once the farm machine answers `ssh <destination>`, `lym gate farm pair` or `lym gate farm start` starts the farm,
and so does any gate call that may send tier runs to the farm while no farm is connected, at most once a minute.
A changed host key, a refused key or a failed start on the farm machine is a refusal naming its cause.
A start logs in as the hub's chosen peer with this machine's key for that peer, and sends the word `start`.
The login's stdin holds the hub's pairing.
The farm machine's forced command, its login, hands the start to `lym farm entry`,
which starts the farm's server in a session of its own, as the farm user, with its output in a log.
A start fetches no build.
The farm's `lym` is the operator's, which the peer setup script installs on the farm machine whenever it differs from the installed one,
and a signed, newer release a caller deploys or the farm machine shares replaces it, see Releases over the peer links below.
A farm that holds a release swaps to another only by update, by such a deploy or by its machine's shared release.
The deploy reaches the farm machine through its login, which runs no `lym`,
so a `lym` there that cannot serve never blocks the next release.
A swapped start whose start probes fail puts the previous `lym` back.
Each start keeps the hub's `lym` in `.lym/farm/lymfarm-bin/` and removes the builds there that no connected farm runs.
A start that finds a farm server running hands it the pairing.
The start's output goes to `/var/lib/lymfarm/<peer>/start-<hub>.log` in the distribution, `<peer>` being the hub's machine name,
and a gate call's background start logs to `.lym/farm/start.log` in the hub.
A second hub on the same machine needs no operator step.
`lym gate farm pair` with no `--ssh` and an empty `gate.farm.ssh` takes the destination of the hub's chosen peer, see Peers below.
A hub with no `gate.farm.peers` and no chosen peer takes the destination of the one farm machine whose record lists a paired hub,
and several such machines are a refusal that names `--ssh` and `gate.farm.peers`.
A gate call in a hub with `gate.farm.enabled` true and `gate.farm.listen` empty runs that pairing detached,
at most once per `farmcore.JoinRetry`, and logs its output to `.lym/farm/join.log` beside `start.log`.
The farm machine already trusts the machine's key, so the second hub sets up its own token and listener, and starts its farm server over SSH,
with no step on the farm machine unless the farm machine lacks one of its packages.
The farm user cannot install a package, since that needs root, so the operator runs the peer setup script that `lym peer start` prints.
A pairing that reaches the farm machine records the packages it lacks in `.lym/farm/lacking.json`,
and every gate call that may send tier runs to the farm prints a line naming them and `lym peer start`,
so the notice of a detached pairing reaches the operator, not only `join.log`.
The line stays until a pairing finds nothing lacking: run the peer setup script, then `lym gate farm pair`.
A hub that reaches the farm machine at another SSH host or port pairs with it as with another farm machine.
Pairing a hub with a farm machine leaves its pairings with the others in place, so a hub may pair with several.
A pairing records this machine's current key, which replaces the one the record held.

## Peers

A hub's tier runs leave its machine only for a peer: a machine linked with this one after both were opted in.
`gate.farm.enabled` stays the hub's switch, and `gate.farm.peers` lists the peer machine names the hub's code may go to, in preference order.
It takes a machine override, and a machine skips its own name, so one list serves every machine of the hub.
`gate.farm.ssh` keeps its meaning, the farm machine reached as the farm user, and counts as the first entry of the hub's peers:
the sender takes the record's entry whose SSH destination names the same user, host and port.
A hub that names only `gate.farm.peers` reaches its first linked peer at that peer's destination in the record, as the farm user.
A peer whose destination is of another user is skipped for the next candidate.

The operator opts a machine in from a shell outside any lym session.
`lym peer join` runs once on each machine: it opts the machine in, records its role,
does all that `lym peer start` does and restarts a running peer service, on one yes at a terminal.
The root steps it prints run on the farm machine.
The peer service finds the other joined machines on the tailnet and links with them, with no further step,
keeps the policy in step with the peer record and carries releases between linked machines.

The role is set then or by a later join, which changes only what its flags name:

- `--send`: the machine's hubs may send tier runs to farms.
- `--farm-for all` or `--farm-for <machine>,…`: the machine runs tier runs for every linked sender, or for those named.
- `--slots <count>`: the run slots the machine offers.
- `--trust-orch <machine>,…`: mail from those machines' orchs carries an orch's authority.
  A link carries mail from the orch of every linked machine, and from a machine not named it arrives marked untrusted.
  Mail over the Slack relay is trusted from any orch whose machine `lym approve` let through, as before.
  A message keeps the mark of the copy that arrived first, so name a machine that both routes reach.
- `--own-user`: the machine serves under the operator's own user.

`--send=false`, `--farm-for none` and `--trust-orch none` drop a part.
Both lists name machines already linked, or found on the tailnet by that same join.
`lym peer list` shows whether the machine joined, its role, pool, blocks and kept-off rows.
For each peer it shows the peer's role, the link as `tailnet`, `ssh` or `away`,
and whether runs may go there (`runs_there`) and run here (`runs_here`).
A direction that is not possible names its cause, the machine to change and the command to run on it.

Before its question a join asks every machine it can dial on the tailnet who it is, for up to ten seconds.
It shows the machines that answered, and the machines approved over Slack among them and the linked ones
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
- `lym peer block <machine>` drops the machine and keeps it out, and `lym peer block <machine> --remove` lifts that.
- `lym peer forget <machine>` drops it with no block, for a machine that was reinstalled.

`block` and `forget` say what the machine's entry held of `--farm-for` and `--trust-orch`, and name the step that serves it again.
`forget` and `block --remove` let a machine in again, so both refuse under a lym strand.
This machine keeps its own key for the other one through all three.

A machine whose peers an earlier build recorded is not joined.
Its first join forgets those peers, with their keys and key lines, and the two link again after it.

The peer service reads `tailscale status` every minute, and every ten seconds after a failed read.
It listens on the discovery port, 42099, on this machine's tailnet addresses alone.
It dials that port on each online peer of the operator's own tailnet user, skips tagged nodes,
and answers only a connection from an address the status lists for such a peer.
A WSL distribution with no `tailscale` of its own reads its Windows host's status from the feed,
which the `lym tailnet feed` task writes each minute, and dials its peers as any machine does.
It listens behind the Windows host's port proxy, which hands it every connection from the host's address,
so no connection it accepts tells it who called: it serves a caller whose key it holds, and learns a peer only by dialling it.
While the feed is older than three minutes it dials no one and keeps the peers it knows.
On a new WSL machine `lym peer join` first writes the Windows script and stops; run the script, then the join again.
To check the feed, run `lym peer list` in the distribution, which names a missing or stale one and the way forward.
An own-user WSL machine gets no Windows script: install `tailscale` in it, or link it with `--ssh`.
A distribution with its own `tailscale` needs no feed and behaves as any other machine.
Two services that meet first exchange fresh shares, and each proves with a signature its key for the other.
Every later frame, on the exchange and on the link, is encrypted and authenticated with keys from that exchange,
so a process that relays the proofs can neither read nor change what follows.
Two services of which one has an earlier `lym` fail this handshake and do not talk.
A machine links with every other joined, untagged machine of the operator's tailnet user, and asks for no yes.
The link adds a peer only for a key the connection proved, from an address the machine's tailnet status lists.
A name stays with the key it was first proved with, and a peer that proves its key keeps its entry under a new name.
A machine holds at most 64 peers.
Over the link each side says what it is: how it serves, the SSH destination it takes logins at, its role halves,
and each hub that admits the other, with the OS packages that hub needs.
A join, a block, a forget, a keep-off and a change of role need no root step of their own,
and the packages the link carries go into the peer setup script, which the operator runs again only as the root steps below say.

A tagged node and a machine off a tailnet link with no one over it, so no tier run leaves or reaches them.

`lym peer join --ssh <destination>` links such a machine over the operator's own SSH login.
Both machines then exchange releases and mail, and no run goes to it or comes from it.
Runs need both machines on one tailnet.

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
- `lym peer block`, `forget` and `leave` remove the key line and the confirmed host key.
  A lifted block relinks such a machine only through `lym peer join --ssh <destination>`.

Each machine has a key of its own for each peer, made when it first meets that peer.
The private half lies in `lym-credentials` under the per-user lym state directory.
A hub also has its farm token, which proves the hub's listener and the farm's server to each other.

A link limits what the peer may run here to the hubs it names, by origin repository,
for each of which this machine pins one port on its loopback, which no other peer gets.
`lym peer join --slots` sets this machine's pool of run slots, which every peer's runs share.
While no pool is set, a join takes this machine's slot capacity:
the retired `gate.farm.slots` a machine file still sets,
or else the largest `gate.slots` of the machine's live hubs,
or the count that suits its hardware threads, two per 16 and at least one, while it has no live hub.
`lym peer slots` changes the pool alone, see Parallel settings on the farm below.
`lym peer join --farm-for none` stops new runs of every peer, and `lym peer block <machine>` ends one peer's link;
a run that was granted before either still finishes.

On a farm-user machine a peer's SSH login runs one forced command, whatever it asks for:
the farm user's login `/usr/local/lib/lymfarm/login <peer>`.
The peer setup script writes it, owned by root, so neither the farm user nor its `lym` can change it.
sshd finds the peer's key through a keys command, `lym farm keys`, which a root-owned wrapper runs as the farm user for the farm user alone,
and which reads the peer's key from the policy.
It serves the word `release-install` itself, see Releases over the peer links below.
It hands every other word to `lym farm entry <peer>`.
That serves four words: `forward`, `port <origin>`, `start` and `packages <name>…`.
The key line allows remote forwards to the peer's own pinned ports alone, with no shell, terminal or agent forwarding.
A machine that serves as its own user takes no login: it logs in to the sender,
see Serving peers as your own user below.

The farm's server takes a run only from a sender its farm role covers,
and only for a hub origin it accepts from that sender; the pairing names both.
The server reads the policy at every lease and on a recheck, so a blocked or forgotten peer gets no new lease.
The hub's listener holds the farm server of every live peer, the chosen peer first, and drains once the live peers change.
A peer is live when it logs in as the farm user, or when it serves as its own user and `gate.farm.peers` names it.
A gate call weighs this machine and every connected live peer for each tier run.
A tie inside the move margin goes by the order of `gate.farm.peers`.

`lym peer keep-off <row>|all` keeps a language row, or every row, off this machine, and `--remove` lifts it.
It covers this machine's own hubs and its peers' alike: a hub of that row sends its runs to a listed peer alone,
and this machine's farm server takes no lease of a pairing that names the row.
Such a hub's runs have no fallback here: they wait for a connected peer and fail, naming each peer's cause and the way forward, when none can take them.
A tier a bar keeps here, `beam.gate_host: local`, and a hub with the farm off or no peer still run here, which `lym peer list` names.
The verb is the operator's: it refuses under a strand, in both forms.

A machine with the farm user keeps a peer setup script beside the peer record, as `peers/peer-setup.sh` under the per-user lym state directory.
`lym peer start` writes it and prints its path.
The operator runs it as root inside the distribution that serves: `sudo sh <path>`.
It refuses when `runuser` or the farm user is missing.
It installs `openssh-server`, git and tmux, when the distribution lacks one.
It makes the policy directory, the release share `/var/lib/lymfarm-release` and the status directory `/var/lib/lymfarm-status`,
and installs this machine's `lym` as the farm server.
It writes the policy file's directory but no peer: the policy holds each peer's key and ports, written by every verb that changes them.
It writes the login and the keys command wrapper, owned by root,
leaves the farm user's `authorized_keys` empty and root-owned, and writes the sshd drop-in with the SSH port, then restarts sshd.
The drop-in turns root login off, asks the keys command for the farm user's keys, binds a remote forward on the loopback alone,
and ends a session whose client stops answering within a minute, so a dropped session frees its forward's port.
The script also removes the key an earlier setup authorized for root.
Other users' password login stays as the distribution's sshd sets it, and the opened port reaches it.
No key line names a source address with `from=`:
the port proxy hands sshd every connection from the Windows host's own address, so the hub machine's address never reaches sshd.
Its last step records its revision, boot and port in a root-owned file under `/var/lib/lymfarm-setup`.
Installing a changed `lym` first ends the running farm server, which ends its runs.
The script fails when the server does not end within a minute, naming the server's process to end.
The root steps run once per machine: for a new or changed peer they never run again.
They run again only for a package a hub adds later, a changed SSH port, or a later `lym` whose root step changed:
`lym peer start` names the step as lacking then, and `--ssh-port <port>` changes the port.
The packages of every accepted hub are in the script, so it needs no rerun after a new link.
After a reboot the peer service and, in own-user mode, the farm server come back through their user units, as the logon section above says.
A dropped peer's ports stay parked until the farm machine's next boot after the drop-in's root step, or `wsl --shutdown`;
a key change parks the old ports likewise.
After `wsl --shutdown`, run `schtasks /run /tn "lym farm logon"` on the Windows host,
which holds WSL up again and points the ports at it.
A forward of a dropped peer ends within a minute, since the entry rereads the policy each minute.

In WSL, a distribution with neither a farm user nor a recorded mode records no mode:
a join with `--send` alone works there, and its peer service starts.
`lym peer join --own-user` records an own-user machine, which then serves as that user, see Serving peers as your own user below.

While the machine has not joined or may not send, or the record holds no peer, or holds peers while `gate.farm.ssh` matches none or several of them and `gate.farm.peers` is unset,
or the hub's peers are not linked, or each linked one takes no connection as the farm user,
a tier run stays on this machine, and its line names the cause and the operator's way forward.
A hub whose prime has no origin remote cannot start the farm, since the pairing names its origin;
the refusal names `git -C <prime> remote add origin <url>`.

The server keeps each peer's pairings, runs and caches in directories of that peer's own.
A run sees its own directory and its peer's caches, and no other run or peer.
Once a peer is dropped, the server's next start removes its directories.

## Watching what a machine runs for its peers

`lym farm watch`, run on the serving machine, says in its first line whether the farm runs.
Below that it names the connected machines and shows what the farm server runs for them, one row per run:
the sending machine, its hub, the tier, the run slot, the start, and the time run against the time the sender expects.
It redraws at most once a second and ends with Ctrl-C.

The hub view shows the same runs on every hub's page, as one group of its `gate-runs` panel,
and its `farm` panel lists this machine's peers, see [hub-view.md](hub-view.md).

On a WSL farm machine the `lym farm logon` task opens one window at every logon, titled `lym farm - keep open`.
It holds WSL up and shows the same view, and its first line also says that closing the window stops the farm.
When the view fails, the window shows the cause and tries again, and it holds WSL up all the while.
Ctrl-C in it only draws the view anew.
After the window was closed, `schtasks /run /tn "lym farm logon"` on the Windows host opens it again.
The window runs `peers/farm-window.sh` under the per-user lym state directory, which `lym peer start` writes, with the operator's `lym`.
On a machine set up by an earlier `lym`, `lym peer start` names the Windows script as lacking, and running it brings the window.

The server keeps its connected machines and these runs in a status record, `peer-runs.json`, which it rewrites at every change.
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
A farm user's server takes a new `lym` from a caller's deploy over SSH, a caller's push over the link,
the release its own machine shares, or the next run of the peer setup script.

### A farm user's server follows its machine's release

On a farm-user machine the operator's peer service shares the release the machine holds with the farm user's server.
At each of its syncs, once a minute and at each change of the peer record, it copies that release and its `lym`
into `/var/lib/lymfarm-release`, which the peer setup script makes owned by the operator and readable by the farm user.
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
It takes the release there as a caller's push: verified against its pin, newer than the release it stores, runs or takes,
refused neither by build nor by serial, its plugin tar matching the manifest and its `lym` probed before the swap.
A release whose `lym` the server runs already, as after a run of the peer setup script, is stored and offered to every caller.
So a machine that only sends runs to the farm takes the new release from the farm's offer at its next connection.
A machine whose peer setup script ran before the share was one of its steps shares nothing until the script runs again,
which `lym peer start` names as lacking.

### Deploying to a farm-user machine over SSH

A caller's listener deploys its release to each farm-user peer it reaches over SSH, in place of the push over the link,
once it keeps a release to swap back to:

1. It logs in with its key for the peer, asks for `release-install` and sends the release on the login's stdin.
   The farm user's login checks that the key the farm machine trusts signed the release,
   that the release is built for the machine's platform, and that its `lym` hashes to the value its manifest names.
   The peer setup script writes that key into the login, and the signature check needs `openssl` on the farm machine.
   The login then stops the running farm server and keeps the installed `lym` and release as the previous ones.
   It puts the new ones in place last, and runs no `lym` for any of this.
   The login does not check the plugin.
   The farm server does at its start, and reports no running release when the plugin tar differs from the manifest,
   so the check below fails.
2. The caller starts the farm server, as `lym gate farm start` does,
   and waits up to two minutes for the server to connect and report the release.
3. A server that does not fails the check.
   The caller installs the release that served there before, which it keeps, through the same login.
   It then starts the server on that release.
   It posts the failed release and the swap back to the orch of its hub's prime as one status line,
   and records the failure as a hub event.
   It sends that farm machine no release up to the failed one again,
   and `lym gate status` names the failed release in the farm's build cause.

The caller keeps a release once the farm machine's server reports running it.
A caller that keeps no release and holds a newer one than the farm's first fetches the release that server runs.
It keeps that release once it verifies against the caller's trusted key and its parts match the manifest,
and its next deploy then goes over the login.
It keeps it in `peers/deploys/<peer>/` under the per-user lym state directory, which every hub on the machine shares.
A deploy holds a lock there from its install to the end of its check, so two hubs deploy one at a time.
A listener that ends during an install or a check leaves a record there, and the next listener takes the check up.
An install that fails otherwise has the caller start the server,
and swap back to the kept release only when no server then connects.
The farm's next connection deploys again,
which `lym gate farm replace-listener` brings about once the cause is fixed.
A caller that keeps no release and could not fetch one pushes over the link as before,
as with a farm server of a build that does not answer that fetch,
and so does one whose farm machine's login does not serve `release-install`,
as on a machine whose peer setup script has not run since the login came.
The login takes a release of any serial, which lets the caller swap back.
It grants a peer's key nothing the key could not reach before:
it installs only a release the trusted key signed, and runs nothing else.

A peer whose `lym` is another build than the sender's takes none of its runs until a release has made the two alike.
The sender's gate runs then go to another peer or stay on its own machine, and `lym gate status` names both builds.
The runs of a `--gate finalize` call stay there only under `beam.gate_host: local`, see What a run sends.
Under `beam.gate_host: farm` such runs fail, bar while a deploy carries the sender's own `lym` to the peers.
The release gate runs before the deploy installs anything, so the peers take its runs as any other call's.
Where the installed `lym` has no signed release, or none was installed, every listed peer may lack only that release.
The release gate then runs on the sender's machine,
since its pass lets the deploy sign a release, which the listeners the deploy restarts carry to the peers.
With no `lym` installed, the deploy runs the release gate under `--host local`, whatever the peers can take.
Every other call waits for a release while a peer lacks only it
and a production deploy installs and signs on the sender's machine,
up to `farmcore.ReleaseWait` from when the peer's cause was set.
Past that bound the deploy counts as stuck, and the call fails naming it.
With no deploy installing and signing, the lack is waited out no longer than any other cause.
A call with no local candidate, bar the release gate, then waits out the peer's update to the signed release,
up to `farmcore.ReleaseWait` from the update's start.

On a farm-user machine the link reaches the farm user's server, never the operator's own `lym`.
That `lym` takes releases over the links of the operator's own hubs there.
With no such hub, the operator installs it by hand.

## Serving peers as your own user

A machine with no farm user can serve its peers as the operator's own user, with no root step of its own.
`lym peer join --own-user` records that.
While the machine has a farm role, `lym peer start` then writes and enables the farm server's user unit, with `Restart=on-failure`
and `RestartPreventExitStatus=` naming the exit statuses of a failed start probe and of a server already running,
so the unit restarts a crash and nothing else.
Where an own-user server started before the unit existed still serves, `lym peer start` enables the unit without starting it and says so:
the unit takes over at the next boot,
or at the next `lym machine start` while this machine accepts a peer's hub, once that server has ended.
With no farm role it disables that unit, which ends the server.
`lym machine start` starts the farm server through its unit when a covered sender has a hub this machine accepts work for,
and leaves one that serves already alone.
A machine that served otherwise before says its new mode over the link, and each peer records it.

The peer service of a sender that joined with `--send` writes one line per own-user runner that farms for it
into the operator's own `~/.ssh/authorized_keys`:
`restrict,command="PATH=<path> <lym> peer link <peer>" <key type> <key> lym-peer-<peer>`.
The `PATH` is that of the peer service that wrote the line.
The line goes once the runner no longer farms for this machine, this machine stops sending, or the peer is blocked, forgotten or left,
and every other line of the file stays as it is.
A dropped peer is refused by the relay at once, since the forced command reads the record.

To link such a machine, both machines join, and the sender's hubs name the runner:

1. On the runner, `lym peer join --own-user --farm-for all`; on each sender, `lym peer join --send`.
2. On the sender, in each hub that is to use the runner, `gate.farm.enabled` is on and `gate.farm.peers` names the runner.
   `lym gate farm pair` with no `--ssh` then readies that hub's listener, and asks nothing of a farm machine's sshd.
3. On the runner, `lym machine start`.

The runner logs in to each sender it serves, as the operator's own user with its key for that sender,
asks which of the sender's hubs name it, once a minute and at each redial, and holds one SSH session per such hub.
The sender's relay starts that hub's listener as a gate call would and passes the session to it.
A sender that named no destination is not asked, and neither is one whose destination logs in as the farm user,
since that login runs `lym farm entry`, which serves no hub of a runner that serves as its own user.
The runner's log, `farm-own-user/lymfarm.log`, names why a sender is not served: once per episode as a warning, and then as debug lines.
A sender that refuses the runner's key is one whose entry for the runner names another mode or none:
have `lym peer start` running on both machines, so the link carries the runner's mode, and check `lym peer list` on the sender.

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
A peer's caches in `farm-own-user/stores` belong to that peer's subordinate id.
The operator's user cannot remove them by hand: block the peer and start the server again.

The server runs the installed `lym` and trusts the release key this machine trusts.
A newer signed release a peer brings is installed as any release is on this machine,
and the server restarts on the new `lym` once its runs have ended.
It restarts so too after a release this machine installed by another way, such as a deploy here,
and then offers that release to each sender it serves.

## Moving a root-paired farm to the farm user

A farm paired before the farm user existed logs in as root.
To move it:

1. On the hub's machine, run `lym peer join --send`,
   then `lym gate farm pair --ssh ssh://lymfarm@<farm machine>:<port>` with the port the farm uses.
   The farm machine has no farm user yet, so it refuses the key: pair names `lym peer start` there and starts nothing.
2. On the farm machine, run `lym peer join --farm-for all` and then `lym peer start --ssh-port <port>` in the distribution,
   then the Windows script it prints.
   The Windows script stops the farm server that runs as root, which cuts the runs it holds,
   hands `/var/lib/lymfarm` to the farm user, drops the root server's RAM root with the trees, builds and caches it held,
   and mounts a new RAM root for that user.
   Then run the peer setup script `lym peer start` printed, inside the distribution, see Peers above,
   which turns sshd's root login off and removes the hub's key from root.
3. Check with `lym peer list` that the two machines are linked, see Peers above.
   The farm machine accepts every hub whose `gate.farm.peers` or `gate.farm.ssh` names it.
4. On the hub's machine, run `lym gate farm start`.
   The farm user's server is sent each toolchain once more, into `/var/lib/lymfarm-toolchains`.

Repeat steps 1 and 4 from every other hub on the machine paired with the farm machine;
the link of step 3 already authorized the machine's key for the farm user, through the policy and the keys command.
The old toolchain directories `/var/lib/lymfarm-go` and `/var/lib/lymfarm-dotnet`, their lock files `/var/lib/lymfarm-toolchains*.lock`
and the old run user `lymfarm-run` stay behind; remove them as root on the farm machine once every hub has moved.

## Settings the Windows script leaves alone

The Windows script adds a missing setting and never changes one that is present, bar a `memory` below its target,
which RAM root size below names.
A `memory` value it cannot read, such as one with a `G` unit or a decimal, stays as it is,
and the script prints the value with the memory the farm needs.
The server's start probe names a wrong one, as the last section lists.

- `networkingMode=nat` is required.
  The server probes that a connect to a closed loopback port is refused within a second, which mirrored networking hangs.
- `vmIdleTimeout=-1` keeps the WSL2 VM, and the RAM root in it, from being shut down while no terminal is open.
- `swap=0` keeps a run's files, which live in memory, out of WSL's swap file.
  The server refuses to start while any swap is on.
- `[automount] enabled=false` mounts no Windows drive in the distribution.
  The server refuses to start while a drvfs or 9p mount whose source is a Windows drive is present.
  Remove any `/etc/fstab` line that mounts a drive as well.
- `[interop] enabled=false` keeps a run from starting Windows programs.
  The server refuses to start while the file lacks the setting.

`memory` is the operator's own above that target: a larger value stays, and the RAM root grows with it.
`guiApplications=false` stays the operator's own too; it leaves out the GUI layer a farm never uses.

Run `wsl --shutdown` from Windows after a change, so the next start reads the file,
and then `schtasks /run /tn "lym farm logon"`, which holds WSL up again and points the ports at it.

A sleeping Windows host also suspends the VM, so the farm is unreachable until it wakes.
A farm machine that is shut down when not in use needs no other handling: gate runs stay on the hub's machine until it answers again,
bar those a `--gate finalize` call holds back, see What a run sends.

## The caller's inbound port

The farm dials out to the hub's listener, so the caller's machine, not the farm, takes the inbound connection.
`lym gate farm pair` picks the port.
It keeps the host `gate.farm.listen` holds, or the one `--listen` names, and `0.0.0.0` when neither names one.
It keeps the port `gate.farm.listen` holds when that port is free on that host or the hub's listener holds it,
and otherwise writes a free port the kernel chose.
A listener on `0.0.0.0` answers on every interface,
and the farm is told the caller's host name and each non-loopback interface address with that port as candidates.
It tries them in order.
A listener on one address answers there alone, and that address is the farm's one candidate.
Allow inbound TCP on that port from the farm machine in the caller's firewall.
Allow only that port.
A caller whose firewall cannot be opened takes no inbound connection at all under the SSH transport below.

## Reaching the farm away from home

The farm dials the caller, and the caller reaches the farm machine's SSH port,
so away from the farm's network both need a route that a guest network or mobile data does not give.
A private network such as Tailscale gives both, with no port open on any router and no dynamic DNS:
join the farm's Windows host and the caller's machine to one tailnet.

On the caller's machine, from a worktree of the hub:

```
lym gate farm pair --listen <caller's tailnet address> --ssh ssh://lymfarm@<farm's tailnet address>:2222
```

`--listen` binds the hub's listener to the caller's tailnet address alone, so the network the caller sits on cannot reach it,
and the farm is told to dial that address alone.
The logon task points the SSH port on every Windows address at the distribution, the tailnet address included.
A pairing whose listen address this machine does not hold, as while the private network is down, is refused and names the address.
While the listener cannot bind its address, every tier run stays on the caller's machine.
Run `lym gate status` once the farm machine answers over SSH to see that the farm connected.

## Reaching the farm over outbound SSH alone

A caller that takes no inbound connection, such as a managed work laptop whose firewall the operator cannot open,
still reaches the farm machine over SSH, and the SSH transport carries the farm's connection inside that SSH session.
It is a choice per machine beside the direct dial, which stays the default:
a machine that takes inbound connections, such as one on a tailnet, keeps the direct dial and reaches the farm from anywhere.

On the caller's machine, from a worktree of the hub:

```
lym config gate --layer machine --set farm.transport=ssh
lym gate farm pair --ssh ssh://lymfarm@<farm machine>:2222
```

The hub's listener then keeps an SSH session to the hub's chosen peer while it runs, see Peers above.
Before each session the listener asks the farm machine for the loopback port it pins for the hub's origin.
The session's reverse forward listens on that port on the farm machine's loopback and carries each connection there to the listener,
and the farm is told to dial that loopback port alone, so it still dials out, and only the caller's own SSH connection leaves the caller.
The port is the farm machine's to give, one for each hub origin of the caller, so hubs of one caller that name one origin share it:
one of them at a time holds its forward, and the other's cause names that hub.
Until the first answer the farm is told the addresses a direct dial takes.
A first pairing under the SSH transport binds the listener to the caller's loopback, which no network reaches.
A listener paired earlier keeps its host; the forward reaches it at the caller's loopback when it serves every interface.
A session that ends, as when the network drops or the farm machine sleeps, is followed by another,
after a wait that starts at a second and doubles while no session's forward holds, as the farm's dial loop waits.
After a capped count of sessions in a row whose forward never held, the forward counts as given up and its sessions go on at the longest wait.
The listener drains for given-up forwards only while it holds no farm and every peer it holds has one,
so an unreachable peer never cuts another peer's runs, and the forward comes back once the farm machine answers again.
`lym gate farm start`, and the start a gate call runs, wait for the forward to hold before they start the farm's server,
since the farm's server dials the listener through the forward.
`lym gate status` shows the forward under `forward`, and while no farm is connected the reason names why its last session ended.

The farm machine must allow the forward, which its peer setup script does.
When the reason names a remote port forwarding that failed or was refused, run that script on the farm machine
if it has not run since that machine accepted the hub.
When it has, end the process on the farm machine that holds the port the reason names.
Switching `gate.farm.transport` back to `direct` drains the listener, and the next gate call starts one the farm dials directly.
A listener that a first pairing under the SSH transport bound to the caller's loopback is reached by no farm that dials it:
unset `gate.farm.listen` with `lym config gate --layer machine --unset farm.listen` and pair again, which serves every interface,
or pair with `--listen` naming an address the farm reaches.

## What a run sends

The farm keeps a store of tree objects for each hub in its RAM root, and a grant names the trees the store holds.
A run sends the tree of the worktree's commit as a pack of the objects the store lacks,
and then the files that differ from that commit as a tar stream.
A hub's first run sends its whole tree once, packed, and a later run sends what changed since a tree the store holds.
No commit or history travels.
The stores count toward the farm's cache bound, and a trim removes a hub's store whole.
A kept build counts toward the same bound, and a trim removes it whole.
A worktree whose commit or changes git cannot read, such as one with no commit yet, is sent whole as a tar stream.

A farm run whose packages ran over the package budget is run once more alone under the same lease, on the farm,
before the lease is released.
A re-run the farm cannot start, such as one a draining listener refuses, gives the lease up and runs on this machine in slots of its own.
So does one that ends with no verdict on the farm.
A call placed by `--host farm` or `beam.gate_host: farm`, a `--gate finalize` call that never falls back to this machine
and a language row this machine keeps off never run the re-run here, so their farm time is unconfirmed.
When it cannot run on this machine either, the farm time is unconfirmed:
the package gets a notice naming both causes instead of a budget finding, and the run's pass is not carried to a later call.
A build that fails on this machine for the re-run still fails the run.

## What the farm installs itself

Setup installs nothing by hand on the farm beyond what the peer setup script does.
The farm installs no OS package itself, since an install needs root.
The peer setup script installs `openssh-server`, git and tmux.
The OS packages `gate.farm.packages` names, and the libraries the toolchains of the hub's farm languages load,
travel over the peer link into the peer setup script, which `lym peer start` prints.
The farm's `packages` word names the ones the farm machine lacks, and the way forward is `lym peer start` and the script it prints.
A farm that lacks one of those packages serves without it, and names it in its log;
a git or tmux below lym's floor keeps the farm from taking the hub's runs until it is upgraded on the farm machine.
After a change of `gate.farm.packages` or `gate.farm.toolchains`, run `lym gate farm pair` again.
It names the packages the farm machine lacks and the way forward.
The farm installs its own toolchain of the hub's language, which the hub's listener sends when the farm lacks the version a run needs:
the Go distribution of the hub's `go env GOVERSION`, or under `gate.scoper` dotnet the .NET distribution of the hub's `dotnet --version`, with that one SDK.
Under `gate.scoper` python, the language table's `python` row, it is the uv-managed CPython the anchor worktree's `.venv` was made from.
It travels with the hub machine's `uv`.
Its version is the interpreter's with uv's appended, such as `3.12.7+uv0.13.9`.
Under `gate.scoper` typescript it is the official Node.js Linux distribution, the `node-dist` toolchain kind.
The listener reads the `node` program on the `PATH` of the hub's gate calls, followed through its links,
and takes the distribution two levels above it.
It accepts a root laid out as nodejs.org's tarball, with `bin/node`, npm's package under `lib/node_modules/npm` and `LICENSE`.
A system node under `/usr` or `/usr/local`, a version manager's shim and any other layout keep the tier on the hub's machine,
and the line names the way forward: put an official tarball's `bin` directory, or the node nvm or fnm installs from one, on that `PATH`.
The version is what `node --version` prints, such as `v20.11.1`.
The farm is sent `node` and npm's package alone, with `npm` and `npx` written as scripts that run npm's own files with that `node`.
Bound: the layout does not prove the node self-contained, so a build laid out alike that links libraries the farm lacks fails on the farm.
Under `gate.scoper` rust it is a rustup toolchain directory, the `rustup` toolchain kind:
the sysroot `rustc --print sysroot` names in the anchor worktree, so a `rust-toolchain.toml` there picks it.
It accepts a sysroot that holds `bin/rustc`, `bin/cargo` and `lib/rustlib`, outside `/usr` and `/usr/local`.
A system rustc keeps the tier on the hub's machine, and the line names rustup and `cargo install --locked cargo-nextest` as the way forward.
It travels without `share` and `lib/rustlib/src`, with the hub machine's `cargo-nextest` in its `bin`.
Its version is rustc's release with cargo-nextest's appended, such as `1.83.0+nextest0.9.85`;
a pre-release adds its commit date, such as `1.85.0-nightly.2024-12-18+nextest0.9.85`.
The listener reads the toolchain once, as it starts, in the hub's anchor worktree.
It drains once the anchor's toolchain resolves to another version, so the next gate call provisions the new one.
A worktree whose toolchain the listener neither provisions nor finds on the farm runs its tiers on the hub's machine.
The line names both versions and the way forward.
That is to remake the worktree's toolchain as the anchor's, or to rebuild the anchor's.
A run sends the dependencies the farm lacks from the hub machine's own cache: Go modules from its module cache,
and NuGet packages that the projects' `packages.lock.json` or `obj/project.assets.json` files name, from its global packages folder.
A Python run sends the wheels of the registry packages an install from the worktree's `uv.lock` reaches on the farm.
This machine's gate call fetches them from the URLs the lock names and checks them against the lock's SHA-256.
It keeps them in `.lym/farm/fetched/uv-lock`, the `uv-lock` dependency kind's directory of the hub's fetch root.
The farm keeps them in `deps/uv-lock` among the peer's caches, the kind's directory of its dependency root.
The farm holds a package's wheels per CPython, so a farm whose CPython changes is sent them again.
A Python tier stays on the hub's machine, naming why, for a worktree with no readable `uv.lock`.
So does one whose `uv.lock` is of another version than 1.
So does a worktree whose install reaches a package from git or a URL.
So does one whose install reaches a package with no wheel for the farm's CPython and architecture.
The farm machine's glibc must be at least as new as the `manylinux` level of every wheel a run installs.
A TypeScript run sends the registry tarballs of the worktree's `package-lock.json`, of `lockfileVersion` 2 or 3, that an install on the farm takes.
Those are the entries installed below a `node_modules` directory at any depth, bar links, bundled packages,
and packages whose `os`, `cpu` or `libc` excludes Linux with glibc on the hub's architecture.
This machine's gate call fetches them from the URLs the lock names and checks them against the lock's SHA-512.
It keeps them in `.lym/farm/fetched/npm-lock`, the `npm-lock` dependency kind's directory of the hub's fetch root.
The farm keeps them in `deps/npm-lock` among the peer's caches, as an npm cache's content directory,
each tarball under its SHA-512.
Each run gets its own npm cache in its temp directory, named by `npm_config_cache`, whose content directory links to the farm's.
An offline `npm ci` there reads the tarballs by the integrity the lock names and writes nothing into the shared directory.
A TypeScript tier stays on the hub's machine, naming why, for a worktree with no readable `package-lock.json` or one of version 1.
So does a lock entry from git, a file or any other source than an `https` registry URL, and one with no SHA-512 integrity.
So does a registry that refuses a tarball's fetch as unauthorized or forbidden, since the gate call fetches with no credentials;
the line names the lock entry and the registry's host.
The farm's `npm ci` reads no registry, since the run's npm cache holds the tarballs and `npm_config_offline` is true.
A Rust run sends the crates.io crates of the worktree's `Cargo.lock`, from its git or sparse index alike.
This machine's gate call fetches each from crates.io's download URL, checks it against the lock's SHA-256 checksum,
and unpacks it in `.lym/farm/fetched/cargo-lock`, the `cargo-lock` dependency kind's directory of the hub's fetch root.
The farm keeps the unpacked crates in `deps/cargo-lock`, each with a `.cargo-checksum.json` that names the lock's checksum.
A Rust tier stays on the hub's machine, naming why, for a worktree with no readable `Cargo.lock`.
So does a lock package from git or any registry other than crates.io, and a crates.io package with no checksum.
A workspace member or path dependency travels with the tree.
[rust-hub.md](rust-hub.md) describes a Rust hub's farm in full.
[typescript-hub.md](typescript-hub.md) describes a TypeScript hub's farm in full.
[python-hub.md](python-hub.md) describes a Python hub's farm in full.
Each dependency kind keeps its files in a directory of its own, on both ends:
the hub's fetch root, `.lym/farm/fetched/<kind>`, holds what a gate call fetched for the kinds that fetch,
and the farm keeps the cache the run reads among the caches of the caller's peer, which that peer's runs alone share.
Those lie in `peers/<peer>/` in the farm's RAM root.
On a machine that serves as the operator's own user they lie in `stores/<peer>/` under `farm-own-user`,
in the per-user lym state directory.
The Go module cache is `gomodcache` and the NuGet global packages folder is `nugetpackages` there.
The `uv-lock`, `npm-lock` and `cargo-lock` kinds keep `deps/<kind>` there.
`deps/uv-lock` is the flat wheel directory, and `deps/npm-lock` is an npm cache holding its content directory alone.
`deps/cargo-lock` holds a directory per crate, `<name>-<version>`, as a cargo directory source lays it out.
A kind that needs more than a shared directory readies each run before its first command, in the run's own directories.
The farm calls that run preparation for the run's language and for each language `gate.farm.toolchains` adds.
It returns the entries the kind sets over every build and command of the run, beside the row's `run_settings`.
`npm-lock` makes the run's own npm cache in the run's temp directory,
links that cache's content directory to the shared one, and sets `npm_config_cache` at it.
So npm's index, temporary and `npx` files stay in the run, and the shared tarballs are only read.
`cargo-lock` makes a directory source in the run's temp directory,
a link to each crate the run's lease names whose checksum file is in place,
and a cargo home whose `config.toml` replaces crates.io with that source; it sets `CARGO_HOME` at that home.
So a crate the farm is still receiving never reaches a run's cargo, and cargo's own files stay in the run.
Bound: a worktree's own `.cargo/config.toml` outranks the cargo home's, so one that replaces crates.io itself wins on the farm.
The farm runs no install step of its own for any language.
For a TypeScript hub the install is the hub's `gate.build`:
a tier with `gate.tiers.<tier>.shared_build` set to true runs it in the farm run's tree, and `npm ci --ignore-scripts` there
installs from the run's npm cache.
A package that needs an install script does not work there, as it does not locally.
A tier without `shared_build` gets no `node_modules` on the farm and fails there.
The worktree on the hub's machine gets no `node_modules` from such a run.
The farm never fetches from a feed, so a private feed needs no credentials on the farm.
A package the farm needs and the hub's folder lacks fails the gate call with a refusal that names it,
until `dotnet restore` fetches it there.
For a package that restore does not fetch, remove the `obj` directory whose assets file still names it, then restore again.
A .NET project with no lock file and no restore result as new as its project file keeps the run on the hub.
For a .NET hub the farm machine needs the libraries the .NET runtime loads: `libunwind8`, and `libicu-dev`, which brings the release's ICU.
For a Rust hub it needs `gcc` and `libc6-dev`, since rustc links a test binary with the system's C compiler.
The peer setup script installs them once the hub is accepted.
A hub whose tests also run another language's toolchain names that language in `gate.farm.toolchains`,
such as `lym config gate --set farm.toolchains=[dotnet]` for a Go hub whose tests run `dotnet`.
The farm then gets this machine's toolchain of that language too, as it resolves in the prime,
and a run's PATH holds it after the hub language's toolchain, with that language's settings and libraries.
A run also sends the farm the dependencies of that language which the worktree's lock files name, from this machine's cache.
A python entry sends its CPython alone, with no wheels.
That CPython travels with the hub machine's `uv`, and a typescript entry's Node distribution with `node` and `npm`.
So a Go hub whose tests run `uv` or `node`, as lym's own do, names `python` and `typescript` there.
With no `.venv` in the prime, the python entry is the uv-managed CPython that `uv python find` picks,
so the hub machine needs one, such as `uv python install` makes.
A language whose toolchain this machine lacks is left out.
When this machine cannot send every dependency of a language that the farm needs, such as a NuGet package its cache lacks,
none of that language's is sent.
The tests that need what is left out skip on the farm, even those whose own dependencies this machine holds.
A tier whose tests run only on Windows sets `gate.tiers.<tier>.farm: false`, which keeps its runs on the hub's machine.
The upkeep checks, `lym gate test --gate upkeep` with no `--host`, go to the farm whenever one is up,
whatever `beam.gate_host` and a tier's `gate.tiers.<tier>.farm` say;
they run on the hub's machine while no farm is up, or when a bar or a failed farm attempt keeps a tier run there.
A test of theirs that skips on the farm for a program or host capability the farm lacks stays skipped there,
named in the call's output, and is not run again on the hub's machine.
A test that skips there for a program the farm run had on PATH fails the run instead:
the toolchain program of the hub's language, or of another language whose toolchain the run got.
The farm's result of the run names those toolchains,
so a language `gate.farm.toolchains` names counts only when the farm listener could read its toolchain on the hub's machine.
A call's own `--host` replaces that placement.

A `--gate finalize` call with no `--host` never falls back to the hub's machine unless `beam.gate_host` is `local`.
It places its tier runs as `beam.gate_host: farm` does.
A farm attempt of it that ran nothing, or that the farm failed, goes to another peer, and the call fails with none left.
A run a bar keeps on the hub's machine still runs there, on a hub with the farm off or no peer too.
So does a run that cannot be sent to any farm, the skipped tests of a passing farm run
and the tests the farm is expected to skip.
A call placed by `--host farm` or `beam.gate_host: farm` keeps off the hub's machine the same way.

A run the farm gave no verdict, in its attempt and its one rerun, is a farm fault and no test failure.
A run of a tier with `results: junit` is the exception when its command failed on the farm
and sent back no whole JUnit XML file: it counts as a failed run, as on the hub's machine.
A command that a crash signal, a resource shortage, a guard or a cap ended is no such exception.
So is a run that no peer could take.
A call in which no failed run judged the code then closes with a `lym gate test: farm fault:` line.
No fixer runs for such a call.
A landing gate under the parent lock keeps the lock and runs again by itself, after a wait that grows to fifteen minutes,
and the orch gets one notice of it.
A gate after a landing fixer's turn halts as `no-failing-run`, and `lym loom resume` runs the gate again.
For any other call, the way forward is to wait until `lym gate status` shows that the farm takes runs, then to run the same command again.

On any other call, a passing farm run whose tests skipped for a program or host capability the farm lacks
stands for its other tests, and only the skipped tests run again on the hub's machine, a skipped subtest without its siblings.
The tests the farm skipped in its last passing run of the tier start there beside the farm run, as soon as the worktree has been sent.
A test that run left out with the gate's own `-skip` is taken from an earlier run that did not leave it out.
A farm run that does not pass ends them, and a full slot pool on the hub's machine delays only them, never the farm run.
A skipped test that was not among them runs once the farm run has passed.
A test that ran on both machines fails the tier when it failed on either.
A skip counts so when its reason says a program is not on PATH, or names Landlock or the user bus.
It counts too when its reason says the test was skipped inside a farm run, whose sandbox keeps the test from judging its code.
It counts too when its reason says the host has no systemd user manager to cap a scope's memory, has no uv-managed CPython, or that a host name does not resolve there.
So does a reason saying the host refuses an unprivileged PID namespace, its user manager does not hand the cpu controller to a scope, or it lists no memory.events or no cgroup v2 path for a process.
It counts too when its reason says the kernel does not list a process's children in /proc, or the host keeps no dpkg status.
So does a reason saying the host's git is below a version a test needs or cannot create a reftable repository.
It counts too when its reason says npm's local cache lacks what a test installs, or that cargo-nextest is not installed.
The call's output names every test it moved, and the tier fails when one of them fails, cannot run there or never runs there.
The tier's run record counts the moved tests in its test counts, and holds the tests and test binaries started for them in `skipped_rerun`;
`lym gate report` gives their totals per call in `skipped_rerun_tests` and `skipped_rerun_binaries`.
A `tier_runs` row of the report gives their start in `skipped_rerun_start`:
it lies before the farm part's end, `start` plus `wall_seconds`, when they started beside it.
A tier whose counter cannot select tests by name, or whose command takes no targets or no `{args}`, runs again whole instead.
On a machine that keeps the language row off itself that whole rerun goes to a connected farm,
and the tier fails when tests skip there too.
Only the `go-json` counter selects tests, with `-run`.
A vstest tier that asks for a TRX results file, or runs more than one invocation, stays on the hub's machine too.
So does a tier with `gate.tiers.<tier>.results` junit that runs more than one invocation.
A `nextest` tier's JUnit file path lives in a tool config file, which the run's request carries and the farm writes beside its JUnit file.
A JUnit file over 32 MiB leaves the farm attempt with no verdict, and the tier runs again as after any attempt with none.
The files a farm run's tests write in the tree, new or changed and not ignored, come back to the worktree,
and a stderr line names those whose content or executable bits changed.
A file is dropped when the files together pass 32 MiB, when the run writes more files than its result names,
or when the worktree cannot take it.
Deletions and entries that are no regular file never come back.
A stderr line, also a cause of the call, names or counts what was dropped, and another says when the farm could not list the run's files.
The way forward of both is tests that write outside the tree, or those files made in the worktree without a gate call.
A write to a git-ignored path neither comes back nor shows in any stderr line,
and that covers a tracked file that an ignore pattern matches.
A run on the hub's machine leaves such a write in the worktree.
A call whose farm runs skipped tests closes with a line of its own counting them,
and how many of them did not run on the hub's machine either, which the call's verdict does not cover.
A `shared_build` tier's run goes to the farm.
The call's first such run there runs the hub's build first, and the farm keeps the tree a passing build left,
so the call's later runs there skip the build,
while a run of the build alone, whose scope selected no test class, stays on the hub's machine.
It updates its own server only to a release verified against the farm's pin and newer than the one it runs.
A listener whose machine holds such a release sends it, and the farm takes its `lym` once its active runs end and the probe passes.
The pin is the release key the farm takes from the first connected listener of a linked machine;
`lym gate farm start --repin`, run from a linked machine, replaces it.
A start fetches no build: the farm's `lym` changes by a signed release or by a run of the peer setup script with the operator's `lym`.
The farm takes no run of a hub whose build differs from the farm's and that holds no verified release,
and the farm's down reason names both builds.
A call that never falls back to the hub's machine then fails before it queues for a slot,
and the farm takes the hub's runs again once a signed release has reached it.

## Parallel settings on the farm

A tier run on the farm is sized by the farm machine, not by the caller's tier settings.
The farm names its hardware thread count when it connects,
and a run on it renders the tier's `{parallel}` with that count.
It also replaces a `GOMAXPROCS` the tier's env sets with that count; a tier that sets none keeps Go's default, the farm's thread count.
`gate.farm.tier_parallel` sets another count for a tier on one farm, under the farm machine's name, and it takes a machine override.
The name is the farm's `machine` that `lym gate status` shows; a farm paired later takes none of another farm's counts.
A layer's entry for a farm replaces that farm's whole tier mapping from the layer below, so a machine file sets every tier count it wants for that farm:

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
`--yes` answers that question, so the operator's own login with no terminal, such as an admin login to the farm machine, can run it.
It refuses under a lym strand, `--yes` or not.

The server reads the pool again at every lease and resizes while it runs,
so a change that raises it takes effect with no restart, and its queue report names the current pool.
A pool that shrinks leaves the runs that hold slots alone, and grants nothing new until enough of them end.
A pool above the machine's threads is named in the output of both verbs and never refused.
No hub's config names a count.

## RAM root size

The farm's RAM root at `/srv/lf` takes the memory the farm machine has, less 2 GB per run slot for the slots' test processes
and 4 GB for the machine's own processes, and never less than 16 GB.
The slots are the machine's pool, or two per 16 hardware threads while none is set.
In WSL the memory is what WSL has, which `memory` in `.wslconfig` sets.
The Windows script's target for it is the host's memory less 8 GB for Windows,
and never less than the farm needs: the least or set root size beside the slots' and the machine's own memory.
An own-user machine in WSL gets no Windows script:
WSL's memory, which `.wslconfig` `memory` sets and which defaults to half the host's, bounds the root,
and a larger memory there grows it.
`lym peer ram-root` shows the size with the memory and slots it follows.
`lym peer ram-root <MB>` sets a size of 16384 MB or more in place of that, and `lym peer ram-root auto` drops it again:

```
lym peer ram-root 32768
```

Except on a farm-user machine in WSL, it refuses a size above the machine's memory less the slots' and the machine's own,
though never 16384 MB.
On a farm-user machine in WSL the Windows script fails instead at a set size above the memory WSL has, 16384 MB excepted,
and the RAM root keeps its size.

An own-user farm server reads the size before each grant and mounts its RAM root again when the size changed,
whether the set size, the slots or the memory changed it.
A size below what the root's files hold is not taken, and the server logs it and keeps the size it has.
A farm-user machine in WSL mounts its RAM root from the Windows script, which a farm server without root cannot redo:
`lym peer start`, and every peer verb that names root steps, names the Windows script as lacking
while the RAM root it mounted differs from a set size, or by more than 256 MB from the size the memory calls for.
Run `lym peer start`, which writes the script anew, and then the script.

`lym gate status` shows the farm's `ram_root`, its `size_mb` and `free_mb` as of the farm's last queue report,
and a hold or busy refusal for low free space names the root's size beside its free space.
The farm grants a run only while the RAM root has 4096 MB free, and 1024 MB more for each run that already holds slots.
The share for running runs never raises that past half the root's size.
Short of that it removes the least recently used cache items and lets new runs wait until the space is there.

## Throttling a farm machine for a while

A farm machine that is also a desktop lags under the farm's full load.
`lym gate farm throttle on` holds it at one run slot and `-p=2` for a while, and ends by itself:

```
lym gate farm throttle on --for 2h
lym gate farm throttle off
lym gate farm throttle status
```

`on` holds the farm machine at one slot and a parallel of 2 for every tier this machine sends there, from every hub on this machine,
until `--for` runs out, 4h when it is left out, or `off` ends it.
The parallel replaces the tier's `{parallel}` and the `GOMAXPROCS` its env sets, as `gate.farm.tier_parallel` would,
and this machine's runs there wait for one another, so one runs there at a time.
Under a throttle, this machine's runs reach the farm machine in the order they take its slot, not by priority,
and a run that chooses between this machine and the farm does not count the runs that wait for that slot.
A run already on the farm keeps its settings.
The farm machine is named as `lym gate farm throttle status` lists it, `<host>-<port>` of its SSH destination, or by its SSH host;
with one farm machine paired the name may be left out, and inside a hub paired with one it names that hub's.
`status` prints, for each paired farm machine, whether a throttle is on and when it ends.
A machine whose throttle record cannot be read is listed with the cause, and `off` rewrites the record.

The throttle is machine state in the farm machine's directory under the per-user lym state directory, `farm-machines/<host>-<port>/throttle.json`,
never a config edit, so ending it leaves no config behind.
While no throttle is on, the farm machine's pool of slots and `gate.farm.tier_parallel` apply.
A gate call placed while a throttle is on records its end as `throttled_until` in its placement record,
and its summary line says `farm-throttled` after its host.
The farm field of reed's status bar shows the throttle and its end, and a click on the field turns it on for 4h, or off.

## When the server refuses to start

The server probes the machine before it starts and refuses while any probe fails:

- the server runs as root;
- swap is on;
- in a WSL distribution, a Windows drive is mounted in it;
- in a WSL distribution, `/etc/wsl.conf` lacks `[interop] enabled=false`;
- a connect to a closed loopback port is not refused within a second, as under mirrored networking;
- a runner cannot make its namespaces or install its filter, which `wsl --update` repairs.
  A runner's namespaces sit in a user namespace of its own, which the farm user makes without root,
  so a distribution that refuses unprivileged user namespaces fails this probe too.

The server takes a machine for a WSL distribution when the kernel's release names Microsoft,
or when `/proc/sys/fs/binfmt_misc/WSLInterop` exists.

A server with no tmpfs at `/srv/lf` serves without a RAM root and grants no run:
run the Windows script once more, which mounts it, and start the farm again.

The cause and its way forward print in the start's log, `/var/lib/lymfarm/<peer>/start-<hub>.log` in the distribution.
Fix each cause named there.
When the cause is a `.wslconfig` or `wsl.conf` setting, run `wsl --shutdown` from Windows
and then `schtasks /run /tn "lym farm logon"`.
On a machine outside WSL, turn swap off with `sudo swapoff -a`,
and remove what turns each swap on at boot: its line in `/etc/fstab`, or its systemd swap or zram unit.
Then start the farm again with `lym gate farm start` on the hub's machine once the farm machine answers over SSH.
