# Shared internal libraries

Loomyard's user-facing modules are self-contained.
All of a module's *domain* logic and its deep test suite live in that module's package and nowhere else.
What they share is a thin layer of **infrastructure plumbing**:
mechanical helpers with no opinion about tasks, worktrees, or panes.
See [overview.md](../overview.md).

**The line we hold:** a shared lib does one mechanical thing,
such as running a git command, taking a lock, resolving a config or reading a state file.
It carries *no* domain logic.
The command *sequences* (which git calls, which lock files, which config keys) stay in the modules.
Each shared lib also has its own deep tests.

The extraction order is tracked on the board.

## Libraries

- [lymcwd.md](lymcwd.md) — `internal/lymcwd`: entry gate that resolves cwd into a legal worktree's coordinates;
  sole owner of cwd resolution, nothing else
- [yamlengine.md](yamlengine.md) — `internal/yamlengine`: pure YAML engine for env expansion and config reconciliation
- [envsource.md](envsource.md) — `internal/envsource`: single source of truth for the environment config expands from:
  `.env` plus an OS overlay
- [configengine.md](configengine.md) — `internal/configengine`:
  strict YAML config loading backed by yamlengine and envsource
- [stencil.md](stencil.md) — `internal/stencil`:
  fills marker fields in a markdown template to produce a prompt, and fails on an unfilled marker

## Implementation-only libraries

The following libraries ship in code and tests;
their mechanics are documented there per the [doc-lifecycle convention](../overview.md#documentation-lifecycle):

- `internal/fsx` — atomic file writes + relative-path guard
- `internal/gitexec` — windowless git spawning:
  `Run` is the checked default;
  `RunGit` is the raw form for sites where a non-zero exit is an answer, not a failure;
  the package also has variants that take a context, stdin or extra env
- `internal/lock` — cross-process file locking
- `internal/logger` — thin log/slog wrapper (Debug/Info/Warn/Error), Warn and above to stderr by default;
  `-v`/`-vv` wires to it in `cmd/lym/main.go`;
  `LYM_LOG_LEVEL`/`LYM_LOG_FILE` env vars activate it for entry points (e.g. `go test`) that bypass CLI flag parsing;
  every line also carries a process trace ID (`TraceID()`);
  `LYM_TRACE_ID` exports it so a spawned child continues its parent's trace;
  whatever the stderr verbosity, every Info+ record also lands in a durable, `AnchorPath()`-anchored sink (`.lym/logs`);
  the sink is opened, appended to and closed per record, not held open,
  and swept at exit at most once an hour per directory, each file by its own age and writing process,
  with the files past that check kept for the newest traces up to a count;
  a repeated command that succeeds moves its lines into a shared file;
  its bounds come from `logger.yaml`, with a per-file size cap;
  under `go test` the sink requires the `LYM_TRACE=1` opt-in;
  an operator verb at a terminal prints each warning as one short line,
  and a caller runs `FlushWarnings` before a prompt or another program takes the terminal
- `internal/loggerconfig` — the `logger.yaml` loader for the trace-retention bounds;
  it lives outside `internal/logger` to avoid the `configengine` import cycle;
  `cmd/lym`'s exit hook loads it only after the sink has armed
- `internal/proc` — cross-OS child-process window-hide (`HideWindow`) and detached-spawn (`Detach`) primitives
- `internal/state` — generic locked typed JSON I/O
- `internal/modelspec` — model-spec parser + models.yaml registry loader;
  the pinned contract is `contracts/specs/llm-model-spec.md`, the as-built API lives in the package doc
- `internal/buildinfo` — the ldflags-stamped build channel (`Channel`, `IsDev`);
  a zero-import leaf, so any CLI can read it with no cycle risk;
  the mapping to a stencil mode lives in `stencilstore.ModeFor`
- `internal/buildvcs` — the running binary's VCS identity (`Identity`, `Running`);
  a stdlib-only leaf beside `internal/buildinfo`
- `internal/dotgit` — the one `.git` parser:
  git dir, common dir, the repository test and the walk-up to a worktree root;
  a stdlib-only leaf
- `internal/toolfloor` — the git and tmux version floor and its version-line parser, a stdlib-only leaf
- `internal/gocmdenv` — the `GOTOOLCHAIN=local` and `-mod=readonly` pins of a go command run on a worktree's module,
  a stdlib-only leaf
- `internal/standalonestate` —
  pure derivation from an absolute target path to a `hash8` and its per-OS state directory;
  it creates nothing on disk
- `internal/fswatch` — the one file-change event source for lym's packages, which names the watcher of `lymnet/filewatch`:
  `Watch` delivers one event per create, write, rename or remove of a named entry and coalesces nothing,
  a watcher's `Removed` channel closes once the watched directory itself is gone,
  and `Watch` returns an fsnotify failure so the caller falls back to polling
