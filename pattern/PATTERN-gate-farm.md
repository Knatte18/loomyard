# PATTERN-gate-farm

A gate tier run sent to a farm reaches it only through the farm's server and the hub's listener, over one protocol,
and the farm bounds what the run can reach.

## Farm run

Rule: Sending a gate tier run to a farm: only via `farmlisten` and `farmserve` over `farmwire`, dialling out; of the caller's files only the tree, excludes, builds, toolchain and dependencies travel, beside run settings; a run stays in RAM and loopback-only, `/run` masked, vsock refused; a run reaches no other run or peer; the farm runs as an unprivileged farm user, or as the operator's own user with every run under a subordinate id and the home masked, never root, root steps only in the farm machine's setup script. (test)

Each clause below names what holds it.

- Only via `farmlisten` and `farmserve` over `farmwire`: `TestFarmRunRoute` in `internal/farmwire` holds it.
  Besides the two ends and `cmd/lym`, which runs the farm's modes, its allowed list admits the packages that take part in the route:
  `internal/gatecli` asks for a run, `internal/gateslot` holds the lease and talks to the listener,
  and `internal/testkit/farmkit` drives both ends in tests.
- `/run` masked: `TestFarmRunRoute` also holds that the runner's default mount steps mask `/run`.
- Vsock refused and a run's caches and environment kept in the run: `TestRunnerMode` in `internal/farmserve`,
  which runs in `tier1`, holds them.
- Loopback only: `TestRunnerNamespacesAndMounts` in `internal/farmserve` holds that a runner's network namespace has loopback alone.
- No other run or peer: the server keeps each peer's pairings, runs and caches in directories of that peer's,
  and a runner binds its own run's directory and its peer's caches alone into an empty view of the RAM root.
  `TestRunnerNamespacesAndMounts` in `internal/farmserve` holds the view.
- The operator's own user: own-user mode runs no peer's command as that user.
  Each peer's runs get a subordinate id of their own and an empty tmpfs over the operator's home.
  Of the server's environment they get its `PATH` alone.
  `TestOwnUserServerConfinesAPeersRun` in `internal/farmserve` holds that.
  A machine that cannot start a runner so serves no peer.
  `TestOwnUserModeRefusesAMachineThatLacksItsNeeds` in `internal/farmserve` holds that.
  A peer's caches are its runs' to write, so the server reads, fills and trims them through `runIdentity.act` alone.
  It acts there as the peer's own id with no capability, so a planted link leads it no further than the run could go;
  held by review alone.
  The caches lie on disk in this mode, under the install directory, while every run's own files stay in RAM.
- Never root: root in the farm's WSL distribution reaches the Windows host's files, so the hub logs in as the farm user alone.
  A start probe in `internal/farmserve` refuses a server run as root, which that package's tests hold,
  and `internal/gatecli` refuses an SSH destination of any other user, which its tests hold.
  Under a farm user a run's commands share the server's user, so every runner masks the server's install directory
  and starts the commands with no capability; `internal/farmserve`'s namespace tests hold both.
- Root steps only in the setup script: what needs root, such as installing OS packages, creating the farm user and mounting its RAM root,
  is a step of the script `lym gate farm pair` writes, which the operator runs on the farm machine; held by review alone.
- Dialling out, and which of the caller's files travel: held by review alone; no test enforces them.
  Under the SSH transport the farm still dials out, to a port on its own loopback,
  which the reverse forward of the SSH session the hub's listener keeps carries to the listener.

## Tented gate calls

A tented session reaches the listener's unix socket like any other process of the user.

- A tented call's lease names its own worktree: the listener reads the connecting process with SO_PEERCRED,
  holds it by its SO_PEERPIDFD, where the kernel hands one out, and then refuses one that has exited,
  counts one in another network namespace as tented, and places it in its strand through `strandbroker.Placer`.
  The placement reads the reed server's panes and the strand identity records, which no tent writes.
  `TestSocket_TentedPeer` in `internal/farmlisten` holds the refusals given a placement.
  The refusal of an exited process, the placement through `strandbroker.Placer` and the records it reads
  are held by review alone.
  An untented call's worktree goes unchecked, since such a process can already do whatever a lease does.
- The listener relays a run's commands as the call sent them, checking only their toolchain.
  Rendering them in the listener from the hub's config would bound nothing:
  the call's own tree's tests run any code on the farm, so the farm's sandbox above is the bound on a run.
  Held by review alone.
