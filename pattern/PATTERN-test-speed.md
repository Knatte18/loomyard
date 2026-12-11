# PATTERN-test-speed

Tests stay fast: `tier0` is offline and spawns nothing, no test waits out a production duration,
and tests run in parallel.

## Five tiers

The hub declares its tiers in `gate.yaml`, numbered `tier0` through `tier4`, and `lym gate test --tier <n>` runs one.

| Tier | Needs | Costs |
|---|---|---|
| `tier0` | nothing: offline, no spawn | seconds, runs on every card gate |
| `tier1` | git, a built `lym`, subprocesses; no tmux server and no LLM, which `tmuxkit.Main` checks at the end of the package | tens of seconds, runs in the keys that list it and at a card gate over the packages that hold tier1 tests and where the card edits a test file |
| `tier2` | a real tmux server, no LLM | slower, runs in the keys that list it and by hand |
| `tier3` | a real LLM session or a real desktop session | billed for an LLM, compiled by every gate and run by hand only |
| `tier4` | the network and a real GitHub repository, no LLM | run by Finalize over the packages a landing's change reaches, as `gate.tiers.tier4.diff_only` sets |

- A package builds one test binary that holds every tier's tests, and the tier is chosen at run time.
  `internal/testkit/tiergate` reads `LYM_TEST_TIER`, one tier (`1`) or a range up to a tier (`0-2`),
  and an unset variable selects `tier0`.
- Each tier in `gate.yaml` sets `LYM_TEST_TIER` in its `env`, so each test runs in exactly one tier;
  a key that wants two tiers lists both.
- Every `Test`, `Benchmark` and `Fuzz` function opens with `tiergate.Require(t, N)` for its tier.
  `Require` skips the function when the selection does not hold N.
  The functions of one test file name one tier, and no test file holds an `Example` function.
  No test file's build constraint names a tier tag or `integration`, `tmux` or `llm`,
  so every tier compiles the same files;
  a platform term stays (`!windows`).
  A support file holds no test function, such as `TestMain` and helpers, and names no tier.
  Enforced over the whole tree at landing by `cmd/lym/tiertags_test.go`,
  and over each card's changed test files by the `tiers` lint step when the hub lists it on its `card` key.
  Both call `internal/tierlint`'s one check of a file.
- A `//lym:guard` test names its tier like any other test.
- A test needing two substrates takes the higher tier.
- `tier3` tests, and with them `internal/testkit/llmkit`, compile into every test binary of their package,
  and no gate runs them.
- A test that reads `LYM_TEST_TIER` keys the Go test cache on it,
  so each tier's run of an unchanged binary misses the cache once.
- A tier's command hands its packages to `go test` through `{test_targets}`.
  `lym gate test` fills it with the packages holding a test of the tier, read from each test's `tiergate.Require`,
  so a pass starts no test binary without one, and a package's first test of a tier joins with no hand edit.

### Gate keys

A gate key in `gate.yaml` names a site's tiers and its scope.
A Go site runs `lym gate test --wait --gate <key>`,
and an agent's card, batch and `webster-fix` calls carry no `--wait`.
No site spells a tier list, a scope or a test command.
`internal/gateslot`'s doc holds the tier plan, which recipe row reads which key.

| Key | Site | Template scope |
|---|---|---|
| `card` | each Webster or Weaver card, through `--card`, then the comment lint, the headroom lint and any lint the hub adds, such as the tier lint | `card` |
| `batch` | each Webster or Weaver batch, each tier run failing on a tmux server socket its end-of-package check finds | `card` |
| `webster-fix` | Webster-Burler-Fix's verify fixers, after the headroom and comment lints | `diff` |
| `webster` | Webster's end gate, and Weaver's plan-level verify | `all` |
| `parent-align`, `finalize` | Parent-Align and Finalize | `all` |
| `adopt` | `lym adopt check <subject>`, in-process through `gatecli.RunGate` in the subject's worktree; the board-tidy agent's whole-tree call on the main branch, every `beam.board_tidy_every` landings | `all` |
| `darn-write`, `code-burler-fix` | darn's writer and the Code-Burler-Fix rows | `own` |
| `harden-burler-fix` | Harden-Burler-Fix's `verify` gate | `diff` |
| `harden-live` | Harden-Burler-Fix's `live` gate: its merge-bar run and its concurrent copies | `diff` |
| `pr-review` | PR-Review's gate over the agent's commits | `diff` |
| `upkeep` | the board-tidy agent of the prime's dobby, on the main branch | `marked` |
| `darn-guards` | Darn-Write's guard pass, each time its verify gate passes; a failure goes to the row's cold gate fixer, never to the writer | `marked`, declared by the hub, since the template leaves the key out |
| By hand | the `tier3` tier | |

### No gate runs `tier3`

Every gate compiles the `tier3` tests, since every test binary holds them, and no gate runs them.
Running it is the operator's call, because a `tier3` run needs a live LLM or desktop session,
and an LLM run is billed and nondeterministic.

### `tier4` runs where a landing's change reaches

A `tier4` test drives a lym verb against real GitHub, so a change in how GitHub answers fails it.
The lower tiers keep their hand-written GitHub answers for every other gate.
The hub sets `gate.tiers.tier4.manual` and `gate.tiers.tier4.diff_only`, and lists `tier4` on the `finalize` key alone.
A `finalize` call then runs it over the impacted set of the diff from the merge base with the parent branch,
so a landing that does not reach a `tier4` test's package runs none.
A change on GitHub's side shows at the next landing that reaches the verb.

### Every gate run takes a slot

Every gate build or test run holds slots of the hub's gate-slot pool,
so the hub never runs more at once than its configured count.
A tier run takes the slots its tier asks for, and the non-tier holders `internal/gateslot`'s doc lists each hold one.
An agent runs a module-wide or `tier2` test only through `lym gate test`, and never as a raw `go` run.
A tagged gate run builds `lym` once and hands it to every package through the `LYM_PREBUILT_LYM` variable.
It builds only when a test it runs may use the binary:
a targeted package's test file imports `internal/testkit/lymbin`, or the kit's own directory is targeted;
a target is a pattern such as `./...`, an import path or absent;
a targeted directory or test file cannot be read or parsed;
or the command takes no targets, so it runs whole.
`lymbin` returns that binary instead of building.
A tagged hub run exports a path named by the binary's content,
and `lym gate test` strips the trace id from `go test`'s environment.
Go keys a cached test result on every variable a test reads.
Bound: a forged value misleads only an ungated raw run, since `lym gate test` sets or strips the variable itself.

## Only `tier3` tests reach an LLM

- A test file that imports `internal/testkit/llmkit` holds only `tier3` tests, or no test at all;
  a file whose tests name a lower tier, or no tier, fails.
- A test file outside `internal/testkit/llmkit` never calls `exec.LookPath` with an LLM binary name,
  as a string literal or a same-file constant;
  it calls `llmkit.Claude`.
- A file under `internal/testkit/llmkit` uses no identifier of `os/exec` but `LookPath`.
  The Testkit import check cannot see that rule.
- Enforced by `cmd/lym/llmtier_test.go`.
- Bound: the guard sees the static shape only.
  Review catches two cases:
  a `tier2` test that drives `lym` into spawning an LLM without calling `llmkit`;
  and a lower-tier test calling an `llmkit` helper of a support file.

## `tier0` tests spawn nothing

- No `gitexec` run function, such as `gitexec.Run` or `RunGit`, and no `exec.Command` or `CommandContext`, appears in a file of `tier0` tests.
  Each banned name is matched whole, so a longer name it only prefixes passes.
  Nor does `hubforge.NewHub`, `hubforge.CopyHub`, `hubforge.SharedHub` or a gitkit spawn.
- The bar holds for a call refused before git starts, such as a `RunGit` that rejects its arguments.
  The scan reads source text and cannot tell a refused call from one that spawns,
  and a test that relies on the refusal would start git at `tier0` unseen the day the refusal stops working.
  Such a test is `tier1`.
- Every `gitkit` export except `gitkit.HermeticGitEnv` counts as a gitkit spawn;
  the set is defined once in `cmd/lym/gitkitspawn_test.go`.
- Any `lymbin.` reference, which builds the `lym` binary, is likewise barred in a file of `tier0` tests.
- Every `tmuxkit` export except `tmuxkit.Main` counts as a tmux spawn and is barred in a file of `tier0` tests.
  The set is defined once in `cmd/lym/tmuxkitspawn_test.go`.
  That covers the `/proc` probes although they spawn nothing.
  The bar costs nothing, because a `tier0` test has no process to probe.
- A file of `tier1` tests referencing a `tmuxkit` spawn fails too; its tests are `tier2` or `tier3`.
  An allowlist entry with a reason admits a `tier1` file that uses only the spawn-free `/proc` probes.
- `time.Sleep(...)` of one second or more in a file of `tier0` tests is flagged unless allowlisted.
- A file's tier is the tier its test functions name, read by `impactset.FileTier`;
  a support file, holding no test function, is not scanned.
- Enforced by `cmd/lym/tierpurity_test.go`.
- Bound: one test binary holds every tier.
  The compiler does not stop a `tier0` test from calling a spawning helper in a support file or a higher tier's file;
  the run-time skip and review hold that line.

## Repository-scanning tests carry `//lym:guard`

- A test that reads repository files outside its own package directory carries `//lym:guard`.
  The marker sits directly above the test's `func Test…` line, the way `//testtiming:keep` sits above a kept test.
- The `card` gate key's guard step runs only the guard tests of the tiers the key lists or they cover.
  A card's break of a cheap repository-wide guard so fails its own gate, before its commit.
  The `batch` key's call after the batch's last card runs every guard test, a higher tier's included.
- A narrowed gate's guard step runs every marked test by name under its file's tier, whatever the impacted set.
  A guard's result depends on files no import edge names.
  It runs a marked test inside the impacted set too when no listed tier is or covers that test's tier.
  The exceptions are a guard test that also carries `//lym:watch`, left out when no changed file concerns it,
  and one that carries `//lym:only` without the call's key.
- A test carrying both markers stacks them as contiguous directive lines directly above its `func Test…` line.
  Either order works.
  `//lym:guard` counts as directly above when only `//testtiming:keep` and other `//lym:` lines lie between.
  `//testtiming:keep` counts as directly above when only `//lym:` lines lie between.
  Two stacked keeps stay an error.
- A test that reads only its own package directory is left unmarked.
  The impacted set selects it whenever that package changes.
- No marked test sits in a file of a tier above `tier1`.
- Whether a scanning test carries the marker is review discipline, not a test.
- Bound: an unmarked scanning test is not run by the round gate or darn's writer gates, so a violation passes those.
  The whole verify catches it at the sites that keep it for a diff touching production code, never on `main`.
  For a tree-scoped darn diff, a site runs its row's key over the trees' targets,
  so such a violation can reach the parent.
  What the hub lists as non-production in `darn.tree_scope` bounds that.

## Slow checks carry `//lym:only`

- A test carrying `//lym:only <key>...` runs only in a `--gate` call whose key the marker names.
  Every other key's call skips it in its listed runs and leaves it out of its guard step.
  A call without `--gate` runs it, so a hand run reaches every test.
- A whole-repository guard of `cmd/lym`, one that carries no `//lym:watch`, names `darn-guards parent-align finalize`.
  So do the tree-sitter link check and the Linux cross-compile.
  Each catches a break and leaves the task gates, where `cmd/lym`'s test binary would otherwise run it on nearly every change.
  The `darn-guards` key runs them in Darn-Write's guard pass, ahead of Code-Review.
  The two landing keys still run them at landing, once over the whole tree or, at a landing `--diff` narrows, through the guard step,
  which runs a watched one only on a change it watches.
  Naming both landing keys lets Finalize carry Parent-Align's pass over an unchanged tree.
- `TestCLIForm_EveryCommand` and `TestOverview_RealFilePassesCheck` name every gate key but `upkeep`, `darn-guards` among them.
  The guard pass reaches them without holding them back at the task gates or at `adopt`.
- A test of `internal/gatecli` that runs over a live farm rig names `parent-align finalize upkeep`.
  Each rig holds a large share of the package's bound on heavy process trees,
  so in a task gate the light tests would queue behind the rigs.
  A break of the farm path stops at landing when the change reaches `internal/gatecli`,
  and otherwise the board tidy's `upkeep` call on the main branch runs the rigs.
  The light farm tests stay at the task gates.
- A landing guard whose rule holds file by file can also run as a gate key's lint step over the files a change touches.
  The step runs in-process and builds no test binary, so the `card` key catches a card's own break before its commit;
  the landing guard stays the backstop over the whole tree.
  The tier guard does so through the `tiers` lint step.
- A check that need not stop a task names `upkeep`:
  the dead-code guard of [PATTERN-test-only-code](PATTERN-test-only-code.md),
  and every test that builds a real .NET project, whatever its package and whether or not it is watched.
  The `upkeep` key's scope `marked` runs only the tests marked for it,
  each under its own file's tier whatever tiers the key lists,
  except that a `manual` tier must be listed by the key or covered by a tier it lists.
  It refuses a call with a marked test of a `manual` tier named in neither way or of a tier the hub does not declare,
  or one that would run none.
  The prime's board-tidy agent runs it on the main branch every `beam.board_tidy_every` landings
  and files a board note per failure: one per dead function, and a bug note for any other test.
- A watched guard that reads a bounded set of files, and a guard of any package but `cmd/lym`, stays at the task gates.
- A marker naming a key `gate.gates` does not hold refuses the gate, naming the test.
- The marker stacks with the other directive lines in any order.
- Bound: a break only a landing check sees fails a task first at Parent-Align, which costs a landing round.
- Bound: dead code lands on `main` and waits for the next upkeep run to become a note.

## Reflective tests carry `//lym:seam`

- A test whose body reflects over a struct's field set carries a `//lym:seam <unit>#<Type>` line.
  The test carries one such line per struct its reflection walks, nested structs included.
  The lines sit in the comment block directly above its `func Test…` line.
- `//lym:seam`, `//lym:guard` and `//testtiming:keep` lines stack there in any order.
- The tier0 scan refuses these:
  an unmarked reflective test it sees;
  a marker whose glyph names no struct;
  and a test reaching `envkit.NilSeams` whose markers miss a struct the `Env` set holds.
- A struct declared outside the module is marked by its import path, such as `//lym:seam time#Time`.
  Such a marker, whose unit's first segment names no worktree directory, is not checked against a declaration.
- Bound: reflection through a non-test helper other than `envkit.NilSeams` is not seen.
- `lym loom validate-plan` reads the markers for `seam-test-unlisted`.

## Narrow tests carry `//lym:watch`

- A test that guards only some files, such as a cross-compile or a fixture build, carries `//lym:watch <pattern>...`.
  `path.Match` matches a pattern holding a `/` against the worktree-relative path, and any other against the base name.
- A `//lym:guard` test whose scan reads a bounded set of files carries the marker too.
  Its patterns cover every file that can change its outcome:
  the files it scans, a package declaring a value it names, and a helper in another file, `scankit` included.
  A recursive walk's patterns reach one directory level below the deepest file it scans today.
- A guard that scans all the Go code of the module, or of `internal/` and `cmd/`, stays unmarked.
  So does one whose inputs no pattern set bounds, such as a link check whose targets come from the link text.
- A narrowed gate runs the test only when a changed file matches a pattern or the test's own file changed.
  A diff-scoped key narrows over its diff, and a `card` key over the diff from the merge base with the parent branch.
- A whole gate always runs it, unless its `//lym:only` marker does not name the gate's key.
- The marker stacks with `//lym:guard`, `//lym:seam` and `//testtiming:keep` lines in any order.
- A misplaced marker, or one with no pattern or a malformed one, refuses the gate.
- Bound: the skip matches by test name, so a test of the same name in another package of the run is skipped too.
- Bound: a file nested deeper than a guard's patterns reach does not run it in a narrowed gate; a whole gate does.

## Time is injectable

- A production interval, timeout or clock that a test would otherwise wait out is a struct field or a parameter.
  It is never a package-level `var`, so tests keep `t.Parallel`.
- Exception: `internal/gitexec`'s remote-attempt bounds and seams stay package-level variables,
  and the tests that replace them run serially.
- Production always passes today's value; the test passes a short one.
- No test in any tier waits out a production duration.
- No test compares a measured real time to a bound a loaded machine can reach.
  A test that proves a call does not wait on something makes that thing outlast a generous deadline, a minute,
  by a release the test controls or a duration far past the deadline.
  Where an outcome already tells the two paths apart, such as an exit code, an error or a pid,
  the test asserts that outcome instead of a time.
- Exception: a cost budget that no outcome can stand in for may compare a measured time to a bound.
  The bound sits far above what load adds to the work it measures, so only a gross regression reaches it.

## Tests run in parallel

- A test calls `t.Parallel` unless it touches process-global state: env, cwd or a shared fixture.
- A comment at the test, or once atop its file, names that state.

## No test skips by design

A skip in a gate log names a missing prerequisite, so every skip is worth reading.
The one exception is the tier selector's own skip:
a tier run skips every test of another tier, with a skip line naming both tiers.

- A test that means something on one OS alone sits in a file only that OS compiles:
  a `_windows` or `_linux` file name, or a `!windows` term in its build constraint.
- A table row or subtest bound to one OS is not generated on another; the loop passes over it before `t.Run`.
- A child-process body is no test function: the package's `TestMain` runs it when its environment variable is set.
- A skip that remains names a prerequisite the host lacks, such as a binary, a privilege or a non-root user.
- Enforcement is review discipline, not a test.

## Tree-sitter links

- Linking tree-sitter slows a test binary's link, so only the packages that call the code index for real may do it.
- `treeSitterAllowedLinks` in `cmd/lym/treesitterlink_integration_test.go` lists those packages, each with its reason.
- The `tier1` guard runs `go list -test -deps` under every tag.
  It fails, naming one import chain, when a test binary outside the list links `github.com/tree-sitter/go-tree-sitter`.
- It also fails when a listed package's test binary does not link it, so the list tracks the tree.
- The chain search and the comparison are in `cmd/lym/treesitterlink_test.go`.

## Tests run through the gate

Running a hub's tests goes through `lym gate test` over the tiers `gate.yaml` declares,
so every run takes its slots, its timeout and its log.

- Tests run only through `lym gate test` over `gate.yaml`'s tiers.
  Two things run outside it: a card `**Verify:**` line and `cmd/testtiming`'s runs in every mode.
- `cmd/testtiming` holds one gate slot in every mode, with its Go flags from `gateslot.HolderEnv` and `LYM_TEST_TIER` from its tags.
  Its `-redundancy` mode runs every test alone under a coverage binary, since coverage counters are process-wide.
- A card `**Verify:**` line runs through the shared `internal/cardverify` runner,
  and `cmd/testtiming` measures outside the gate because its modes measure what a tier run hides.
- A site or stencil names a gate key, never a tier list, scope form, test command or target list.
- Darn's tree-scoped sites add the touched trees' targets to the key's call.
- The shell guard refuses a command with a prefix in `gate.refuse_raw`,
  so an agent's raw test run is steered to the gate.
- The plan gate's `verify-raw-command` finding flags a card `**Verify:**` line that starts with a `gate.refuse_raw` prefix.

## A package stays within its time budget

Each Go test package has a time budget in one tier run of `lym gate test`:
its test binaries' run times summed over the run's commands, builds and cached results left out.

- `gate.package_budget_sec` is the default budget, and 0 turns the check off.
- `gate.package_budget_exempt` lists the packages with a budget of their own, each `{package, budget_sec}`.
  An entry is a ceiling, not a lift: the package still fails past it, so it cannot grow while its tests wait to be cut.
  Both keys are guard keys, so a run's agent never lifts its own package's budget.
- A package the change touches that runs over its budget runs once more alone with the test cache off,
  and the lower of its two times counts.
  Still over, it fails the call with a budget finding that names both times, the budget and its slowest tests.
  The way forward is to cut its tests to fewer, broader ones under [Test economy](#test-economy).
- A re-run on the gate's own machine confirms nothing when other work kept half its CPU time busy just after it,
  since a loaded host slows every test it runs.
  The same load just before it counts too, and is read only when the first run was on that machine.
  A time over the budget from such a re-run passes with a notice, and the run's pass is not carried.
- A package over its budget that the change does not touch passes with a notice,
  so a slow package fails only the change that touches it.
- A whole-tree call of the `finalize` or `adopt` key notices an exempt package that ran within the default,
  and `lym gate report` lists those exemptions, which can go.

## Test economy

The repository keeps few broad tests that catch most breaks, never a test for every corner.
A test exists for a behavior, not for a symbol, and no two tests cover the same behavior.
Enforcement is review discipline, not a test.
The general rules live in `scribe:testing` and `scribe:golang-testing`;
this section keeps what is project-specific, and it wins where it differs from them:
no rule here asks to cover every path, case or edge.

- A broad test drives a module's public surface through many behaviors, branches and refusals,
  and it asserts what each one produces.
  The surface is the exported API, a CLI verb or a file contract.
  An unexported helper is tested through the surface that uses it.
- A case gets a test or a row of its own only when it broke before or guards something critical.
  Critical means a break that lands wrong code, loses data, or corrupts a record or run state.
  Any other case, branch, refusal or key is caught by a broad test or goes untested.
- A missing test for a single case, branch, refusal or key is never a blocking review finding,
  and it is no finding at all unless that case broke before or guards something critical.
  A review may ask to merge narrow tests into a broad one, or to drop a narrow test a broad one already catches.
- A behavior is tested at the lowest tier its real modules run in.
  An in-memory or temp-dir fixture of the module's own state, or a stand-in for something outside the repository,
  keeps it at `tier0`; such a behavior is never tested through a real hub.
  Another module is never faked to lower a tier:
  when the real one spawns, the test takes its tier, per [PATTERN-test-stand-ins](PATTERN-test-stand-ins.md).
- A new test function or file must cover a behavior no existing test covers.
  Otherwise it becomes a row in an existing table-driven test, or an assertion in an existing test of that behavior.
- Many items of one kind (refusals, claims, rows, verbs, keys) are covered by one table-driven or contract-level test.
  They never get one test each, and that test need not hold a row for every item.
- No test pins a stencil's static prose.
  A stencil test may pin only:
  a marker set, a Fill round-trip or a Go-filled marker's position;
  a value Go fills, reads or names, a fragment Go chooses, or a rule across a stencil family.
  Review guards the wording.
- A review fix adds a test only when the finding is a coverage gap:
  a case that broke before or guards something critical, with no test that catches its break.
  For any other finding it corrects the existing test that asserted the wrong thing.
- A redundant test is a finding, as a missing test for a case that broke before or guards something critical is.
  The finding names the existing test that already covers the behavior,
  so it stays grounded and fixable by folding or deleting.
- `go run ./cmd/testtiming -redundancy` writes the per-test coverage report, `docs/benchmarks/test-redundancy.md`.
  A run narrowed with `-pkg` rewrites the header and only its own packages' sections of the existing report,
  so parallel tasks pruning different packages merge cleanly.
  The run judges a candidate over the blocks of its own package's files,
  and adds a "Contained module-wide" column saying whether the candidate is also contained over every block of the module.
  A candidate in it is evidence, not a verdict:
  coverage blocks do not see assertions,
  so a candidate whose assertions differ from its covering tests is kept or folded.
  A prune finding names the covering test from the report,
  and only the removable set may be deleted together:
  deleting a candidate outside it can leave a block uncovered once its partner is gone.
  A candidate that is kept carries `//testtiming:keep <reason>` directly above its `func Test…` line,
  and the reason names what it pins that its covering tests do not (an error message, an output shape, an ordering);
  the report lists it under "Kept".
  A test in the "no coverage" list is outside the report's judgment, not exempt from the rules above.
- The "no coverage" list holds:
  - a test that is skipped, failed or covers nothing of its own package;
  - a test above tier0 with a call the static scan cannot resolve;
  - a test that may run this module's code in another process:
    one that sits in a `tier2` file;
    or one that references `internal/testkit/lymbin`, `os.Executable`, `os.Args[0]` or `exec.Command("go", ...)`.
    The reference counts when it is direct or sits in a followed call.
- Spawning git, using `hubforge` or driving a tmux server through `tmuxkit` does not exclude a test,
  and a tier0 test is always judged.
- The scan does not see a hook, alias or helper a test installs so that git runs module code,
  so the hand check before deleting a candidate also asks whether the candidate makes git run module code.
