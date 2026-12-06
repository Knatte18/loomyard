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
  the user's `~/.ssh/known_hosts`, so ssh can check an origin's host key,
  and the few lym records outside the hub the area needs.
  No grant covers a private ssh key.
- **execute** — read and run programs, never change them.
- **write** — change files.
  The hub folder, the area's own temp folder and Go caches, and the terminals a session draws in.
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
A terminal pane's shell inside starts with no startup file: bash with `--norc`, zsh with `--no-rcs`, fish with `--no-config`.
Those files live in the home folder, which no grant covers, and one may export a token the area keeps out.
tmux starts that line through the configured shell with `-c`, which bash reads no startup file for unless `BASH_ENV` names one;
zsh still reads `~/.zshenv` and fish its `config.fish` there.

The grants of the known hosts file, the Claude account folder and the ssh agent's socket below are derived, as the hub folder's are;
none comes from the area file.

The hub's owner adds paths beyond these through the area file's `read`, `write`, `exec` and `connect` rows,
and the contract lists them with the rest.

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
