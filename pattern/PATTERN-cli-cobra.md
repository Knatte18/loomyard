# PATTERN-cli-cobra

## Cobra subtree

Adding a CLI module: a cobra subtree under one root in `cmd/lym/main.go`.

- Each module exposes `Command() *cobra.Command`.
  A test runs it in process through `clihelp.Execute` or, at an explicit working directory, `clihelp.ExecuteIn`;
  a module carries no wrapper of its own around either.
- An alias command may delegate into another module's subtree with no seam function of its own.
- Every command has a non-empty `Short`.
- Every invocable command carries an `audience` annotation from the closed set `clihelp.Audiences`;
  a hidden one is `internal`, and a non-invocable group carries none.
  `clihelp.Invocable` decides which commands are invocable.
  A command with subcommands is invocable when it is runnable and its `Use` carries a token after its name;
  it is also invocable when it is runnable and has a visible local flag.
  Any other group carries no audience, prints help on a bare call and refuses a mistyped subcommand.
  Behavior meant for the group name belongs on a leaf such as `show`.
- `Use` is the command name, then argument tokens: `<arg>`, `[<arg>]`, `<arg>...` or `[<arg>...]`.
  It may also carry `--flag <value>` for a flag cobra marks required, or a brace-balanced `{...}` payload span.
  `Short` is one line with a lower-case first letter and no final period,
  and `Long` stays within `maxLongBytes`, which `lym loom lint-limits` checks without a test run.
- Errors are JSON via `internal/output`, one object per line.
- A pre-run that cannot set its command up writes the error and calls `clihelp.Abort`.
  `clihelp.RunRootCtx` then skips the command's `RunE`, so no command checks for an abort itself;
  a group's `clihelp.GroupRunE` still runs.
- The global `--json` flag prints a command's help as JSON and never runs it,
  and the global `--envelope` flag keeps the full JSON envelope where an operator verb would print a readable summary,
  and the whole log line where it would print a warning short.
  A command's own local flag of either name shadows the global one, as in `lym shed status --json`.

`cmd/lym/clitree_test.go` checks the audience, `Use`, `Short` and `Long` form, bare-group listing
and unknown-subcommand refusal of every command under `newRoot()`,
and `cmd/lym/registration_test.go` checks that every `Command()` package is mounted.
A module needs no copy of these checks in its own tests.

### Farm server modes

`lym farm <mode>` runs the gate farm server's modes on the farm machine, ahead of `newRoot`,
since that machine holds no hub and the run mode runs as the init of a PID namespace.
They parse their own flags and mount no cobra tree,
so none of the root's hooks, flags, log setup or exit steps run there, and `newRoot`'s checks do not walk them.
The bare `serve` and `--probe` modes run the same way,
since a farm server of the replaced `lymfarm` program probes and restarts a lym in those forms,
and a farm server of lym restarts in the bare `serve` form too.
Review holds that lym is the one program; no test enforces it.

### Interactive-handoff exception

The exception to JSON output is narrow and per command, covering:

- `lym reed attach` and `lym reed watchdog`.
- `lym loom status --watch`, `lym shed status --watch` and `lym batten status --watch`.
- The `status` verbs' terminal rendering.

### Package naming

`<module>cli` imports `<module>engine`; an engine never imports cli or cobra.
Deviations, whose imports show what they use:

- With another package as the engine: `stencilcli` (`internal/stencilstore`, and `internal/shedrun`
  for the stencils a run recorded at its start), `peercli` (`lymnet/peerengine`), `viewcli` (`internal/hubview`),
  `reviewcli` (`internal/reviewtask`) and `sandboxcli` (`internal/sandboxhub`).
- With no engine package of its own, calling other packages:
  `adoptcli`, `battencli`, `beamcli`, `claudecli`, `cleanupcli`, `gatecli`, `hardencli`, `helpcli`, `machinecli`,
  `quarrycli`, `shedcli` and `versioncli`.
- `tendercli` uses `tenderengine`, and mounts one root command, `tender`.
- `shortcutcli` mounts one root command per shortcut from its embedded file, with no `Command()`;
  a shortcut is an alias stretched to a sequence of argvs, so the module guards skip its group.

## Sole wiring

`internal/cliwire` is the sole owner of standalone and hub CLI wiring resolution for the standalone-capable CLIs:
it alone resolves target dir, repo root and state.

- A `<module>cli` never re-implements `--target-dir` resolution, the repository-root lift or mode-derived state.
  Nor does it re-implement plan and stencils resolution, the nested-geometry guard or the durable-sink redirect.
  It declares its own `cliwire.Module` descriptor and calls in.
- `internal/cliwire` is the only production caller of `standalonestate.Derive`;
  test files may call it to build fixtures and to assert the real derivation.

Tests in `internal/cliwire` enforce both.
`TestDeriveCallerSet_CliwireOnly` holds the `Derive` pin.
`TestBannedDeclarations_CliPackagesCallIntoCliwire` catches only the helper names it bans,
and only in the packages `policedCliDirs` lists.
