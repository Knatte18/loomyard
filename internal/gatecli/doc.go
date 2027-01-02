// Package gatecli provides the cobra command tree for `lym gate`.
// Its verb `test` is the sanctioned route for running the hub's test tiers.
// Its verb `status` shows who holds the hub's gate slots, and its verb `report` totals the run records per gate key.
// Its verb `tests-judged` answers whether the tests of the committed tree are settled.
// Its verb `card-verify` runs a plan card's `**Verify:**` line.
// Its verb `red-first` runs the tests the worktree's diff adds or changes on the base's code.
// It reports whether any of them failed there.
// Its verb `baseline raise` states a rise of Go test packages' cost or test count.
// It is the one way for a change past a package's cost baseline, or past its merge base's test count, to land.
// Its verb `timed-host-rule` prints the rule on the `--host` value of the gate calls whose times a run compares.
//
// The module is not standalone-capable.
//
// # Where each topic stands
//
// The sections below cover what holds for every call.
// Each other topic has a doc file of its own:
//
//   - `verbdoc.go`: the `lym gate test` verb, its flags, a tier's command and environment, and reruns.
//   - `scopedoc.go`: the scope forms, each language's scoper, a repository with no code and the inert paths.
//   - `stepsdoc.go`: the runs a call adds to its listed tiers, and the watched and held tests.
//   - `builddoc.go`: the build step that tiers share.
//   - `slotsdoc.go`: the gate slots, `lym gate status`, a call over two machines and one inside an enclosing run's slot.
//   - `greendoc.go`: the green record, by which a passed tier is carried, and the record of the judged tree.
//   - `goflagsdoc.go`: the `-trimpath` line and the test result cache.
//   - `countersdoc.go`: the counter kinds, and the run record and log.
//   - `budgetdoc.go`: a Go test package's time budget, test count check and cost ratchet.
//   - `childdoc.go`: the tents, the end and priority of a run's processes, and the guards over them.
//   - `tempdoc.go`: a call's temporary files.
//   - `detachdoc.go`: the detached run and the capped call.
//   - `farmdoc.go`: the farm, its runs and the farm machines.
//   - `cardverifydoc.go`: `lym gate card-verify`.
//   - `cardfixerdoc.go`: the cold fixer of a red card gate.
//   - `redfirstdoc.go`: `lym gate red-first`.
//   - `reportdoc.go`: `lym gate report`.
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
// The lints are `comments`, `pattern`, `tiers` and `go`.
// `go` runs the golangci-lint the repository pins over the changed Go lines, on this machine and holding one slot.
// A call that changed no Go file starts nothing for it.
// `comments` reads the source files of the hub's language that takes Go's gate extras.
// On a hub with no such language a key listing it prints a line saying it read no file.
// `comments`, `pattern` and `go` lint from the darn gate's base.
// That is the merge base with the merge record's parent tip or the parent branch.
// Outside a hub or with no parent they lint from HEAD, and a merge base that cannot be read prints a line saying so.
// Their way forward names the `lym loom lint-<name>` call with that base.
// So does a key's line saying it linted no `comments`.
// A step that finds something or cannot run is a failed run `lint <name>`, exiting 1 when no earlier run failed;
// its findings go into the failure report, and a call with manual flags runs none.
// A `go` step that got no tent, or whose pinned program the machine lacks, judged no code, as the closing lines say.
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
// # In-process run
//
// `RunGate(ctx, dir, gate, out, stderr, observer)` runs the gate key `gate` in `dir`.
// It runs as `lym gate test --wait --gate <gate>` does, with the CLI's defaults.
// It gets the call's exit code, the envelope on `out` and the summary lines on `stderr`.
// A `TierObserver` hears each tier of the run through `Started` and `Ended`, and a nil func is skipped.
// It hears one at a time, and a tier may start and end while a tier on another machine runs.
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
