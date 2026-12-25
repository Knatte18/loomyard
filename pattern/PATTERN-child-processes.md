# PATTERN-child-processes

A started process is logged at its spawn,
waited on by its starter, bar a double fork's intermediate, which exits at once,
and, when it belongs to a run, registered in `internal/runproc` and ended only through it.

## Spawn observability

Rule: Starting OS process from `lym`: log the spawn via `internal/logger`;
logging in a loop or poll follows its Level policy.

Every code path reachable from a `lym` command that starts a real OS process
logs its spawn via `internal/logger`, and logs its teardown wherever it waits for one.
The level is `Info` for a lifecycle spawn and `Debug` for a spawn inside a polling probe.

- A detached spawn, reaped in the background by `proc.Reap`, logs the spawn alone;
  there is no teardown to observe.
- A site structurally barred from importing `internal/logger` is exempt,
  and carries a written reason wherever the exemption is recorded.
- Test-fixture machinery, standalone harnesses and dev tooling under `tools/` are outside this rule,
  not exemptions to it.
- Never re-exec `os.Executable()` under `go test`.
  A command that names this lym binary for a pane, a tmux job or binding, a hook or a lym child or detached process
  resolves it through `selfexec.LymBinary`, or `selfexec.ResolveLymBinary` over an injectable lookup,
  which refuses the running test binary.
  Only a read of the binary itself, such as a build identity or a commit label, calls `os.Executable` directly.
  Two kinds of site also call it directly.
  The drive wiring in `internal/loomcli` and the wire in `internal/battencli` each resolve the path once at wiring.
  The geometry builders in `internal/hubgeom` hand the path to a spawner that refuses to start under `go test`.
  `testmain.Main` exits 2 on a positional first argument, so a pin that slips past still never runs a suite.
- A retry loop around a real spawn caps attempt COUNT, not only elapsed time.

### Log levels

Logging inside a loop or a poll follows `internal/logger`'s Level policy, stated in its package doc:
no `Warn` in a loop that iterates without a state change;
a failure that repeats each tick logs `Warn` once per episode.

## Run process owner

Rule: A run's processes: registered in `internal/runproc`, ended or signalled only via `runproc`'s `End`,
`EndSparing`, `EndRole`, `SuspendRole`, `EndRecord`, `EndSubject` or `QuitRecord`.

Every detached or long-lived process lym starts for a run joins one owner record,
and a run's processes are ended or signalled only through `runproc`'s `End`, `EndSparing`, `EndRole`,
`SuspendRole`, `EndRecord`, `EndSubject` or `QuitRecord`.

- The record lives in `internal/runproc`, one file per process under the run's slug.
  A process that belongs to the hub, such as a detached board sync or the Slack relay, sits under `runproc.HubOwner`.
- A spawner registers a child it starts with `runproc.ChildRecord`;
  a process that runs for a run registers itself with `runproc.SelfRecord`, under a role the package names.
- Work a process runs for a run inside itself, as a dobby runs each batten pass on a goroutine,
  registers with `runproc.InProcessRecord`.
  No end signals such a record's process, and the host removes the record once the work ends.
- The orch's start registers the provider process of the worktree's orch session with `runproc.RegisterOrch`.
  The record sits under the beam's slug, or `runproc.HubOwner` for the prime, since that process runs in its pane.
- `End`, `EndSparing`, `EndRole`, `SuspendRole`, `EndRecord` and `EndSubject` end the processes an owner holds.
  Every verb that ends or tears down a run calls one of them with the caller's own pid,
  so the caller and its ancestors are spared.
  - `QuitRecord`, which signals a process before an end, ends only what an exit on that signal leaves.
  - `EndSparing` leaves named roles alone.
  - `EndRole` ends one role's records under an owner with `End`'s sequence,
    so the rest of the owner's processes go on.
  - `SuspendRole` ends like `EndRole`,
    and its end notices mark the end as one the ended runs' next driver resumes.
  - `EndRecord` ends one record under an owner by its pid the same way, so another record of the same role goes on.
  - `EndSubject` ends the processes this machine runs for a subject another machine owns,
    its runs first and, when the caller asks, its dobby last;
    its doc comment names the roles it spares.
- `QuitRecord` sends SIGQUIT to one record under an owner, that process alone,
  so a Go process prints its goroutine stacks and exits.
  Once the process has exited, it ends the group and the descendants the process left.
  A caller ending a stalled process runs it before `EndRecord`, which ends one that outlived the signal.
- `EndProcess` serves the orphans `lym tender reap` ends, which no record names,
  and the Hardener sandbox reaper's,
  bounded to processes under a `hardener` run's sandbox root that no record names.
- No process removes its own record; the read of a record prunes the ones whose process is gone.
- A site that signals a run's process by any other route is a review finding.

### Enforcement

- `internal/runproc`'s tests pin the record and the end sequence, and its leaf test pins the import set.
- Review covers the rest: that each spawn registers,
  and that each end goes through `End`, `EndSparing`, `EndRole`, `SuspendRole`, `EndRecord`, `EndSubject`
  or `QuitRecord`.

## Reap children

Rule: Starting a child process: its starter waits on it, by `cmd.Wait` or `proc.Reap`, never only releasing it,
bar a double fork's intermediate, which exits at once;
a process that re-execs itself calls `proc.ReapInheritedChildren` before it starts a child.

The exception lets the intermediate of a double fork start the real process in a new session.
The intermediate exits without waiting on it,
so the process is reparented out of the starter's tree (the Slack relay).
The starter still waits on the intermediate.
The released process is reaped by whatever it is reparented to.
No lym process is a child subreaper.
A Go test binary that runs through `testmain.Main` is one on Linux, so it can count a daemon's cost:
`internal/testkit/costkit` keeps the main goroutine on the main thread, which the kernel hands every orphan to,
and while it measures it reaps only the main thread's exited children,
so a child a test started is left to its own Wait.
