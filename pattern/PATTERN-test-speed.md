# PATTERN-test-speed

Tier guide: `docs/benchmarks/running-tests.md`.

## Tiers

| Tier | Needs | Run by |
|---|---|---|
| `tier0` | offline, no spawn | every card gate |
| `tier1` | git, a built `lym`, subprocesses; no tmux server or LLM | listing keys; card and `own` gates, over edited test packages |
| `tier2` | a real tmux server, no LLM | listing keys, hand |
| `tier3` | a real LLM or desktop session | hand only, though every gate compiles it |
| `tier4` | network and real GitHub, no LLM | `finalize` alone (`manual`, `diff_only`) |
| `tier5` | as `tier1`, for release tests | release deploy, hand, task keys on a watched change |
| `tier6` | tenter on Linux | as `tier4`, hand |

- Each `Test`, `Benchmark` and `Fuzz` opens with `tiergate.Require(t, N)`, in `lymnet/` `tiercheck.Require(t, N)`.
  A test needing two substrates takes the higher tier.
- Bound: a change on GitHub's side shows only at the next landing that reaches the verb's `tier4` test.
- A test file names one tier and holds no `Example`;
  its build constraint names no tier tag, `integration`, `tmux` or `llm`; a platform term may stay.
  A support file holds no test function and names no tier.
  `cmd/lym/tiertags_test.go` and the `tiers` lint (changes since `HEAD` only) enforce this.
  Bound: a `tier4` or `tier5` tag passes.
- A run with no target and every whole tier run cover `lymnet/`; `./...` from the root does not.
- `tier5` holds `internal/farmlive`'s tests alone, bar its contract test against the real Claude Code (`tier3`).
  A hub sets it `manual`, lists it on `release` and chosen task keys, on no other key of scope `all`,
  and names the tested code and tests in `watch_paths`.
  Bound: a break through an unlisted path first fails at release.

## Only `tier3` tests reach an LLM

- A test file importing `internal/testkit/llmkit` holds only `tier3` tests, or none.
- A test file outside the kit calls `llmkit.Claude`, never `exec.LookPath` on an LLM binary name.
- A file of the kit uses nothing of `os/exec` but `LookPath`.
- Enforced by `cmd/lym/llmtier_test.go`.
  Bound: static shape only, so review catches a `tier2` test driving `lym` into spawning an LLM,
  and a lower tier calling an `llmkit` helper of a support file.

## `tier0` tests spawn nothing

- A `tier0` file holds no git, process, hub-building, `lym`-building or tmux spawn, nor a `lymnet` spawn, git or farm start:
  see `bannedTokens` in `cmd/lym/tierpurity_test.go`, `gitkitspawn_test.go` and `tmuxkitspawn_test.go`.
  A gitkit spawn is any export but `gitkit.HermeticGitEnv`.
  Allowed: `farmstart.Jobs`, `testmain`'s entry point and `/proc` probes.
- A call refused before git starts is barred too, since a refusal that stops working would start git unseen:
  such a test is `tier1`.
- A `tier1` file references no tmux spawn, bar an allowlisted spawn-free `tmuxkit` export.
- A literal `time.Sleep` of a second or more in a `tier0` file fails unless allowlisted.
- Enforced by `cmd/lym/tierpurity_test.go`.
  Bound: a longer name that a banned one prefixes passes.
  Support files are unscanned, so only the run-time skip and review keep a `tier0` test off their spawning helpers,
  or a higher tier's.

## Time, parallelism, skips

- An interval, timeout or clock a test would wait out is a field or parameter, never a package `var`;
  production passes today's value.
  Exception: `internal/gitexec`'s remote-attempt bounds and seams stay package variables, their tests serial.
- No test waits out a production duration.
- No test compares measured time to a bound a loaded machine can reach.
  To prove a call does not wait on something, make that thing outlast a generous deadline, a minute,
  and assert an outcome, such as an error, where one tells the paths apart.
  Exception: a cost budget no outcome can stand in for, bounded far above what load adds.
- A test calls `t.Parallel` unless it touches process-global state (env, cwd, a shared fixture),
  named in a comment there or atop the file.
- No test skips by design, bar the tier selector's skip.
  An OS-bound test sits in a file only that OS compiles; an OS-bound row or subtest is not generated;
  a child-process body runs from `TestMain`, not as a test.
  Any other skip names a prerequisite the host lacks.
  Review holds this.
- Only packages that call the code index for real, or read source by its grammar, link tree-sitter:
  `treeSitterAllowedLinks` in `cmd/lym/treesitterlink_integration_test.go`.

## Markers

Directive lines sit contiguous above `func Test…`, in any order, with at most one `//testtiming:keep`.
In `lymnet/`, `//lym:guard` and `//lym:only` mark nothing.

- `//lym:guard`: every test reading repository files outside its package, and no other; review holds this.
  None sits above `tier1`; a guard over `lymnet/` files lives in lym.
  Bound: an unmarked scan passes the round and darn writer gates.
  The whole verify catches it only on a diff touching production code, never on `main`;
  from a tree-scoped darn diff it can reach the parent (bounded by `darn.tree_scope`).
- `//lym:only <key>...`: runs only at those keys and without `--gate`; an unknown key refuses the gate.
  It, or a watched test, runs anyway when a same-named test of another package has to, as a skip goes by name alone.
  A whole-repository `cmd/lym` guard with no `//lym:watch` names `darn-guards finalize`,
  as do the tree-sitter and Linux cross-compile checks.
  A check that need not stop a task names `upkeep`: the dead-code guard (beside `darn-guards`)
  and every test that builds a real .NET project, in any package, watched or not, bar one in `tier5`.
  A `gatecli` test over a live farm rig names `finalize`.
  A guard outside `cmd/lym`, and a watched one over a bounded set, stays at task gates.
  Bound: a break only a landing check sees costs a Finalize round,
  and dead code a fixer or parent merge leaves lands until `upkeep` notes it.
- `//lym:watch <pattern>...`: guards only some files (patterns: `internal/impactset`'s doc).
  A `//lym:guard` scan over a bounded set carries it, covering every file that can change its outcome:
  scanned files, packages declaring named values, helpers (`scankit` included),
  and for a recursive walk one level below the deepest file.
  A scan of all Go code of the module, or of `internal/` and `cmd/`, takes no `//lym:watch`, bar the file length guard;
  nor does one no pattern set bounds.
  A misplaced or malformed `//lym:watch`, or one with no pattern, refuses the gate.
  Bounds: a file nested deeper than the patterns reach does not run the guard in a narrowed gate,
  though a whole gate does.
- `//lym:seam <unit>#<Type>`: one per struct a reflective test walks, nested included;
  outside the module the unit is the import path.
  `TestSeamMarkers_ReflectiveTestsAreMarked` in `internal/testkit/envkit` enforces it.
  A guard step runs a `tier0`/`tier1` one on a Go edit in `<unit>`, bar a `--gate card` call without `--guards`;
  a misplaced or malformed one refuses the gate.
  Bound: it misses reflection through a non-test helper other than `envkit.NilSeams`.

## Running tests

- Tests run only through `lym gate test`; an agent never runs a module-wide or `tier2` test with raw `go`.
  Exceptions: a card `**Verify:**` line and `cmd/testtiming`.
- A site or stencil names a gate key (`internal/gateslot/template.yaml`), never a tier list, scope, test command
  or target list, bar darn's tree-scoped sites, which add the trees' targets.
  A Go site passes `--wait`; an agent's card and batch calls do not.
- The shell guard, and the plan gate on a card's `**Verify:**` line (`verify-raw-command`),
  refuse a `gate.refuse_raw` prefix.

## Package budget, cost and test count

The gate fails a change taking a touched package past its time budget, cost baseline or merge-base test count
(`internal/gatecli`'s doc).

- Over time or cost: cut to fewer, broader tests, after merging the parent where the finding asks.
  `gate.package_budget_exempt` sets ceilings an agent never lifts.
- A new case is a row or assertion in an existing test; a new top-level test only where none covers the area.
- A change that must cost more or add a test runs `lym gate baseline raise <package>... --reason <why>`,
  the only way past a finding; a landing itself sets the count baselines to what it measured.
- A test builds its commands, git aside, through `execkit` and polls through `pollkit`, so cost counts them.
  `internal/proc`'s in-package tests and `lymnet/`'s keep `os/exec`.
- A task or decision that aims at cheaper tests states its aim and result
  in the `package_costs` counts of `lym gate report`, never in wall seconds.

## Test economy

`scribe:testing` and `contracts/stencils/loom/loom-fragment-test-economy.md`, which wins over the scribe skills,
hold the general rule; review enforces it and guards stencil wording.
Here also:

- A behavior is tested at the lowest tier its real modules run in, bar `tier5`'s release tests.
  A fixture of the module's own state, or a stand-in for something outside the repository, keeps it `tier0`,
  never through a real hub.
  Another module is never faked to lower a tier ([PATTERN-test-stand-ins](PATTERN-test-stand-ins.md)).
- A stencil test pins only a marker set, a Fill round-trip or Go-filled marker's position,
  a value Go fills, reads or names, a fragment Go chooses, or a rule across a stencil family.
- `go run ./cmd/testtiming -redundancy` reports candidates to prune.
  A candidate is evidence, not a verdict, since coverage sees no assertions: keep or fold one whose assertions differ.
  A finding names the covering test, and only the removable set is deleted together.
  A kept one carries `//testtiming:keep <reason>` naming what it alone pins.
- Its "no coverage" list is unjudged, not exempt: a test skipped, failed or covering nothing of its package;
  above `tier0` with an unresolvable call;
  or maybe running module code in another process (a `tier2` file,
  or a followed reference to `lymbin`, `os.Executable`, `os.Args[0]` or an `exec`/`execkit` `go` command).
  Git, `hubforge` or `tmuxkit` use does not exclude a test, and `tier0` is always judged.
  Check by hand before deleting that no hook, alias or helper makes git run module code.
