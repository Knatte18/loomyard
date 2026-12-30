# PATTERN-leaf-packages

Each package named below imports a closed set and never a feature package; a reverse import is never allowed.

## Sets held by a test

Each of these has a `TestLeafInvariant_*` test in its own directory, and the test holds the set.
The tests are in `leaf_enforcement_test.go`, bar `shellguard`'s in `rows_test.go`
and `machinename`'s in `machinename_test.go`.
They see only direct imports of production files.

- No import at all, not even the standard library: `buildinfo`.
- Standard library only: `codefence`, `consoletitle`, `dotgit`, `durfmt`, `fabricvocab`, `gocmdenv`,
  `gopanic`, `haltnote`, `lensreport`, `pacedwait`, `secretform`, `secretpath`, `segmentcolor`, `sleepjournal`,
  `standalonestate`, `stopclass`, `toolfloor`.
- A wider set: `agentconfig`, `claudeimports`, `fabriccore`, `fabriclayout`, `friction`, `fswatch`, `gitkit`, `lenses`, `lymtemp`,
  `machinename`, `modelspec`, `pattern`, `pauserecord`, `reviewbudget`, `runproc`, `selfexec`, `shellguard`.

All are under `internal/`.

## What the tests do not show

| Package | Rule, or why an import is admitted |
|---|---|
| `buildinfo` | Exposes only `Channel`, its values `ChannelProduction` and `ChannelDev`, `Checkout`, and the accessors `IsDev()` and `IsProduction()`. Review holds this. |
| `standalonestate` | Never resolves a working directory, and `Derive` creates nothing on disk. |
| `fabricvocab` | Holds only the vocabulary predicates and their data, because the owner-set row exempts the whole package from the bare-token rule. |
| `fabriclayout` | Runs no git, starts no process, touches no filesystem and takes no lock. It holds fabric's names, path constants, pure path functions, plain option and result types and the mutation record data, so a caller that needs only these leaves the engine's gate scope. |
| `fabriccore` | Runs no git, starts no process, touches no filesystem and takes no lock. It holds the snapshot, phase, action list and outcome types and fabric's rules over them, so each rule is checked at tier0. |
| `gitkit` | Builds no repository fixture: a test that needs a hub takes one from `hubforge`. Test git plumbing lives here: a package-local `_test.go` helper that shells out to git is a review flag, held by no scan. |
| `shellguard` | `agentname` and `gateslot` are admitted for the environment-variable names the raw go row's pattern holds. `gateslot` departs from "never a feature package", because declaring each name once outweighs a dependency-free leaf. `langtable` is admitted for the language rows' shell guard extensions. |
| `selfexec` | `logger` is admitted because the helper logs its stat, exec and replace outcomes. |
| `friction` | `logger` is admitted so that the marker-absent helper logs the absence itself, not every caller; `stencilstore` already reaches it. |
| `machinename` | `standalonestate`, itself standard library only, is admitted for the per-user config directory of the machine file. |
| `runproc` | `lymcwd` is admitted for the one Bolt directory name `HubOwner` takes from it. The package is told the record directory and derives no path. |
| `gocmdenv` | Spawns and logs nothing. |
| `sleepjournal` | Spawns no process. |
| `toolfloor` | Spawns, caches and logs nothing. |
| `secretform` | Never returns or logs a secret, only its form, line and fingerprint. |
| `secretpath` | Reads no config: the caller hands it the patterns a hub adds. |
| `stopclass` | Does no I/O. No other package decides who settles a stop class. |
| `dotgit` | The sole `.git` parser; spawns nothing. `doc.go` says why it is a package of its own. |
| `claudeimports` | The one expander of Claude instruction-file imports, which the engines share. `codefence`, itself standard library only, is admitted for what a fenced code block is. |
| `lenses` | Owns `lenses.yaml` and the fan key grammar that tapestry and darn share, and imports no engine. |
| `gopanic` | Standard library only, so every package whose goroutines a dobby's in-process pass starts can import it. |
| `agentconfig` | Shuttle, its engines and every spawning package read its `agents.yaml`, so it imports none of them. |
| `reviewbudget` | The tapestry and darn configs build on its review budget key family, so it imports neither engine. |
| `consoletitle` | Imports no lym package, so `fabricengine`, which learns nothing of the board, forms a workspace title with the function the board's titles use. |
| `lymtemp` | Importable from production code; it is no test kit. |
| `fswatch` | Every lym process that waits on a file event goes through it, and it imports `lymnet/filewatch` alone, the one package that imports `fsnotify`. `TestNetworkModule_EachConcernHasItsOwner` in `cmd/lym` holds this for `lymnet`, and `TestEnforcement_TestmainClosureReachesNoDirectoryNames` in `internal/testkit` holds the imports of `lymnet/filewatch`; review holds the rest. |

`fabriclayout` and `fabriccore` also have `TestLeafInvariant_NoIO`,
which refuses `os`, `io/ioutil`, `io/fs`, `syscall`, `net` and any import under `os/` or `net/`.
Bound: it sees imports only; review holds a `path/filepath` call that reads the disk, such as `Abs` or `EvalSymlinks`.
Every other "no I/O", "spawns nothing" or "reads nothing" above is held by review.

## Sets held by review alone

No import-set test covers these, so the set is here.

- `internal/actionconfig`: standard library, `configengine` and `yamlengine`.
  It holds settings only and never runs a script, since the board checks the script names in its `action.yaml`.
- `internal/agentdirs`: standard library, `lazyregexp`, `lock`, `lymdirs` and `state`.
  It names folders an agent writes in apart from lym's files, and Weaver's reports folder,
  so an engine asks it for one of those and spells none.
- `internal/loomcore`: standard library only; does no I/O.
- `internal/gatecore`: standard library only; does no I/O.
- `internal/markdownquote`: standard library only; does no I/O.
- `internal/operatorcommand`: standard library only; does no I/O.
- `internal/runfsm`: standard library and `internal/shedengine`, for the record type; reads nothing.
- `lymnet/jsonkeep`: standard library only; does no I/O.
- `lymnet/sshdest`: standard library only; does no I/O.
- `lymnet/farmcore`: standard library and `lymnet/sshdest`; does no I/O.
- `lymnet/farmjob`: standard library and `lymnet/farmwire`.
- `lymnet/farmlang`: standard library and `lymnet/farmwire`; does no I/O.
