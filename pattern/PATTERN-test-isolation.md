# PATTERN-test-isolation

A test package never reaches the operator's global gitconfig or default tmux socket directory.
The network module `lymnet` cannot import `internal/`, so it uses its own counterparts under `lymnet/testkit/`.

## Hermetic git

- `TestMain` calls `gitkit.HermeticGitEnv()` before `m.Run()`, or `allowedNonHermetic` allowlists the package.
  A `lymnet` test package runs through `testmain.Main` of `lymnet/testkit/testmain` instead.
- `cmd/lym/hermeticenv_test.go` enforces it on each package with a test file that holds one of its `gitSpawnTokens`
  or references a gitkit spawn, as `PATTERN-test-speed` defines one.
  It checks only that a test file of the package names the call; review checks that `TestMain` makes it in time.
- The call also allows only the file transport and refuses every credential prompt,
  so a real push to a network origin fails at once, and a test sets no variable for that itself.
- A test widens the transports for its own git alone, never process-wide,
  in that repository's config or on one command's `git -c`:
  `protocol.http.allow` for a refused loopback http port, which `gitkit.AllowHTTPTransport` sets,
  and `protocol.ext.allow` for an `ext::` origin.

## The test main

- Every test package runs its tests through `testmain.Main` of `internal/testkit/testmain`, or `lymnet`'s own,
  whether or not it starts tmux, since starting tmux has no static shape.
- On every platform that compiles any of the package's test files, a file declaring `TestMain` compiles,
  and every `TestMain` in the package calls that `Main`.
- It exits 2, running no test, when the binary's first argument is not a flag.
  A `TestMain` that serves helper roles dispatches them before it calls `Main`.
- Every test binary links it, so it imports few `lym` packages, and none of `lymdirs`, `logger` or `lymcwd`.
- In a `tier0` run `Main` spawns nothing.
- A package whose tests start no tmux server imports no tmux kit.
- `allowedNoTmuxMain` admits a package whose `TestMain` cannot call `Main`.
  The reason names that obstacle; "does not start tmux" is not one.
  That `TestMain` removes the process run directory after `m.Run` through `lymtemp.Remove`.
  The entry gives up tmux isolation, and leaves `t.TempDir` trees in the system temp directory after a kill.
- `cmd/lym/tmuxisolation_test.go` enforces the calls, `internal/testkit/enforcement_test.go` the closed import set.

## tmux servers

- A test that starts a tmux server takes its `-L` key from `tmuxkit.Socket`,
  or registers a key it did not mint, such as a fixture hub's `reedengine.ServerName`, with `KillOnCleanup`.
- `PackageServer` is only for a test that names its own sessions, kills no server
  and asserts nothing about the server's whole session set.
  A test that drives reed through a hub keeps the hub's `reedengine.ServerName` key;
  one that runs `Down` or `kill-server`, or compares `list-sessions` to an exact set, keeps `Socket`.
- A `tier2` or `tier3` test that boots reed registers its key through `KillOnCleanup` as soon as the key is known,
  before the first `Up`, `EnsureSession`, `Resume` or `lym` run that arms reed.
  The registration sits in that test or a helper only such tests call,
  never in one a `tier1` test calls, since that would start a server in `tier1`.
- A test registers after reed's first boot instead, so that reed starts its own server,
  when it pins reed's own server start, teardown or recovery, asserts on that server's log files
  or exercises `reed.tmux_conf`.
  For the latter it sets `LYM_REED_TMUX_CONF`, which `Main` unsets, to a file it wrote.
- A test that builds a subprocess environment from scratch passes `TMUX_TMPDIR` through.
- `TestServerEnviron_MatchesEveryEnginesScrub` pins `tmuxkit.ServerEnviron` to the engines' environment scrub.
- Reed's one production accommodation is that a session-less server answering `@lym_test_server on` is never stale.
  Reed's own boots never set the option;
  an operator config that sets it disables the reap for its own servers,
  and a server with `exit-empty off` but no option is still reaped.
- Bound: socket files that earlier runs left in `/tmp/tmux-$UID/` are not cleaned.

## What a run fails on

`testmain.Main` points the temp, per-user state and desktop directories into the process run directory;
a test that sets `XDG_STATE_HOME` itself wins.
A test that sets `GIT_TRACE2_EVENT` takes its own git calls out of the run's cost count.
A test that makes a directory read-only or unreadable uses `permkit.Chmod`.

- A process still referencing the run directory after the run is killed and fails the package.
  A `lym reed watchdog` daemon fails nothing, and neither does a process older than the test binary
  or a descendant of such a process.
  Off Linux there is no such scan.
- A tmux socket fails the package: any socket in a run that selects neither `tier2` nor `tier3`,
  otherwise one whose key no test registered through `tmuxkit`, a reed capability-probe key excepted.
  A `tmux-<uid>` directory alone is no finding.
- A test writes only under its own `t.TempDir`:
  a `.git` appearing directly in the lym temp root or the system temp directory fails the package
  whose binary or descendant was working there.
- Bounds: the socket check misses a test that points `TMUX_TMPDIR` elsewhere, a server from a binary other than tmux,
  and a server reed tore down itself.
  A binary killed by a panic or timeout skips the post-run checks.
  `testmain`'s package doc gives the bounds of the `.git` check.

## Testkit

Test support used by two or more packages (builders, fixtures, the scan harness, stand-ins for outside things)
lives in one kit package under `internal/testkit/<kit>/`.
It is never duplicated per package, and a stand-in never sits under the package whose seam it fills.
[PATTERN-test-stand-ins](PATTERN-test-stand-ins.md) bars a stand-in for a repository module;
the kits that hold one, such as `shedfake`, predate it and last until a sweep removes them.

A kit imports only the lowest packages defining the types it fakes.
A package an import cycle bars from a kit keeps exactly one local copy,
and a fixture used by one package stays in its `_test.go` files.
`scankit`, `permkit` and `filekit` import the standard library only.

`internal/testkit/enforcement_test.go` holds these import rules:

- No non-test file outside `internal/testkit/` imports a path under it; a kit may build on another kit.
- No non-test file under `internal/testkit/` imports an `internal/*cli` package or a package in `kitDeniedImports`,
  which start processes or build on one that does.
  `kitMayImport` holds the exemptions, and each exempt kit's package doc states its bound.
  The ban on `lymbin`, `testmain`, `tmuxkit` and `llmkit` keeps one kit from handing another a process start;
  `tmuxkit` alone imports `testmain`.

Only test files of `tier3` tests and support files import `llmkit`.
A test of the root module starts a farm server or its start script only through
`lymbin.StartFarm` or `lymbin.StartUnprivilegedFarm`; a `lymnet` test only through `lymnet/testkit/farmstart`.
An `internal/farmlive` test may also start `lym farm commands` from `lymbin.Build`.

For `lymnet`, the same test holds that no non-test file outside `lymnet/testkit/`, in either module, imports a path under it,
and that none under it imports a package in `moduleKitDeniedImports`.
`farmstart`, the starter, alone is exempt from the `os/exec` and `spawn` bans,
and no non-test file of either module's test support imports it.

Review discipline covers the rest: a kit starts no process, tmux server or agent beyond what its imports allow.
A kit asserts nothing beyond `t.Fatalf` on its own setup, with these exceptions:

- `scankit`'s scan results;
- `pollkit`'s `WaitFor` failure when the awaited condition does not come in time;
- `fsizekit`'s `RunUnderLimit` failure when the child does not run its operation to the end;
- `shedfake`'s `CallOK` and `RequireOutcome` outcome check;
- `envelope`'s `RequireOK` and `RequireErr` shape check;
- `fabrickit`'s `RequireOneWorktreeEvent`, `RequireCloneMadeWorktreeEvent` and `RequireWorktreeSeamWarning` checks
  of what the worktree seam reported;
- `stencilkit`'s `RequireEditDirectiveOf` check of the edit directive a rendered prompt carries;
- `formkit`'s `Find` failure when the page under test holds no matching form;
- `testmain`'s `KillPushersOnCleanup` failure when a pusher outlives its kill;
- `testmain`'s `Main` failure when the package's run leaves a tmux socket or a process behind;
- `tmuxkit`'s `ReleaseOnCleanup` failure when a process other than a leftover conhost still holds the hub;
- the `lymbin` and `farmstart` failure when a farm process they started does not exit at cleanup;
- `farmkit`'s failures when the listener's `Run` ends with an error,
  and when a wait passes its bound, such as `Receive`, `OutcomeOf` or `WaitState`;
- a stand-in's failure on a call it holds no answer for, as `tmuxrec` and `farmkit` report,
  and `tmuxrec`'s failure when no call reached the replay.

`shedcheckkit` asserts nothing.

## Hub fixtures

Every hub fixture is built by `internal/hubforge` through `fabriccli.CloneAndWire`; no hub is hand-assembled.

- No package in `fabriccli`'s dependency set may import `hubforge`.
- A start state no shape of `Shapes()` holds is a package-level `hubforge.Registration`, copied by `CopyRegistered`.
  Its template is built from the base shape, never from a copy.
- `CopyHub` and `SharedHub` refuse a `OneRepository` shape, which takes a registration of its own.
- A build function makes no process-wide change its TB cannot see,
  and pushes its board commits to the board's upstream and nothing else there;
  `Registration.Build` lists what is refused.
  A test that installs a process-global seam takes its copies before installing it.
- No test package wraps `hubforge` in its own fixture type;
  a test takes a `*hubforge.Hub` and reads `h.Topology`, `AddPairWith` and `OpenFabric` directly.

Review discipline holds the process-wide clause and the wrapping ban.
