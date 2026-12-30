# PATTERN-child-processes

## Spawn observability

Rule: Starting OS process from `lym`: log the spawn via `internal/logger`;
logging in a loop or poll follows its Level policy.

Every code path reachable from a `lym` command that starts a real OS process
logs its spawn via `internal/logger`, and logs its teardown wherever it waits for one.
The level is `Info` for a lifecycle spawn and `Debug` for a spawn inside a polling probe.

- A detached spawn, reaped in the background by `proc.Reap`, logs the spawn alone.
- A site structurally barred from importing `internal/logger` is exempt,
  and carries a written reason wherever the exemption is recorded.
- Test-fixture machinery, standalone harnesses and dev tooling under `tools/` are outside this rule,
  not exemptions to it.
- Never re-exec `os.Executable()` under `go test`.
  A command that names this lym binary for a pane, a tmux job or binding, a hook or a lym child or detached process
  resolves it through `selfexec.LymBinary`, or `selfexec.ResolveLymBinary` over an injectable lookup,
  which refuses the running test binary.
  A shell command from a plan or the hub's config may name a bare `lym`,
  so its environment goes through `selfexec.EnvWithLymFirst`, as `verifyrun` does,
  and the command runs the same binary as the process that starts it.
  A command that runs in a gate's tent is the exception: it finds no `lym`,
  while a line that `verifyrun.HoldsOnlyGateCalls` accepts runs outside the tent,
  through `selfexec.EnvWithLymFirst`.
  A tier's own command is exempt: it inherits its environment from the gate call that runs it.
  `os.Executable` is called directly only by a read of the binary itself, such as a build identity or a commit label,
  and by three kinds of site:
  the drive wiring in `internal/loomcli` and the wire in `internal/battencli`, which each resolve the path once;
  the geometry builders in `internal/hubgeom`,
  which hand it to a spawner that refuses to start under `go test`;
  and the farm modes in `lymnet/farmserve`, which may import no lym package, `selfexec` included.
  A farm mode takes from the path only its own runner and install directory,
  and under `go test` it runs only in a test binary that serves the farm modes itself.
  As a backstop, `testmain.Main` exits 2 on a positional first argument.
  `cmd/testtiming`, which is no `lym` command, also calls it, to run itself again under a memory cap.
- A retry loop around a real spawn caps attempt COUNT, not only elapsed time.
- Logging inside a loop or a poll follows the Level policy in `internal/logger`'s package doc.

`TestSpawnObservability_ProductionSpawnsAreLogged` in `cmd/lym` holds the spawn log,
with its exemptions in `spawnObservabilityAllowedSpawners`.
Bound: it checks per file that a spawning file imports `internal/logger`,
so an unlogged spawn in a file that logs something else passes, and teardown logs are not checked.
Review holds the rest.

## Run process owner

Rule: A run's processes: registered in `internal/runproc`, ended or signalled only via `runproc`'s `End`,
`EndSparing`, `EndRole`, `SuspendRole`, `EndRecord`, `EndSubject` or `QuitRecord`.

Every detached or long-lived process lym starts for a run joins one owner record.
The `internal/runproc` package doc says what each end function above does.

- A spawner registers a child it starts with `runproc.ChildRecord`;
  a process that runs for a run registers itself with `runproc.SelfRecord`, under a role the package names.
  A process that belongs to the hub sits under `runproc.HubOwner`.
- Work a process runs for a run inside itself, as a dobby runs each batten pass on a goroutine,
  registers with `runproc.InProcessRecord`.
- The orch's start registers the provider process of the worktree's orch session with `runproc.RegisterOrch`,
  since that process runs in its pane.
- Every verb that ends or tears down a run calls `End`, `EndSparing`, `EndRole`, `SuspendRole`, `EndRecord`
  or `EndSubject` with the caller's own pid, so the caller and its ancestors are spared.
- A caller ending a stalled process runs `QuitRecord` before `EndRecord`.
- `runproc.EndProcess` is the one end of a process no record names:
  it serves the orphans `lym tender reap` ends, the creel daemon `lym beam stop --all` ends by its lock's recorded holder,
  and the Hardener sandbox reaper's, bounded to processes under a `hardener` run's sandbox root that no record names.
- A site that signals a run's process by any other route is a review finding.

`internal/runproc`'s tests pin the record and the end sequence, and its leaf test pins the import set.
Review covers the rest: that each spawn registers, and that each end goes through the functions above.

## Reap children

Rule: Starting a child process: its starter waits on it, by `cmd.Wait` or `proc.Reap`, never only releasing it,
bar a double fork's intermediate, which exits at once;
a process that re-execs itself calls `proc.ReapInheritedChildren` before it starts a child.

The exception lets the intermediate of a double fork start the real process in a new session.
The intermediate exits without waiting on it,
so the process is reparented out of the starter's tree (the Slack relay).
The starter still waits on the intermediate.
No lym process is a child subreaper.

Held by review alone.
