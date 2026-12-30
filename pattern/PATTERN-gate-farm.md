# PATTERN-gate-farm

## Farm run

Rule: Peer tier runs: only `farmlisten` to `farmserve` over `farmwire`,
carried by the two peer services inside Tailscale or SSH;
each machine enforces its own role;
only the caller's tree, excludes, builds, toolchain, deps, settings, listed `farm_data` travel;
files on disk or in RAM as the hub sets, a `disk` hub's temporary files in either, a `ram` hub's never on disk;
loopback only, no `/run`, no vsock, no root;
forced-command logins; home masked; own-user: subuids. (test)

How the farm does each is in the docs of `lymnet/farmserve`, `farmlisten`, `peerservice` and `peerengine`.
The tests named below are in `lymnet/farmserve` unless a package is given.

- Only via `farmlisten` and `farmserve` over `farmwire`: `TestFarmRunRoute` in `cmd/lym`,
  whose allowed list names each package that may import `farmwire`, with the reason.
- `/run` masked: `TestFarmRunRoute` also holds the runner's default mount steps to it.
- Vsock refused, and a run's caches and environment kept in the run: `TestRunnerMode`, in `tier1`.
- Loopback only: `TestRunnerNamespacesAndMounts`.
- No other run or peer: a runner sees of the farm's roots its own run's files and its peer's caches alone
  (`TestRunnerNamespacesAndMounts`).
- Nothing of a `ram` hub, compiled code included, reaches the disk root,
  and of a `disk` hub the RAM root holds the temporary files of its runs alone, each gone once its run ends:
  `TestOnlyTheTemporaryFilesOfARunOnDiskLieInRAMAndNoneOfARAMHubsOnDisk`.
- The status record names every peer's runs, so every runner masks its directory:
  `TestServerLogsToItsRAMRoot` under a farm user, `TestOwnUserServerConfinesAPeersRun` in own-user mode.
- Own-user mode runs no peer's command as the operator's user:
  each peer gets a subordinate id of its own and an empty tmpfs over the operator's home,
  and of the server's environment the `PATH` alone (`TestOwnUserServerConfinesAPeersRun`).
  A machine that cannot start a runner so serves no peer (`TestOwnUserModeRefusesAMachineThatLacksItsNeeds`).
- In own-user mode the server reads, fills and trims a peer's caches through `runIdentity.act` alone,
  since the peer's runs write them and could plant a link; held by review alone.
  The temporary files of a run on disk, which may lie in the RAM root, are measured so too.
  The caches lie in the same root as the runs that use them.
- Never root: root in the farm's WSL distribution reaches the Windows host's files,
  so the server runs as the farm user or the operator's own,
  and a start probe in `lymnet/farmserve` refuses root, which that package's tests hold.
  Under a farm user a run's commands share the server's user,
  so every runner masks the server's install directory and starts the commands with no capability;
  the namespace tests hold both.
- Root steps lie only in the Windows script and the peer setup script that the farm machine's `lym` writes:
  whatever needs root is a step of one of them, and the operator runs it; held by review alone.
  The one exception is a root command of the host script the Windows script leaves,
  which sets the CPUs of the farm user's slice.
  `TestRootStepScriptsCarryNoPeerDataAndRunNoFarmUserFileAsRoot` in `lymnet/peerengine` refuses any other there.
- On a Windows host the operator alone starts the farm:
  nothing the Windows script leaves there starts WSL or the farm at a logon, a start of Windows or on a timer.
  A farm gets no scheduled task, and another machine's feed task acts only on a running distribution.
  `TestRootStepScriptsCarryNoPeerDataAndRunNoFarmUserFileAsRoot` in `lymnet/peerengine` holds it.
- Carried by the two peer services: the listener and the server serve no TCP port and dial no other machine;
  the server's start probe alone touches TCP, on loopback.
  Each takes farm connections on a unix socket from its machine's peer service,
  and the server closes one of any other user (review alone).
  The services prove both machines' keys on every farm connection and encrypt it,
  since the token handshake inside authenticates and does not encrypt.
  A connection runs over the tailnet, the operator's SSH login or a relaying peer, encrypted end to end:
  `TestARelayConnectsTwoPeersThatReachOnlyIt` in `lymnet/peerservice` holds the relay,
  and `TestFarmConnectionsCrossBothWaysOverOneLogin` in `cmd/lym` holds SSH.
- Each machine enforces its own role: the sender's peer service hands over only a hub whose farm is on,
  and only when its record says it sends; the server holds its policy at every lease.
  The server takes the peer's name from the key its peer service proved, never from what the sender says.
- Forced-command logins: `lym farm entry` and `lym peer link` serve the command words of their session alone,
  and `lym peer link` refuses a peer its machine's record holds no link with.
  `TestFarmEntryServesItsCommandWordsAlone` holds the entry's refusals.
  The farm user's forced command is a root-owned login that only the machine's own key opens, from loopback,
  and no run is taken under that key.
  The key reaches sshd through `lym farm keys`, which a root-owned wrapper runs as the farm user for the farm user alone;
  its `authorized_keys` stays empty and root-owned.
  `TestTheFarmUsersLoginTakesTheMachinesOwnKeyAlone` holds a real sshd to the forced command,
  to no port forward and to the refusal of an unnamed key.
  The login installs only a release the trusted key signed, running no `lym`
  (`TestAProbedReleaseIsInstalled` in `internal/farmlive`).
  Keepalive and the service's own start rest on sshd(8), held by review alone.
- Of the caller's worktree, no ignored file travels,
  and no uncommitted file whose name `internal/secretpath` matches, `fabric.secret_paths` included:
  `TestFarmWorktreeFlowsOnOneLiveFarm` in `internal/gatecli` holds the second, for the shipped names.
  A tier with such a file among its own language's source files runs on the caller's machine:
  `TestFallbacksOverAScriptedFarm` there.
  Which other files of the caller travel is held by review alone.
- Of the caller's home, only the directories that `gate.tiers.<tier>.farm_data` lists in the hub's last config commit,
  without the files whose name `internal/secretpath` matches, and nothing a link in them leads to outside.
  `TestReadFarmDataTakesTheListOfTheCommittedConfigAlone` in `internal/gatecli` holds the commit,
  `TestFarmWorktreeFlowsOnOneLiveFarm` there the names,
  and `TestDataDirsSendTheListedFilesAloneAndRefuseWhatLeadsOut` in `lymnet/farmcaller` the links.
  The farm keeps those files where no run sees them, and each run gets copies.
- What travels back is the run's output, result, JUnit file and the files its commands wrote in the tree.
  The caller copies those files into its worktree through an `os.Root` of it, so no write leaves the worktree.
  It refuses a name that could run code there: a hidden path, a name that is no clean local path,
  and a source, runner, build, project or test configuration file of a language lym knows, fixtures apart.
  It never writes an uncommitted secret file that was kept home, since the caller's has no other copy.
  `TestFarmWrittenFilesCopyBack` in `internal/gatecli` holds all three.
  Bound: any other file a tool runs, such as a shell script or a makefile, is still copied.

## Gate calls on the listener's socket

Held by review alone.

- The listener holds the connecting process by its `SO_PEERPIDFD`, where the kernel hands one out,
  and refuses one that has exited or that it cannot read.
- A call's worktree goes unchecked, since a process of the user can already do whatever a lease does.
- The listener relays a run's commands as the call sent them, checking only their toolchain:
  rendering them from the hub's config would bound nothing,
  since the call's own tree's tests run any code on the farm.
  The farm's sandbox above is the bound on a run.
