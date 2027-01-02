// `countersdoc.go` holds the package documentation's Counters section:
// the counter kinds a tier names, the results files they read, and the run record and log each tier writes.

// # Counters, record and log
//
// A tier's output goes through a counter of a kind declared for the tier.
// The counter passes the output on and counts the tier's tests.
// Whether a tier may go to the farm comes from its kind's declaration, never from its name.
// Two kinds belong to no language and take any command.
// `junit` reads the JUnit XML file the command writes at the path `{results_file}` gives it.
// `exit-code` goes by the command's exit code alone.
// The summary line of such a tier says `no tests counted`, its record carries `uncounted`,
// and its failure report shows the last lines of the output.
// A tier that sets no `results` keeps the console counts.
// With `results: junit`, the counts and failed tests come from one JUnit XML file per invocation.
// A missing or cut file, and an XML file whose root element is neither `testsuites` nor `testsuite`, fails the tier.
// So does a command that exits 0 over a file that records a failure, whatever the counter.
// For a file that could not be read, the failure report shows the errors and the last lines of the invocation's output.
// A test marked todo counts as skipped, also when it failed.
// A setup script of cargo-nextest counts as no test, and one that failed is named among the failures.
// pytest and cargo-nextest each have an exit code that says it ran no test.
// That code passes the run when the file holds only skipped tests and records no failure.
// An exit code of 0 over a file with no test says the same.
// A call that names targets or gives words after `--` fails when its tier runs end so and none selected a test.
// Its failure report names those targets and words, and no such run is recorded green.
// Words that only shape output or pace, such as `--no-capture` for cargo-nextest and `-v` for pytest, pick no test.
// A `--filter` after `--` whose `vstest` run reports no test selects none too.
// So does a `-t` or `--testNamePattern` whose `vitest` run skips every test it reports.
// A pytest module that skips itself whole counts as selected.
// Bound: a pytest call whose words match no test passes when such a module is among its files.
// vitest's exit code 1 over a file with no test passes when the run's directory holds no test file.
// Otherwise the run's message says that its targets may match none.
// A leftover `.only` fails a vitest run.
// A skip whose reason in a JUnit or TRX file names a missing program or host capability counts as one in Go does.
// Bound: vitest writes no skip reason into its file, so such a skip of its tests goes unseen.
// A `vstest` tier reads the summaries of VSTest and of Microsoft.Testing.Platform, in English,
// so every command of a gate call gets `DOTNET_CLI_UI_LANGUAGE=en`.
// With `results: trx`, they come from the TRX files the gate asks for, and replace the console counts.
// Where the nearest `global.json` names the testing platform as the runner, the gate asks for them with `--report-trx`.
// An invocation that wrote no readable TRX file keeps the console counts.
// A run-level error message in those files, such as a test host crash, is listed among the causes.
// A tier with `results: junit` and more than one invocation stays on this machine.
// The gate sets some options itself, so a call whose own words set one of them is refused.
// Those are `--junit-xml`, `--junitxml`, `--outputFile` (also `--outputFile.<reporter>`),
// `--profile`, `-P` and `--tool-config-file`.
// For TRX, they are the results-directory word, a `trx` logger, `--report-trx` and `--report-trx-filename`.
//
// A tier command on this machine that prints nothing for two minutes gets a stderr line naming what it still runs,
// and another each time the silence has doubled.
// The line names the tests a `go-json` run started and did not end.
// For any other counter it names the running command lines.
// Under a runner that gives each test a process of its own, such as cargo-nextest, those hold the test's name.
// The line cargo-nextest repeats for a slow test does not count as printing anything.
// When the timeout ends such a silence and no started test is known, the last such line is among the run's causes.
//
// A run on the farm gets such a line too, from the silence of the output the farm sends, counted once the tree is sent.
// It names the tests a `go-json` run started and did not end.
// Under cargo-nextest it names those of the latest slow-test lines.
// Bound: the processes on the farm cannot be read,
// so a line with neither says that what still runs there cannot be read.
//
// After each tier the verb prints a summary line to stderr.
// It names the host the tier ran on, `host local` or `host farm:<machine>`, and a carried tier names none.
// A run placed on a throttled farm machine adds `farm-throttled` after the host.
// A run that had the farm to itself from start to end adds `farm-alone threads <count>`, the threads it could use.
// `wait` is the tier's wait for its gate slots, also on a rerun.
// `wall` is the run's own time without that wait; a farm run's `wall` includes the build it runs first.
// Work done in the held slots before the command, such as a shared build, is no part of `wait`.
// The prebuild of a `--copies` run is in neither figure; a run without copies counts it in `wall`.
// A passing `vstest` invocation that reports no test prints a line to stderr and the log.
// It fails the run when its project was never restored, since `dotnet test --no-build` then exits 0 without a test.
// A solution or solution filter target is judged so by the test projects it lists.
// A run through a project's testing platform property also fails when an assembly passed without a summary of its tests:
// its process then ended with exit code 0 before its test session did.
// A passing `vitest` or `pytest` invocation of a narrowed share that reports no test prints a line too.
// A run on the farm of one invocation gets the same lines.
// An early exit fails such a run of any target.
// A project that was never restored fails it for a project file target alone.
// A farm of an earlier build does not say whether the project was restored there, so such a run passes with a line.
// A `vstest` run whose output warns that its test filter was not used prints a line saying so, on the farm too.
// The line is among the causes of a failed run.
//
// The verb writes the run record and log under the board's gate directory inside a hub,
// so they outlive the worktree; elsewhere it writes them under the worktree's `.lym` gate directory.
// A write failure is logged and decides nothing.
// The record carries each failed test with its first line as `failures`, and `launches` for a `go-json` run.
// A `go-json` run also keeps `slowest_tests`: the slowest top-level tests of each package it ran whole and passed.
// Packages with a test skipped for a missing program or host capability are left out.
// So are those the run skipped a watched test of that its tier would have run,
// and all of them when a narrowed run skipped one.
// A guard step keeps none;
// nor does a run whose words after `--` filter the tests or change their cost.
// The skip of held `//lym:only` tests does not stop the record.
//
// `package_peaks` holds the most memory each package's test processes held together, as the memory guard read it.
// It names a Go package by import path, a crate under cargo-nextest by its directory,
// and a .NET project by its project file when one command tests that project alone.
// `missing_peaks` says why a package has none, or why the whole run has none:
// other runners do not tell which of their processes run which package.
// A peak of a package a landing skipped a watched test of, one its tier would have run, is marked `partial`.
// The report leaves such a value out, and the split of a later run, described below, still reads it.
// The report shows the newest value beside each package's cost.
// A record of a guard step, or of a call whose words pick tests or change their cost, carries `peaks_partial`,
// and the report leaves its values out.
//
// A Go run reads the highest peak each of its packages had in the last day's records of the tier, from any host.
// The heaviest of them, as many as run at once, may together pass the memory the run may take.
// The command then runs its packages in a few parts, one after another, and a line on stderr says so.
// The run may take what its memory limits leave as it starts: the tier's `memory_mb` on this machine,
// and the limit of the cgroup lym runs in, here or on the farm, less the share below which the guard kills.
// Copies of a run share what the cgroup leaves in equal parts.
// The command stays one command when the packages fit, no limit is known or no package has an earlier peak.
// It does so too in these cases:
// the tier runs one package at a time, the host is Windows, the command has no `{test_targets}`,
// or `-coverprofile` is set.
// So does a command of parts past 32 KiB, with a line on stderr.
package gatecli
