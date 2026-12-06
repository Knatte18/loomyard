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
  and the few lym records outside the hub the area needs.
- **execute** — read and run programs, never change them.
- **write** — change files.
  The hub folder, the area's own temp folder and Go caches, and the terminals a session draws in.
- **sockets** — make its own socket in one folder, where other hubs reach this hub's messages.

Nothing grants write on the home folder, `~/.config`, `/tmp` or the user's own Go caches.
The area refuses to start when a write grant would cover the whole home folder, being the home folder itself or a folder above it,
or any file outside the hub that a program outside the area reads or runs.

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
