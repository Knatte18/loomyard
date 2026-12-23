// budgetdoc.go holds the package documentation's sections on what a Go test package may spend:
// the package time budget and its re-run, the test count check that holds a package to its merge base's tests,
// and the cost ratchet that holds a package to its baseline.

// # Package time budget
//
// A `go-json` tier run measures each Go test package's time:
// the elapsed time of its closing `pass` events summed over the run's commands, so a build adds nothing.
// A package whose output says `(cached)` adds nothing either, and one with only cached results is unmeasured.
// The counter keeps each top-level test's time too.
// A package that failed or was killed is not judged.
// A package's budget is its `gate.package_budget_exempt` entry, else `gate.package_budget_sec`;
// a default of 0 turns the check off, and a `--copies` call, a temp checkout and a carried tier check none.
// The check judges the run whose verdict stands, after any rerun of the tier.
// A package over its budget that the change under test does not touch passes with a notice line on stderr.
// The change is the diff from the merge base with the parent branch,
// and a package is touched when its directory, or a directory under it that no package owns, holds a changed file;
// a call with no parent branch touches none.
// The touched packages over their budget run once more together, alone, with the test cache off:
// the budget re-run keeps the run's args, filter and skips, and has its own tier timeout inside the run's slots.
// A farm run's budget re-run runs on the farm under the attempt's own lease, as a follow-up run,
// so it adds no slot holder on either machine.
// When the farm cannot start a follow-up run, such as one a draining listener refuses, or it ends with no verdict there,
// the run gives the lease up and the budget re-run runs on local slots of its own instead.
// A call whose runs never move to this machine leaves the farm time unconfirmed instead.
// One placed by `--host farm` or `beam.gate_host: farm` is such a call.
// So is a finalize call that never falls back to this machine, and so is a kept-off language row.
// When it cannot run there either, the farm time is unconfirmed, with a notice naming both causes and no finding.
// A build that fails there still fails the run, with the build's exit code.
// A re-run on this machine is unconfirmed too when other work kept half its CPU time busy just after it,
// or just before it when the first run was on this machine.
// A package's time is the lower of its two;
// a re-run that was stopped or killed judged no time, so the first time stands.
// A re-run that fails, or any re-run that leaves a stray file, fails the call as a failure of its own.
// A touched package still over is a budget finding, and one under passes with a notice.
// Each finding fails the run, as a budget-only failure when nothing else failed it.
// Its line, `gateslot.BudgetFindingLine`, joins the run's causes in the failure report.
// The line names both times with their hosts, the budget and the slowest tests of the time that counted.
// The record holds the findings, the notices and the re-run's launches apart from `launches`;
// the re-run writes no record of its own.
// A call with a finding closes with `gateslot.BudgetLine`, which states whether other failures stand.
// It also names the packages of the findings whose directory holds a test file or a fixture file the change touches.
// A test file is one the test-file patterns of the hub's language table name,
// and a fixture file is one under a fixture directory the table names for Go packages.
// A `finalize` call over the whole tree notices an exempt package measured within the default, whose exemption can go.
// Bound: one budget re-run per tier run.
// The budget is an upper bound in wall seconds on every machine, for a test that hangs;
// the cost ratchet below holds a package to what it cost.
//
// # Test count check
//
// A package's test count is the top-level test functions and subtest calls its `_test.go` files declare.
// A subtest call is a `Run` call with two arguments that reads as one:
// its second is a function literal over `*testing.T` or `*testing.B`, or its receiver is a parameter of such a type.
// `internal/testreach` counts both from the files' text.
// A table-driven test's loop counts once, so a row added to it raises no count.
// The check judges the calls and runs the cost ratchet judges, bar a guard run, after the time budget.
// It counts, once per call, the packages whose test files the change touches.
// The change is the diff from the merge base with the parent branch, and a package is counted in both trees.
// A call with no parent branch counts none, and a count that does not read is logged and judges none.
// A package with no test file at the merge base is judged against the tests of the files renamed into it,
// so a moved or renamed package keeps its source's count.
// A package of a tier run that declares more tests than at the merge base is a test count finding.
// A rise of the package that the call's own task stated passes it while it holds; another task's rise does not.
// A batch's chain commit carries other tasks' tests, so there any task's holding rise passes it.
// A later card of a plan may delete the tests that bring a count down.
// So a `--gate card` call over uncommitted work that does not name the plan's last card makes no finding.
// It prints `gateslot.TestCountNoticeLine` on stderr instead.
// The call over the batch's committed tree then judges the count.
// A finding's line, `gateslot.TestCountFindingLine`, names both counts and joins the run's causes;
// its way forward is a row or an assertion in an existing test, or a stated rise.
// It fails the run as a budget finding does, and the closing budget line names its package too.
// The baseline is the merge base's tree, so a landing that cuts tests lowers it for every branch that holds the landing.
// `TestCountRises` counts and judges the same way with no tier run, for every package the change touches.
// It returns an error for a count that does not read, where the check of a run logs it.
//
// # Cost ratchet
//
// A package's test binary that runs through `testmain.Main` prints the cost line `internal/testcost` declares,
// and the counter adds it to the package's measurement where it adds the package's time.
// The ratchet judges that cost in the run whose verdict stands, after the time budget.
// It judges nothing outside a hub, in a `--copies` call, a temp checkout or a guard run.
// Nor does it judge a call whose words after `--` filter the tests, since such a run's cost is no whole package's.
// Nor one whose words multiply or cut a run's cost.
// Those words are `-count` other than 1, `-race`, `-short`, `-cpu`, `-msan` and the coverage flags.
// A package is judged against its baseline in the run's tier, read once per call from the hub's cost baseline record.
// A package with none there is judged against its baseline in the lowest tier that covers the run's tier.
// That tier runs at least the same tests, so the bound is exact for a package with no test of the higher tier,
// and lenient for any other.
// A count is past it when it exceeds the baseline by more than `gate.package_count_margin`'s share of it.
// The rise must also pass the count's own floor, which for the sampled sleep time is `gateslot.SleepSlack`.
// The CPU time is judged only against the baseline of the machine the run ran on.
// It is past it when it exceeds the baseline times `gate.package_cpu_factor` plus a second.
// That second is slack for the noise of CPU time sampled on a shared host.
// A package with no baseline, or one a stated rise keeps open, is judged by its time budget alone.
// A touched package past its baseline, with the touched set the time budget reads, runs once more.
// That run also holds the packages over their time budget.
// It is a cost finding for the measures past their allowance in its run.
// A measure the re-run could measure again stays only when it is past its allowance there too.
// A re-run on another machine leaves the CPU time standing when that machine holds no CPU baseline of the package;
// when it holds one, the re-run is judged against it.
// A CPU time still past its allowance in a re-run on the same machine is unconfirmed, as a time over budget is.
// That holds when other work kept half that machine's CPU time busy around the re-run.
// It passes with a notice line, the record keeps it apart, and the run's pass is not carried.
// Its line, `gateslot.CostFindingLine`, names each rise and joins the run's causes.
// It says whether the re-run measured each rise again, so a stopped run's note tells a repeated rise from one sample.
// It names the machine, landing and day each baseline was measured, and what the newest landing measured of the figure.
// A CPU time compares only with a landing measured on the run's own machine.
// With no such figure recorded, the line says how the parent branch's session measures one.
// It fails the run as a budget finding does, and the closing budget line names its package too.
// A baseline names the landing commit that last lowered its counts, and each machine's CPU time.
// A branch whose HEAD lacks the commit of a figure it rose past may still run the costlier tests that landing replaced.
// When the parent branch holds that commit, the finding's line names it.
// Its way forward is then to merge the parent branch and run again, ahead of cutting tests or stating a rise.
// The budget line names such packages in a `baselines behind` clause, which a verify site's hand-back reads.
// An untouched package past its baseline passes with a notice line on stderr.
// The record holds every costed package's cost, the findings and the notices.
// A `finalize` call that passes keeps what its runs measured as its task's pending measurement,
// and the task's landing folds it into the baselines, so a baseline follows its package down.
// Only a run of a whole package is kept.
// A package with a test skipped for what the host lacks is left out.
// One whose tests always skip so on a host therefore gets no baseline from it,
// and a raise of it drops a baseline that no landing on that host sets again.
// A run that skipped watched tests keeps nothing.
// `lym gate baseline raise <package>... --reason <why>` is the one way up: it records the rise for the worktree's task.
// That task's landing sets the packages' baselines again, once no other task's rise of them is left.
// While the rise holds, the test count check passes the packages too, in that task's calls and on a batch's chain commit.
package gatecli
