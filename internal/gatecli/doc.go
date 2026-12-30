// Package gatecli provides the cobra command tree for `lym gate`.
// Its verb `test` is the sanctioned route for running the hub's test tiers.
// Its verb `status` shows who holds the hub's gate slots, and its verb `report` totals the run records per gate key.
// Its verb `card-verify` runs a plan card's `**Verify:**` line.
// Its verb `red-first` runs the tests the worktree's diff adds or changes on the base's code.
// It reports whether any of them failed there.
// Its verb `baseline raise` states a rise of Go test packages' cost or test count.
// It is the one way for a change past a package's cost baseline, or past its merge base's test count, to land.
// Its verb `timed-host-rule` prints the rule on the `--host` value of the gate calls whose times a run compares.
//
// The module is not standalone-capable.
//
// # Verb
//
// The form is `lym gate test [-C <dir>] [--gate <key> [--diff | --tier0-base <rev>]] [--tier N]... [--upto N] [--card <id>]... [--main-packages] [--base <rev>] [--all] [--guards] [--stop-on-fail] [--no-carry] [--copies N] [--wait] [--restart] [<targets>...] [-- <args>]`.
// `--tier` takes a tier's number, such as 2, or its name as the gate prints it, such as tier2.
// It runs the tiers the hub declares in gate.yaml in ascending tier number.
// It then runs the vet step and the guard step below when they are planned.
// A run that fails does not stop the call: every later tier, vet and guard run still runs,
// so a failure the change under test did not cause hides no later check.
// `--stop-on-fail` ends the call at its first failed run instead, naming the failed run and every run it skipped.
// A run that judged no code stops nothing.
// `--no-carry` treats every tier of the call as a `carry: false` tier.
// A call over an unchanged tree then still runs its tests.
// When a run failed, the call prints the failure report, then closes with one stderr line naming each failed run.
// The line names a vet run as `vet tierN`, a guard run as `guard tierN` and a lint step as `lint <name>`.
//
// `--tier` names a tier and may repeat; the default is tier0, and what the Touched tiers section adds to it.
// A tier another listed tier covers is dropped and named as covered on stderr.
// `--upto N` adds every declared tier numbered 0 through N, skipping a tier marked `manual` unless `--tier` names it,
// so a tier that spends tokens never starts from a range.
// `--tags` is refused, naming `--tier`; a tier's own command sets its build tags.
// The words after `--` fill each tier's `{args}`.
//
// `--gate <key>` runs the tiers and the scope the `gate.gates` key of that name holds.
// It goes with none of `--tier`, `--upto`, `--all` and `--base`.
// A key the config does not hold, an empty tier list and an undeclared tier are refused, naming `lym config gate`.
// In a hub that declares no tier at all, a `--gate` call runs the key's lints and no tier.
// A key of scope `card` takes the `--card` ids and is refused without one.
// A key of scope `all` is the `--all` form, and `diff` is the computed form.
// `--diff` beside a key of scope `all` runs the computed form instead.
// `--diff` with no `--gate`, or beside a key of another scope, is refused.
// `--tier0-base <rev>` beside a key of scope `all` runs tier0 over the impacted set of the diff from `<rev>`,
// and the key's other tiers whole, when tier0 is of the `go` row; else every tier runs whole.
// A landing gate takes it when its merge-in brought parent commits.
// The revision it names is the task's merge base with the parent before that merge.
// A call that narrows any tier records scope form `base` for every listed tier, the tiers that run whole included.
// The narrowed tier is tier0, a tier that sets `gate.tiers.<tier>.diff_only`, or any tier a low-risk change narrows.
// A call that runs every tier whole records `all`.
// `--tier0-base` with no `--gate`, beside `--diff` or beside a key of another scope is refused.
// Under every scoper but `none` a key of scope `all` narrows a tier with `gate.tiers.<tier>.diff_only: true`.
// It runs over the scoper's share of the diff from the merge base with the parent branch.
// On `gateslot.FinalizeGateKey`, a change inside `gate.risk.low_paths` narrows every tier of the key so.
// On every key of scope `all`, one touching `gate.risk.high_paths` narrows none.
// Such a key narrows the tiers of each language of the hub, each through its own scoper.
// A source file of another language that a tier's row cannot place runs a narrowed tier whole.
// A change of inert files alone leaves every tier of the key that carries nothing to run, this one included.
// It runs whole with no parent branch, when the share falls back, under `--no-carry` and when it takes no targets.
// A key of scope `card`, `diff` or `own` runs a `gate.tiers.<tier>.watch_paths` tier only for a change it watches.
// It runs the tier whole when the task's change touches a file a pattern matches, and runs no test of it otherwise.
// A change that cannot be read runs it whole, and a key of scope `all` or explicit targets run it as any other tier.
// Under `--no-carry` or a tier's `carry: false`, a key of scope `card`, `diff` or `own` runs it whole on any change.
// A tier with nothing to run, as the section on a repository with no code says, is the exception.
// A key of scope `marked` runs only the tests marked for it, as the Held tests section says.
// Explicit `<targets>` beside `--gate` replace the key's scope, bar a key of scope `marked`, whose call they narrow.
// Each run record carries the key as `gate_key`.
// A record of a call that picks its tests by hand or runs copies is marked `hand_picked`.
// `--gate` opens no flag combination the manual flags lack, except the key's lint steps.
//
// `--copies N` runs N copies of one tier side by side, each the tier's own command over the same explicit targets.
// It needs `--gate` and explicit targets, the key must name one tier that is not billed,
// and it is refused inside a slot an enclosing gate run holds.
// The call takes one lease of N times the tier's slots, and a count above the pool's slots runs one copy per share held.
// Each copy runs under the tier's own counter, timeout and guards.
// A failed copy is labelled `copy <i>` in the report.
// A copy is a tier run of its own, never a raw test binary, and the green record carries none.
//
// Every run of a tier whose language row takes Go's extras prints one started line.
// Parse it with `gateslot.ParseStartedLines` alone.
// The line counts Go test binaries, so a tier of another language prints none.
//
// Under the `--card` scope form, when no run failed, the verb closes with a stderr line.
// The line names each declared tier that no tier run of the call is or covers, manual tiers included;
// a card gate that runs tier0 is therefore never read as fully green.
// A vet or guard run does not count as running a tier, and an edited tier's run does.
// The line is output only and changes no exit code or record.
//
// A tier run that fails without timing out is rerun once after a delay in three cases.
// The first is a run with no failing test whose output holds a resource-shortage marker and no NuGet restore error.
// The markers are `resource temporarily unavailable`, `failed to create new OS thread` and `cannot fork`.
// The second is a run with no failing test that exits 128 plus a crash signal's number, as a shell reports a crash.
// So is a `vstest` run with no failing test that fails with `Internal CLR error. (0x80131506)` in its output:
// `dotnet test` exits 1 when the runtime of its test host aborts.
// The text of an aborted test run alone is no crash: a stack overflow in the code under test prints it too.
// Bound: a crashed MSBuild worker node ends a run or build with exit 1 and `error MSB4166`, and nothing the node printed.
// That does not tell the runtime's fault from one of a build task, so it is a failed run and gets no rerun.
// A farm run copies a bounded number of a crashed runtime's crash reports into its output, and a stderr line names them.
// The third is a run whose only stops were the memory guard's slice-pressure kills.
// Such a run has no failing test and no failed package but those whose test binary was killed.
// The rerun's result is the tier's.
// The first run's record carries `runner_crash` for a crash; the rerun's record carries `rerun`.
// The record of a run the guard stopped so, the first or the rerun, carries `memory_pressure`.
// Every tier run's record lists the memory guard's kills in it under `guard_kills`, whatever their cause.
// Each entry names the killed test binary, its pid, package directory and test filter.
// It also gives the memory the killed tree held and whether other load drove the kill.
// A call that failed closes with one line saying so when none of its failures judged the code.
// `closingLine` chooses the line, which tells a runtime's crash or a full memory limit from a failing test.
// Bound: one rerun per tier run, and a test that aborts its own runner is reported as a crash, not a failing test.
// The shared build gets the same one rerun after a crash signal, and its rerun's verdict is the build's.
// The budget re-run of the Package time budget section is a run of its own, after the run whose verdict stands.
//
// A tier is one shell command that may hold these placeholders:
// `{targets}`, `{test_targets}`, `{parallel}`, `{args}`, `{filter}`, `{test_timeout}` and `{results_file}`.
// Each target and arg is quoted for the platform shell.
// `{results_file}` renders as the quoted path of the command's JUnit XML file.
// Only a `junit` tier's command holds it.
// `{filter}` renders as `--filter ` and the tier's filter expression, or as nothing when there is none.
// A narrowed dotnet invocation combines the tier's filter with the class terms the scoper chose.
// A project selected whole carries none, nor does one on the testing platform whose framework takes no `--filter`.
// A `--filter` among the words after `--` leaves `{args}`,
// and it replaces the tier's filter in `{filter}`, still ANDed with the class terms.
// It names the tests to run, so a test the tier's filter leaves out, such as an NUnit `[Explicit]` class, runs too.
// The reason is that `dotnet test` refuses a second `--filter`.
// A command without `{filter}` renders no filter whatever terms it is given, and keeps a `--filter` in its `{args}`.
// Planning refuses a `--filter` after `--` for a command that holds a `--filter` of its own.
// That refusal names the tier's `gate.tiers.<tier>.filter` key.
// It also refuses words after `--` that end in `--filter`, which has no expression to take.
// It refuses a nextest filterset after `--` for a command that holds one of its own.
// cargo-nextest would run the union of the two.
// `{test_targets}` stands where the targets reach `go test`.
// It renders each invocation's targets narrowed to the packages that hold a test function the tier runs,
// so a pass starts no test binary that would find no test of its tier.
// A test function opening with `tiergate.Require(t, N)` counts for tier N alone, and any other for every tier.
// A test of the network module opens with `tiercheck.Require(t, N)`, which counts the same way.
// An invocation with no package left runs no command and says so on stderr.
// A run of explicit targets also names there each package directory left out beside those that run.
// Bound: a tier whose `LYM_TEST_TIER` names a range runs the tests of tiers it does not `covers`,
// and a package holding only those is left out.
// Only a tier of the go-packages scope kind has its targets' test files read:
// for any other `{test_targets}` renders every target, and a tier with `prebuilt_lym` always builds.
//
// The command runs in the run directory, the tier's `dir` or the worktree's anchor.
// The environment is this process's, less the strand-name and trace-id variables.
// An inherited `gateslot.PrebuiltLymEnv` is dropped too.
// So is each PATH entry an agent session put there for itself, as `shuttleengines.WithoutSessionPath` tells them.
// A test that hands PATH to a sandbox would otherwise find a program there that the sandbox cannot read.
// `lym gate card-verify` drops them for its line too.
// A value of the `env` config module then replaces an inherited value, save for the account as said below.
// `proc.BuildServerOffEnv` replaces an env module value, and the tier's `env` replaces an env module value.
// The switches that turn off the .NET SDK's workload update check and make its output English replace one too.
// A call lym starts itself in a hub's worktree runs its tiers on the provider account of the worktree's sessions.
// The builds before the tier runs take the same account.
// Without one they run on the account their next launch would take.
// `gateslot.OwnCallEnv` marks such a call, and `RunGate` makes one.
// No account it inherits or the env module names decides that, and a tier's own `env` still does.
// With no account to choose, the call says so and runs its tiers all the same.
// Any other call started on a registered account that has a hub letter keeps it, whatever the env module names.
// Every other call keeps the account it was started with unless the env module names one.
// That covers every call on a machine with no registered account.
// The build red-first runs in the worktree chooses no account, so the env module's value replaces an inherited one there.
// The run record names the account's hub letter as `account_letter`.
// A tier run first prints and logs one line naming each `env` variable the session sets to another value.
// It names the tier's value only, never the session's, which may be a secret.
// A tier with `prebuilt_lym` first builds `lym` inside its slots and timeout, where the worktree root holds `cmd/lym`.
// In a hub's worktree the pool keeps those builds; unchanged source gets one back, but not in a go red-first run.
// The verb then exports `gateslot.PrebuiltLymEnv`.
// A failed run whose binary is gone once its commands end prints and logs `gateslot.PrebuiltLostNoticeLine`.
// Such a run judged no code, which `closingLine` counts, and it stops no `--stop-on-fail` call.
// The tier builds only when a test it runs may use the binary.
// A command that takes no targets runs whole, so it always builds.
// For one that takes targets, that is so when a targeted package's test file imports `internal/testkit/lymbin`.
// It is also so when the kit's own directory is targeted, or when a target is a `...` pattern or no directory.
// The whole set's `./...` therefore builds it, and an invocation with no target does too.
// The Testkit Invariant keeps every other file from importing the kit,
// so a test reaches the binary through no other route.
//
// # Scope
//
// A call takes one scope form:
// explicit `<targets>`, `--all`, `--card <id>`, `--base <rev>` or, with none of them, the computed form.
// Explicit targets replace each run's `{targets}` and run in the `-C` directory, else in the tier's `dir`.
// With `-C` they go in as typed.
// Without it, a path that names nothing in the tier's `dir` is read from the worktree root:
// when it exists there and lies in the tier's `dir`, the run gets it relative to that `dir`, and a stderr line says so.
// A bare Go package directory, as in `internal/x`, gets its `./` form, and a stderr line says so.
// Any other target goes in as typed, bar a path under the `rust` scoper.
// It goes only to the tiers of its language, as the section on them says.
// `--all` sets `{targets}` to the tier's `all_targets`.
// A command holding neither `{targets}` nor `{test_targets}` runs once, whole, under any scope, and says so on stderr.
// Explicit targets that no listed tier's command takes are refused before any slot.
// When every such command holds `{args}`, the refusal also names a filter after `--` as the way to select tests.
// It names too the words after `--` that show a passing test's own output, for a runner that hides it.
// Beside a `--gate` key of scope `marked`, explicit targets instead narrow its guard step.
// The Held tests section says how.
// A stderr line or slot label that names a list of targets or packages names a short list whole.
// A longer one reads as its count and, per directory below the list's common directory, how many lie there,
// so an agent reading the line over a wide scope pays for a few words, not every target.
// The budget re-run line keeps every package in the run log, and the tiers' command lines still carry every target.
// Flag-shape refusals need no config and no hub:
// `--tags`; a `--tier` word that is no number, whose refusal names the number form; a negative `--upto`;
// `-C` without explicit targets; `--gate` beside `--tier`, `--upto`, `--all` or `--base`;
// more than one scope form; and `--main-packages` without `--card`.
// A run agent is a call whose environment names a strand through `agentname.StrandNameEnv`.
// Once the config is loaded, its call is refused in two cases, neither of which refuses an orch's call.
// The first is for a tier whose `gate.tiers.<tier>.tmux` is true, whatever its number:
// `--tier` or a reaching `--upto` lists it, or a `--gate` key does and the call has explicit targets,
// and the call names no package or holds a wildcard;
// a wildcard is `all`, `work` or a word holding `...`, among the targets or the words that open the args after `--`;
// a filter after `--` alone does not open the call.
// The refusal names `lym gate test --tier <n> <package> -- <filter>` as the way forward.
// For a whole run of the tier it names the agent's parent.
// `--host farm` does not open the call:
// tests a passing farm run skipped for what the farm lacks still run on this machine.
// A tier that does not set the key is not refused so, whatever its number.
// The second is on a hub that sets `gate.tiers.tier3.billed` false:
// `--tier` or a reaching `--upto` lists tier3, and the call does not name exactly one test in full.
// Each counter kind says how its runner names one, such as `--filter FullyQualifiedName=<name>` for `vstest`,
// and the refusal names that form.
// A call that passes with no target, `--base` or `--card` runs as `--all` does.
// Its diff scope could leave the named test out.
// On a hub whose tier3 is billed the gate refuses no such call, and the agents' prompts leave the tier to the operator.
// `RefusesRunAgentCall` judges a call's words by the same two rules, so a call written into text is judged early.
// Bound: both read only the call's words,
// so a name that several files or packages share counts as one test.
// A `--gate` key that lists either tier is not refused over its own scope, since `gate.yaml` sets it.
// A key of scope `marked` is never refused, since its targets only narrow the marked tests.
//
// # Scoper
//
// The hub's languages are the ones `gate.languages` lists, in any order, and none of them is the main one.
// A tier's scoper is its `gate.tiers.<tier>.scoper`, or else the one language that list holds.
// It decides what the computed, `--base` and `--card` forms mean for the tier.
// Each language of the listed tiers derives one scope, and a tier gets its own language's targets alone.
// Each changed file counts for the tiers of one language by the first of these rules that fits it:
// an inert file counts for no tier;
// a file that a `gate.tiers.<tier>.input_paths` pattern matches runs that tier whole;
// a file the scoper places, such as any file under a Go package directory, narrows the tiers;
// a source file of another language of the hub is skipped, bar by a row that names no source file, such as `none`;
// and any other file runs the tiers whole.
// A tier left with no file runs nothing, and one whose command takes no targets runs whole when a file is left.
// A `--card` call reads the files its cards name for `input_paths`, and every file of a named symbol's directory.
// A symbol may have no readable directory, such as a C# or Python one.
// It runs whole every tier that declares inputs, bar those of the plan's own row.
// The call skips a member symbol of another language of the hub, bar for a row that names no source file.
// Under `--card` a tier of the `go` row runs the packages that hold the cards' targets instead of these rules,
// so a target in a directory with no Go source gives it none.
// Bound: a test that starts a program of another language, or reads its source, is missed without `input_paths`.
// A tier that names no scoper, but whose counter belongs to another row than the hub's one language, takes no targets.
// It runs whole, and a stderr line names the scoper to set.
// Go's extras, such as nested modules and guard, held and watched tests, act on Go tiers beside any other language.
// Guard tests under the number of a tier of another language are named on stderr as left unrun.
// The go.mod and the guard tests of a call are read in tier0's directory, or the lowest Go tier's when tier0 is none.
// The computed form takes its base per listed tier.
// The base is the newest ancestor of HEAD the green record holds whole-green for the tier.
// Whole-green there means under the tier's current fingerprint, in its own module and in every nested module it covers.
// With no such ancestor, the base is the merge base of HEAD with the parent branch.
// A tier with neither base, such as the prime on `main`, runs whole.
// A dirty worktree reads no record, so it takes the merge base.
// A `--gate` call of `gateslot.FinalizeGateKey` takes the merge base too, never a green ancestor.
// `--base` names one base for every tier.
// `--card`, repeatable, reads the plan and takes the packages of the named cards.
// A package the cards only removed files from, by deleting, moving or renaming, is left out.
// That holds once it holds no .go file.
// A path one named card writes and a named card numbered after it removes is left out once it is gone from disk.
// An id is a card's number or its `N-slug`; an unknown id and a worktree with no plan are refused.
//
// Under the `none` scoper each scoped form is whole, so a tier takes its `all_targets`, and no guard step is planned.
// A tier there runs none of the nested modules that the `go` scoper's paragraph below defines.
// When a whole run or an explicit target reaches one, the call names it on stderr.
// The line names the `gate.tiers.<tier>.scoper` value that runs it.
// A hub that lists `go` gets no such line.
// Under the `go` scoper a computed or `--base` scope is the packages the base-to-working-tree diff impacts.
// A derivation that falls back gives a whole scope and names the reason on stderr.
// A `--gate` key of scope `own` takes the changed packages alone instead.
// A changed embedded file, such as a prompt template, also adds each package whose tests name the variable it fills.
// Its guard step takes the guard tests of the packages that depend on them, and a key of scope `all` runs those packages.
// It reads the change from the parent merge base, whether the derivation narrows or widens to whole.
// An explicit-targets call reads it too.
// It names the changed tests it leaves unrun, as the steps section states.
// It takes the edited tier unless the call takes explicit targets,
// and a `--guards` call over explicit targets names none.
// A change that touches a path a `gate.risk.high_paths` pattern matches widens such a key to the impacted packages,
// and the call says so on stderr.
// A change whose every file a `gate.risk.low_paths` pattern matches narrows a `--gate` key of scope `diff`.
// That key then takes the changed packages alone, and the call says so on stderr.
// That change is the diff from the merge base with the parent branch to the working tree, untracked files included.
// Under the `dotnet`, `python` and `none` scopers scope `own` is scope `diff`.
// A `--card` scope is the cards' packages and, per module, every package whose build or tests reach one of them.
// So a test outside the cards that asserts on what they change runs in the same call;
// a module `go list` cannot list keeps the cards' packages alone, which the call names on stderr.
// With `--main-packages` it also holds every `package main` package of tier0's module.
// Under `--gate card` every listed tier runs the cards' packages alone,
// and the guard step takes only the guard tests of the tiers the listed runs are or cover.
// It says so on stderr, since a `--gate batch` call over the cards runs the dependent packages and every guard test.
// Under `--gate batch` the lowest declared Go tier runs that scope, and so does a tier covering it.
// Each listed tier above it that does not cover it runs the cards' packages alone, with the main packages when asked,
// and the call names it on stderr.
// A tier that runs whole is neither narrowed nor named there.
// The gates that run the whole tree run the slower tests of the dependent packages once per plan.
// A narrower scope runs each listed tier once per module, in that module's directory.
//
// Under the `go` scoper a tier whose command takes targets also covers its nested modules.
// A nested module is one that the go.mod of the tier's module replaces with a directory inside that module.
// A whole run makes the tier's own invocation and then one over `./...` in each such nested module's directory.
// That holds for `--all`, a fallback, a `carry: false` tier and every tier a gate key runs whole.
// Explicit targets without `-C` are split by module.
// A target at or under a nested module's directory runs in that module's directory.
// It may be spelled from the worktree root, from the tier's `dir` or as an absolute path.
// The invocation spells it relative to the module's directory, with a trailing `/...` kept.
// The other targets stay in the tier's own invocation, which is left out when none is left for it.
// A wildcard typed above a nested module, such as `./...`, holds no package of it, as `go` reads it.
// The guard step, `//lym:only` and `--guards` read the root module alone.
// A tier run over explicit targets goes on past a failing invocation, so the named packages of every module run.
// It stops there only under `-failfast`, or when a timeout or a guard ended the invocation.
// Any other tier run stops at its first failing invocation,
// so a failure in the root module leaves the nested ones unrun until it is fixed and the call is run again.
// The failure report names the targets a run left unrun.
// A farm of an earlier build stops at the first failure over explicit targets too, and the report then names the rest.
//
// One slot hold and one `gate.tiers.<tier>.timeout_min` cover every invocation.
// An empty scope, such as a diff of Markdown files only, runs no listed tier's command, bar a tier with `carry: false`:
// each other listed tier passes with zero discovered and takes no slot, and only the guard step runs.
// A tier with `carry: false` runs whole over its `all_targets` under every scope form but explicit targets.
// A tier with nothing to run, as the section on a repository with no code says, is the exception.
// The import graph cannot see everything a narrower run skips, such as `go build ./...`;
// the whole runs at `final` and `landing` cover that.
// A landing gate that a `--tier0-base` call narrows lacks that cover.
// So does a tier that sets `gate.tiers.<tier>.diff_only` or that a low-risk change narrows.
//
// A whole run of a `dotnet`, `python` or `typescript` tier may leave tests under the tier's `dir` out.
// The call then names on stderr those that no target of a declared tier of that language reaches.
// The line gives the `lym config gate` call that adds them to `all_targets`.
// When the longer value would not run, it names that key alone.
// It changes no exit code or record.
//
// A narrowed run of such a tier may leave a changed file without a test.
// The call then names on stderr each changed file for which the tier runs none, a test outside its targets not counted.
// The line also names the call that runs the tier whole.
// That is the `finalize` gate's when it runs the tier whole on every change, and one with `--tier` and `--all` otherwise.
// It changes no exit code or record.
//
// Under the `dotnet` scoper the forms are derived over test projects and their classes.
// A narrowed share runs each selected test project once in the tier's `dir`.
// The project path is `{targets}` and its class terms render into `{filter}`.
// A project selected whole has no class terms.
// Explicit targets run once each too, since `dotnet test` takes one project, and the tier reports them as one run.
// So do the words of `all_targets` in a whole run.
// A value that holds an option goes into one invocation, since an option belongs to the target beside it.
// An option starts with `-`, or is a slash switch such as `/p:Name=value`.
// A derivation that falls back gives its tiers a whole share and prints the reason.
// A `--card` call starts from the cards' seeds for the `dotnet` row.
// A target that names no file or type for it runs the tiers whole, such as a Go symbol in a hub with no Go language.
// When no run of the call reaches a selected project, the call closes with a stderr line per project.
// The line says the pass is not green for that project; it is output only and changes no exit code or record.
// A command or target that names a solution or solution filter reaches the projects that file lists.
// An empty scope is no invocation when nothing testable changed,
// and a tier with `shared_build` runs only its build when no test class is named.
// Any other tier runs whole, so a compile break still fails the gate.
// A key of scope `all` may narrow a tier, by `gate.tiers.<tier>.diff_only` or a low-risk change.
// Such a tier runs not at all instead.
// A compile break is then caught only by a tier that runs whole or has `gate.tiers.<tier>.shared_build`.
// A `--diff` call is the computed form, so it keeps that form's rule and runs such a tier whole.
// A share of that narrowing by a key of scope `all` may select more than one project, one that runs whole included.
// That change counts as one to a shared type, so its tiers stay whole and the call prints why.
// A `--diff` call does not apply this rule.
// Each tier of that narrowing reads its test filter against the selected classes' source.
// The filter is the call's own `--filter`, else `gate.tiers.<tier>.filter`, read only when the command holds `{filter}`.
// A tier whose filter selects none of the classes runs no test, bar the build of a `gate.tiers.<tier>.shared_build` tier,
// and the call prints why.
// A tier whose filter may select any of them runs every selected class.
// The scope plans no guard step and no vet step,
// and a hub none of whose languages takes Go's extras refuses `--guards`, naming its languages.
// A project invocation that carries class terms is partial and writes no green entry.
// A project selected whole carries none, so its invocation is not partial.
// The class closure misses the references the package doc of `internal/dotnetimpact` names;
// the `finalize` gate, which runs whole, catches those.
// A landing gate a `--tier0-base` call narrows is not one of them.
// Nor is a `gate.tiers.<tier>.diff_only` tier or a tier a low-risk change narrows.
//
// Under the `python` scoper the forms are derived over pytest test files.
// A narrowed share runs each tier once in its `dir`.
// Its `{targets}` are the selected test files' paths relative to that `dir`.
// Each tier takes only the files its `all_targets` reach, and a tier left with none is one whose change selects no test.
// A tier whose files would make the command too long for the system runs whole, and the call prints why.
// A derivation that falls back gives its tiers a whole share and prints the reason.
// A change that selects no test file runs a tier with `shared_build` only its build, and any other tier whole.
// A key of scope `all` may narrow a tier, by `gate.tiers.<tier>.diff_only` or a low-risk change.
// Such a tier runs not at all instead of whole.
// A `--card` scope starts the import closure from the cards' seeds for the `python` row:
// a file target seeds that file, and a glyph or `plan:` handle seeds the files of its dotted module.
// A target that seeds neither, such as a Go symbol in a hub none of whose languages is Go, runs the tiers whole.
// The scope plans no guard step and no vet step, as under `dotnet`.
//
// Under the `typescript` scoper the forms are derived over vitest test files.
// Its shares, fallbacks and refusals are those of the `python` scoper.
// A `--card` scope starts the import closure from the files the cards name by path.
//
// Under the `rust` scoper the forms are derived over the crates of the Cargo workspace `cargo metadata` reports.
// A share holds the members owning a changed file and every member depending on one of them.
// A changed member manifest also selects the members it depends on, since it may turn on their features.
// It selects too the members that use a crate outside the workspace that one of these uses.
// A change inside such a crate that lies in a member also selects the members that use the crate.
// A narrowed share runs each tier once in its `dir`, its `{targets}` one `--package=<name>@<version>` word per crate.
// A derivation that falls back gives its tiers a whole share and prints the reason.
// A `--card` scope starts from the files the cards name by path.
// Each explicit target that is a path becomes the words of the crates that own it or a path below it.
// A path that names no crate refuses the call.
// The scope plans no guard step and no vet step, as under `dotnet`.
//
// Once the config is loaded, planning refuses these before any slot, naming `lym config gate`:
// words after `--` for a tier whose command lacks `{args}`;
// explicit targets no listed tier's command takes, bar beside a `--gate` key of scope `marked`;
// an undeclared tier; a hub with no `tier0`, naming `gate.tiers.tier0` in full;
// a `--filter` after `--` for a command that holds a `--filter` of its own and no `{filter}`;
// a `covers` entry naming an undeclared tier; and a guard group whose tier the hub does not declare.
// Every such refusal but the `tier0` one closes with a clause for a session that is not the prime:
// it takes none of the steps, reports status: FAILED and leaves them to the orch.
// A hub with no tier at all meets the `tier0` refusal too.
// That refusal names the `lym config gate --set` command that declares the tier.
// It sends a session that is not the prime to its parent, reporting status: FAILED and naming `gate.tiers.tier0`.
// Such a session runs no test any other way.
//
// # A repository with no code
//
// A repository that holds no code of a tier's language yet has nothing for that tier to test,
// and a runner such as `go vet ./...` fails there.
// A tier whose command takes targets then runs no command and no shared build, a tier with `carry: false` included.
// It passes with a stderr line that says so.
// A code file is told by the extensions of the tier's language row, and a row with no source extension never applies.
// Both the working tree, untracked files included, and the commit the change starts from must hold none.
// That commit is `--base`'s, else the merge base with the parent branch, else HEAD.
// So the call that tests the removal of the last code file still runs its tiers, and fails where the runner does.
// These run as in any other repository, bar that a hub of several languages skips such a tier under explicit targets:
// explicit targets, a key of scope `marked`, a `--card` scope that names packages, and a command that takes no targets.
//
// A hub that takes Go's extras also judges each run directory of a whole run on its own.
// Take a `./...` invocation where the pattern matches no package under the tier's build tags:
// it runs nothing and prints a stderr line that says so, while the tier's other invocations still run.
// A tier left with no invocation passes as in a repository with no code.
// The invocation runs as usual in two cases:
// the change since the commit above removed or altered a Go file there that the pattern could have matched,
// or it altered a `go.mod` or `go.work` there while that commit held such a file.
// It runs too when the packages or that commit cannot be read.
// So does one of a call whose words after `--` set build tags, such as `-tags` or `-race`.
// Explicit targets and narrowed shares are never dropped.
// Bound: a command that takes targets and is of another language still runs where its runner matches nothing.
// Bound: the listings show no ignored file and nothing inside a git submodule,
// so a repository whose only code stands there passes such a tier.
// Bound: a file under a directory named like one of the row's fixture directories is no code file.
// Code only there passes such a tier.
// A tier that names no scoper, but whose counter belongs to another row than the hub's one language, still runs.
// Bound: only a `go` card scope names packages here.
// Under another scoper a `--card` call can pass when the source its card names was not written.
// Bound: with no parent branch, a removal that is already committed is not seen.
//
// # Inert paths
//
// A hub's `gate.inert_paths` lists the patterns of files no test reads.
// A file a pattern matches is no inert file when a test may read it, which two things tell.
// One is its place: a word of its directory's path opens with `test`, and only patterns without a slash match it.
// The other is the code of the hub's languages, which may name it by a string literal or a `//go:embed` pattern.
// Such a literal, as in `include_str!`, holds the file's path from the code file's directory.
// One that holds a slash may hold the path from any directory above the code file too.
// Under the `go` and `none` scopers a computed or `--base` scope gets the empty scope when its diff is inert-only.
// A diff is inert-only when it matches only inert paths, untracked files included;
// an empty diff is not inert-only, and a read error holds the diff not inert.
// Under `dotnet` and `python` the derived scope leaves inert paths out.
// Under every scoper a `--gate` key of scope `all` checks the diff from the merge base with the parent branch,
// so the Finalize gate of an inert-only change runs no tier.
// A `--card` scope is not narrowed by `gate.inert_paths`.
// A whole invocation of a tier that carries is carried over inert-only history.
// This holds when the newest whole entry of an ancestor has an inert-only diff to the working tree;
// the entry is taken under the tier's fingerprint and module, and a whole entry is written for the current tree.
// The carry runs only on a clean tree, and the inert list is part of the fingerprint.
// A `--gate` call of `gateslot.FinalizeGateKey` takes such a carry only from an entry a run passed on its tree.
// So a parent that moved by inert files alone reruns no carried tier the landing gate passed before the move.
// On its own tree such a call reuses only a pass of that tree, or of a tree the format step turned into it.
// The record marks an entry a run on its tree passed as `ran_on_tree`, and such a call reuses only those,
// so it skips the entry a carry writes for the current tree.
// Bound: a test that reads an inert file in another way is skipped when only that file changes.
// Such a file is one named by a path put together at run time, or by a project file alone.
// So is one named by its bare file name from another directory than the code file's.
//
// # Build step
//
// A build step declares a shell command that `shared_build: true` tiers depend on.
// A tier's step is its own `gate.tiers.<tier>.build`, or else its language's `gate.languages.<language>.build`.
// Steps with one command and one directory are one build, which runs once per call here, whichever tiers declare it.
// The first such tier in plan order whose run takes slots runs its build inside its slots, before its own command.
// A call whose opted-in tiers are all carried or empty runs no build; a `carry: false` tier runs it before its command.
// A `shared_build` tier with no invocation takes its slots only to run the build,
// so a compile break still fails the gate.
// A tier with nothing to test, in a repository with no code or with no package in any run directory, runs no build.
// The command runs in the build's `dir` with the call's environment plus the build's `env`.
// The words after `--` never reach it.
// The build's own `timeout_min` counts from the hold.
// A timeout kills the tree, exits 1 and prints `gateslot.BuildTimeoutLine`.
// The build writes a run record with `build` true and scope form `build`, and prints `gateslot.BuildSummaryLine`.
// A failed build is a failed run counted before its tier, and every tier that opts into it from there on runs no command:
// its record has outcome failed, the build's exit code and `blocked_by` the build's log.
// Tiers that do not opt in, and tiers with another build, still run.
// Messages name a language's build `build of <language>`, and one a tier declares `build of tier<N>`.
// A build whose shell could not start ran no build, so the next opted-in tier runs it before its command.
// That holds after a budget re-run on this machine that such a refusal left unmeasured.
// `lym gate report` totals build records apart, in `build_runs` and `build_seconds`.
// Bound: a `shared_build` tier whose command lacks `--no-build` builds again inside its own run; lym does not read it.
//
// A `dotnet test --no-build` run of a project the build leaves out would test the binaries of some earlier build.
// So would one in another build configuration than the build's.
// The run of such a project fails without starting, and the line names the way forward, such as a `dotnet sln add` call.
// A tier run that names such a project stays on this machine, so it fails the same way whatever the call's host.
// A solution or solution filter among the targets is judged by the C# test projects it lists.
// A build takes the projects that its command names or that a solution or solution filter named there builds.
// A command that names none builds the solution or project file of its `dir`.
// A build also takes what such a project references, directly or through others.
// Bound: a reference through a property such as `$(SolutionDir)` counts for every project whose path ends as it does.
// One that is a property alone counts for every project, so no project is then told to be left out.
// Bound: this is judged only for a build command made of `dotnet` calls that name what they build.
// A script, a `dotnet run`, a `.proj` file, a shell variable, a pipe or a quoted space leaves every project unjudged.
// Bound: a project whose build files set a configuration or an output path is tested in whatever configuration.
//
// A `shared_build` tier run sent to the farm runs the build there as its first command.
// The run names the call's id with a digest of the build's command and directory as the build's key.
// The farm keeps the tree as a passing build left it under that key.
// A later farm run of the call with that build, a budget re-run included, starts from that tree and skips the build,
// so the farm runs each build once per call, and that run's log says it reused the build.
// A kept build is a cache item of the farm, so once a trim drops it the call's next farm run builds again.
// The build runs in the build's `dir` in the farm's tree, with the build's `env` over the run's environment,
// and the build's `timeout_min` adds to the tier's bound.
// The build also gets the call's own value of each variable the tier's `env` sets and of `GOFLAGS`,
// so it builds as a local build does, and the build's own `env` wins over them.
// A variable the call's environment lacks keeps the tier's value, since a sent entry cannot unset it.
// A build that fails there fails that tier run with the build's exit code; it writes no build record and blocks no tier.
// The farm's result names no command that ended the run,
// so a farm build's timeout reads as the tier outliving its summed bound,
// and a build killed by a crash signal with no failing test reads as a crash of the tier's test runner.
// Bound: each farm machine keeps its own builds, so a call whose tiers go to two farm machines builds once on each.
// Bound: a later farm run starts from the build as the run that built it made it.
// That build got that run's tier `env` for each variable the env sets and neither the call nor the build's `env` sets.
// It ran under that run's own directory, so output that records the tree's absolute path names that run's path.
// Bound: the farm record of the run that built counts the build in its `wall`, while a local record does not,
// so the machine choice weighs that farm run with its build against a local run without it.
// A run of the build alone, whose scope selected no test class, stays on this machine.
// A tier rerun on this machine after its farm attempt runs its build first, unless the call already ran it.
// A `vstest` farm run sends back TRX files for its skip reasons, and a line names the skips whose reasons it lacks.
//
// # Hub resolution
//
// A call may be made from any directory inside a worktree, a nested module included.
// Every verb acts on code, so a directory in a records worktree resolves to the code worktree it pairs with.
// Inside a hub the config is the hub's, this machine's override included.
// An absent gate.yaml, an invalid one and a hub with no tier are refused with a way forward.
// A present config that does not load also closes the call's stderr with the line of `gateslot.CauseConfigRefused`,
// so a site reads the call as one that ran no test.
// The call loads the config once, at its start: its slot waits keep the limits of that load when a later read fails.
// A plain git worktree of a hub's repository, made outside the hub, takes that hub's config, slots and run records.
// Its tiers run there over explicit targets only, on this machine, with no green record; another scope form is refused.
// Elsewhere outside every hub, in a git worktree whose hub carries no board, the run is unslotted on its own gate.yaml.
// With none, or in no git worktree, the call is refused naming `lym config gate`.
//
// # Slots
//
// A tier first takes the slots it asks for, under a holder that names the tier.
// It releases them before the next tier.
// A farm attempt takes a farm lease of its own in place of the local slots,
// and its one local rerun takes a local lease of its own.
// The wait of a call that runs in this process has no cap and ends when the slots free.
// An interrupt cancels the wait and exits 128 plus the signal number.
// A tier with `slots: all` holds every slot and waits behind the pool's drain.
// The holder carries the call's slot priority, read once before the first tier.
// A call whose worktree's run holds a live parent lock of the hub waits first.
// A `card` or `batch` call waits next, and every other call last.
// A parent lock store that cannot be read is logged and reads as no lock held.
// Bound: no timeout caps a tier's hold of its slots as a whole.
// The hold spans the tier's build step when the tier opts into it and is the first of the call to run it.
// When that build crashed, the hold also spans its one rerun after the rerun delay.
// Each build run is under the build's own `timeout_min`.
// It goes on through the tier's attempt, its one rerun after the rerun delay and its budget re-run.
// Each of the three runs under its own `gate.tiers.<tier>.timeout_min`.
// The build step takes no slots of its own.
// Outside a hub the tiers run unslotted.
//
// `lym gate status` reads the pool of the hub that contains the working directory and changes nothing.
// It answers an ok envelope with `in_hub`, the pool's `slots` count, `draining`, `held`, `waits` and `farm`.
// `held` has one entry per held slot, oldest first, each with its `host`, which is this machine's name.
// `waits` has one entry per live wait record of the worktree, each with its `host`:
// the farm's machine for a run queued on the farm, else this machine's name.
// `queued_seconds_last_hour` adds up how long the hub's ended runs waited for slots in the last hour.
// It counts the waits on this machine and on farms.
// Outside every hub it answers `in_hub: false` and nothing held.
//
// # Inheritance
//
// The slot variable gateslot.InheritEnv may name a held slot of the pool.
// The slot counts only when the pid in its holder record is the call's own process or an ancestor of it.
// The run then goes inside that slot without acquiring,
// so a verify command that calls `lym gate test` cannot deadlock.
// A slot another process now holds is not inherited,
// so a process that outlived the run which set the variable takes a slot of its own.
// Bound: a forged variable naming a slot an ancestor holds runs unslotted inside that holder's slot.
// The standing agent deny refuses an agent command that names the variable.
// An operator shell or a script that hides the name is outside the bound.
//
// The prebuilt-binary variable is set or stripped on every path,
// so a forged value never reaches a gated run and can mislead only an ungated raw run.
//
// # Timeouts
//
// The tier's `gate.tiers.<tier>.timeout_min` bounds the prebuild and every invocation of its command.
// It counts once the tier's slots are held.
// A tier that outlives it has its process tree killed, fails with exit code 1 and prints `gateslot.TierTimeoutLine`.
// The tree is what the Child lifetime section says the verb kills.
// The log and the failure report then name the tests that started and never finished, at most a few per package.
// Bound: only a `go-json` tier reports when a test starts, so a tier of any other counter names none.
// The bound counts only the time the host was awake.
// A tier the host suspended or hibernated through therefore keeps the time left on it.
// A build's `timeout_min` counts the same way.
// The work before the first tier is bounded by a ceiling;
// a step that outlives it fails naming the step, and the way forward is to run the same command again.
//
// # Stray files
//
// A file new after a tier run fails the run with exit 1, a failing run keeping its own code.
// A line names the stray files.
// A `--copies` run is listed once around all its copies.
//
// # Lint steps
//
// A `--gate` key's `lints` run in order after an uncancelled call's tier, vet and guard runs, untracked files included.
// The lints are `comments`, `pattern` and `tiers`.
// `comments` reads the source files of the hub's language that takes Go's gate extras.
// On a hub with no such language a key listing it prints a line saying it read no file.
// `comments` and `pattern` lint from the darn gate's base.
// That is the merge base with the merge record's parent tip or the parent branch.
// Outside a hub or with no parent they lint from HEAD, and a merge base that cannot be read prints a line saying so.
// Their way forward names the `lym loom lint-<name>` call with that base.
// So does a key's line saying it linted no `comments`.
// A step that finds something or cannot run is a failed run `lint <name>`, exiting 1 when no earlier run failed;
// its findings go into the failure report, and a call with manual flags runs none.
// Bound: `tiers` lints only changes since HEAD.
//
// # Failure report
//
// A call with a failed run, a halted call included, prints the failure report to stderr before its closing line,
// so one read of the call's result shows every failure.
// It opens with `gate test: failure report, every failure of this call:`.
// It names each failed run in plan order, lint steps last, with its outcome and log path.
// A run on the farm also names the farm machine and `--host farm`, which repeats the run there.
// Under a run each failure follows: a failed test as its package and test path, a package that failed outside any test,
// and a lint finding as its `file:line`, each with the lines it printed.
// A call whose own targets and words select no test is listed there as a failed run too.
// A run that read no test and printed no line the report reads lists its log's distinct error lines instead.
// Each such line comes with the places the compiler printed under it.
// A `vstest` run that read no failed test lists its build errors and the error lines of its last invocation.
// One that read some lists the build errors after them, and the last invocation's error lines when that ran no test.
// Only the last few are listed when there are many.
// After its failures a run of a `go-json` tier names what they kept from running:
// each package with a failed test whose test binary ended early, as on a panic,
// and the targets of each invocation that did not run to its end.
// A run whose command or args hold `-failfast` names neither, and says only that the rest of it did not run.
// A farm run does not tell which invocation failed, so it names those of every invocation but the first.
// Each failure shows all of them while every failure shown whole fits the report's bound, else only its first few;
// a line then counts the lines it does not show and points at the log.
// The report holds a bounded number of lines and names the lines each run lost.
// It points at the logs, or at the standalone lint verb for a lint step, and closes with the files the change touches.
// They are the diff from the merge base with the pair's parent branch;
// outside a hub or without a parent they are the diff from HEAD.
//
// # Trimpath
//
// A hub's tiers set `-trimpath` in their GOFLAGS so a fresh worktree reuses the build cache.
// Under it `runtime.Caller` reports module-relative file paths,
// so a test that locates its repository from one fails, though a raw `go test` passes.
// When a tier's last GOFLAGS entry enables it, the verb prints a line naming the tier and its GOFLAGS value.
// The line gives the way forward, locating the repository from the working directory or `go.mod`.
// The line opens the tier's log and goes to stderr just before the tier's summary line.
// Only a tier whose language row takes Go's extras gets the line, though every tier gets the flag.
//
// # Test result cache
//
// A tier command runs with `gateslot.TestCacheOffFlag`, `-count=1`, first in its GOFLAGS,
// so `go test` keeps no test result cache and the green record carries a pass over an unchanged tree.
// A tier with `gate.tiers.<tier>.test_cache` true runs with `gateslot.TierCacheKeyFlag` first instead.
// `go test` then reuses a package's result while its test binary and flags are unchanged,
// and the files and environment variables its tests read are too; it also skips linking that binary.
// The flag differs per tier, so tiers that share a test binary keep separate cache entries.
// A run that must start its tests runs with `-count=1` all the same.
// That is a run of a tier with `gate.tiers.<tier>.carry` false or `gate.tiers.<tier>.manual` true, or of the billed tier.
// So is every run of a --no-carry or --copies call, guard steps included.
// So is every run of a call whose gate key sets `gate.gates.<key>.reuse` to false.
// A slot holder's child inherits a GOFLAGS that opens with `-count=1`.
// So a caching run of a tier whose `gate.tiers.<tier>.env` sets no GOFLAGS drops each `-count=1` that opens the value,
// and a gate call from a card's `**Verify:**` line or a drift step caches too.
// Any other `-count` in GOFLAGS, the tier env's own included, or one in the words after `--`, still wins.
//
// A tier that `gate.tiers.<tier>.covers` a caching tier runs that tier's tests in their own cache entry.
// The split looks at the packages its `{test_targets}` keeps and at the tiers the run executes.
// A package whose tests belong to one covered caching tier alone runs first under that tier's own command and env.
// The exception is a split that would leave the tier's own command no package.
// `go test` then reuses the result a run of the covered tier kept, and the tier's own command takes the other packages.
// A test function without `tiergate.Require`, or `tiercheck.Require` in the network module, counts for every tier,
// so its package stays with the tier's own command.
// The split needs a covered command that takes targets and `{args}`, and the same counter as the tier.
// A run that must start its tests splits off nothing, nor does a run on the farm, whose commands share one env.
// An invocation whose packages would all go to covered tiers runs unsplit under the tier's own command.
// Anything else that command runs, such as a `go vet` step, then still runs over those packages.
//
// # Child lifetime
//
// A tier's shell ends when the verb dies, a hard kill included.
// On a terminating signal, including one sent to the verb's own group, the verb kills the shell's whole tree.
// It releases its slots and exits with 128 plus the signal number.
// Bound: where the shell runs in no scope of its own, the parent-death signal reaches the shell alone,
// so a command the shell forks rather than replaces outlives a hard kill of the verb there;
// a tier command that must die with it starts with `exec`.
//
// A tier's or the build's shell that exits ends its run with its own exit code.
// This holds even while a leftover, such as an MSBuild worker node a crashed `dotnet` left, holds its output pipe.
// After a bounded delay the verb kills every process left in the shell's scope, and what is left of its process group.
// Every shell gets an environment entry of its own, `LYM_GATE_CHILD_<pid>_<token>_<n>=1`, inherited by what it starts.
// The token is random per gate process, since a gate in another PID namespace may share its pid.
// The verb then also kills every process carrying that entry.
// A leftover in a session of its own, such as a test host, therefore dies too.
// The same holds for a shell a timeout, a terminating signal or a memory kill ended.
// Bound: with no scope of the shell's own, a process outside the group with no readable environment escapes that kill;
// on Windows the shell's kill-on-close job ends its tree instead.
//
// The `go list` that expands a tier's package pattern sets `GOTOOLCHAIN=local` and appends `-mod=readonly` to GOFLAGS,
// so the worktree's go.mod picks no other Go release and the listing rewrites neither go.mod nor go.sum.
//
// A tier's or the build's shell runs at a low CPU priority.
// So do the `go build` of a prebuilt `lym` and the `go list` that expands a tier's package pattern.
// On Unix the verb sets the nice value of each one's process group to 10 once it runs,
// and every process it starts inherits it; a group already at a higher nice value keeps it.
// On Windows each starts in the below-normal priority class.
// The verb itself keeps its own priority.
// A nice value orders processes only against the others of their own cgroup.
// Sibling cgroups share a busy CPU by their `cpu.weight`, whatever the nice values inside them.
// So on Linux a tier's or the build's shell also runs in a transient scope of its own.
// The scope's `cpu.weight` is 1 against the default of 100.
// A program in another cgroup, such as a desktop application, then wins the CPU over the run.
// The build's shell has no cap of its own, and neither has a tier's shell with no `gate.tiers.<tier>.memory_mb`.
// Such a shell's scope takes the `memory.max` and `memory.swap.max` of the cgroup the verb runs in.
// A cap on the session that started the verb therefore still holds the shell.
// A kernel kill at that carried cap prints a line naming the shell and the session's cap.
// It fails the tier, which is never rerun; the build's exit code alone still decides the build.
// A shell that does not start in its scope is a refusal naming the scope and its way forward.
// The shell runs in the verb's cgroup, at the nice value alone, where the user manager cannot cap a scope's memory.
// It does so too when the shell's environment names neither `DBUS_SESSION_BUS_ADDRESS` nor `XDG_RUNTIME_DIR`.
// So it does when the verb's cgroup sets no `memory.max` and no scope starts with the shell's environment.
// Bound: the `go build` of a prebuilt `lym` and the `go list` that expands a tier's pattern stay in the verb's cgroup.
// Bound: the other `go list` runs of a call, such as those that derive its scope, keep the verb's priority.
// On Unix every shell starts under a soft core file size limit of 1 byte, or a lower hard limit.
// Under the 1-byte limit no child, even one a test ends with SIGABRT, leaves a core dump or wakes a crash handler.
// The hard limit stays, so a child may still raise its soft limit up to it.
// Bound: a process that leaves its process group before the verb lowers the priority keeps its own.
//
// # CPU watchdog
//
// The verb runs a CPU watchdog over each tier's command unless `gaterun.WatchdogApplies` turns it off.
//
// # Memory guard
//
// The tier's log and failure report carry the line of each kill.
// A tier whose only stops were slice-pressure kills, and that failed nothing else, is rerun once;
// after any other guard kill the tier is never rerun.
// A kill at a tier's `gate.tiers.<tier>.memory_mb` fails the run, and the tier is never rerun.
// A command that cannot be started under the cap is a refusal naming the cap and its way forward.
//
// # Process cap
//
// A tier that trips the process cap fails with a line naming the cap and the way forward,
// and is never rerun as a resource shortage.
//
// # Detached run
//
// `lym gate run-detached <run-dir>` is a hidden internal-audience verb: it runs a gate call that outlasts its caller.
// A run lives in `gateslot.WaitDir(anchor)/detach/<key>/<run id>`, under the never-tracked gate directory,
// and its directory holds the request, lease, process claim, tree identity, phase, line, exit and output files.
// The lease is the latest deadline any call wrote, and only an explicit expiry moves it earlier.
//
// Before it runs anything, the runner refuses a directory with no live lease or a missing or malformed request.
// It also refuses a verb it does not run and a claimed run.
// Each refusal names `lym gate test` and `lym gate card-verify` as the way forward.
// One runner alone claims a run, in `process.json`.
// Bound: a direct call reaches only a directory a front made and refuses one its runner claimed,
// so a hand-written lease lets one run start, which ends at that lease.
//
// The runner runs the request as a `--wait` call does,
// and reports the tier it waits for or runs to `phase.json`.
// It cancels the call once the lease lapses or a terminating signal arrives.
// It kills its tiers and releases its slots as a signal does, and its records carry the abandoned mark.
// A call that ended on its own writes its own code to `exit.json`.
// A lease that lapsed while the call ran appends an abandoned line to `stderr` and writes code 1 and the abandoned mark.
// A lease that lapsed after the call returned abandons nothing.
//
// Each capped call that starts or joins a run records its own wait under the run directory:
// its strand, its start, its deadline and, once it returns, its end.
// `CallWaitsIn` reads one strand's waits, the time it spent waiting on gate calls.
// A wait with no end runs until the earlier of now and the call's deadline.
//
// # Capped call
//
// A `lym gate test` call without `--wait` from an agent strand is capped:
// it starts or joins a detached runner and waits for the run's result up to the caller role's keep-warm cap,
// so a run that outlasts the cap keeps the agent's prompt cache warm instead of blocking one long call.
// A call is not capped when it gives `--wait` or when `agentname.StrandNameEnv` is empty.
// A call is also not capped in no git worktree, at a resolver cap of zero or inside a slot an enclosing gate run holds.
// Nor is a run agent's `--tier` or `--upto` call that is refused, or made while the gate config does not load.
// An uncapped call runs in this process; `RunGate` and every call a verify or card-verify line makes are among them.
// Bound: the strand is read from the caller's environment,
// so a forged or absent strand chooses only how long a call blocks, never what runs or its verdict.
//
// A call's key is a hash of the verb, the resolved run directory and the call's words.
// A call from a fixer strand adds its strand name to the hashed words,
// so a fixer's own gate call never joins the run waiting on it and two fixer strands never share one.
// The front joins the key's current run when it is joinable, else starts a fresh one.
// A run is joinable while its lease holds, no front printed its result, and it ended unabandoned or has a live runner.
// A running run whose `tree.json` differs from HEAD's tree and the sorted dirty paths is joined, so no edit drops it:
// the going answer carries `tree_changed: true` and names `--restart`, and the replay prints a stderr line saying so.
// An ended run is joined only over the tree its `tree.json` records, so a call over a changed tree starts a fresh one.
// `--restart` supersedes such a run alone; a fresh run expires its lease, so a live runner of it ends at its next read.
// The front launches `lym gate run-detached <run dir>` detached with the strand name dropped.
// The teardown of a pair ends a runner started in that pair.
// A launch that fails, or a runner that ends or does not claim in time, is a failed start:
// the front exits 1 with a way forward of running the same command again, then with `--wait`.
// A signal ends the front alone with 128 plus the signal number while the runner goes on.
//
// A result without the abandoned mark is printed: `stdout`, then `stderr`.
// A `stdout` past the replay's size bound is named on stderr with its size.
// Its last line is printed when it is a JSON envelope, so the answer reads as one tool result.
// The call exits with the recorded code; a recorded 75 exits 1 after a stderr line saying the code was a test's own.
// A passed cap, and a result with the abandoned mark, answer ok with `done: false` and the phase from `phase.json`.
// The answer carries a message to run the same command again in a turn that does nothing else.
// While the run waits for its slots it also carries `slot_free: false` with each holder's worktree, site and tier.
// A run waiting for a farm's slots carries `slot_free: false` and `farm`, that machine's name, with no holder.
// While a tier's command prints nothing for long, it carries `quiet`, the line naming what the tier still runs.
// The exit code is SlotBusyExit.
//
// A call with `--gate <key>` may wait one long call in place of many short ones:
// the cap is raised to the resolver's long cap,
// which happens when the median wall time of the key's latest full calls exceeds the cap times the resolver's break-even.
// Only the calls of the last day count, and a key with too few of them takes the short cap.
// A call counts toward a host's median only when every tier it ran to a verdict ran on that host.
// Its attempts with no verdict are left out, and the longer of the two hosts' medians decides.
// Bound: an estimate from a few earlier calls can mis-pick, which costs cache money only, never a verdict.
// Bound: the join compares the tree and the dirty paths, not the dirty files' content,
// so an edit to an already-dirty file between two calls with the same words joins with no `tree_changed`.
// Bound: the plan lives under `_lym`, which neither the join nor the dirty check reads.
// So after a plan edit a `--card` call with the same words joins the run of the old plan while its lease holds.
//
// # Card fixer
//
// A red `lym gate test --gate <key>` agent call hands its failure to a cold fixer when the key's `fixer` is set.
// The call answers with the re-run's result, unless the fixer's edits would get into the card's commit or undo its work.
// `fixer` is allowed on the `card` key alone, so only the card gate hands off;
// only a capped call reaches a runner;
// an operator's call, a `--wait` call and a call inside an enclosing slot never do.
// A call outside a hub, with no slug, or for a key or role that does not hand off ends as it does without a fixer.
// A fixer that cannot be set up ends the same way, after the runner logs why.
//
// Before the gate runs, a live fixer an earlier run left is waited on, and its files are formatted as described below.
// A fixer record that cannot be read ends the call with exit 1 and the way forward, and the gate does not run:
// the fixer it names may still be editing the tree.
// With the card fixer on, stderr names the files changed since that fixer started, also when a failed wait stopped it.
//
// On a red verdict, once the slots are released, the runner writes the phase `fixing`.
// It writes the stderr report to `fixer-report.md` and spawns one fixer with the shared cold frame and the card body.
// The body lists the commits the task branch holds beyond its parent branch, the plan's earlier cards among them,
// so a fixer sees a move that left a guard's allowlist entry stale.
// While `gate.format` is true it then formats the files the fixer's commits changed and those left uncommitted.
// The formatting of committed files gets a commit of its own, and that of uncommitted ones stays uncommitted.
// It then runs the gate again.
// It appends the fixer's reply or the dead note to the re-run's stderr under `## Cold fixer reply`.
// A line above the reply says it is older than the re-run and describes the earlier, failed run.
// A line below it names every file the fixer changed, committed or not, as the worktree shows them and not the reply.
// `fixer-start.json` holds the worktree's content from before the fixer, which that line compares with.
// The fixer commits its edits outside the caller's uncommitted card work, so the card's commit holds only the card.
// Such a commit's subject is `fix: <summary>`, which the verb's help states.
// An edit it left uncommitted there, a path dirty after it that the red run's tree had clean, ends the call:
// the gate does not run again, a line names the paths and the way forward, and the exit is the first run's.
// The fixer's reply then follows the first run's report, with no line calling it older.
// The same holds for a path of the card's uncommitted work that the fixer committed or reverted.
// A pass, an abandoned exit, a `card-verify` request and a refusal end with the first run's result.
// So does a failed spawn.
// So does a red verdict holding the line of a failure that judged no code, which `gateslot.FindUnjudged` finds.
// So does a red verdict whose budget line states no other failure, since cutting tests to a time is the writer's call;
// the report a fixer gets for other failures leaves the budget line out.
// A passed lease or a terminating signal during the phase stops the fixer and the run ends abandoned.
// A caller's repeated call joins a run in the phase `fixing` with no `tree_changed`, whatever the fixer changes.
// Bound: one fixer per red call, which Go bounds;
// the number of red calls per card is left to the implementer.
// Bound: a fixer's own gate call never hands off, and its strand name keys it apart from the call waiting on it.
//
// # Report
//
// `lym gate report [--slug <slug>] [--since <YYYY-MM-DD>]` prints one row per slug, gate key and host.
// It reads this machine's run records.
// The host is the machine a record names, or this machine's name for a record that names none,
// so the timings of two machines never mix.
// A record from before `--gate` has no key and groups under its tier list and scope form, such as `tiers 0,1 all`.
// `--slug` keeps one slug's records, and `--since` drops the records started, and the fixers spawned, before its day.
// `fixer_findings` lists the undecodable fixer records files and the fixer directories of no run row.
// A row holds the tier runs, the carried tiers, the partly carried tiers, the summed wall time and slot wait,
// and the launch time with its share.
// Of a row's totals, a record with no verdict counts only in `no_verdict_runs`,
// so a farm attempt that judged no code adds nothing to a host's totals.
// One in which a Go toolchain program crashed counts in `toolchain_crashes` too, so repeated faults of one machine show.
// A tier is partly carried when its record names earlier passes and it ran the rest.
// Such a tier counts in `partly_carried` and not among the tier runs.
// `farm_first_runs` counts the tier runs that farm-first placed on the farm for its free slots.
// A record marked abandoned counts only in the row's `abandoned_*` fields and adds nothing to the other totals.
// After the rows, `calls` gives each gate call's discovered, passed, failed and skipped tests, keyed by call id.
// Its `uncounted_runs` counts the call's tier runs that count no tests, so they add nothing to those four.
// Inside a hub the run records live in the hub's gate run directory, so a landed task's counts outlive its worktree.
// A record that is abandoned, has no verdict or is the build step's adds nothing to a call's counts.
// A tier's rerun replaces its first attempt in its call's counts.
// A call's `skipped_rerun_tests` and `skipped_rerun_binaries` sum its records' `skipped_rerun`:
// the tests and test binaries its local runs of the tests a farm skips started.
// Its test counts include those tests.
// `droppable_exemptions` lists each package whose exemption a kept record noticed can go, with its newest such time.
// `tier_runs` lists, in record order, each run a row counts in `tier_runs` or `partly_carried`.
// It also lists each recorded farm attempt with no verdict that sent something, marked `no_verdict`.
// An attempt that falls back to this machine leaves no record, so what it sent is not listed.
// A run recorded after its call was cancelled is not listed.
// Each row gives the run's tier, scope form, host, start and wall seconds, so one tier's time reads per host.
// Its `cpu_seconds` sums the CPU time of the record's `package_costs`;
// it leaves out builds, `go vet` and packages that print no cost line, and a record with no package cost has none.
// Its `skipped_rerun_start` is when the first local run of the tests the farm skips started, absent without one.
// A farm run's `transfer_seconds` is how long sending the worktree and the dependencies the farm lacked took,
// and its `sent_dependencies` names those dependencies as `<name>@<version>`, absent when it sent none.
// Its `sent_data` names the files of `gate.tiers.<tier>.farm_data` it sent, whose sending `transfer_seconds` counts too.
// `transfer_seconds` leaves out the send of a budget re-run.
// `slowest_tests` lists per tier the slowest top-level tests of the newest whole-tree run that measured each package.
// Each test names that run's host and start.
// A whole-tree run is a record of scope form `all` that is no guard step and reuses no earlier pass.
// `package_costs` gives, per package and tier, its cost baseline inside a hub, its stated rises,
// and its newest cost and newest memory peak a kept record measured, each with that run's host and start.
// A baseline and a cost measured on Linux hold the kernel counts too, which no call is judged against.
// A baseline set under a rise names it in `raised_by`.
// A tier's baseline names in `counts_lowered_by` the landing commit that last lowered its counts.
// A later landing that raises them past their noise drops that name.
// It names in `cpu_lowered_by`, per machine, the commit that last lowered that CPU time.
// Each key is absent when no commit is known.
// Its `counts_source` names each judged count's last setting or lowering measurement by machine, commit and time.
// `cpu_source` names the same of each machine's CPU time.
// `cpu_counts` names how many CPUs a farm had at that measurement, absent for a machine that named none.
// `landed` keeps per machine the newest landing's whole measurement of the package, and `landed_before` earlier ones.
// Inside a hub, `fixers` tallies the gate fixers of each reported slug from the hub's records repository.
// It reads each archive tag and records branch of the slug, and counts a fixer kept at several of them once.
// A fixer row holds the episodes, the replies, the ends without a reply with their timeouts and interruptions,
// the passes over and hand-backs to the writer, and the summed spawn-to-end seconds of the timed episodes.
// The archive tags read are those the records repository or its origin holds;
// the commits only origin holds are fetched.
// A malformed `--since` is refused naming the expected form before hub resolution.
// The verb carries the operator audience annotation, takes no slot and changes no branch or tag.
//
// # Card verify
//
// `lym gate card-verify [--restart] <card id>` runs a card's `**Verify:**` line.
// It carries the role audience annotation.
// An id is a card's number or its `N-slug`, read from the plan at the anchor's plan directory;
// an unknown id and a worktree with no plan are refused.
// A card with no `**Verify:**` line passes with a message saying so.
// The line's output passes through and the verb exits with the line's own code.
// A line that timed out or did not start exits 1.
// Inside a hub a line that is not a `--wait` gate call takes one slot of the hub's pool.
//
// The verb has no `--wait`, so a call from an agent strand is capped as a `lym gate test` call is,
// and the line runs in a detached runner the call starts or joins.
// The key is the verb, the worktree and the matched card's `N-slug` id, so `4` and `4-<slug>` share one run.
// A cancelled line's process group gets SIGTERM and then SIGKILL,
// and a front that supersedes a run whose runner is not live first kills the group `line.json` records.
// The runner removes `line.json` once the line ended, so only a line whose runner died while it ran is killed.
// Bound: a job that cannot be held on Windows is logged and the line runs without it,
// so the runner's death leaves the line's tree to its own end.
// Bound: on Linux a dead runner's line runs on until a front supersedes it, or to its own end when no front comes.
// Bound: the key is the card's id,
// so a call after an edit of the card's `**Verify:**` line joins the run of the old line while its lease holds.
//
// # In-process run
//
// `RunGate(ctx, dir, gate, out, stderr, observer)` runs the gate key `gate` in `dir`.
// It runs as `lym gate test --wait --gate <gate>` does, with the CLI's defaults.
// It gets the call's exit code, the envelope on `out` and the summary lines on `stderr`.
// A `TierObserver` hears each tier of the run through `Started` and `Ended`, and a nil func is skipped.
// A tier carried as already green ends with no start, and a tier blocked by a failed build ends with its blocked record.
// A rerun tier ends once, with the rerun's record, and a refusal after a start ends with no end.
//
// # Exit codes
//
// The exit code is the first failing run's own code, in plan order.
// For a test binary the watchdog quit it is the test run's failure code.
// For a runner crash on a signal it is 128 plus the signal.
// A crash in which the runtime of a test host aborted gives the command's own code, such as 1 from `dotnet test`.
// A tier that timed out gives 1, a run that ended without a failure while the call was cancelled gives 1,
// and a refusal gives 1 with a JSON error envelope on stdout.
// A terminating signal gives 128 plus the signal number.
// SlotBusyExit (75) comes only as a capped call's `done: false` answer.
package gatecli
