# PATTERN-test-speed

Tests stay fast: `tier0` is offline and spawns nothing, no test waits out a production duration,
and tests run in parallel.

## Six tiers

The hub declares its tiers in `gate.yaml`, numbered `tier0` through `tier5`, and `lym gate test --tier <n>` runs one.

| Tier | Needs | Costs |
|---|---|---|
| `tier0` | nothing: offline, no spawn | seconds, runs on every card gate |
| `tier1` | git, a built `lym`, subprocesses; no tmux server and no LLM, which `testmain.Main` checks at the end of the package | tens of seconds, runs in the keys that list it and at a card gate over the packages that hold tier1 tests and where the card edits a test file |
| `tier2` | a real tmux server, no LLM | slower, runs in the keys that list it and by hand |
| `tier3` | a real LLM session or a real desktop session | billed for an LLM, compiled by every gate and run by hand only |
| `tier4` | the network and a real GitHub repository, no LLM | run by Finalize over the packages a landing's change reaches, as `gate.tiers.tier4.diff_only` sets |
| `tier5` | what `tier1` needs, for the tests of a release: a built `lym` installed, updated, probed and served to a peer | run by the production deploy that signs a release before it installs anything, by hand, and by a task key only for a change `gate.tiers.tier5.watch_paths` matches or under `--no-carry` |

- A package builds one test binary that holds every tier's tests, and the tier is chosen at run time.
  `internal/testkit/tiergate` reads `LYM_TEST_TIER`, one tier (`1`) or a range up to a tier (`0-2`),
  and an unset variable selects `tier0`.
- A test of the network module, `lymnet/`, opens with `tiercheck.Require`, which reads the same variable,
  and `internal/testkit/tiergate`'s tests hold the two together.
- Each tier in `gate.yaml` sets `LYM_TEST_TIER` in its `env`, so each test runs in exactly one tier;
  a key that wants two tiers lists both.
- Every `Test`, `Benchmark` and `Fuzz` function opens with `tiergate.Require(t, N)` for its tier,
  or in the network module with `tiercheck.Require(t, N)`.
  `Require` skips the function when the selection does not hold N.
  The functions of one test file name one tier, and no test file holds an `Example` function.
  No test file's build constraint names a tier tag or `integration`, `tmux` or `llm`,
  so every tier compiles the same files;
  a platform term stays (`!windows`).
  A support file, such as one of `TestMain` and helpers, holds no test function and names no tier.
  `cmd/lym/tiertags_test.go` enforces this over the whole tree at landing,
  and the `tiers` lint step over each card's changed test files when the hub lists it on its `card` key.
  Both call `internal/tierlint`'s one check of a file.
  Bound: its `tierTagNames` stops at `tier3`, so a `tier4` or `tier5` tag passes it.
- A `//lym:guard` test names its tier like any other test.
- A test needing two substrates takes the higher tier.
- `tier3` tests, and with them `internal/testkit/llmkit`, compile into every test binary of their package.
- A test that reads `LYM_TEST_TIER` keys the Go test cache on it,
  so each tier's run of an unchanged binary misses the cache once.
- A tier's command hands its packages to `go test` through `{test_targets}`.
  `lym gate test` fills it with the packages holding a test of the tier,
  read from each test's `tiergate.Require`, or `tiercheck.Require` in the network module,
  so a pass starts no test binary without one, and a package's first test of a tier joins with no hand edit.
- A `lym gate test` with no target and every whole tier run cover the network module,
  and `lym gate test ./lymnet/<pkg>` runs one package of it;
  `./...` from the root holds none.

### Gate keys

A gate key in `gate.yaml` names a site's tiers and its scope.
A Go site runs `lym gate test --wait --gate <key>`,
and an agent's card and batch calls carry no `--wait`.
No site spells a tier list, a scope or a test command.
`internal/gateslot`'s doc holds the tier plan, which recipe row reads which key.

| Key | Site | Template scope |
|---|---|---|
| `card` | each Weaver card, through `--card`, then the comment lint, the headroom lint and any lint the hub adds, such as the tier lint | `card` |
| `batch` | each Weaver batch, each tier run failing on a tmux server socket its end-of-package check finds | `card` |
| `weave` | Weaver's plan-level verify | `all` |
| `finalize` | Finalize | `all` |
| `adopt` | `lym adopt check <subject>`, in-process through `gatecli.RunGate` in the subject's worktree | `all` |
| `darn-write`, `code-burler-fix` | darn's writer and the Code-Burler-Fix rows | `own` |
| `harden-burler-fix` | Harden-Burler-Fix's `verify` gate | `diff` |
| `harden-live` | Harden-Burler-Fix's `live` gate: its merge-bar run and its concurrent copies | `diff` |
| `pr-review` | PR-Review's gate over the agent's commits | `diff` |
| `upkeep` | the board-tidy agent of the prime's dobby, on the main branch | `marked` |
| `darn-guards` | Darn-Write's guard pass, each time its verify gate passes, and Weave's guard pass once its implementer is done; a failure goes to the row's cold gate fixer, never to the writer | `marked`, declared by the hub, since the template leaves the key out |
| `release` | the production deploy that signs a release, before it installs anything; a failed call refuses the install and the release | `all`, declared by the hub, since the template leaves the key out |
| By hand | the `tier3` tier | |

### No gate runs `tier3`

Every gate compiles the `tier3` tests, since every test binary holds them.
Running them is the operator's call, because a `tier3` run needs a live LLM or desktop session,
and an LLM run is billed and nondeterministic.

### `tier4` runs where a landing's change reaches

A `tier4` test drives a lym verb against real GitHub, so a change in how GitHub answers fails it.
The lower tiers keep their hand-written GitHub answers for every other gate.
The hub sets `gate.tiers.tier4.manual` and `gate.tiers.tier4.diff_only`, and lists `tier4` on the `finalize` key alone.
A `finalize` call then runs it over the impacted set of the diff from the merge base with the parent branch,
so a landing that does not reach a `tier4` test's package runs none.
A change on GitHub's side shows at the next landing that reaches the verb.

### `tier5` runs at release

`internal/farmlive`'s tests install, update and probe a built `lym` and serve it to a peer.
They matter when a release goes out,
and their package imports `internal/testkit/lymbin`, which puts it in nearly every impacted set.

- The package's tests name `tier5`, bar the contract test against the real Claude Code, which names `tier3`;
  no other package's tests name `tier5`.
- The hub sets `gate.tiers.tier5.manual`,
  and lists `tier5` on the task keys of scope `card`, `diff` and `own` it wants to prove a farm change,
  and on no key of scope `all` but `release`.
- `gate.tiers.tier5.watch_paths` names the farm, release and peer code the tests reach, and the tests themselves.
  A task key's call runs `tier5` whole when the change touches one of those paths, and runs no test of it otherwise.
  A call under `--no-carry` runs it whole on any change.
- The production deploy that signs a release runs `lym gate test --wait --gate release` before it installs anything,
  and installs and signs nothing when the call fails.
- Bound: a change that breaks the farm through a path the patterns miss passes every task gate and Finalize,
  and fails at the next release.

### Every gate run takes a slot

Every gate build or test run holds slots of the hub's gate-slot pool,
so the hub never runs more at once than its configured count.
A tier run takes the slots its tier asks for, and a non-tier holder, as `internal/gateslot`'s doc describes it, holds one.
An agent runs a module-wide or `tier2` test only through `lym gate test`, and never as a raw `go` run.
A gate run of a tier with `prebuilt_lym` set builds `lym` once
and hands it to every package through the `LYM_PREBUILT_LYM` variable.
It builds only when a test it runs may use the binary:

- a targeted package's test file imports `internal/testkit/lymbin`, or the kit's own directory is targeted;
- a target is a pattern such as `./...`, an import path or absent;
- a targeted directory or test file cannot be read or parsed;
- or the command takes no targets, so it runs whole.

`lymbin` returns that binary instead of building.
Such a run in a hub exports a path named by the binary's content,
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

- No `gitexec` run function, such as `gitexec.Run` or `RunGit`,
  and no `exec.Command`, `CommandContext`, `execkit.Command` or `execkit.CommandContext`,
  appears in a file of `tier0` tests.
  Each banned name is matched whole, so a longer name it only prefixes passes.
  Nor does `hubforge.NewHub`, `hubforge.CopyHub`, `hubforge.SharedHub` or a gitkit spawn.
  Nor do the network module's `spawn.Command`, `spawn.Run`, `spawn.Start`,
  `spawn.Output` and `spawn.OutputQuiet`,
  nor its `gitstore.Run`, `gitstore.InitEmpty`, `gitstore.TakePack`,
  `gitstore.CheckOutTree` and `gitstore.VersionLine`.
  Nor do its test starts `farmstart.Run`, `farmstart.StartFarm`,
  `farmstart.StartUnprivilegedFarm` and `farmstart.StartSSHD`.
  `farmstart.Jobs` is allowed there, since a `tier0` test may hand it on and runs no job.
- The bar holds for a call refused before git starts, such as a `RunGit` that rejects its arguments.
  The scan reads source text and cannot tell a refused call from one that spawns,
  and a test that relies on the refusal would start git at `tier0` unseen the day the refusal stops working.
  Such a test is `tier1`.
- Every `gitkit` export except `gitkit.HermeticGitEnv` counts as a gitkit spawn;
  `cmd/lym/gitkitspawn_test.go` defines the set.
- Any `lymbin.` reference, which builds the `lym` binary, is likewise barred in a file of `tier0` tests.
- Every `tmuxkit` export, and `testmain.KillServer`, counts as a tmux spawn and is barred in a file of `tier0` tests.
  `cmd/lym/tmuxkitspawn_test.go` defines the set.
  `testmain`'s entry point and `/proc` probes spawn nothing and are no tmux spawn.
- A file of `tier1` tests referencing a tmux spawn fails too;
  its tests are `tier2` or `tier3`.
  An allowlist entry with a reason admits a `tier1` file that uses only a spawn-free `tmuxkit` export.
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
- A `//lym:guard` or `//lym:only` marker in the network module marks nothing, so a guard over its files lives in lym.
- The `card` gate key's guard step runs only the guard tests of the tiers the key lists or they cover.
  A card that breaks a cheap repository-wide guard so fails its own gate, before its commit.
  The `batch` key's call after the batch's last card runs every guard test, a higher tier's included.
- A narrowed gate's guard step runs every marked test by name under its file's tier, whatever the impacted set,
  since a guard's result depends on files no import edge names.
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
- Bound: the round gate and darn's writer gates do not run an unmarked scanning test, so a violation passes those.
  The whole verify catches it at the sites that keep it for a diff touching production code, never on `main`.
  For a tree-scoped darn diff, a site runs its row's key over the trees' targets,
  so such a violation can reach the parent.
  What the hub lists as non-production in `darn.tree_scope` bounds that.

## Slow checks carry `//lym:only`

- A test carrying `//lym:only <key>...` runs only in a `--gate` call whose key the marker names.
  Every other key's call skips it in its listed runs and leaves it out of its guard step.
  A call without `--gate` runs it, so a hand run reaches every test.
- A whole-repository guard of `cmd/lym`, one that carries no `//lym:watch`, names `darn-guards finalize`.
  So do the tree-sitter link check and the Linux cross-compile.
  Each catches a break and leaves the task gates,
  where `cmd/lym`'s test binary would otherwise run it on nearly every change.
  The `darn-guards` key runs them in the guard pass of Darn-Write and of Weave, ahead of Code-Review.
  The `finalize` key runs them at landing, once over the whole tree
  or, at a landing `--diff` or `--tier0-base` narrows, through the guard step,
  which runs a watched one only on a change it watches.
- `TestCLIForm_EveryCommand` and `TestOverview_RealFilePassesCheck` name every gate key but `upkeep` and `release`,
  `darn-guards` among them.
  The guard pass reaches them without holding them back at the task gates or at `adopt`.
- The file length guard of [PATTERN-file-length](PATTERN-file-length.md) names `card` and `batch` beside `darn-guards finalize`,
  and carries `//lym:watch *.go`.
  A card that takes a file past the cap so fails its own gate, where splitting the file is still the card's work,
  and a card that touches no Go file does not run it.
- A test of `internal/gatecli` that runs over a live farm rig names `finalize` too.
  Each rig holds a large share of the package's bound on heavy process trees,
  so in a task gate the light tests would queue behind the rigs.
  A break of the farm path still stops at landing, and the light farm tests stay at the task gates.
- A landing guard whose rule holds file by file can also run as a gate key's lint step over the files a change touches.
  The step runs in-process and builds no test binary, so the `card` key catches a card's own break before its commit;
  the landing guard stays the backstop over the whole tree.
  The tier guard does so through the `tiers` lint step.
- A check that need not stop a task names `upkeep`:
  the dead-code guard of [PATTERN-test-only-code](PATTERN-test-only-code.md),
  and every test that builds a real .NET project, whatever its package and whether or not it is watched,
  bar one in `tier5`.
  Such a `tier5` .NET test runs at a task key
  whose change touches a `gate.tiers.tier5.watch_paths` path, or under `--no-carry`.
  That is accepted because a farm change must be proved before it lands.
  The dead-code guard names `darn-guards` beside it, so the guard pass runs it once per implementation,
  where a card gate would fail a card whose new function only a later card calls.
- The `upkeep` key's scope `marked` runs only the tests marked for it,
  each under its own file's tier whatever tiers the key lists,
  except that a `manual` tier must be listed by the key or covered by a tier it lists.
  It refuses a call with a marked test of a `manual` tier named in neither way or of a tier the hub does not declare,
  or one that would run none.
  The prime's board-tidy agent runs it on the main branch every `beam.board_tidy_every` landings
  and files a board note per failure: one per dead function, and a bug note for any other test.
- A watched guard that reads a bounded set of files, and a guard of any package but `cmd/lym`, stays at the task gates.
- A marker naming a key `gate.gates` does not hold refuses the gate, naming the test.
- The marker stacks with the other directive lines in any order.
- Bound: a break only a landing check sees fails a task first at Finalize, which costs a landing round.
- Bound: dead code the guard pass's fixer leaves, or a merge from the parent brings in,
  lands on `main` and waits for the next upkeep run to become a note.

## Reflective tests carry `//lym:seam`

- A test whose body reflects over a struct's field set carries a `//lym:seam <unit>#<Type>` line.
  It carries one such line per struct its reflection walks, nested structs included.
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
- A guard that scans all the Go code of the module, or of `internal/` and `cmd/`, stays unmarked,
  bar the file length guard, whose result only a change to a Go file can alter.
  So does one whose inputs no pattern set bounds, such as a link check whose targets come from the link text.
- A narrowed gate runs the test only when a changed file matches a pattern or the test's own file changed.
  A diff-scoped key narrows over its diff, and a `card` key over the diff from the merge base with the parent branch.
- A whole gate always runs it, unless its `//lym:only` marker does not name the gate's key.
- The marker stacks with `//lym:guard`, `//lym:seam` and `//testtiming:keep` lines in any order.
- A misplaced marker, or one with no pattern or a malformed one, refuses the gate.
- Bound: the skip matches by test name, so a test of the same name in another package of the run is skipped too.
- Bound: a file nested deeper than a guard's patterns reach does not run it in a narrowed gate;
  a whole gate does.

## Time is injectable

- A production interval, timeout or clock that a test would otherwise wait out is a struct field or a parameter.
  It is never a package-level `var`, so tests keep `t.Parallel`.
- Exception: `internal/gitexec`'s remote-attempt bounds and seams stay package-level variables,
  and the tests that replace them run serially.
- Production always passes today's value;
  the test passes a short one.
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
- A table row or subtest bound to one OS is not generated on another;
  the loop passes over it before `t.Run`.
- A child-process body is no test function:
  the package's `TestMain` runs it when its environment variable is set.
- A skip that remains names a prerequisite the host lacks, such as a binary, a privilege or a non-root user.
- Enforcement is review discipline, not a test.

## Tree-sitter links

- Linking tree-sitter slows a test binary's link,
  so only the packages that call the code index for real, or read source by its grammar, may do it.
- `treeSitterAllowedLinks` in `cmd/lym/treesitterlink_integration_test.go` lists those packages, each with its reason.
- The `tier1` guard runs `go list -test -deps` under every tag.
  It fails, naming one import chain,
  when a test binary outside the list links `github.com/tree-sitter/go-tree-sitter`.
- It also fails when a listed package's test binary does not link it, so the list tracks the tree.
- The chain search and the comparison are in `cmd/lym/treesitterlink_test.go`.

## Tests run through the gate

Tests run only through `lym gate test` over the tiers `gate.yaml` declares,
so every run takes its slots, its timeout and its log.

- Two things run outside `lym gate test`: a card `**Verify:**` line and `cmd/testtiming`'s runs in every mode.
- `cmd/testtiming` holds one gate slot in every mode,
  with its Go flags from `gateslot.HolderEnv` and `LYM_TEST_TIER` from its tags.
  Its `-redundancy` mode runs every test alone under a coverage binary, since coverage counters are process-wide.
- A card `**Verify:**` line runs through the shared `internal/cardverify` runner,
  and `cmd/testtiming` measures outside the gate because its modes measure what a tier run hides.
- A site or stencil names a gate key, never a tier list, scope form, test command or target list.
- Darn's tree-scoped sites add the touched trees' targets to the key's call.
- The shell guard refuses a command with a prefix in `gate.refuse_raw`,
  so an agent's raw test run is steered to the gate.
- The plan gate's `verify-raw-command` finding flags a card `**Verify:**` line
  that starts with a `gate.refuse_raw` prefix.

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
- A `finalize` call over the whole tree notices an exempt package that ran within the default,
  and `lym gate report` lists those exemptions, which can go.
- The budget is an upper bound in wall seconds on every machine, for a test that hangs.
  Seconds depend on the machine and its load, so the cost baseline below holds a package to what it cost.

## A package holds to its cost baseline

Every test binary that runs through `testmain.Main` prints its cost once its tests have run:
counts of the costly operations its tests made, which do not depend on the machine or its load,
and the CPU time of the binary and the children it waited for,
which depends on the machine but little on its load.
`internal/testkit/costkit` measures it, and `internal/testcost` declares the line and is its sole parser.

- The counts are every git process in the binary's process tree, the processes and tmux servers the kits start,
  and the time its goroutines spend asleep.
  A rise names why a package got slower.
- A test builds every command it starts itself, git's aside, through `execkit`, which counts its process,
  and polls through `pollkit`, which waits in `time.Sleep`, so the sampled sleep time takes the wait in.
  A process the code under test starts outside git, and a timer wait in a `select` or channel receive, go uncounted;
  CPU time is their measure.
  The in-package tests of `internal/proc` keep `os/exec`:
  `execkit` imports `costkit`, which imports `internal/proc`, so they cannot import the kit.
  The network module's tests keep `os/exec` too, since they cannot import the kit.
- On Linux the line also holds the counts the kernel keeps, with no root:
  the bytes and calls of read and write of the binary and every child it reaped,
  and the page faults and context switches of those children.
  The binary is a child subreaper,
  so a daemon a test starts is reaped and counted when it exits before the line is printed.
  The baselines keep these kernel counts and `lym gate report` shows them, and no call is judged against them.
- The hub keeps a baseline of each package's counts per tier, and of its CPU time per tier and machine.
  A passing `finalize` call keeps what its runs measured, and the change's landing sets a missing baseline from it
  and lowers one the package now beats, so a baseline follows its package down and never rises by itself.
  Only a run of a whole package counts: one that skipped tests for what the host lacks, or watched tests, does not.
- A tier with no baseline of a package is judged against that of the lowest tier covering it.
  That tier runs at least the same tests, so its figures are an upper bound.
- A package the change touches that rises past its baseline runs once more,
  and fails the call with a cost finding for the measures past their allowance in its run,
  cut to those the re-run measured past it again where the re-run could measure them.
  The allowance of a count is `gate.package_count_margin`'s share and its own floor.
  That of CPU time is `gate.package_cpu_factor` times its baseline on the same machine,
  plus a second of slack for the noise of a shared host.
  A finding says whether the re-run measured each rise again.
  The sleep time is sampled, so its floor is 6 seconds at a baseline of none
  and grows with the square root of a large baseline.
  An untouched package passes with a notice, and a package with no baseline is judged by its time budget alone.
  Both keys are guard keys.
- A baseline names the landing commit that last lowered its counts, and each machine's CPU time.
  A touched package's cost finding on a branch that lacks such a landing,
  which its parent branch holds, names the commit.
  Its way forward is to merge the parent branch, ahead of cutting tests or stating a rise.
- A cost finding names the machine, landing and day each baseline was measured, and what the newest landing measured,
  so an agent tells its change's share of a rise from what the parent branch already carries.
  With no such figure recorded, it says how the parent branch's session measures one.
- A CPU time still past its allowance in a re-run on the gate's own machine confirms nothing
  when other work kept half that machine's CPU time busy around the re-run.
  It passes with a notice, the run record keeps it apart, and the run's pass is not carried.
- A change that must make a package costlier, such as a new broad test, states why with
  `lym gate baseline raise <package>... --reason <why>`.
  The rise drops the package's baselines and keeps them open for the change's task,
  whose landing sets them again;
  a rise whose task never lands lapses.
  No other step raises a baseline.
- `lym gate report` shows each package's baseline with the rise that set it, its stated rises and its newest cost.
- A task or decision that aims to make a package's tests cheaper states its aim and its result in these counts,
  read from `lym gate report`'s `package_costs`.
  It never states a target in wall seconds, which depend on the machine and its load.

## A package holds to its test count

As [Test economy](#test-economy) says,
a fix or a new case is a row or an assertion of an existing table-driven test or flow.
A new top-level test function comes only when no test of its package covers the area.
The gate holds each Go test package to that by its count of tests.

- A package's count is the top-level test functions and subtest calls of its `_test.go` files.
  A subtest call is a two-argument `Run` call whose second argument is a function literal
  taking one `*testing.T` or `*testing.B`, or whose receiver is such a parameter of an enclosing function.
  `internal/testreach` counts both from the files' text.
  So a table-driven test's loop counts once, however many rows it holds.
- The baseline is the package's count at the merge base with the parent branch,
  so a landing that cuts tests lowers it for every branch that holds the landing.
  A moved or renamed package keeps the count of the test files renamed into it.
- A package the change raises past its baseline fails the tier run with a test count finding,
  in the calls the cost ratchet judges, and the finding names both counts.
  A `card` gate call over uncommitted work that does not name the plan's last card passes the rise with a notice,
  since a later card may delete tests;
  the call over the batch's committed cards judges the count.
- `lym loom lint-limits` makes the same count of the working tree with no test run.
- A change that needs a new top-level test states why with `lym gate baseline raise <package>... --reason <why>`,
  and its change description names the test.
  The rise passes the count in that task's own calls, and on a batch's chain commit, until the task lands.
  The rise also drops the package's cost baselines until the landing sets them again.

## Test economy

The general rule on which tests a change adds, keeps or merges stands in the `scribe:testing` skill.
What lym adds to it, and what a review raises about tests, holds for every repository
and stands once, in the shipped stencil `contracts/stencils/loom/loom-fragment-test-economy.md`.
A brief includes the stencil by name, and a review rubric points at it, so neither restates it.
Review enforces it, and the gate holds its rows-over-new-tests part,
as [A package holds to its test count](#a-package-holds-to-its-test-count) says.
The stencil wins where `scribe:testing` or `scribe:golang-testing` differs from it.
This section keeps only this repository's own parts.

- A behavior is tested at the lowest tier its real modules run in.
  The one exception is the release tests of [`tier5` runs at release](#tier5-runs-at-release),
  which need what `tier1` needs and run in `tier5`.
  An in-memory or temp-dir fixture of the module's own state, or a stand-in for something outside the repository,
  keeps it at `tier0`;
  such a behavior is never tested through a real hub.
  Another module is never faked to lower a tier:
  when the real one spawns, the test takes its tier, per [PATTERN-test-stand-ins](PATTERN-test-stand-ins.md).
- A stencil test may pin only:
  a marker set, a Fill round-trip or a Go-filled marker's position;
  a value Go fills, reads or names, a fragment Go chooses, or a rule across a stencil family.
  Review guards the wording.
- `go run ./cmd/testtiming -redundancy` writes the per-test coverage report, `docs/benchmarks/test-redundancy.md`.
  A run narrowed with `-pkg` rewrites the header and only its own packages' sections of the existing report,
  so parallel tasks pruning different packages merge cleanly.
  The run judges a candidate over the blocks of its own package's files,
  and adds a "Contained module-wide" column
  saying whether the candidate is also contained over every block of the module.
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
    or one that references `internal/testkit/lymbin`, `os.Executable`, `os.Args[0]`,
    or a command of the program `go` that `os/exec` or `execkit` builds.
    The reference counts when it is direct or sits in a followed call.
- Spawning git, using `hubforge` or driving a tmux server through `tmuxkit` does not exclude a test,
  and a tier0 test is always judged.
- The scan does not see a hook, alias or helper a test installs so that git runs module code,
  so the hand check before deleting a candidate also asks whether the candidate makes git run module code.
