// farmskips.go settles the tests a farm attempt skipped for a program or host capability the farm lacks:
// which of them fail the attempt, how they run on this machine,
// and what they add to its result.

package gatecli

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/gateslot"
)

// failOnCarriedToolSkips returns result, a passing farm attempt, failed when a test of it skipped for one of programs.
// programs are the toolchain programs the farm run had on PATH.
// The farm run lost a toolchain it was given, so a pass would leave those tests unrun.
// The second return is the line that names those skips, and the failed result keeps it in its log and causes.
// It returns result and an empty line when result did not pass or no such test skipped.
// label names the run in the line.
func failOnCarriedToolSkips(result tierResult, programs []string, label string) (tierResult, string) {
	if result.record.ExitCode != 0 || result.record.TimedOut {
		return result, ""
	}
	var carried []toolSkip
	var named []string
	for _, skip := range result.toolSkips {
		program := skippedProgram(skip.reason)
		if !slices.Contains(programs, program) {
			continue
		}
		carried = append(carried, skip)
		if !slices.Contains(named, program) {
			named = append(named, program)
		}
	}
	if len(carried) == 0 {
		return result, ""
	}
	list := strings.Join(named, ", ")
	line := fmt.Sprintf("gate test: %s skipped %s on the farm, whose run had %s on PATH, so it fails; "+
		"way forward: find why the farm run lacks %s, such as a toolchain distribution the farm holds incomplete, "+
		"then re-run the same command", label, describeToolSkips(carried), list, list)
	return failedWithLine(result, line), line
}

// failOnUnmovedToolSkips fails result, a passing farm attempt whose skipped tests no run on this machine follows.
// A pass would leave those tests unrun.
// The failing line names them, goes to the log, joins the causes and is returned.
// It is empty when result stands as it is.
// label names the run in the line.
func failOnUnmovedToolSkips(result tierResult, label string) (tierResult, string) {
	if result.record.ExitCode != 0 || result.record.TimedOut || len(result.toolSkips) == 0 {
		return result, ""
	}
	line := fmt.Sprintf("gate test: %s skipped %s on the farm in its one rerun, and those tests did not run, so it fails; "+
		"way forward: give the farm the program or capability the reason names, then re-run the same command",
		label, describeToolSkips(result.toolSkips))
	return failedWithLine(result, line), line
}

// failOnSkips returns result, a farm attempt of run, failed when its skipped tests keep its pass from standing.
// unmoved says no run on this machine follows for them.
// A failing line goes to stderr too.
func (e *execution) failOnSkips(run tierRun, result tierResult, unmoved bool) tierResult {
	result, line := failOnCarriedToolSkips(result, farmPrograms(e.cfg, run.tier, result.farmExtraToolchains), runLabel(run))
	if line != "" {
		printLine(e.request.stderr, line)
	}
	if !unmoved {
		return result
	}
	if result, line = failOnUnmovedToolSkips(result, runLabel(run)); line != "" {
		printLine(e.request.stderr, line)
	}
	return result
}

// failedWithLine returns result failed with exit 1, with line added to its log and its causes.
func failedWithLine(result tierResult, line string) tierResult {
	result.log = append(result.log, line+"\n"...)
	result.causes = append(result.causes, line)
	result.record.ExitCode = 1
	result.record.Outcome = "failed"
	return result
}

// describeToolSkips returns how many of skips there are and why the first skipped.
// It reads like `1 test for a missing program or host capability (first p TestA: dotnet is not on PATH)`.
func describeToolSkips(skips []toolSkip) string {
	count := "1 test"
	if len(skips) > 1 {
		count = fmt.Sprintf("%d tests", len(skips))
	}
	return fmt.Sprintf("%s for a missing program or host capability (first %s: %s)", count, skips[0].name(), skips[0].reason)
}

// skippedTestsRun returns run narrowed to the packages and tests of skips, which a farm skips,
// selecting a subtest alone, and reports whether run could be narrowed that way: skips must not be empty,
// the tier's command must take targets and {args},
// and its counter kind must select tests.
func skippedTestsRun(run tierRun, root string, skips []toolSkip) (tierRun, bool) {
	selectTests := counterKindOf(run.tier).selectTests
	if len(skips) == 0 || selectTests == nil || !strings.Contains(run.tier.Command, "{args}") {
		return run, false
	}
	var packages, names []string
	for _, skip := range skips {
		if !slices.Contains(packages, skip.pkg) {
			packages = append(packages, skip.pkg)
		}
		if !slices.Contains(names, skip.test) {
			names = append(names, skip.test)
		}
	}
	narrowed, ok := narrowToPackages(run, root, packages)
	if !ok {
		return run, false
	}
	at := slices.IndexFunc(run.args, func(arg string) bool { return arg == "-args" || arg == "--args" })
	if at < 0 {
		at = len(run.args)
	}
	narrowed.args = slices.Insert(slices.Clone(run.args), at, selectTests(names)...)
	return narrowed, true
}

// judgesCode reports whether r, a farm attempt's result, passed or failed on the code alone.
// An attempt that failed for its machine's state did not, and neither did one that kept an edited file.
func (r tierResult) judgesCode() bool {
	return r.record.ExitCode == 0 ||
		r.noVerdict == "" && r.shortage == "" && r.crash == "" && runnerCrash(r) == "" && !r.pressureStop && r.editedLine == "" && !faultedOnFarm(r)
}

// settleFarmSkips returns result once the tests the farm skipped have run here.
// result is a farm attempt of run that judged the code.
// The caller has released the farm lease.
// beside is the local run beside the attempt, which settleFarmSkips waits for; its result joins result's.
// The skipped tests it did not run run now, unless it failed: they then stay among result's tool skips.
// A cancelled call leaves result as it is.
func (e *execution) settleFarmSkips(run tierRun, result tierResult, beside *besideRun) tierResult {
	missed := result.toolSkips
	again, ran := beside.wait()
	if e.ctx.Err() != nil {
		return result
	}
	if ran {
		beside.passOutput(e.out, e.request.stderr)
		missed = missedSkips(missed, again)
		result = withLocalRun(result, runLabel(run), again, nil)
		if again.record.ExitCode != 0 {
			result.toolSkips = append(result.toolSkips, markFarmSkips(markAbsentHere(missed, missed))...)
			return result
		}
	}
	skipped, movable := skippedTestsRun(run, e.request.root, missed)
	if !movable {
		return result
	}
	return e.runSkippedHere(run, skipped, missed, result)
}

// missedSkips returns the tests of skips that again, a run on this machine, neither ended nor skipped a parent of.
func missedSkips(skips []toolSkip, again tierResult) []toolSkip {
	var missed []toolSkip
	for _, skip := range skips {
		ended := again.outcomes[testKey{skip.pkg, skip.test}].ended()
		for parent := skip.test; !ended && strings.Contains(parent, "/"); {
			parent = parent[:strings.LastIndex(parent, "/")]
			ended = again.outcomes[testKey{skip.pkg, parent}].onlySkipped()
		}
		if !ended {
			missed = append(missed, skip)
		}
	}
	return missed
}

// markFarmSkips returns a copy of skips with each marked as a skip of the farm.
func markFarmSkips(skips []toolSkip) []toolSkip {
	marked := slices.Clone(skips)
	for i := range marked {
		marked[i].onFarm = true
	}
	return marked
}

// markAbsentHere returns a copy of skips with each one that is among absent marked as a test this machine may not have.
func markAbsentHere(skips, absent []toolSkip) []toolSkip {
	marked := slices.Clone(skips)
	for i := range marked {
		marked[i].absentHere = slices.Contains(absent, skips[i])
	}
	return marked
}

// runSkippedHere runs skipped, run narrowed to the tests missed, in slots of its own on this machine.
// result is a farm attempt's that skipped them,
// and the farm lease is already released.
// It prints a line naming every moved test, and returns result as the run here leaves it.
// A subtest this machine's tests do not have is settled by the nearest test above it that they do have, run whole.
// With no such test, result fails.
func (e *execution) runSkippedHere(run, skipped tierRun, missed []toolSkip, result tierResult) tierResult {
	// Everything before this passed, so space that was short then says nothing of the tests that run now.
	e.restartTempReadings()
	label := runLabel(run)
	line := fmt.Sprintf("gate test: %s skipped %s on the farm machine %s; running only those tests on this machine: %s",
		label, describeToolSkips(missed), result.record.Host, nameToolSkips(missed))
	printLine(e.request.stderr, line)
	result.log = append(result.log, line+"\n"...)
	again, cause := e.rerunOnLocalSlots(skipped)
	if cause != "" {
		return e.failNotMoved(run, missed, again, cause, result)
	}
	result = withLocalRun(result, label, again, nil)
	unrun := missedSkips(missed, again)
	if again.record.ExitCode != 0 {
		result.toolSkips = append(result.toolSkips, markFarmSkips(markAbsentHere(unrun, unrun))...)
		return result
	}
	parents, unsettled := parentsRunHere(unrun, again)
	if len(parents) > 0 {
		// The same run was narrowed to subtests of these tests before, so it can be narrowed to them.
		whole, _ := skippedTestsRun(run, e.request.root, parents)
		stoodFor := slices.DeleteFunc(slices.Clone(unrun), func(skip toolSkip) bool { return slices.Contains(unsettled, skip) })
		line := fmt.Sprintf("gate test: %s skipped %s on the farm, and no subtest of that name ran on this machine; "+
			"running the tests above them whole on this machine, whose results stand for them: %s",
			label, nameToolSkips(stoodFor), nameToolSkips(parents))
		printLine(e.request.stderr, line)
		result.log = append(result.log, line+"\n"...)
		again, cause := e.rerunOnLocalSlots(whole)
		if cause != "" {
			return e.failNotMoved(run, unrun, again, cause, result)
		}
		result = withLocalRun(result, label, again, parents)
		unsettled = append(unsettled, missedSkips(parents, again)...)
	}
	if len(unsettled) == 0 {
		return result
	}
	line = fmt.Sprintf("gate test: %s skipped %s on the farm, and no test of that name ran on this machine, so it fails; "+
		"way forward: give each of them the same name on both machines, or give the farm the program or capability its skip reason names, "+
		"then re-run the same command", label, nameToolSkips(unsettled))
	printLine(e.request.stderr, line)
	result.log = append(result.log, line+"\n"...)
	result.causes = append(result.causes, line)
	result.failHere(1)
	result.toolSkips = append(result.toolSkips, markFarmSkips(markAbsentHere(unsettled, unsettled))...)
	return result
}

// failNotMoved returns result, a farm attempt's of run, failed since its skipped tests missed did not run here for cause.
// again is the result of the run here that did not start, which says whether its build failed.
func (e *execution) failNotMoved(run tierRun, missed []toolSkip, again tierResult, cause string, result tierResult) tierResult {
	line := fmt.Sprintf("gate test: the tests %s skipped on the farm did not run on this machine: %s", runLabel(run), cause)
	code := 1
	if again.buildFailed {
		built, _ := e.buildOutcome(run)
		line = fmt.Sprintf("gate test: the tests %s skipped on the farm did not run, since the %s failed; see %s", runLabel(run), built.name, built.failureLog)
		code = built.exit
	}
	printLine(e.request.stderr, line)
	result.log = append(result.log, line+"\n"...)
	result.causes = append(result.causes, line)
	result.failHere(code)
	if result.farmSkipsRanHere {
		result.toolSkips = append(result.toolSkips, markFarmSkips(markAbsentHere(missed, missed))...)
	}
	return result
}

// failHere fails r with exit code for a failure on this machine.
// A result that had failed already keeps its exit code and outcome, and the machine it failed on.
func (r *tierResult) failHere(code int) {
	r.budgetOnly = false
	if r.record.ExitCode != 0 {
		return
	}
	r.record.ExitCode, r.record.Outcome, r.failedHere = code, "failed", true
}

// parentsRunHere returns, for the subtests of skips, the nearest test above each that ended in again, each test once.
// again is a run on this machine in which none of skips ended.
// A returned test carries the skip reason of a subtest it stands for.
// The second return holds those of skips with no such test.
func parentsRunHere(skips []toolSkip, again tierResult) (parents, orphans []toolSkip) {
	for _, skip := range skips {
		parent := skip
		found := false
		for !found && strings.Contains(parent.test, "/") {
			parent.test = parent.test[:strings.LastIndex(parent.test, "/")]
			found = again.outcomes[testKey{parent.pkg, parent.test}].ended()
		}
		switch {
		case !found:
			orphans = append(orphans, skip)
		case !slices.ContainsFunc(parents, func(other toolSkip) bool { return other.pkg == parent.pkg && other.test == parent.test }):
			parents = append(parents, parent)
		}
	}
	return parents, orphans
}

// nameToolSkips returns the name of each of skips, joined by commas.
func nameToolSkips(skips []toolSkip) string {
	names := make([]string, len(skips))
	for i, skip := range skips {
		names[i] = skip.name()
	}
	return strings.Join(names, ", ")
}

// withLocalRun returns result with again merged in, where again is a run on this machine of the tests the farm skipped.
// result is a farm attempt that judged the code.
// Each test counts the runs of one machine alone, and counts as failed when it failed on either.
// A failure of again fails a passing result, and adds its failures to a failed one, whose exit code stays.
// label names the run in the line that failure adds, which also names the tests that failed on this machine.
// parents are the tests again ran whole in place of subtests this machine lacks, none for another run.
// The tool skips become those this machine reported for tests the farm skipped, and any from an earlier run here.
// A skip beneath one of parents counts too, unless the farm ran that test.
// The record's `SkippedRerun` adds the tests and binaries this machine started to any earlier ones,
// and keeps the start of the first run.
func withLocalRun(result tierResult, label string, again tierResult, parents []toolSkip) tierResult {
	result.log = append(result.log, again.log...)
	moved := gateslot.SkippedRerun{Tests: again.startedTests, Binaries: again.startedBinaries, Start: again.record.Start}
	if earlier := result.record.SkippedRerun; earlier != nil {
		moved.Tests, moved.Binaries, moved.Start = moved.Tests+earlier.Tests, moved.Binaries+earlier.Binaries, earlier.Start
	}
	result.record.SkippedRerun = &moved
	result.countLocalOutcomes(again.outcomes)

	var skippedHere []toolSkip
	if result.farmSkipsRanHere {
		skippedHere = result.toolSkips
	}
	for _, here := range again.toolSkips {
		// A test the farm ran has its verdict there, so its skip here leaves nothing unrun.
		unrun := slices.ContainsFunc(result.farmSkips, func(farmed toolSkip) bool {
			return farmed.pkg == here.pkg &&
				(farmed.test == here.test || isSubtestOf(farmed.test, here.test) || isSubtestOf(here.test, farmed.test))
		}) || result.outcomes[testKey{here.pkg, here.test}].onlySkipped() && slices.ContainsFunc(parents, func(parent toolSkip) bool {
			return parent.pkg == here.pkg && isSubtestOf(here.test, parent.test)
		})
		if unrun && !slices.Contains(skippedHere, here) {
			skippedHere = append(skippedHere, here)
		}
	}
	result.toolSkips, result.toolSkipsHere, result.farmSkipsRanHere = skippedHere, true, true

	if again.record.ExitCode != 0 {
		result.failures = append(result.failures, again.failures...)
		result.record.Failures = append(result.record.Failures, again.record.Failures...)
		cause := fmt.Sprintf("gate test: the tests of %s that ran on this machine for the farm failed with exit %d", label, again.record.ExitCode)
		var failed []string
		for _, failure := range again.failures {
			if failure.test != "" {
				failed = append(failed, strings.TrimSpace(failure.pkg+" "+failure.test))
			}
		}
		if len(failed) > 0 {
			cause += ": " + strings.Join(failed, ", ")
		}
		result.causes = append(result.causes, cause)
		result.causes = append(result.causes, again.causes...)
		result.unrun = append(result.unrun, again.unrun...)
		result.cutShort = append(result.cutShort, again.cutShort...)
		if result.record.ExitCode == 0 {
			result.prebuiltLost = again.prebuiltLost
		}
		result.failHere(again.record.ExitCode)
	}
	return result
}

// countLocalOutcomes folds here, each test's counts of a run on this machine, into r's record counts and outcomes.
// A test both machines ran counts with the runs of one of them alone:
// this machine's when it failed here,
// or when the farm only skipped it and it passed here, else the farm's.
func (r *tierResult) countLocalOutcomes(here map[testKey]tierCounts) {
	if r.outcomes == nil {
		r.outcomes = map[testKey]tierCounts{}
	}
	for key, local := range here {
		farmed, seen := r.outcomes[key]
		if seen && local.failed == 0 && !(farmed.onlySkipped() && local.passed > 0) {
			continue
		}
		record := tierCounts{r.record.Discovered, r.record.Passed, r.record.Failed, r.record.Skipped}.minus(farmed).plus(local)
		r.record.Discovered, r.record.Passed, r.record.Failed, r.record.Skipped = record.discovered, record.passed, record.failed, record.skipped
		r.outcomes[key] = local
	}
}

// toolSkipHost returns the farm machine r's tool skips skipped on, empty when they skipped on this machine.
func (r tierResult) toolSkipHost() string {
	if r.toolSkipsHere {
		return ""
	}
	return r.record.Host
}

// farmSkipTally counts the tests r's farm attempt skipped for what the farm lacks.
// It also counts those of them that did not run on this machine either.
// Once a run on this machine followed that attempt, those that run's tool skips do not name count as run.
// A test skipped here when r's tool skips name it or a test it is a subtest of.
func (r tierResult) farmSkipTally() farmSkipTally {
	if !r.farmSkipsRanHere {
		return unrunFarmSkips(len(r.farmSkips))
	}
	tally := farmSkipTally{skipped: len(r.farmSkips)}
	for _, farmed := range r.farmSkips {
		if slices.ContainsFunc(r.toolSkips, func(here toolSkip) bool {
			return here.pkg == farmed.pkg && (farmed.test == here.test || isSubtestOf(farmed.test, here.test))
		}) {
			tally.unrun++
		}
	}
	return tally
}

// unrunFarmSkips returns the tally of count farm-skipped tests none of which ran on this machine.
func unrunFarmSkips(count int) farmSkipTally {
	return farmSkipTally{skipped: count, unrun: count}
}

// toolSkipLines returns the stderr lines of the run labelled label that name r's tool skips, none when it has none.
// The skips marked as the farm's get a line of their own, apart from those of the host the others skipped on.
func (r tierResult) toolSkipLines(label string) []string {
	var others, marked []toolSkip
	for _, skip := range r.toolSkips {
		if skip.onFarm {
			marked = append(marked, skip)
		} else {
			others = append(others, skip)
		}
	}
	var lines []string
	if len(others) > 0 {
		lines = append(lines, toolSkipLine(label, r.toolSkipHost(), r.record.ExitCode, others))
	}
	if len(marked) > 0 {
		lines = append(lines, toolSkipLine(label, r.record.Host, r.record.ExitCode, marked))
	}
	return lines
}

// toolSkipLine returns the stderr line of the run labelled label,
// describing the tests skipped for what their host lacks.
// host names the farm machine the tests were skipped on, and is empty for this machine.
// The line says the pass is not carried when exitCode is 0,
// and that those tests did not run otherwise.
// It ends with the way forward:
// give the machine that lacks it the program or capability its reason names, then re-run the same command.
// After a failed farm run it also names the option that runs the tests on this machine.
// It leaves that option out when this machine may not have one of the tests of skips.
func toolSkipLine(label, host string, exitCode int, skips []toolSkip) string {
	where, lacking := "this machine", "this machine"
	if host != "" {
		where, lacking = "the farm machine "+host, "the farm"
	}
	cause := fmt.Sprintf("%s skipped %s on %s", label, describeToolSkips(skips), where)
	wayForward := fmt.Sprintf("give %s the program or capability the reason names, then re-run the same command", lacking)
	if exitCode != 0 {
		if host != "" && !slices.ContainsFunc(skips, func(skip toolSkip) bool { return skip.absentHere }) {
			wayForward += fmt.Sprintf(", or run it with --%s %s, which runs those tests on this machine", hostFlag, beamsetting.GateHostLocal)
		}
		return fmt.Sprintf("gate test: %s, so those tests did not run; way forward: %s", cause, wayForward)
	}
	return gateslot.UncarriedPassLine(cause, wayForward)
}
