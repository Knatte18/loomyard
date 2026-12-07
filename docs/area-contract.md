# The closed area's contract

lym runs coding agents, and every process they start, on one machine.
A hub is the folder that holds one project's checkouts and lym's records for it.
A hub's closed area is a Linux kernel boundary around everything lym runs for that hub:
one Landlock ruleset, applied before the first process starts, that every later process inherits and none can widen.
This page states what a process inside that boundary may do, for a reader who has never used lym.

The exact lists for one hub on one machine come from one command, run from a shell outside the area:

```sh
lym area show
lym area show --task <worktree>
```

Its `contract` field is computed by the same code that builds the area's ruleset, never kept by hand beside it.
It comes from the area file and the machine as they stand when the command runs.
A running area keeps the ruleset it started with until it is stopped and started again.
`contract.hub` is the hub's whole domain, and `contract.session` the narrower domain of one task's session.

## Inside: the folders

A process inside touches a path only when the contract lists it, or a folder above it.
The contract puts each path in one list, by the widest thing it allows:

- **read** — read files and list folders, nothing more.
  The system's `/proc`, `/sys`, `/dev` and `/run`, the user's git configuration,
  the user's `~/.ssh/config`, `~/.ssh/known_hosts` and public keys, so ssh can check an origin's host key,
  and the few lym records outside the hub the area needs.
  No grant covers a private ssh key.
- **execute** — read and run programs, never change them.
- **write** — change files.
  The hub folder, the area's own temp folder and Go caches, and the terminals a session draws in, `/dev/tty` among them.
  Also lym's machine-wide Claude account folder, `claude-accounts` in lym's per-user state folder,
  where every agent session's launch reserves its account.
- **sockets** — make its own socket in one folder, where other hubs reach this hub's messages.

Nothing grants write on the home folder, `~/.config`, `/tmp` or the user's own Go caches.
The area refuses to start when a write grant would cover the whole home folder, being the home folder itself or a folder above it,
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

lym derives the grants of the hub folder, the Claude account folder and the ssh agent's socket from its own layout.
Every other grant outside the hub comes from the area's grant list, below, or from the area file.

The hub's owner adds paths beyond these through the area file's `read`, `write`, `exec` and `connect` rows,
and the contract lists them with the rest.

### The grant list

What the area reaches outside the hub beyond lym's own layout is a list:
`area.grants`, in the hub-wide config file `area.yaml`.
lym's template holds the default list, which every hub gets.
Each grant has a name, and a hub's own `area.yaml` adds a grant under a new name, or replaces a default under its name;
every grant it does not name stays as the template has it, so a hub never restates the defaults.
The area takes the list at its next start, from a shell outside it.

A grant has a `kind`:

- `path` gives its `access`, some of `read`, `write`, `exec`, `ioctl` and `connect`, on its `path`.
  The path is absolute, or opens with `~` for the home folder, `{area}` for the hub's area folder,
  `{lym_config}` for lym's per-user config folder, or `{creel_root}` for the folder of every hub's message socket.
  A `*` in its last element matches files, and a path that does not exist on the machine gets no rule.
  The start creates the folder of a write grant in `{area}` first, so that grant always gets its rule.
- `shell_rc` starts an area shell from the area's own rc file, with its `prompt` and its `history` file.
- `machine_id` has the start write this machine's id on the host, so lym inside only reads the machine record.
- `path_from_exec` builds the area's `PATH` from the host's folders that lie within an execute grant or hold one.
  A lookup in a folder that only holds one may find a program the area cannot run beside the one it may.
  When no folder is left, `PATH` is `/dev/null`, so a lookup finds nothing.
- `env_keep` keeps the `LYM_` variables it `names` from the shell that starts the area; the area keeps no other.

The defaults grant `/dev/tty`, so a passphrase prompt works, the user's git configuration,
`~/.ssh/config`, `~/.ssh/known_hosts` and `~/.ssh/*.pub`, the machine record and connect on every hub's message socket,
so an orchestrator posts mail to every hub that trusts it.
They grant write on `{area}/claude-state`, where an agent session's Claude Code keeps its own state.
They also start the area shell from the area's rc file, have the start write the machine id, build `PATH`,
and keep `LYM_LOG_LEVEL` and `LYM_TRACE`.
Any other `LYM_` variable, `LYM_REED_TMUX_CONF` among them, reaches the area only through an `env_keep` grant the hub adds.

A hub adds a grant with an entry like this one in its `area.yaml`:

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
Agents inside the area write the hub's config, so a grant they add takes effect at the operator's next start;
`lym area show` lists every grant with the source `config` before that start.

### Per session

An agent working on one task gets a narrower domain, nested below the hub's.
Inside the hub it writes only:

- its own worktree and the records worktree beside it;
- the Bolt checkout, which holds the hub's shared configuration and records;
- the git folders of those checkouts' repositories;
- a temp folder that every session of the area shares.

It keeps every grant the hub's domain has outside the hub.
It cannot reach another task's worktree, and cannot start a terminal pane, whose process would run outside its narrower domain.
A session of the project's main checkout, and of a few roles that act across tasks, keeps the hub's whole domain;
`contract.session.hub_wide_roles` names those roles.

### First boot

The area's own Claude folders start empty: no login, and no record of Claude's first-run setup.
lym marks that setup done in a folder when a session first launches on its account, so no session opens on Claude's theme picker.
Logging in is the operator's one step, since no grant reaches the logins in the user's own Claude folders.
A launch on an account whose area folder holds no login is refused, naming the account and this step:

1. With the area started, run `lym reed attach` from a shell outside the area, in a worktree of the hub.
2. In the attached session's shell window, run `lym claude login <account>` with the letter or number the refusal names.
3. Type `/login` in the Claude session it opens, finish the login in the browser, and quit Claude.
4. Detach, and run `lym beam start` again from the host shell.

A session that still meets Claude's first-run or login screen ends at once, and its error names the same step for its account.

## Outside: the exits

A process inside reaches the rest of the machine in four ways, and no other:

- **Host exits.**
  A supervisor process runs outside the area and answers a fixed set of requests over one socket.
  Each request does one named thing, such as opening a terminal window on a worktree or hibernating the machine,
  and none takes a command line from inside.
  `contract.hub.outside.host_exits` lists each request with what it does.
- **Sockets.**
  A process connects only to the unix sockets the contract lists under `connect`:
  the supervisor's socket, the folder of lym's message sockets, and any socket the area file adds.
  When the area starts from a shell whose `SSH_AUTH_SOCK` names the ssh agent's socket, the contract lists that socket too,
  and the processes inside carry the same `SSH_AUTH_SOCK`,
  so git pushes to an ssh origin through the agent, which signs without handing over a key.
  A task's session may also connect in the hub's farm folder, once that folder exists;
  its contract names the folder whether or not it exists.
- **Network.**
  The network stays open.
  The ruleset governs files and sockets on this machine, not the network,
  so a process inside reaches every host and port the machine reaches.
- **Signals.**
  A process inside signals no process outside its own domain,
  and connects to no abstract unix socket outside it.

## What the contract does not cover

The contract is the kernel's file and socket boundary.
It says nothing of what a process inside sends over the open network,
and nothing of programs outside the area that read what the agents write inside the hub.
