// verbdoc.go holds the package documentation's section on the `lym gate test` verb:
// its flags, the placeholders and environment of a tier's command, its reruns and its prebuilt `lym`.

// # Verb
//
// The form is `lym gate test [-C <dir>] [--gate <key> [--diff | --tier0-base <rev>]] [--tier N]... [--upto N] [--card <id>]... [--main-packages] [--base <rev>] [--all] [--guards] [--guards-only] [--stop-on-fail] [--no-carry] [--copies N] [--wait] [--restart] [<targets>...] [-- <args>]`.
// `--tier` takes a tier's number, such as 2, or its name as the gate prints it, such as tier2.
// It runs the tiers the hub declares in gate.yaml in ascending tier number.
// It then runs the vet step and the guard step, as the sections on them say, when they are planned.
// The runs that may go to the farm run beside those that stay on this machine, as the Two machines section says.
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
// A test that an outside service keeps from a verdict prints the notice of `internal/noverdict` and fails.
// The service's quota was used up, or it answered with a server error or not at all.
// A run whose every failed test did so judged no code, and the line names the tests and what each met.
// Bound: the notice is matched on the test's name alone, so it also speaks for a test of that name in another package.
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
package gatecli
