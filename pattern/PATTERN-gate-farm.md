# PATTERN-gate-farm

A gate tier run sent to a farm reaches it only through the farm's server and the hub's listener, over one protocol.
The two machines' peer services carry it, and the farm bounds what the run can reach.

## Farm run

Rule: Peer tier runs: only `farmlisten` to `farmserve` over `farmwire`, carried by the two peer services inside Tailscale or SSH; each machine enforces its own role; only the caller's tree, excludes, builds, toolchain, deps, settings travel; RAM, loopback only, no `/run`, no vsock, no root; forced-command logins; home masked; own-user: subuids. (test)

Each clause below names what holds it.

- Only via `farmlisten` and `farmserve` over `farmwire`: `TestFarmRunRoute` in `cmd/lym` holds it.
  Besides the two ends and `cmd/lym`, which runs the farm's modes, its allowed list admits the packages that take part in the route:
  `internal/gatecli` asks for a run through the lease client that `lymnet/farmlisten` holds,
  `internal/gateslot` weighs the farm's queue reports for the hub's slots,
  `lymnet/farmcaller` provisions a farm from the calling machine,
  `lymnet/farmjob` declares the job a run's commands go in as,
  `lymnet/farmlang` lays out the dependencies the messages name,
  `lymnet/testkit/farmstart` starts the farm's modes in tests,
  and `lymnet/testkit/farmkit` drives both ends in tests.
- `/run` masked: `TestFarmRunRoute` also holds that the runner's default mount steps mask `/run`.
- Vsock refused and a run's caches and environment kept in the run: `TestRunnerMode` in `lymnet/farmserve`,
  which runs in `tier1`, holds them.
- Loopback only: `TestRunnerNamespacesAndMounts` in `lymnet/farmserve` holds that a runner's network namespace has loopback alone.
- No other run or peer: the server keeps each peer's runs and caches in directories of that peer's,
  and a runner binds its own run's directory and its peer's caches alone into an empty view of the RAM root.
  `TestRunnerNamespacesAndMounts` in `lymnet/farmserve` holds the view.
- No view of the other peers' work: the status record names every peer's runs, so every runner masks its directory.
  `TestServerLogsToItsRAMRoot` in `lymnet/farmserve` holds it under a farm user,
  and `TestOwnUserServerConfinesAPeersRun` there in own-user mode.
- The operator's own user: own-user mode runs no peer's command as that user.
  Each peer's runs get a subordinate id of their own and an empty tmpfs over the operator's home.
  Of the server's environment they get its `PATH` alone.
  `TestOwnUserServerConfinesAPeersRun` in `lymnet/farmserve` holds that.
  A machine that cannot start a runner so serves no peer.
  `TestOwnUserModeRefusesAMachineThatLacksItsNeeds` in `lymnet/farmserve` holds that.
  A peer's caches are its runs' to write, so the server reads, fills and trims them through `runIdentity.act` alone.
  It acts there as the peer's own id with no capability, so a planted link leads it no further than the run could go;
  held by review alone.
  The caches lie on disk in this mode, under the install directory, while every run's own files stay in RAM.
- Never root: root in the farm's WSL distribution reaches the Windows host's files, so the farm's server runs as the farm user or the operator's own.
  A start probe in `lymnet/farmserve` refuses a server run as root, which that package's tests hold.
  Under a farm user a run's commands share the server's user, so every runner masks the server's install directory
  and starts the commands with no capability; `lymnet/farmserve`'s namespace tests hold both.
- Root steps lie in two scripts the farm machine's `lym` writes, the Windows script and the peer setup script:
  what needs root, such as installing OS packages, creating the farm user, mounting its RAM root and writing sshd's settings,
  is a step of one of them, which the operator runs on the farm machine; held by review alone.
- Carried by the two peer services: the listener and the server open no TCP port and dial no address.
  Each takes farm connections on a unix socket from its machine's peer service,
  and the server closes one of any other user than that service's.
  The services prove both machines' keys on every farm connection and encrypt what follows,
  since the token handshake inside it authenticates and does not encrypt.
  A farm connection runs over the tailnet between addresses the status admits, or over the operator's SSH login,
  or through a peer that relays, over two such connections, encrypted between its two ends.
  `TestARelayConnectsTwoPeersThatReachOnlyIt` in `lymnet/peerservice` holds the way through a relay.
  `TestFarmConnectionsCrossBothWaysOverOneLogin` in `cmd/lym` holds the way over SSH;
  the server's check of the connecting user is held by review alone.
- Each machine enforces its own role: the sender's peer service hands over only a hub whose farm is on, that names the peer,
  and only when its record says it sends; the server holds its policy at every lease.
  The server takes the peer's name from the key its peer service proved, never from what the sender says.
- Forced-command logins: `lym farm entry` and `lym peer link` serve the command words of their session alone,
  and `lym peer link` refuses a peer its machine's record holds no link with.
  `TestFarmEntryServesItsCommandWordsAlone` in `lymnet/farmserve` holds the entry's refusals.
  The farm user's forced command is its login, `/usr/local/lib/lymfarm/login`, which the peer setup script writes owned by root.
  Only the machine's own key opens it, from a loopback address, and no run is taken under that key.
  The key reaches sshd through its keys command, `lym farm keys`, which a root-owned wrapper runs as the farm user for the farm user alone;
  the farm user's `authorized_keys` stays empty and root-owned.
  The login serves `release-install` itself, installing only a release the trusted key signed and running no `lym`,
  and hands every other word to `lym farm entry`.
  `TestAProbedReleaseIsInstalled` in `internal/farmlive` holds its refusal of an unsigned release.
  `TestTheFarmUsersLoginTakesTheMachinesOwnKeyAlone` in `lymnet/farmserve` holds a real sshd to the forced command,
  to no port forward and to the refusal of an unnamed key.
  Keepalive and the service's own start rest on sshd(8), held by review alone.
- Which of the caller's files travel: held by review alone; no test enforces it.
- What travels back: the run's output, its result, its JUnit file and the files its commands wrote in the tree.
  The caller copies those files into its worktree through an `os.Root` of it, so no write leaves the worktree;
  held by review alone.

## Gate calls on the listener's socket

- The listener holds the connecting process by its SO_PEERPIDFD, where the kernel hands one out, and refuses one that has exited or that it cannot read.
  Held by review alone.
- A call's worktree goes unchecked, since a process of the user can already do whatever a lease does.
- The listener relays a run's commands as the call sent them, checking only their toolchain.
  Rendering them in the listener from the hub's config would bound nothing:
  the call's own tree's tests run any code on the farm, so the farm's sandbox above is the bound on a run.
  Held by review alone.
