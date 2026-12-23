// countersdoc.go holds the package documentation's Counters section:
// the counter kinds a tier names, the results files they read, and the run record and log each tier writes.

// # Counters, record and log
//
// A tier's output goes through its counter, of a counter kind `internal/langtable` declares.
// The counter passes the text on and counts its tests.
// The `pytest`, `vitest` and `nextest` counters parse none of that text and count from JUnit XML files instead.
// The `vstest` counter reads the summary of every console logger verbosity:
// the minimal one's `Passed!` or `Failed!` line, and the normal and detailed ones' `Total tests:` block.
// Each counter kind's code is an entry of `counterKinds`, keyed by the declared kinds:
// the counter, the words that ask for the results file, the words a call may not give, and the read of an invocation.
// Which tier runs may go to the farm is read from the kind's declaration, never from its name.
// After each tier the verb prints `gateslot.TierSummaryLine` to stderr.
// That line names the host the tier ran on, `host local` or `host farm:<machine>`, and a carried tier names none.
// A run placed while its farm machine is throttled adds `farm-throttled` after the host.
// In that line `wait` is the tier's wait for its gate slots, on the line of a rerun too.
// Work done inside the held slots before the tier's command, such as the shared build, is no part of it.
// Its `wall` is the run's own time without that wait.
// A farm run's `wall` holds the build it runs as its first command.
// The `lym` prebuild of a `--copies` run is in neither figure, while a run without copies counts it in `wall`.
// The verb then writes the run record and log through `gateslot.WriteRunRecord` under `gateslot.RunLogDir`:
// the board's gate directory inside a hub, so the records outlive the worktree;
// else the worktree's `.lym` gate directory.
// A write failure is logged and decides nothing.
// The record carries each failed test with its first line as `failures`, and `launches` for a `go-json` run.
// A `go-json` run also keeps `slowest_tests`: the slowest top-level tests of each package it ran whole and passed.
// A package with a test skipped for a missing program or host capability is left out.
// A guard step and a run that skips watched tests keep none.
// Nor does a run whose words after `--` filter the tests or change their cost.
// The skip of held `//lym:only` tests does not stop the record.
//
// A `vstest` tier that sets `results: trx` gets its results from TRX files the gate asks for.
// The gate owns the results-directory and logger words, so a call whose own words hold them is refused.
// The TRX files replace the console counts and failed tests.
// A run-level error message, such as a test host crash, is listed among the causes.
// An invocation that wrote no readable TRX file keeps the console counts.
// A `vstest` tier that sets no `results` keeps the console counts and logs no crash cause.
//
// A `pytest` tier sets `results: junit`, and the gate puts `--junit-xml=<file>` at the front of the tier's `{args}`.
// The gate owns that option, so a call whose own words hold `--junit-xml` or `--junitxml` is refused.
// The counts and failed tests come from the file of each invocation, and a collection error it records is a failed test.
// Exit code 5, which pytest ends with when it collected no test, is judged as 0 when the file holds no test,
// so the run passes with zero tests.
// Any other non-zero exit fails the tier and is listed among the causes with its code.
// A file that is missing or unreadable fails the tier, and the cause names its path.
// On the farm the file comes back in results chunks, and the counter reads it as it reads a local one.
// A farm attempt whose file is missing or over 32 MiB has no verdict,
// and the tier runs again as after any attempt with none.
// A `pytest` tier with more than one invocation stays on this machine.
//
// A `vitest` tier sets `results: junit`.
// The gate puts `--reporter=default --reporter=junit --outputFile.junit=<file>` at the front of the tier's `{args}`.
// vitest then writes the file and keeps its console output.
// The gate owns the output file, so a call whose own words hold `--outputFile` is refused.
// That holds for the word alone and with a reporter's name after a dot.
// An invocation of a narrowed share of a computed, base or card scope also gets `--passWithNoTests`,
// so a share whose files the tier's include globs do not match passes with zero tests;
// a whole invocation never gets it.
// The counts and failed tests come from the file as a `pytest` tier's do, and every non-zero exit fails the tier.
// A file that is missing or unreadable fails the tier, on the farm as on this machine,
// and a `vitest` tier with more than one invocation stays on this machine.
//
// A `nextest` tier sets `results: junit`.
// cargo-nextest takes no option for its JUnit file's path, only a profile's `junit.path` in a config file.
// So before each invocation the gate writes a tool config file beside the JUnit file.
// The config declares the profile `lym-gate` with the JUnit file as its `junit.path`.
// It puts `--tool-config-file=lym:<config> --profile=lym-gate` at the front of the tier's `{args}`.
// The profile inherits the settings of the repository's own default profile.
// The gate owns both, so a call whose own words hold `--profile`, `-P` or `--tool-config-file` is refused.
// The counts and failed tests come from the file as a `pytest` tier's do.
// Exit code 4, which cargo-nextest ends with when it selected no test, is judged as 0 when the file holds no test,
// and any other non-zero exit fails the tier.
// On the farm the farm writes the tool config file beside the run's JUnit file, from the text the run's request carries,
// and the words name it as `"$LYM_RESULTS_CONFIG_FILE"`.
// A `nextest` tier with more than one invocation stays on this machine.
//
// A `go-json` tier under the `go` scoper fails with exit 1 when a package holding a test under the tier's tag ran none;
// the tier's command then lacks its tag.
// The line names the tier, the package and `lym config gate`.
// A run whose words after `--` carry `-run`, `-skip`, `-list` or `-bench` is exempt.
// A watch-skipped test does not count as a test the package holds.
// A passing `vstest` invocation whose output reported no test still passes and prints a line to stderr and the log.
// The line is there because a test project can skip all tests unless an MSBuild property is passed.
// The line cannot see a disabled project beside a project that ran, or name the property behind a skip.
// When the words after `--` carry a test filter, the line says instead that no test of the project matched it.
// It names the declared tiers the call does not run, and `--tier` as the way to run the test through its own tier.
package gatecli
