# The closed area's contract

lym runs coding agents, and every process they start, on one machine.
A hub is the folder that holds one project's checkouts and lym's records for it.
A hub's closed area is a Linux kernel boundary around everything lym runs for that hub,
applied before the first process starts, which every later process inherits and none can widen.
tenter, a Go module lym is built with, builds and applies that boundary.
tenter grants nothing of its own, so lym hands it the area's whole grant list at every restriction:
the area's launcher, which starts every process of the area, and the operator's attach client each restrict themselves to it.
This page states what lym grants an area, and the ways out its supervisor offers.

The lists for one hub on one machine come from one command, run from a shell outside the area:

```sh
lym area show
```

It prints every path grant as the machine resolves it, with its access names,
each recorded hub whose message socket lies outside the granted folder of message sockets,
and the contract of the area's rules: what a process inside may read, execute and write, and the sockets it may reach.
Under `kernel_refusal` it prints why this kernel cannot run an area, when it cannot.
It comes from the area file, the grant list and the machine as they stand when the command runs.

## What the area is granted

lym derives some grants from its own layout:
read on `/proc`, `/sys`, `/dev` and `/run`, the terminal devices,
the hub folder, the area's own temp folder and Go caches,
lym's machine-wide Claude account folder, `claude-accounts` in lym's per-user state folder,
where every agent session's launch reserves its account,
and the ssh agent's socket, when the shell that starts the area names one in `SSH_AUTH_SOCK`.
Every other grant outside the hub comes from the area's grant list, below, or from the area file.
The hub's owner adds paths through the area file's `read`, `write`, `exec` and `connect` rows.

The start refuses when a write grant would cover the whole home folder, being the home folder itself or a folder above it,
or any file outside the hub that a program outside the area reads or runs.
The Claude account folder is the one exception:
lym outside the area reads its records to pick an account, and runs nothing from them.
Nothing grants the user's own Claude folders, `~/.claude` and `~/.claude-account<n>`:
an agent session inside logs in and keeps its settings in the area's own Claude folders, under the hub.
Claude Code finds its state folder through `XDG_STATE_HOME`,
so a session's launch sets it, for Claude's process alone, to `claude-state` in the hub's area folder.
lym reads its own per-user state ahead of that from `LYM_STATE_HOME`, which the area sets to the host's state base,
so a lym call that the session's tools run still finds the host's lym state.
In an area that sets no `LYM_STATE_HOME`, one still running from before it did, the launch leaves `XDG_STATE_HOME` alone.
A terminal pane's shell inside reads none of the host's startup files.
bash starts from an rc file of the area's own with `--rcfile`, zsh with `--no-rcs`, fish with `--no-config`.
Those files live in the home folder, which no grant covers, and one may export a token the area keeps out.
tmux starts that line through the configured shell with `-c`, which bash reads no startup file for unless `BASH_ENV` names one;
zsh still reads `~/.zshenv` and fish its `config.fish` there.
The area's rc file sets a prompt that opens with `(area)`, keeps the shell's history in the hub's area folder,
and sets the area's `PATH`.

### The grant list

What the area reaches outside the hub beyond lym's own layout is a list, the hub's grant list file
`area-<hub key>.grants.yaml`, beside the area file in lym's per-user config folder, outside every hub.
lym's template holds the default list, which every hub gets.
Each grant has a name, and the hub's file adds a grant under a new name, or replaces a default under its name;
every grant it does not name stays as the template has it, so a hub never restates the defaults.
Only `lym config area` from a shell outside every area writes the file, and it refuses inside one,
so no process inside an area widens what its area reaches.
The area takes the list at its next start, from a shell outside it.
The hub-wide `area.yaml` once held the list as `area.grants`; that key is retired, and no start reads it.

The list stays on each machine, never in the hub's `_tenter/` folder in the Bolt checkout beside the agents' policy.
A process inside the area writes the whole hub, the Bolt checkout included,
and a pull brings in what another machine committed there.
A list kept there would let either widen what the area reaches at its next start,
and the area has no approval step like the one that holds back a changed agents' policy.
A hub that wants the same grants on several machines sets them with `lym config area` on each.

A grant has a `kind`:

- `path` gives its `access`, some of `read`, `write`, `exec`, `ioctl` and `connect`, on its `path`.
  The path is absolute, or opens with `~` for the home folder, `{area}` for the hub's area folder,
  `{lym_config}` for lym's per-user config folder, or `{creel_root}` for the folder of every hub's message socket.
  A `*` in its last element matches files, and a path that does not exist on the machine is left out.
  The start creates the folder of a write grant in `{area}` first, so that grant always resolves.
- `shell_rc` starts an area shell from the area's own rc file, with its `prompt` and its `history` file.
- `machine_id` has the start write this machine's id on the host, so lym inside only reads the machine record.
- `path_from_exec` builds the area's `PATH` from the host's folders that lie within an execute grant or hold one.
  When no folder is left, `PATH` is `/dev/null`, so a lookup finds nothing.
- `env_keep` keeps the `LYM_` variables it `names` from the shell that starts the area; the area keeps no other.

The defaults grant `/dev/tty`, so a passphrase prompt works, the user's git configuration,
`~/.ssh/config`, `~/.ssh/known_hosts` and `~/.ssh/*.pub`, the machine record and connect on every hub's message socket,
so an orchestrator posts mail to every hub that trusts it.
They grant write on `{area}/claude-state`, where an agent session's Claude Code keeps its own state.
They also start the area shell from the area's rc file, have the start write the machine id, build `PATH`,
and keep `LYM_LOG_LEVEL` and `LYM_TRACE`.
Any other `LYM_` variable, `LYM_REED_TMUX_CONF` among them, reaches the area only through an `env_keep` grant the hub adds.
No grant covers a private ssh key.

A hub adds a grant from a host shell, in a worktree of the hub:

```sh
lym config area --set grants.nscd.kind=path --set grants.nscd.path=/var/run/nscd/socket --set 'grants.nscd.access=[connect]'
```

That writes this entry to the hub's grant list file:

```yaml
grants:
  nscd:
    kind: path
    path: /var/run/nscd/socket
    access: [connect]
```

A path grant covers what its path resolves to, every symbolic link followed.
A write grant passes the same check as an area file's write row;
one on `/dev/tty`, `/dev/ptmx`, `/dev/null` or a terminal under `/dev/pts` is no write on a host input.
Agents inside the area write the hub's config but not the grant list file, so no grant of theirs reaches a start.

### First boot

The area's own Claude folders start empty: no login, and no record of Claude's first-run setup.
lym marks that setup done in a folder when a session first launches on its account, so no session opens on Claude's theme picker.
Logging in is the operator's one step, since the area's own Claude folders hold none of the user's logins.
A launch on an account whose area folder holds no login is refused, naming the account and this step:

1. With the area started, run `lym reed attach` from a shell outside the area, in a worktree of the hub.
2. In the attached session's shell window, run `lym claude login <account>` with the letter or number the refusal names.
3. Type `/login` in the Claude session it opens, finish the login in the browser, and quit Claude.
4. Detach, and run `lym beam start` again from the host shell.

A session that still meets Claude's first-run or login screen ends at once, and its error names the same step for its account.

## Outside: the exits

A supervisor process runs outside the area and answers a fixed set of requests over one socket.
Each request does one named thing, such as opening a terminal window on a worktree, hibernating the machine
or recording a landed commit for the operator to deploy, and none takes a command line from inside.
When the area starts from a shell whose `SSH_AUTH_SOCK` names the ssh agent's socket,
the processes inside carry the same `SSH_AUTH_SOCK`,
so git pushes to an ssh origin through the agent, which signs without handing over a key.

## What lym leaves to tenter

How the kernel enforces these grants is tenter's:
it turns each into a Landlock rule, scopes signals and abstract sockets to the area, and adds a seccomp filter.
The network is not confined: a process inside reaches every host and port the machine reaches.
