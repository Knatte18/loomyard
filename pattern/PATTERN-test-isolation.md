# PATTERN-test-isolation

A test package never reaches the operator's global gitconfig or default tmux socket directory.

## Hermetic git

- `TestMain` calls `gitkit.HermeticGitEnv()` before `m.Run()`,
  or `cmd/lym/hermeticenv_test.go` allowlists the package.
- A test package of the network module `lymnet`, which cannot import `internal/`,
  runs through `testmain.Main` of `lymnet/testkit/testmain` instead.
- The guard takes a package as git-spawning when a test file holds one of its `gitSpawnTokens`
  or references a gitkit spawn, by the same definition `PATTERN-test-speed` uses.
- Enforced by `cmd/lym/hermeticenv_test.go`.
- `HermeticGitEnv` also lets git use only the file transport,
  and it refuses every credential prompt git or an askpass helper makes.
  It does so in every test binary whose `TestMain` calls it:
  a test that wires a real push to a network origin fails at once and sets none of those variables itself.
- A test widens the transports for its own git alone, never process-wide.
  A repository whose origin is a refused loopback http port takes `protocol.http.allow`,
  which `gitkit.AllowHTTPTransport` sets;
  an `ext::` origin takes `protocol.ext.allow`.
  Either key goes in that repository's config or on one command's `git -c`.

## tmux isolation

- Every test package runs its tests through `testmain.Main` of `internal/testkit/testmain`,
  so no test touches the operator's default tmux socket directory;
  its `t.TempDir` trees live in the process run directory.
  In `lymnet` the entry point is the module's own `testmain.Main`.
- On every platform that compiles any of the package's test files, a file declaring `TestMain` compiles,
  and every `TestMain` in the package calls its entry point.
- Every test binary links the entry point, so a change to any package its imports reach reaches every test package.
  Its imports therefore reach few lym packages and none of `lymdirs`, `logger` or `lymcwd`:
  a change to any other package reaches only the test packages whose code imports it.
  A package whose tests start no tmux server imports no tmux kit;
  `tmuxkit` starts the servers and builds on `testmain`.
  Enforced by `internal/testkit/enforcement_test.go`, which holds every package of that closure to a closed import set.
- The rule covers every test package, not only those that start tmux:
  starting tmux has no static shape, so every package carries the one call;
  it costs one run directory per test binary.
- In a `tier0` run the entry point spawns nothing.
- The entry point exits 2 without running a test when the binary's first argument is not a flag,
  so a command that names a test binary in place of `lym` never runs its suite.
  A `TestMain` that serves helper roles of its own dispatches them before it calls the entry point.
- A package whose `TestMain` cannot call the entry point is admitted by an allowlist entry.
  The entry's reason names that obstacle;
  "does not start tmux" is not a reason.
  That `TestMain` removes the process run directory after `m.Run` through `lymtemp.Remove`.
  The entry lets through two lapses:
  the package's tmux isolation, and its `t.TempDir` trees left in the bare system temp directory after a kill.
- Enforced by `cmd/lym/tmuxisolation_test.go`.

## tmux socket files

- A test that starts a tmux server takes its `-L` key from `tmuxkit`:
  `Socket` mints one,
  and `KillOnCleanup` covers a key the test did not mint, such as a `reedengine.ServerName` key of a fixture hub.
- `PackageServer` returns one key per test binary, with a hermetic server started on first use.
  It has no cleanup of its own, because `testmain.Main`'s sweep kills every server under the run's socket directory.
  A test takes it only when it names its own sessions and kills no server.
  The test must also assert nothing about the server's whole session set.
  A test that drives reed through a hub keeps the hub's `reedengine.ServerName` key;
  a test that runs `Down` or `kill-server`, or compares `list-sessions` to an exact set, keeps `Socket`.
- A `tier2` or `tier3` test that boots reed registers its key through `KillOnCleanup`.
  It registers as soon as the key is known,
  before the first `Up`, `EnsureSession`, `Resume` or `lym` run that arms reed,
  so reed's boot finds the hermetic server.
  The registration sits in the `tier2` or `tier3` test or a helper only such tests call.
  It never sits in a helper a `tier1` test calls, since that would start a server in tier 1.
  A test that asserts on the log files of a server reed starts itself registers its key after its first boot instead.
- Both `Socket` and `KillOnCleanup` run `kill-server` at cleanup and then remove that key's socket file,
  so a run leaves none behind.
  Every kit kill of a server, at cleanup or in `testmain.Main`'s sweep,
  then kills each process still in a session one of its panes led.
  The hangup `kill-server` sends misses a pane child that ignores SIGHUP or sits outside the terminal's foreground.
  The removal touches one path only: the key's socket under the current `TMUX_TMPDIR`'s per-user directory.
  It removes the socket only when it refuses connections.
- A test that builds a subprocess environment from scratch passes `TMUX_TMPDIR` through,
  so the subprocess's tmux lands in the isolated directory.
- Bound: socket files already in `/tmp/tmux-$UID/` from earlier runs are not cleaned.

## Private temp directory and leftovers

- `testmain.Main` runs in the process run directory of `internal/lymtemp`.
  It points `TMPDIR` (and `TMP` and `TEMP` on Windows) at that directory, as it does `TMUX_TMPDIR`,
  so every `t.TempDir`, `os.MkdirTemp("")`, `lymbin` build and child temp file of a test package lands there.
  `Main` also sets `GIT_CEILING_DIRECTORIES` to that directory on every platform,
  so neither a repository-root walk nor a spawned git from a temp fixture climbs above it.
  `Main` also points `XDG_STATE_HOME`, and on Windows `LOCALAPPDATA`, at that directory,
  so a test, or a `lym creel daemon` it spawns, never writes the operator's per-user state directory;
  a test that sets the variable itself wins.
  `Main` also clears `LYM_STATE_HOME`, which lym reads ahead of `XDG_STATE_HOME`.
  `Main` also points `XDG_DESKTOP_DIR` at that directory on every platform,
  so no dobby a test starts writes a launcher on the operator's desktop.
  A test binary re-executed as a helper inherits that directory,
  and its own run directory is made beside it by the temp package's beside-the-parent rule rather than inside it,
  so nesting never pushes a socket path past the `sun_path` limit.
- After the run `Main` removes the run directory on every platform, Windows included.
  A failed removal is reported on stderr and leaves the exit code unchanged;
  a lingering child's cwd blocking it on Windows is one such failure.
  A binary killed by a panic or timeout skips the removal,
  and the next start's sweep of `internal/lymtemp` removes its directory once the OS has released its lock.
  The sweep first gives every directory in that tree owner read, write and search permission,
  so a directory the killed test left read-only or unreadable is removed with the rest.
- `Main` measures the run's cost.
  It points `GIT_TRACE2_EVENT` at a datagram socket in the run directory for the length of the run,
  and prints the package's cost line on stdout before its sweep.
  A test that sets the variable itself takes its own git calls out of the count.
  A binary that inherits a value keeps it, opens no socket and prints no cost line.
  On Linux a binary that counts its git calls is also a child subreaper,
  so a daemon a test starts that exits before the cost line is printed is reaped by the binary rather than by init.
- A test that makes a directory read-only or unreadable takes the change from `permkit.Chmod`,
  which registers the restore that lets the test's temp tree be removed.
- After the run `Main` sweeps the servers.
  On Linux it then scans `/proc` for any process whose cwd, executable or an argv element references that directory.
  It waits up to two seconds for such a process of this run to exit on its own.
  A leftover is killed and fails the package with exit 1, naming its pid, cwd and argv on stderr;
  a `lym reed watchdog` daemon is killed without failing the package, because it idles out on its own schedule.
  A process that started before the test binary is killed and reported as a machine finding without failing the package,
  and so is a descendant of it that the scan finds through an unbroken chain of found parents:
  an earlier binary whose run directory had the same name left it, killed before its own sweep,
  and a later start's sweep of `internal/lymtemp` removed that directory.
  Off Linux the scan is skipped.
- The probes behind the scan are `testmain` exports, in its `proc.go`.
  They read files only and start nothing.
- Before the sweep, `Main` checks the sockets under its directory's per-user directory:
  in a run whose `LYM_TEST_TIER` selection holds neither `tier2` nor `tier3`, every socket is a finding;
  in a run holding either, only a socket with an unregistered key is a finding,
  and a reed capability-probe key is none.
  A test registers a key through `tmuxkit`'s `Socket`, `KillOnCleanup` or `PackageServer`.
  A finding fails the package with exit 1, naming the key and the way forward:
  make the test a `tier2` test, or register the key.
  The check runs before the sweep because the sweep removes the socket files it reads.
- The per-user directory `tmux-<uid>` is no finding by itself:
  tmux creates it on any invocation that names a `-L` key,
  including a client probe of a server that never started, and such a probe starts no server.
- Bound: the check misses a test that points `TMUX_TMPDIR` elsewhere and a server started by a binary other than tmux.
  It also misses a server that reed tore down itself within the run, since reed removes its server's socket file.
  That holds in every tier.
- `Main` checks for a `.git` that appears during its run in one of two places:
  directly in the lym temp root, or directly in the system temp directory above it.
  Both are shared by every test binary on the machine,
  so such an entry makes go's VCS stamping and git's discovery read everything below it as one repository.
  A test writes only under its own `t.TempDir`;
  the finding names the path.
  `Main` watches both directories through `internal/fswatch` during the run.
  On Linux, the moment such an entry appears, it reads `/proc` for the other test binaries running,
  leaving out its own descendants, and for every process working in that directory.
  It fails the package with exit 1 only when its own binary or a descendant of it was working in that directory then.
  Otherwise it reports a machine finding that names the other test binaries and keeps the exit code:
  the binaries named are candidates running at that moment, not the writer.
  `Main` removes the entry when it is an empty directory and asks for its removal by hand otherwise.
  Bound: the finding never fails the package off Linux, when the process table does not hold the binary itself,
  or when no watch saw the entry appear.
  A writer that exits before the snapshot, or is no test binary, such as a daemon a finished test left, fails no package.
  An entry present before the run is no finding.
- Bound: a test binary killed by a panic or timeout skips the post-run check.

## Hermetic servers

- `Socket` and `KillOnCleanup` pre-start a server on the key before returning, except on Windows.
  The server starts from `tmux -f <config> -L <key> start-server`, so no pre-started server reads `~/.tmux.conf`.
  The kit writes the config once per test binary, with these options:
  - `default-shell` and an equal `default-command`:
    a non-empty `default-command` makes tmux start a pane's shell without the login flag,
    so the operator's rc files still run and the login profile does not.
  - `exit-empty off`, so the server outlives having no session.
  - `@lym_test_server on`.
- A server reed starts sources the file `reed.tmux_conf` names.
  `testmain.Main` empties that setting by unsetting `LYM_REED_TMUX_CONF`,
  so a test that exercises it sets `LYM_REED_TMUX_CONF` to a file it wrote
  and registers its key after reed's first boot.
- The pre-start applies the environment hygiene reed's own server spawn applies:
  the server's environment is the test process's, less the variables `tmuxkit.ServerEnviron` removes.
  Every session and pane on the key inherits from that server.
  `ServerEnviron` copies the scrub the engines declare.
  The kit cannot import that scrub, because reed's own tests import the kit.
  `tmuxkit`'s `TestServerEnviron_MatchesEveryEnginesScrub` pins `tmuxkit.ServerEnviron` to that scrub.
- Reed's `sessionlessSocketHolderPersists` is the one production accommodation:
  before its grace loop it asks the holder `show-options -gqv @lym_test_server`,
  and a holder answering `on` is never stale.
  Without it, reed would reap the session-less pre-started server after `staleSocketGrace`
  and replace it with a config-less one.
  Bound: only the kit's config sets the option, and reed's own boots never do;
  an operator config that sets it disables the reap for its own servers,
  and a server that sets `exit-empty off` without it is still reaped.
- A server reed starts itself reads no `~/.tmux.conf` either:
  its spawn and its capability probe carry `-f /dev/null` on every platform but Windows,
  and reed pins `default-shell` and an equal `default-command` on each session,
  so strand panes start non-login shells.
  The kit's server differs from reed's own only by `exit-empty off` and the `@lym_test_server` marker.
  Reed's boots never set either.
  Reed starts its own server for a test that registers its key after reed's boot,
  and on every boot after a test's own `down` or `kill-server` on its key.
  Those tests pin reed's own server start, teardown or recovery, which a pre-started server would bypass.
  The pre-started server runs without reed's `-v` debug flags and with the kit's directory as its cwd,
  so it writes no `tmux-server-<pid>.log` into the hub logs dir;
  a test that asserts on those artefacts registers its key after reed's boot.

## Testkit

Test support used by two or more packages lives in one kit package under `internal/testkit/<kit>/`.
Such support covers builders, fixtures, the scan harness and stand-ins for things outside the repository.
It is never duplicated per package, and a stand-in is never placed under the package whose seam it fills.
[PATTERN-test-stand-ins](PATTERN-test-stand-ins.md) bars a stand-in for a repository module.
The kits that hold one, such as `shedfake`, predate it and last until a sweep removes them.

- No non-test file outside `internal/testkit/` imports a path under it, so every kit is reachable only from tests.
  Files under `internal/testkit/` are exempt, so a kit may build on another kit.
- No non-test file under `internal/testkit/` imports an `internal/*cli` package.
- No non-test file under `internal/testkit/` imports `os/exec`, `internal/gitexec` or `internal/gitkit`.
  None imports `internal/hubforge`, `internal/testkit/lymbin`, `internal/testkit/tmuxkit` or `internal/testkit/llmkit`.
  None but `tmuxkit` imports `internal/testkit/testmain`.
  - `internal/testkit/lymbin` is exempt from the `os/exec` ban alone.
    The exemption covers `go build` of `./cmd/lym`, running the built `lym` under group kill,
    and starting an installed `lym` as the farm server, or its start script, ended at cleanup:
    in an unprivileged user and mount namespace, or as the test's own user with no capability.
    It builds `lym` at most once per test binary and per ldflags, or returns the binary `gateslot.PrebuiltLymEnv` names.
    A gate run of a tier with `prebuilt_lym` set builds the `lym` binary once for all its packages.
    A test of the root module starts a farm server or its start script only through `lymbin.StartFarm`
    or `lymbin.StartUnprivilegedFarm`.
    In `lymnet` a farm server starts only through `lymnet/testkit/farmstart`.
    An `internal/farmlive` test may start the commands mode `lym farm commands` from `lymbin.Build` the same way.
    Banning its import keeps the kit-on-kit exemption from handing another kit a transitive `go build`.
  - `internal/testkit/testmain` is also exempt from the `os/exec` ban alone, bounded to these uses:
    running the `tmux` binary against sockets under the run's own directory or registered keys,
    and the post-run `/proc` scan that kills a leftover process.
    Only `tmuxkit` imports it, for the same reason.
  - `internal/testkit/tmuxkit` is also exempt from the `os/exec` ban alone,
    bounded to starting servers under the kit's own config on its own fixture keys.
    No other kit imports it, for the same reason.
  - `internal/testkit/llmkit` is also exempt from the `os/exec` ban alone.
    The exemption covers `exec.LookPath` for the `claude` binary;
    it starts nothing.
    Only test files of `tier3` tests and support files import it, and no other kit does, for the same reason.
  - `internal/testkit/execkit` is also exempt from the `os/exec` ban alone,
    bounded to building the command a test starts itself and counting it as one process of the run.
    It starts nothing, and it refuses git, whose processes the cost measurement counts from git's own trace events.
- A kit imports only the lowest packages defining the types it fakes.
  A package an import cycle bars from a kit keeps exactly one local copy,
  and a fixture used by one package stays in that package's `_test.go` files.
- `internal/testkit/scankit` imports the standard library only, so every package's tests can import it.
- `internal/testkit/permkit` imports the standard library only.
- The network module `lymnet` has its own test support under `lymnet/testkit/`:
  `testmain` is its test main, `tiercheck` its tier check and `netkit` its plain test-support package.
  `farmstart` is its starter, the counterpart of `internal/testkit/lymbin` for a module that builds no `lym`:
  it installs the test binary as the farm server, starts it, and stands in for the job interface.
  `farmkit` is its farm kit, which runs the real listener in the test's process and connects a built server to it.
- No non-test file outside `lymnet/testkit/` imports a path under it, in either module.
- No non-test file under `lymnet/testkit/` imports `os/exec`, `lymnet/spawn` or `lymnet/internal/gitstore`.
  - `lymnet/testkit/farmstart` alone is exempt from the `os/exec` and `lymnet/spawn` bans.
    The exemption covers running an installed copy of the test binary, or a program that starts one,
    ended at cleanup or at a timeout, and running a job's shell commands.
    It also covers the container of a real sshd, ended at cleanup:
    `newuidmap` and `newgidmap`, which map its ids, and the `sshd` its init starts.
- No non-test file of either module's test support imports `lymnet/testkit/farmstart`,
  so no kit hands another a process start.

### Enforcement

`internal/testkit/enforcement_test.go` enforces the import rules.
Review discipline covers the rest: a kit starts no process, tmux server or agent beyond what its imports allow.
A kit asserts nothing beyond `t.Fatalf` on its own setup, with these exceptions:

- the `shedfake` `CallOK` and `RequireOutcome` outcome check;
- the `envelope` `RequireOK` and `RequireErr` shape check;
- the `fabrickit` `RequireOneWorktreeEvent`, `RequireCloneMadeWorktreeEvent` and `RequireWorktreeSeamWarning` checks
  of what the worktree seam reported;
- the `stencilkit` `RequireEditDirectiveOf` check of the edit directive a rendered prompt carries;
- the `formkit` `Find` failure when the page under test holds no matching form;
- the `testmain` `KillPushersOnCleanup` failure when a pusher outlives its kill;
- the `testmain` `Main` failure when the package's run leaves a tmux socket or a process behind;
- the `lymbin` and `farmstart` failure when a farm process they started does not exit at cleanup;
- the `farmkit` failures when the listener's `Run` ends with an error,
  and when a wait passes its bound, such as `Receive`, `OutcomeOf` or `WaitState`;
- a stand-in's failure on a call it holds no answer for, as `tmuxrec` and `farmkit` report,
  and `tmuxrec`'s failure when no call reached the replay.

`scankit` additionally asserts scan results.
`plankit` asserts nothing beyond `t.Fatalf` on its own setup.
`shedcheckkit` asserts nothing: it returns its findings to the test.

## Hub fixtures

Every hub fixture is built by `internal/hubforge` through `fabriccli.CloneAndWire`.
No hub is hand-assembled.

- No package in `fabriccli`'s dependency set may import `hubforge`.
- A copy from `hubforge.CopyHub` relocates a hub that `fabriccli.CloneAndWire` built into a per-binary template.
  It is never a hub assembled another way.
  `SharedHub` hands out that template itself to a test that only reads.
- A start state the closed shape set cannot hold, such as commits, pushes and pairs under fixed slugs,
  is a registered template: a package-level `hubforge.Registration` of a key, a base shape and a build function.
  `hubforge.CopyRegistered` copies it the way `CopyHub` copies a shape's.
  Its template is the base shape's `fabriccli.CloneAndWire` hub plus the build function's steps, never a copy.
  The build's TB fails it on `Cleanup`, `Setenv`, `TempDir`, `Chdir`, `ArtifactDir` or a skip,
  and the build fails unless the board's HEAD is the tip of the board's upstream in the records bare.
- A base shape with `OneRepository` set builds a one-repository hub: one origin, copied from the code bare,
  that the clone seeds with the records and the board under the namespace `PATTERN-single-repo-hub` sets.
  Its board's upstream is the ref its branch merges from there,
  and a copy writes its folded board commit to that ref in origin, so origin's code branch keeps the code commit.
  The mark is part of the shape's name:
  `CopyHub` and `SharedHub` refuse such a shape, and it takes a registration of its own.
- A build function makes no process-wide change its TB cannot see:
  no `os.Setenv`, `os.MkdirTemp`, global git config, package-global seam setter or once-only registration,
  and no code whose result such a registration changes, such as a Bolt replay.
  A test that installs a process-global seam takes its copies before installing it.
  Enforcement of this clause is review discipline, not a scan.
- No test package wraps `hubforge` in its own fixture type;
  a test takes a `*hubforge.Hub` and reads `h.Topology`, `AddPairWith` and `OpenFabric` directly.
  Enforcement of this clause is review discipline, not a scan.
