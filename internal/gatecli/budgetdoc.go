// `budgetdoc.go` holds the package documentation's sections on a Go test package's time, test count and cost.

// # Package time budget
//
// A `go-json` tier run measures each Go test package's time: the elapsed time of its closing `pass` events,
// summed over the run's commands, so a build adds nothing.
// A package whose output says `(cached)` adds nothing, and one with only cached results is unmeasured.
// A package that failed or was killed is not judged.
// A package's budget is its `gate.package_budget_exempt` entry, else `gate.package_budget_sec`;
// a default of 0 turns the check off.
// The check is off for a `--copies` call, a temp checkout and a carried tier.
// The check judges the run whose verdict stands, after any rerun of the tier.
// A package over its budget that the change under test does not touch passes with a notice line on stderr.
// The change is the diff from the merge base with the parent branch.
// A package is touched when its directory, or a directory under it that no package owns, holds a changed file.
// A call with no parent branch touches none.
// The touched packages over their budget run once more together, alone, with the test cache off.
// The re-run keeps the run's args, filter and skips, and has its own tier timeout.
// A farm run's budget re-run runs on the farm, or on this machine's own slots when the farm cannot run it.
// When the farm cannot run it and the call never moves its runs to this machine, the farm time is unconfirmed.
// A call placed with `--host farm` or `beam.gate_host: farm` is such a call.
// So is one whose language row is kept off this machine.
// When the re-run cannot run on this machine either,
// the farm time is unconfirmed, with a notice naming both causes and no finding.
// A re-run whose build fails still fails the run, with the build's exit code.
// A re-run's time is unconfirmed too when other work kept its machine busy around it, whichever machine that is.
// That is when at least half the time of the CPUs a run may use there was busy just after the re-run or just before it.
// The CPUs a farm run yielded to a landing count as busy.
// The farm reads its own load, and a farm of an earlier build reads none.
// A re-run on this machine after a farm run is read just after it alone.
// Bound: load that a virtual machine's host puts on those CPUs is not seen.
// A package's time is the lower of its two;
// a re-run that was stopped or killed judged no time, so the first time stands.
// One that outlived the tier's timeout on a loaded farm leaves the first time unconfirmed instead.
// A touched package still over is a budget finding, and one under passes with a notice.
// Each finding fails the run, as a budget-only failure when nothing else failed it.
// A finding's line joins the run's causes in the failure report.
// The line names both times with their hosts, the budget and the slowest tests of the time that counted.
// A call with a finding closes with a budget line, which states whether other failures stand.
// The budget line also names a finding's package when its directory holds a test or fixture file the change touches.
// A test file is one the test-file patterns of the hub's language table name,
// and a fixture file is one under a fixture directory the table names for Go packages.
// A `finalize` call over the whole tree notices an exempt package measured within the default, whose exemption can go.
// It gives no such notice for a package it skipped a watched test of that its tier would have run.
// Bound: one budget re-run per tier run.
// The budget is an upper bound in wall seconds on every machine, for a test that hangs;
// the cost ratchet below holds a package to what it cost.
//
// # Test count check
//
// A package's test count is the top-level test functions and subtest calls its `_test.go` files declare.
// A subtest call is a `Run` call with two arguments that reads as one:
// its second is a function literal over `*testing.T` or `*testing.B`, or its receiver is a parameter of such a type.
// The count reads both from the files' text.
// A table-driven test's loop counts once, so a row added to it raises no count.
// The check judges the calls and runs that the cost ratchet judges, except a guard run.
// It counts, once per call, the packages whose test files the change touches.
// It counts each such package in the merge base's tree and in the change.
// A call with no parent branch counts none.
// A package with no test file at the merge base is judged against the tests of the files renamed into it,
// so a moved or renamed package keeps its source's count.
// A package of a tier run that declares more tests than at the merge base is a test count finding.
// A rise of the package that the call's own task stated passes it while it holds; another task's rise does not.
// A batch's chain commit carries other tasks' tests, so there any task's holding rise passes it.
// A later card of a plan may delete the tests that bring a count down,
// so a `--gate card` call over uncommitted work that does not name the plan's last card makes no finding;
// it prints a notice line on stderr instead.
// The call over the batch's committed tree then judges the count.
// A finding's line names both counts and joins the run's causes;
// its way forward is a row or an assertion in an existing test, or a stated rise.
// It fails the run as a budget finding does, and the budget line names its package too.
// The baseline is the merge base's tree, so a landing that cuts tests lowers it for every branch that holds the landing.
// `TestCountRises` counts and judges the same way with no tier run, for every package the change touches.
//
// # Cost ratchet
//
// A package's test binary that runs through `testmain.Main` prints a cost line,
// and the package's measurement takes it along with the time.
// The ratchet judges that cost in the run whose verdict stands.
// It judges nothing outside a hub, nor in a `--copies` call, a temp checkout or a guard run.
// Nor does it judge a call whose words after `--` filter the tests, since such a run's cost is no whole package's.
// Nor one whose words multiply or cut a run's cost.
// Those words are `-count` other than 1, `-race`, `-short`, `-cpu`, `-msan` and the coverage flags.
// A package is judged against its baseline in the run's tier, from the hub's record of cost baselines.
// A package with none there is judged against its baseline in the lowest tier that covers the run's tier.
// That tier runs at least the same tests, so the bound is exact for a package with no test of the higher tier,
// and lenient for any other.
// A count is past it when it exceeds the baseline by more than `gate.package_count_margin`'s share of it.
// The rise must also pass the count's own floor, which for the sampled sleep time is the sleep slack.
// Load on the machine raises the sleep time, and a re-run meets the same load.
// So its rise counts only beside a rise of the processes, git calls or tmux servers that the change made.
// Alone it passes with a notice line, and asks for no re-run.
// Bound: a change that only makes a test sleep longer is told of it, never stopped.
// The CPU time is judged only against the baseline of the machine the run ran on.
// It is past it when it exceeds the baseline times `gate.package_cpu_factor` plus a second.
// That second is slack for the noise of CPU time sampled on a shared host.
// Tests held to fewer CPUs than their kernel counts cost far more CPU time, so a farm's CPUs decide how it is judged.
// A run on a farm held to fewer CPUs, or with another number of them than its baseline's, has no CPU time judged.
// A farm cannot tell when it or its baseline names no CPUs.
// Nor can one in WSL, whose Windows host may hold it unseen.
// There a CPU rise counts only beside a rise of the processes, git calls or tmux servers that the change made.
// Alone it passes with a notice line, and asks for no re-run.
// A package with no baseline for the run, or one a stated rise keeps open, is judged by its time budget alone.
// A touched package past its baseline runs once more, with the touched set the time budget reads.
// That run also holds the packages over their time budget.
// It is a cost finding for the measures past their allowance in its run.
// A measure the re-run could measure again stays only when it is past its allowance there too.
// A re-run that cannot judge the CPU time leaves it standing, as one on a machine with no CPU baseline of the package.
// On another machine that holds one, the re-run is judged against it.
// A CPU time still past its allowance in a re-run on the same machine is unconfirmed, as a time over budget is.
// That holds when other work kept that machine busy around the re-run, as the time budget reads it.
// It passes with a notice line, and the run's pass is not carried.
// A cost finding's line names each rise and joins the run's causes.
// It says whether the re-run measured each rise again, so a stopped run's note tells a repeated rise from one sample.
// It names the machine, landing and day each baseline was measured,
// and what the newest landing measured of the figure.
// It names what the change added to the figure of the newest landing HEAD holds, when the record keeps one.
// A CPU time compares only with a landing measured on the run's own machine.
// With no such figure recorded, the line says how the parent branch's session measures one.
// It fails the run as a budget finding does, and the budget line names its package too.
// A baseline names the landing commit that last lowered its counts, and each machine's CPU time.
// A later landing that raises the counts past their noise and lowers none drops the name of the counts.
// A branch may lack the commit that lowered a figure it rose past.
// Such a branch may still run the costlier tests that landing replaced.
// One that lacks a newest landing whose figure a rise is within the allowance of has not merged what it measured.
// When the parent branch holds such a commit, the finding's line names it.
// Its way forward is then to merge the parent branch and run again, ahead of cutting tests or stating a rise.
// The budget line names such packages in a `baselines behind` clause.
// An untouched package past its baseline passes with a notice line on stderr.
// So does a rise of a touched one that earlier landings made:
// it is within an allowance over the figure of the newest landing HEAD holds.
// That allowance is the larger of the one over the baseline and the one the ratchet allows over that figure.
// So is a count of a later landing that the record holds only as the baseline, such as one measured on a held farm.
// Bound: landings that each add less than the allowance raise a package's cost, and its baseline, step by step.
// The record keeps a few landings per machine, so a newer one the branch lacks does not hide that figure.
// A landing older than one a machine's full history may have dropped is not read.
// The measure may always stand above that landing's figure by its noise, the count's floor or the second of CPU time.
// A `finalize` call keeps what its runs measured under the git tree it ran on, in its task's pending measurement.
// The task's landing folds what was measured on the tree that landed into the baselines.
// The baselines of the processes, git calls and tmux servers become what it measured, higher or lower.
// Those of the sleep and CPU time only follow down, since load on a machine raises both.
// A call that fails still keeps the packages that passed in it.
// A landing may follow once the failed tests alone have passed again.
// A call whose passes were carried from a tree that differs by inert files or formatting alone keeps that tree's figures.
// A call over uncommitted changes keeps nothing.
// A run that skipped a watched test of a package keeps its figure with the names of the tests it skipped there.
// The figure sets a baseline of its own, and a run is judged against it only when it skips all those tests too.
// Of the baselines that so bound a run, the one the newest landing measured counts.
// It takes the higher counts that a later landing raised another of them to.
// A run of a test the newest landings skipped is judged against an older baseline measured with every test it runs.
// That is the newest one the record keeps, and the time budget alone judges the run when it keeps none, as after a raise.
// Such a baseline still rises to at least the counts of the newer landings that skipped more.
// A test of a tier that the run's tier neither is nor covers would not run, so skipping it takes nothing from the run.
// A narrowed run that skipped a watched test keeps nothing.
// A run on a farm held to fewer CPUs than it has sets no CPU baseline.
// A package with a test skipped for what the host lacks is left out.
// A package whose tests always skip so on a host gets no baseline from it,
// and a raise of it drops a baseline that no landing on that host sets again.
// `lym gate baseline raise <package>... --reason <why>` lets a change past its baseline land:
// it records the rise for the worktree's task.
// It refuses a folder's path unless the baseline record holds it or it is the import path of a package with Go files.
// Such a package lies in any module of the worktree.
// That task's landing sets the packages' baselines again, once no other task's rise of them is left.
// While the rise holds, the test count check passes the packages too,
// in that task's calls and on a batch's chain commit.
package gatecli
