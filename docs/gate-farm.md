# Setting up a gate farm

A gate farm is a second machine that runs the hub's gate tier runs.
This page is the one-time setup of a farm that is a Windows machine running WSL2 with an Ubuntu distribution.
The farm server, `lymfarm`, runs inside that distribution.
Setup touches the Windows side by hand, since no test reaches it:
`.wslconfig`, `wsl.conf`, Windows' power settings and the desktop shortcut.

## Windows: `.wslconfig`

Create or edit `%UserProfile%\.wslconfig` on the farm machine:

```ini
[wsl2]
networkingMode=nat
vmIdleTimeout=-1
swap=0
memory=24GB
guiApplications=false
```

- `networkingMode=nat` is required.
  The server probes that a connect to a closed loopback port is refused within a second, which mirrored networking hangs.
- `vmIdleTimeout=-1` keeps the WSL2 VM, and the RAM root in it, from being shut down while no terminal is open.
- `swap=0` keeps a run's files, which live in memory, out of WSL's swap file.
  The server refuses to start while any swap is on.
- `memory=24GB` is a first value: the RAM root takes up to 16 GB of it, and the runs' own memory comes from the rest.
- `guiApplications=false` leaves out the GUI layer a farm never uses.

Run `wsl --shutdown` from Windows after a change, so the next start reads the file.

## Linux: `/etc/wsl.conf`

Inside the distribution, `/etc/wsl.conf` holds, one key per line:

```ini
[automount]
enabled=false

[interop]
enabled=false
```

- `[automount] enabled=false` mounts no Windows drive in the distribution.
  The server refuses to start while a drvfs or 9p mount whose source is a Windows drive is present.
  Remove any `/etc/fstab` line that mounts a drive as well.
- `[interop] enabled=false` keeps a run from starting Windows programs.
  The server refuses to start while the file lacks the setting.

Run `wsl --shutdown` from Windows after a change.

## Windows: hibernation and fast startup

Windows can write the VM's memory to disk, which would carry a run's files out of memory.
Turn both off:

- Hibernation: run `powercfg /hibernate off` in an administrator terminal.
- Fast startup: in Control Panel, Power Options, "Choose what the power buttons do", clear "Turn on fast startup".

A sleeping Windows host also suspends the VM, so the farm is unreachable until it wakes;
set the machine never to sleep while it is a farm.

## The caller's inbound port

The farm dials out to the hub's listener, so the caller's machine, not the farm, takes the inbound connection.
`lym gate farm pair` picks the port.
It keeps the port `gate.farm.listen` holds when that port is free or the hub's listener holds it,
and otherwise writes `0.0.0.0:<port>` with a free port the kernel chose.
The printed command carries the caller's host name and each non-loopback interface address with that port as candidates,
and the farm tries them in order.
Allow inbound TCP on that port from the farm machine in the caller's firewall.
Allow only that port.

## Pairing

On the caller, from a worktree of the hub, with `gate.farm.enabled` true:

```
lym config gate --set farm.enabled=true
lym gate farm pair
```

The verb creates the hub's farm token when there is none, keeps the `lymfarm` installed beside `lym`,
starts the hub's listener and prints one PowerShell command.
Paste that command once into a PowerShell window on the farm machine.
It writes the start script into `/var/lib/lymfarm` in the distribution, creates a `lymfarm <hub>` shortcut on the desktop and runs it once.
The token in the command lets its holder run commands on the farm machine, and PowerShell history may keep the command.

Start the farm again by opening the desktop shortcut.
It runs the installed `lymfarm`, or else the kept previous one, once its probe passes,
and otherwise fetches the server from the hub's listener by its SHA-256.
A start that finds a farm server running hands it the pairing, and the window ends.
Pairing a second hub from the same machine runs the same command with that hub's pairing.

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

The cause and its way forward print in the shortcut's window, which stays open until a key is pressed.
Fix each cause named there, run `wsl --shutdown` from Windows when the cause is a `.wslconfig` or `wsl.conf` setting, and open the shortcut again.
