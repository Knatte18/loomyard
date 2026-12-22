# PATTERN-leaf-packages

Each package below imports a closed set and never a feature package; a reverse import is never allowed.

## `internal/gitkit`

Imports only the standard library, `lymcwd`, `weftname`, `configengine`, `lymdirs`, `lymtemp` and `dotgit`.
It also reaches `gofrs/flock` through `lymtemp`.
- `gitkit.CopyRepo` is callable from `lymcwd` alone; everyone else takes a hub from `hubforge`.
- Test git plumbing lives in `gitkit`; a package-local `_test.go` helper that shells out to git is a review flag.
  This is review discipline, not a scan.

## `internal/fabricvocab`

Imports only the standard library.
It holds only the vocabulary predicates and their data.
That limit matters because the owner-set row exempts the whole package from the bare-token rule.

## `internal/fabriclayout`

Imports only the standard library, `internal/lymdirs` and `internal/weftname`.
It runs no git, starts no process, touches no filesystem and takes no lock:
no `os`, `io/ioutil`, `io/fs`, `syscall` or `net` import, nor any import under `os/` or `net/`.
Bound: the scan sees imports only; a `path/filepath` call that reads the disk, such as `Abs` or `EvalSymlinks`, is held by review.
It holds fabric's names, path constants, pure path functions, plain option and result types and the mutation record data,
so a caller that needs only these leaves the engine's gate scope.

## `internal/fabriccore`

Imports only the standard library and `internal/fabriclayout`.
It runs no git, starts no process, touches no filesystem and takes no lock:
no `os`, `io/ioutil`, `io/fs`, `syscall` or `net` import, nor any import under `os/` or `net/`.
Bound: the scan sees imports only; a `path/filepath` call that reads the disk is held by review.
It holds the snapshot, phase, action list and outcome types and fabric's rules over them, so each rule is checked at tier0.

## `internal/haltnote`

Imports only the standard library.

## `internal/modelspec`

Imports only the standard library, `configengine` and `gopkg.in/yaml.v3`.

## `internal/agentconfig`

Imports only the standard library, `configengine` and `gopkg.in/yaml.v3`.
It owns `agents.yaml`, which shuttle, its engines and every spawning package read, so it imports none of them.

## `internal/lenses`

Imports only the standard library, `configengine` and `gopkg.in/yaml.v3`.
It owns the `lenses.yaml` module and the fan key grammar tapestry and darn share, and imports no engine.

## `internal/reviewbudget`

Imports only the standard library and `configengine`.
It declares the review budget key family tapestry and darn config build on, and imports neither engine.

## `internal/buildinfo`

Imports nothing at all, not even the standard library.
It exposes only `Channel` and its values `ChannelProduction` and `ChannelDev`.
The only accessors are `IsDev()` and `IsProduction()`.

## `internal/standalonestate`

Imports only the standard library.
It never resolves a working directory, and `Derive` creates nothing on disk.

## `internal/shellguard`

Imports only the standard library, `internal/agentname`, `internal/gateslot` and `internal/langtable`.
- `internal/agentname` and `internal/gateslot` are admitted for environment-variable names.
  The raw go row's pattern names those variables.
  The `gateslot` admission departs from the header's "never a feature package" for the constants `gateslot` owns.
  Declaring each name once outweighs a dependency-free leaf.
- `internal/langtable` is admitted for the language rows' shell guard extensions, which the shell-edit row refuses a shell write to.

## `internal/segmentcolor`

Imports only the standard library.

## `internal/selfexec`

Imports only the standard library and `internal/logger`.
`internal/logger` is admitted because the helper logs its stat, exec and replace outcomes.
It owns `LymBinary`, the one lookup of the running lym binary that every command pinned into tmux or a process goes through,
so every package that pins one can import it.

## `internal/gopanic`

Imports only the standard library.
It starts goroutines whose panic goes to the catcher their context carries,
or, for a group that carries no context, to the goroutine that waits for them,
so every package whose goroutines a dobby's in-process pass starts can import it.

## `internal/pattern`

Imports only the standard library, `lymdirs`, `stencilstore` and `stencil`.

## `internal/friction`

Imports only the standard library, `internal/logger`, `internal/stencil` and `internal/stencilstore`.
- `internal/logger` is admitted because the marker-absent helper logs the absence.
  Returning a bool instead would make every caller duplicate that logging.
  `internal/friction` already reaches `logger` through `internal/stencilstore`, so the admission widens nothing.

## `internal/claudeimports`

Imports only the standard library.
It is the one expander of Claude instruction-file imports that `claudeengine`, `heddleengine` and `codexengine` share.

## `internal/durfmt`

Imports only the standard library.

## `internal/consoletitle`

Imports only the standard library, so `fabricengine`, which learns nothing of the board, forms a workspace title with the same function the board's titles use.

## `internal/lensreport`

Imports only the standard library, so every lens review host and `planparser` can share the lens report naming.

## `internal/machinename`

Imports only the standard library and `internal/standalonestate`.
- `internal/standalonestate` is admitted for the per-user config directory the machine file lives in.
  It imports only the standard library, so the admission reaches no feature package.

## `internal/runproc`

Imports only the standard library, `internal/proc`, `internal/state`, `internal/logger` and `internal/lymcwd`.
`internal/lymcwd` is admitted for the one Bolt directory name `runproc.HubOwner` takes from it.
It is told the record directory and derives no path.

## `internal/sleepjournal`

Imports only the standard library.
It spawns no process: each caller runs `journalctl` itself and wraps the clause `Read` returns in its own note.

## `internal/dotgit`

Imports only the standard library.
It is the sole `.git` parser: git dir, common dir, the repository test and the walk-up to a worktree root.
It also parses a repository's worktree list:
each `worktrees/<id>/` entry's `gitdir`, `HEAD` and `locked` files,
the loose refs and `packed-refs` a `HEAD` resolves through,
and the `core.bare`, `core.ignorecase`, `extensions.refStorage` and `extensions.objectFormat` settings of its `config`.
It also lists the config git sees in a directory, as `git config --list` lists it, from the config files and their includes.
It parses in-process and spawns nothing.
A repository whose ref storage is not `files` is refused with a named error, and its callers ask git instead.
It is its own package because `gitrepo`'s in-package test imports `gitkit`, which reaches `lymcwd`.
A `lymcwd` import of `gitrepo` would therefore close a cycle.

## `internal/toolfloor`

Imports only the standard library.
It holds the git and tmux version floor and the version-line parser, and spawns, caches and logs nothing.

## `internal/gocmdenv`

Imports only the standard library.
It holds the environment pins of a go command run on a worktree's module, and spawns and logs nothing,
so every package that runs such a command can import it.

## `internal/pauserecord`

Imports only the standard library and `internal/state`, and `gofrs/flock` through it.
It is the one leaf every reader of a pause imports.
Each reader is told its `Geometry` and derives no path of its own.

## `internal/lymtemp`

Imports only the standard library and `internal/lock/oslock`, and `gofrs/flock` through it.
It is importable from production code, not a kit.

## `internal/fswatch`

Imports only the standard library and `github.com/fsnotify/fsnotify`.
- Every lym process that waits on a file event goes through it, so fsnotify is imported nowhere else.
- An fsnotify error after the watch opens is dropped unlogged,
  so every test binary's entry point can watch a directory without the logger.

## `internal/secretpath`

Imports only the standard library.
It holds the secret-file patterns lym ships and the matcher fabric and webster share, and reads no config:
each caller hands it the patterns a hub adds.

## `internal/stopclass`

Imports only the standard library and does no I/O.
It holds the stop classes and the one settlement table that decides who settles each;
no other package decides who settles a stop class.
It also holds the autonomy levels, the action rows and the alias reader of a stamped level.

## `internal/loomcore`

Imports only the standard library and does no I/O.
It holds the loom verbs' decisions as functions from plain facts; the verb that reads the hub hands them in.

## `internal/landingcore`

Imports only the standard library and does no I/O.
It holds Finalize's, PR review's, the fixer's and ahead-align's decisions as functions from plain facts;
`internal/landingshed` reads the hub, hands the facts in and acts on the result.

## `internal/webstercore`

Imports only the standard library and does no I/O: no `os`, `io/ioutil`, `io/fs`, `syscall` or `net` import, nor any under `os/` or `net/`.
It holds the `lym webster` verbs' and the webster engine's decisions as functions from plain facts;
`websterengine` and `webstercli` read the run, hand the facts in and act on the result.

## `lymnet/sshdest`

Imports only the standard library and does no I/O.
It reads an SSH destination into its user, host and port.

## `lymnet/farmcore`

Imports only the standard library and `lymnet/sshdest`, and does no I/O.
It holds the hub side's gate farm decisions as functions from plain facts: a tier run's placement bar,
the listener's and the farm server's starts, the listen verb's refusals, the listener's drain
and what a farm attempt's end makes of its tier run.
`internal/gatecli` reads the hub, hands the facts in and renders the result.

## `lymnet/farmjob`

Imports only the standard library and `lymnet/farmwire`.
It declares the job a run's commands go in as, so the farm server and its test starter share it without importing each other.

## `lymnet/farmlang`

Imports only the standard library and `lymnet/farmwire`, and does no I/O.
It holds the farm's language facts and dependency layouts, so test support imports them without the farm server.

## `internal/gatecore`

Imports only the standard library and does no I/O.
It holds `lym gate test`'s decisions outside the farm as functions from plain facts:
a call's scope shares and diff bases, the tests a gate key holds or runs, a tier's start, reuse and recorded pass,
the shared build, and a detached call's front and runner.
`internal/gatecli` reads the hub, runs git and `go list`, hands the facts in and renders the result.

## `internal/runfsm`

Imports only the standard library and `internal/shedengine`, for the record type.
It derives a run's state and decides whether a verb may act, and reads nothing:
callers read the tracked records and the machine-local facts and hand them in.
