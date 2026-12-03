# Setting up a gate farm

A gate farm is a second machine that runs the hub's gate tier runs.
This page is the one-time setup of a farm that is a Windows machine running WSL2 with an Ubuntu distribution.
The farm server, `lymfarm`, runs inside that distribution.
The operator runs one script on the farm machine, and lym on the hub's machine does the rest over SSH:
it installs or updates `lymfarm` in the distribution and starts it there, and the server dials the hub's listener.

## Pairing

On the hub's machine, from a worktree of the hub:

```
lym config gate --set farm.enabled=true
lym gate farm pair --ssh ssh://root@<farm machine>:2222
```

`--ssh` writes `gate.farm.ssh` to the machine layer: the destination the hub's machine reaches the distribution at, as root.
The port is the one the distribution's sshd is to take; it must not be one Windows itself serves.
The verb creates the hub's farm token when there is none, keeps the `lymfarm` installed beside `lym`,
starts the hub's listener and writes the farm machine's setup script, `.lym/farm/lymfarm-setup.cmd` in the hub, whose path it prints.
It refuses while no identity file `ssh` offers at the destination has a public key file beside it;
`ssh-keygen -t ed25519` makes one.

Copy the setup script to the farm machine and run it once.
It asks for administrator rights, and then:

- in `%UserProfile%\.wslconfig`, under `[wsl2]`, adds `networkingMode=nat`, `vmIdleTimeout=-1` and `swap=0` where the key is missing;
- in `/etc/wsl.conf`, turns on systemd and adds `[automount] enabled=false` and `[interop] enabled=false` where the section is missing;
- restarts WSL when it changed either file;
- installs `openssh-server` when the distribution lacks it, runs sshd on the port with root login by key alone, and authorizes the hub machine's public key for root;
  other users' password login stays as the distribution's sshd sets it, and the opened port reaches it;
- keeps the distribution running in a minimized window titled `lymfarm SSH`;
- points the port, on every Windows address, at WSL's current NAT address, and allows it inbound in the Windows firewall,
  removing the proxy and firewall rule an earlier port left;
- turns hibernation off, which also turns fast startup off;
- registers itself as the logon task `lymfarm SSH`, so it runs again, elevated, at every logon.

It ends with `Ready` when every step succeeded, and otherwise with `Setup failed`, below the messages of the failed step.

Closing the `lymfarm SSH` window stops SSH access until the next logon or the next run of the script.
The script never holds the farm token, so it may be copied over any channel.

Once the farm machine answers `ssh <destination>`, `lym gate farm pair` or `lym gate farm start` starts the farm,
and so does any gate call that may send tier runs to the farm while no farm is connected, at most once a minute.
A changed host key, a refused key or a failed start on the farm machine is a refusal naming its cause.
A start writes the hub's start script into `/var/lib/lymfarm` in the distribution and starts it in a session of its own.
The script runs the installed `lymfarm`, or else the kept previous one, once its probe passes,
and otherwise fetches the server from the hub's listener by its SHA-256.
A start that finds a farm server running hands it the pairing.
The start's output goes to `/var/lib/lymfarm/start-<hub>.log` in the distribution,
and a gate call's background start logs to `.lym/farm/start.log` in the hub.
Pairing a second hub with the same farm machine runs `lym gate farm pair` from that hub.

## Settings the setup script leaves alone

The setup script adds a missing setting and never changes one that is present.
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

Two `.wslconfig` settings stay the operator's own:

- `memory=24GB` is a first value: the RAM root takes up to 16 GB of it, and the runs' own memory comes from the rest.
- `guiApplications=false` leaves out the GUI layer a farm never uses.

Run `wsl --shutdown` from Windows after a change, so the next start reads the file.

A sleeping Windows host also suspends the VM, so the farm is unreachable until it wakes.
A farm machine that is shut down when not in use needs no other handling: gate runs stay on the hub's machine until it answers again.

## The caller's inbound port

The farm dials out to the hub's listener, so the caller's machine, not the farm, takes the inbound connection.
`lym gate farm pair` picks the port.
It keeps the port `gate.farm.listen` holds when that port is free or the hub's listener holds it,
and otherwise writes `0.0.0.0:<port>` with a free port the kernel chose.
The farm is told the caller's host name and each non-loopback interface address with that port as candidates,
and tries them in order.
Allow inbound TCP on that port from the farm machine in the caller's firewall.
Allow only that port.

## What the farm installs itself

Setup installs nothing by hand on the farm.
The farm installs its own packages: the OS packages `gate.farm.packages` names, through `apt-get` in the distribution, and git and tmux when the distribution's versions are below lym's floor.
It installs its own Go toolchain, which the hub's listener sends when the farm lacks the version a run needs.
It updates its own server: a farm of another build than the hub's takes the hub's `lymfarm` once its active runs end and the binary's probe passes.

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

A run that falls back to the caller's machine, or is rerun there, keeps the caller's own settings.

## When the server refuses to start

The server probes the machine before it starts and refuses while any probe fails:

- swap is on;
- a Windows drive is mounted in the distribution;
- `/etc/wsl.conf` lacks `[interop] enabled=false`;
- a connect to a closed loopback port is not refused within a second, as under mirrored networking;
- a runner cannot make its namespaces or install its filter, which `wsl --update` repairs.

The cause and its way forward print in the start's log, `/var/lib/lymfarm/start-<hub>.log` in the distribution.
Fix each cause named there, run `wsl --shutdown` from Windows when the cause is a `.wslconfig` or `wsl.conf` setting,
and start the farm again with `lym gate farm start` on the hub's machine once the farm machine answers over SSH.
