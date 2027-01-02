# Setting up a gate farm

A gate farm is a second machine that runs a hub's gate tier runs.
It is a Linux machine on your tailnet or reached over SSH, or a Windows machine running WSL2 with Ubuntu.

![On the machine you work on, lym picks the machine expected to finish the tests first, this one or a farm machine.
It sends the farm machine the code, without its git history, and the language tools it lacks.
The tests run there, and the result comes back: passed, or what failed.
When the farm is down, the tests run on your own machine.
The farm is off until you turn it on for the project.](../architecture/figures/gate-farm.svg)

Know what you allow before you set one up:

- Turning a hub's farm on lets its code go to every linked machine that runs tier runs for yours.
- A machine with `--farm-for` runs code that the sending machine chooses.
- Joined machines of one tailnet user link with each other by themselves, with no further yes.

## Setting up

Install `lym` on both machines, and run the `peer` commands from a shell outside any lym session.

1. On the farm machine, run `lym peer join --farm-for all`, or name the senders instead of `all`.
   - A Linux machine serves as your own user: first give it what [Serving peers](#serving-peers-as-your-own-user) lists.
   - On Windows, run it inside the WSL distribution, then run the root steps it prints, see [A WSL farm](#a-wsl-farm).
2. Link the two, from the machine you work on:
   - both on the tailnet: run `lym peer join --send`, and they find each other;
   - over SSH: run `lym peer join --send --ssh <destination>`, see [Linking over SSH](#linking-over-ssh).
3. From a worktree of the hub, turn the farm on:

   ```
   lym config gate --set farm.enabled=true
   ```

4. Check with `lym peer list`, which shows whether runs may go to the farm, and what to do when they may not.

A second hub on the same machine needs step 3 alone.
The hub needs an `origin` remote, since the machines name a hub by it.

To turn it off:

- One hub: `lym config gate --set farm.enabled=false`.
- A farm machine, for every sender: `lym peer join --farm-for none`.
  Runs already granted finish.
- A machine altogether: `lym peer leave`, which ends every link and removes their key lines.
  On a farm machine, first run `--farm-for none` and wait until the farm server has stopped,
  or the peers' files may stay on its disk.

### A WSL farm

The farm server runs as the unprivileged user `lymfarm`.
Root in the distribution can mount any Windows drive and so reaches the Windows host's files.

Setup takes two root steps, each printed with its command:

1. Run `lym-farm-setup.cmd` from Windows, at the `\\wsl.localhost\<distro>\…` path printed.
   It asks for administrator rights.
2. Run the peer setup script inside the distribution: `sudo sh <path>`.

What the Windows script changes on the host:

- It adds `networkingMode=nat`, `vmIdleTimeout=-1`, `swap=0` and, when useful, `memory` to `.wslconfig`.
- It turns on systemd in `/etc/wsl.conf`, and turns off Windows drive mounts and interop there.
- It restarts WSL when it changed either file.
- It creates the farm user and the farm's RAM root, a tmpfs at `/srv/lf`.
- It turns hibernation off, which also turns fast startup off.
- It makes the desktop shortcut `Farm on-off`.

What the peer setup script changes in the distribution:

- It installs `openssh-server`, git, tmux and the packages your hubs need.
- It sets up sshd on port 2222, or the one `lym peer start --ssh-port <port>` recorded, and restarts it.
- Its sshd settings turn off root login and TCP and socket forwarding,
  so your own `ssh -R` and `ssh -L` through it stop working.
- Password login for other users stays as it was, and the opened port reaches it.

The script adds a missing setting and never changes one that is there.
These must hold, or the server refuses to start or the farm drops out:

| File | Setting |
| --- | --- |
| `.wslconfig`, `[wsl2]` | `networkingMode=nat`, `vmIdleTimeout=-1`, `swap=0` |
| `/etc/wsl.conf` | `[automount] enabled=false`, `[interop] enabled=false` |
| `/etc/fstab` | no line that mounts a Windows drive |

After changing one, run `wsl --shutdown` from Windows and turn the farm on again.

Run a root step again only when `lym peer start` or `lym peer list` names it,
such as after an upgrade of `lym` that changed the script, a new package or a changed SSH port.
The peer setup script first ends a running farm server, and with it its runs.

### Turning a WSL farm on and off

Double-click `Farm on-off` on the Windows desktop and accept the administrator prompt.
Nothing else starts the farm, so after a reboot it is off until you do.

- Turning it on starts the distribution and opens the window `lym farm - keep open`.
  It also opens the SSH port on every Windows address, the discovery port on the host's tailnet address,
  and UDP port 42100 to the local subnet.
- Closing that window stops the farm.
- With the window open, the shortcut asks and then runs `wsl --shutdown`, which stops every WSL distribution.
- When the window does not open, mend the cause shown and double-click again.
  Errors are also in `%ProgramData%\lymfarm\farm.log`.

A sleeping Windows host makes the farm unreachable until it wakes.

### How many threads a WSL farm may use

Press a key in the farm window, at any time, to limit the farm:

| Key | Threads |
| --- | --- |
| `a` | all |
| `t` | three quarters |
| `f` | five eighths |
| `h` | half |
| `l` | a quarter |
| digits, then Enter | the number typed |

`lym peer gaming --threads 24` does the same, and 0 means all.
The count is remembered and applies to runs already going.
A line in the window that opens with `THIS DIFFERS` says that the limit is not in force.

### Gaming mode on a WSL farm

The farm can use fewer CPUs and run slots while a program you name runs:

```
lym peer gaming --program game.exe --program 'D:\Games' --cpus 16-31 --slots 1
```

- `--program` takes a file name or a folder.
  One call replaces the list, and `--program ""` empties it.
- `--cpus` are the CPUs, as Windows numbers them, that the farm keeps to meanwhile.
- `--slots` is the most run slots it offers meanwhile.
- `lym peer gaming` alone shows the settings.

The limit holds for every WSL distribution of the machine.
It also replaces an `AllowedCPUs` limit set by hand on the farm user's systemd slice.
A CPU rule that another tool, such as Process Lasso, sets on `vmmemWSL` overrides it.

## Peers

A peer is a machine linked with this one after both were opted in with `lym peer join`.
A later join changes only what its flags name:

| Flag | Meaning |
| --- | --- |
| `--send` | this machine's hubs may send tier runs to farms |
| `--farm-for all` or `<machine>,…` | run tier runs for every linked sender, or those named |
| `--slots <count>` | the run slots this machine offers |
| `--trust-orch <machine>,…` | mail from those machines' orchs carries an orch's authority |
| `--relay` | connect two of your peers that have no link of their own |
| `--own-user` | serve under your own user |
| `--ssh <destination>` | link the machine at this SSH destination |

`--send=false`, `--relay=false`, `--farm-for none` and `--trust-orch none` drop a part.
Mail comes over every link, and from a machine not named in `--trust-orch` it arrives marked untrusted.

To take a link away:

- `lym peer block <machine>` drops the machine and keeps it out; `--remove` lifts that.
- `lym peer forget <machine>` drops it with no block, as after a reinstall.
- Blocking or forgetting a relay also drops the peers known only through it.

`lym peer keep-off <row>|all` stops a language row's gates from running on this machine,
your own hubs' as well as your peers'.
Such runs go to a farm and have no fallback here; `--remove` lifts it.
It does not move the runs of a hub with the farm off or no farm peer, or those that `beam.gate_host: local` keeps here;
`lym peer list` names them.

On the tailnet, machines find and dial each other on TCP port 42099; tagged nodes are skipped.
A WSL distribution without its own `tailscale` gets the tailnet status from its Windows host,
and only while the farm window is open, or, on a machine that only sends, while the distribution runs.
On such a distribution, `--farm-for <name>` for an unlinked machine works only after the Windows script has run.
An own-user WSL machine gets no Windows script: install `tailscale` in it, or link it with `--ssh`.

### Finding machines on the local network

Joined machines announce themselves by multicast on private IPv4 networks, on UDP port 42100.

- `lym peer list` shows the machines heard under `found`.
- `lym peer join <machine>` or `<user>@<machine>` links one over SSH, after you confirm its host key.
  The other machine must have joined first.
- After that the two connect by themselves whenever they share a network.

Anyone on the network can read an announcement: the machine's `lym` name, SSH port and host key fingerprint.
Anyone there can also forge one.
A forged one links nothing, but it can hide a machine from a join by name; `--ssh` links it then.

When a join by name finds no one:

- let UDP port 42100 in on both machines;
- use `--ssh` on a network that stops multicast, or when two machines claim one name;
- on WSL, join first, then name a machine that `lym peer list` shows, which can take some minutes.

### Linking over SSH

`lym peer join --ssh <destination>` uses your own SSH config, agent and password prompt.
Both machines then send releases, mail and gate runs both ways, though only one can log in to the other.
So a machine that takes no inbound connection can still take and send runs.

- When only the farm can log in to your machine, run `lym peer join --send` on yours
  and then `lym peer join --ssh <destination>` on the farm.
- The other machine needs `lym` on the `PATH` of your login shell, and must have joined.
- It adds a restricted key line to your `~/.ssh/authorized_keys`, which `block`, `forget` and `leave` remove.
- This machine's peer service then logs in there by itself.
- A refused login or host key shows in `lym peer list`; run the same join again to relink.

### What a link carries and allows

- Each machine has its own key for each peer, in `lym-credentials` under the per-user lym state directory.
- Everything on a link is encrypted and authenticated with those keys.
- A peer may run here only the hubs it named, by origin repository, and only if `--farm-for` covers it.
- All peers share this machine's one pool of run slots.
- A run sees its own files and its peer's caches, and no other run or peer.
- A blocked or forgotten peer gets no new run; one already granted finishes.
- A dropped peer's files on the farm's disk go within about an hour, once no run uses the disk,
  and those in RAM at the server's next start.

### Relaying between two peers

A machine that cannot join the tailnet can reach a farm through a machine that both are linked with.
Run `lym peer join --relay` on that middle machine; it is off by default, since it joins two networks.

- The two ends then link by themselves, and each needs its own role: `--send` and `--farm-for`.
- The relay can neither read nor change what passes, but it sees who talks, when and how much.
- Both ends trust the relay for who the other one is.
- A farm with `--farm-for all` runs the tier runs of every machine its relays introduce.

## Watching what a machine runs for its peers

- `lym farm watch`, on the farm machine, shows whether the farm runs, who is connected and each run.
  The WSL farm window shows the same view.
- The hub view shows the same runs, see [hub-view.md](hub-view.md).
- `lym gate status`, on your machine, shows whether the farm is connected.
- `lym peer list` shows each peer's link and whether runs may go there and come here.

## Releases over the peer links

A peer takes your runs only when both run the same build of `lym`.
Links carry signed releases, so one production deploy updates every linked machine.

- A machine installs only a release signed by the key it trusts and newer than its own.
- On a machine that trusts no key, `lym peer join` pins one when the machines that answer name exactly one.
  Otherwise run `lym machine release trust <machine> <public-key>`,
  with the key that `lym machine release key` prints on the signing machine.
- A deploy on a machine without the release key signs nothing, so it updates no peer.
- A release is installed after the runs in progress end.

When a farm user's server fails to start on a new release, `lym peer list` on the farm names it with its cause.
Deploy a newer release, or mend the cause and run `lym peer start` there.

## Serving peers as your own user

A machine with no farm user serves its peers as your own user.
Each peer's runs get a subordinate id and an empty directory in place of your home.
They can still read any file outside your home that every user may read,
and this confines the runs, not the server, which is `lym` itself.

Set these up as root:

- `kernel.unprivileged_userns_clone` is 1 and `kernel.apparmor_restrict_unprivileged_userns` is 0,
  where the kernel has them;
- an entry for your user in `/etc/subuid` and `/etc/subgid`;
- `newuidmap` and `newgidmap`, from the `uidmap` package.

Its files are in `farm-own-user` under the per-user lym state directory, with the log `lymfarm.log`.
You cannot delete a peer's cached files by hand; use `lym peer disk-root empty`.

With swap on, the server starts only through the unit `lym peer start` writes,
and only if your systemd user manager holds the memory controller.
Otherwise turn swap off.
The farm's memory cannot then be paged out, and the RAM root is at least 16 GB,
so a machine with little more than that makes a poor farm for a hub on `ram`.

## What a run sends

- The files of the worktree's commit and your uncommitted changes, without git history.
  After a hub's first run, only what changed is sent.
  Each file has the same bytes there as in your worktree, whatever line endings `.gitattributes` asks for.
- Your locale: the `LANG` and `LC_*` variables of the shell you call from.
  A tier's `env` that names one of them wins, and a run with no `LANG` from either gets `C.UTF-8`.
  .NET needs nothing more, but a program that reads the locale through the C library needs it installed on the farm:
  name a package that holds it, such as `locales-all`, in `gate.farm.packages`.
  Without it such a program runs in the `C` locale, which has no UTF-8, often without saying so.
- Your time zone: the `TZ` variable of the shell you call from, or else the zone your machine is set to.
  A `TZ` that names your machine's own `/etc/localtime` is sent as that zone's name.
  A tier's `env` that sets `TZ` wins.
  Most programs need the zone's file on the farm, and read UTC without it:
  name the package that holds the zones, `tzdata`, in `gate.farm.packages`.
- No other variable that the shell you call from exports, since it may hold a secret or a path of your machine.
  The shell's `GOFLAGS` is sent, unless the tier or the hub sets its own.
  A test that reads a variable left out can therefore pass on the farm and fail on your machine,
  or the other way round.
  To send one, set it in `gate.tiers.<tier>.env`, or for the whole hub in `env.vars`.
  A variable that names a provider account is sent only when its value is a directory of the worktree,
  and `XDG_RUNTIME_DIR` and `DBUS_SESSION_BUS_ADDRESS` are never sent.
  A stderr line names, without its value, each variable left out that the tier's command
  or a code or build configuration file of its language mentions.
  It does not name those that describe a machine, a login, a desktop or a terminal, such as `HOME`, `DISPLAY` and `TERM`,
  an agent session's own, or those that start with `LYM_`.
  Nor does it name a variable the farm sets for a language, such as `GOPROXY`,
  and the tier cannot set one that belongs to a language of the run.
- No file of a git submodule.
  A worktree with a checked-out submodule therefore runs its tiers on your machine, under `--host farm` too,
  and a stderr line names the submodule.
  When no test needs it, run `git submodule deinit` on it to let the tiers go to the farm.
- Never an ignored file, or an uncommitted file with a secret's name, such as `.env`.
  The names are those a push refuses, including `fabric.secret_paths`,
  and those of settings files that may hold a secret: `.npmrc`, `.yarnrc.yml`, `nuget.config` and `appsettings.*.json`.
  A stderr line names each one left behind; run a tier that needs one with `--host local`.
  When one is a source file of the tier's own language, the tier runs on your machine instead, under `--host farm` too,
  since the farm would judge other code than yours.
  A stderr line names the file; if it holds no secret, rename it to let the tier go to the farm.
  A file the run writes under the name of one left behind is not copied back, so yours stays as it is.
  A tier that reads a lock file git ignores runs on your machine;
  take the file out of `.gitignore` to let the tier go to the farm.
- The toolchain of the tier's language, and of the hub's other languages, when the farm lacks it.
  `node` must be an official tarball layout or one from nvm or fnm, `rustc` must come from rustup,
  and Python must be a uv-managed CPython.
  The farm also gets yours when it holds another distribution of the same version.
  It gets the version that resolves in the hub's anchor worktree.
  A tier whose folder pins another, as with a `global.json`, runs on your machine unless the farm holds that one.
  Of a .NET root such as `~/.dotnet` only the install itself is sent, never your own files there.
  A toolchain no run has used for a week leaves the farm, and is sent again when your hub needs it.
- The dependencies the farm lacks, from your machine's caches or lock files.
  The farm itself reads no package feed, so private feeds need no credentials there.

A run that takes a dependency from a path outside the worktree stays on your machine, and a line names the path.
Such a path is one of these:

- Go: a `replace` in `go.mod` or `go.work`, also with a `vendor` directory, or a `use` in `go.work`;
- .NET: a project that a `ProjectReference` or a solution names;
- Python: a path source in `uv.lock`;
- TypeScript: a link in `package-lock.json`;
- Rust: a path dependency, a `[patch]`, a `[replace]` or a workspace member in `Cargo.toml`.

Bound: a source that `.cargo/config.toml` names, and a `go.work` above the worktree, are not read.

Settings in the hub's gate config:

| Key | Use |
| --- | --- |
| `farm.enabled` | the hub's one switch, off by default |
| `farm.toolchains` | languages not in `gate.languages` whose tools your tests run, such as `[dotnet]` |
| `farm.packages` | OS packages the tests need on the farm |
| `farm.storage` | `disk` (default) or `ram`, see [Disk or RAM](#disk-or-ram) |
| `tiers.<tier>.farm` | `false` keeps the tier on your machine, bar `--host farm` and upkeep calls |
| `tiers.<tier>.farm_data` | directories under your home that the tests read, such as `["~/.local/share/recordings"]` |

`farm_data` must be committed, its files are copies, and files with secret names stay behind.

`beam.gate_host`, or `lym gate test --host` for one call, chooses where runs go:

- `auto` (default): the machine expected to finish first;
- `local`: your machine;
- `farm`: a farm, failing when none can take the run;
  a run that no farm could take, as with the farm off, still runs on your machine;
- `farm-first`: a farm, waiting for a slot while it is full;
  your machine only when the run is expected to finish there before that slot comes free, or when no farm takes runs.

Upkeep and finalize gate calls prefer the farm.
Tests that skip on the farm for a program or host capability it lacks are run again on your machine,
also when other tests failed on the farm, except in an upkeep call, which names them.
When the farm run failed and the tier's runner cannot select single tests, they are named instead,
and `--host local` runs them.
A skipped subtest that your machine's tests do not have is settled by running the test above it whole.
A skip for a toolchain program that the farm run had on its `PATH` fails the run instead.
vitest gives no reason for a skip, so a test it skips there is not run again.
For .NET the run's TRX files give the reasons,
and [a run that cannot write them](../languages/dotnet-hub.md#tiers) names its skipped tests instead.

Files that tests write in the tree come back to your worktree, apart from hidden, source, build and config files.
Git-ignored writes do not come back, and a stderr line names other files that were dropped.
Other files a tool may run, such as shell scripts and makefiles, are copied back.
A file you changed after the worktree was sent stays as you left it, and the run fails and names it:
run the same command again.
When a run of that call on your machine wrote the file, have the tests write outside the tree instead.

[dotnet-hub.md](../languages/dotnet-hub.md#the-farm), [rust-hub.md](../languages/rust-hub.md),
[typescript-hub.md](../languages/typescript-hub.md) and [python-hub.md](../languages/python-hub.md)
describe each language's farm.

A run that fails, with no failing test, because the farm lacks a dependency of it judges no code.
The output names what is missing, and the run is repeated, on your machine unless the call keeps off it.

A closing `lym gate test: farm fault:` line means that no run judged the code.
Wait until `lym gate status` shows that the farm takes runs, then run the same command again;
a landing or verify gate mostly retries by itself, or halts until `lym loom resume`.

A closing `lym gate test: farm lacks a dependency:` line means that the repeat lacked the same dependency too.
Waiting does not help: run the same command with `--host local`.
A landing gate that ends so halts as `farm-lack`.

## Parallel settings on the farm

The farm machine sets the number of run slots, shared by all peers:

```
lym peer slots 4
```

One busy sender can fill all of them.

The runs share the CPUs equally, except while a landing that holds a parent lock runs there.
Every other run then keeps to a quarter of the CPUs the farm may use, until the landing's run is over.
Such a run takes longer, and a package over its time budget in a re-run slowed so is no finding.

A tier's `{parallel}` on the farm is the number of CPUs the farm's runs may use.
To set another count for one farm, on your machine:

```
lym config gate --layer machine --set farm.tier_parallel.<farm machine>.tier1=8
```

The entry replaces that farm's whole tier mapping from the layer below, so set every tier you want for it.

## Running a benchmark alone

A benchmark can have a farm to itself, with every thread the farm's runs may use.
Declare it as a [timing tier](../languages/dotnet-hub.md#a-timing-tier), and send it with a direct call:

```
lym gate test --wait --tier 2 --host farm -- <benchmark arguments>
```

- A farm takes `slots: all` only from a tier with `manual: true`, and never from a `--gate` call.
  Any other such run stays on your machine, and a line says why.
- The run starts once the runs ahead of it have ended.
  No later run of any peer passes it, except a landing that holds a parent lock.
- Until it ends, every other run waits, so set the tier's `timeout_min` with that in mind.
  `lym gate status` and the farm window name the run and when it is expected to end.
- The run's summary line then says `farm-alone threads <count>`.
  Its run record holds the same as `farm_alone` and `farm_cpus`.
- The farm's thread limit and gaming mode still apply.
- Other work on the farm machine is not held back, so leave the machine alone meanwhile.

## Disk or RAM

`farm.storage` says where a farm keeps a hub's caches and run files.
Under `ram` nothing of the hub, compiled code included, reaches the farm's disk.
Under `disk` the farm drops what no run has used for a day, and temporary files use RAM while there is room.
A rename or hard link between `TMPDIR` and the run's tree can then fail.

The farm machine decides what it allows:

| Command | Effect |
| --- | --- |
| `lym peer disk-root` | show whether disk is allowed, and the bound |
| `lym peer disk-root off` / `on` | forbid disk, so every hub runs in RAM, or allow it |
| `lym peer disk-root <MB>` / `auto` | set the bound; the default is 204800 MB or half the free space, if less |
| `lym peer disk-root empty` | delete the farm's files on disk |
| `lym peer ram-root` | show the RAM root's size |
| `lym peer ram-root <MB>` / `auto` | set it, at least 16384 MB |

In WSL, set a disk bound that the Windows disk has room for.
On a WSL farm, run `lym peer start` and then the Windows script after a change of the RAM root's size.

## Throttling a farm machine for a while

To ease the load on a farm that you are also using, run on your machine:

```
lym gate farm throttle on --for 2h
lym gate farm throttle off
lym gate farm throttle status
```

It holds the farm at one run slot and a parallel of 2 for what this machine sends, for 4 hours by default.
With several farms, name one as `status` lists it.
An own-user farm takes no throttle; lower its `lym peer slots` instead.

## When the server refuses to start

The cause and the way forward are in `/var/lib/lymfarm/start.log`,
or in `farm-own-user/start.log` under the per-user lym state directory.
The server refuses when:

- it runs as root;
- swap is on and no systemd unit keeps the server out of it;
- in WSL, a Windows drive is mounted, or `[interop] enabled=false` is missing;
- a connect to a closed loopback port is not refused within a second, as under mirrored networking;
- it cannot set up its sandbox; in WSL, `wsl --update` repairs a filter that fails to install.

Fix the cause, then run `lym peer start` on the farm machine.
On Linux, `sudo swapoff -a` turns swap off until the next boot,
so also remove its `/etc/fstab` line or its systemd swap or zram unit.

A server with no tmpfs at `/srv/lf` grants no run: run the Windows script again, then end the server.
When `lym peer list` on the farm names a missing package, run the peer setup script that `lym peer start` prints.
