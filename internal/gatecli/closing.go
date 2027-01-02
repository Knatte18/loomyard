// closing.go holds the rules that close a `lym gate test` call: which runs failed, the exit code they leave,
// and the closing lines, which name the failed runs, a halt, a --stop-on-fail stop, an unjudged failure,
// the tiers a card pass did not run and the runs that stayed off the farm, and count the tests the farm skipped.

package gatecli

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/output"
)

// refuseScope writes the error envelope of a call that could not derive its scope or scan its guard tests.
// The envelope marks the refusal as a scope refusal.
// It returns the call's exit code.
func refuseScope(out io.Writer, err error) int {
	return output.ErrFields(out, err.Error(), map[string]any{gateslot.ScopeRefusedKey: true})
}

// callFailures collects the failed runs of one call, in the order the call reached them.
// It holds the labels the closing line names, the exit code of the first failure and whether any failure judged the code.
// It also counts the tests the call's farm attempts skipped.
// It names the runs that stayed off a farm the call asked for.
type callFailures struct {
	// labels are the failed runs' labels, each failed build's before the first tier it blocked.
	labels []string
	// code is the exit code of the first failed run,
	// and firstFailed names that run;
	// both are zero while nothing failed.
	code        int
	firstFailed string
	// buildsNamed are the names of the failed builds that labels holds.
	buildsNamed []string
	unjudged    unjudgedRuns
	farmSkips   farmSkipTally
	// stayedHere are the runs this machine ran though the call asked for the farm, each with its cause.
	stayedHere []string
	// unselected are the labels of the tier runs in which the call's own picks selected no test.
	// unselectedLog is the log of the first of them.
	unselected    []string
	unselectedLog string
	// selectedSome is set once a tier run selected a test.
	selectedSome bool
}

// farmSkipTally counts the tests farm attempts skipped for a program or host capability the farm lacks.
type farmSkipTally struct {
	// skipped counts those tests, and unrun those of them that did not run on this machine either.
	skipped, unrun int
}

// addRun records the run of the plan that ended as end, when it failed or its build blocked it.
// It counts the run's farm skips, and notes a run that stayed off the farm, whatever its outcome.
func (c *callFailures) addRun(run tierRun, end runEnd) {
	if end.stayedHere != "" {
		c.stayedHere = append(c.stayedHere, fmt.Sprintf("%s (%s)", runLabel(run), end.stayedHere))
	}
	c.farmSkips.skipped += end.farmSkips.skipped
	c.farmSkips.unrun += end.farmSkips.unrun
	if !run.guardStep && !run.vetStep {
		switch end.selection {
		case selectionSome:
			c.selectedSome = true
		case selectionEmpty:
			if len(c.unselected) == 0 {
				c.unselectedLog = end.log
			}
			c.unselected = append(c.unselected, runLabel(run))
		}
	}
	if end.blockedBy != "" {
		if !slices.Contains(c.buildsNamed, end.blockedBy) {
			c.buildsNamed = append(c.buildsNamed, end.blockedBy)
			c.labels = append(c.labels, failureLabel(end.blockedBy, end))
			c.unjudged.add(end.blockedBy, end)
			if c.code == 0 {
				c.code, c.firstFailed = end.code, end.blockedBy
			}
		}
		c.labels = append(c.labels, runLabel(run)+" (blocked by the "+end.blockedBy+")")
	} else if end.ran && end.code != 0 {
		c.labels = append(c.labels, failedRunLabel(run, end))
		c.unjudged.add(runLabel(run), end)
		if c.code == 0 {
			c.code, c.firstFailed = end.code, runLabel(run)
		}
	} else {
		for _, cause := range []gateslot.UnjudgedCause{gateslot.CauseFarmFault, gateslot.CauseTentRefused} {
			if _, kept := end.unjudgedBy(cause); kept {
				c.unjudged.runs = append(c.unjudged.runs, gateslot.Unjudged{Cause: cause, Named: runLabel(run) + " (not run)"})
			}
		}
	}
}

// addLint records a lint step that found something or could not run.
// With no reasons the step judged the code; otherwise the first says why it judged none.
// The step fails the call with exit 1 when nothing failed before it.
func (c *callFailures) addLint(label, outcome string, reasons []gateslot.Unjudged) {
	if len(reasons) == 0 {
		c.unjudged.judged = true
	} else {
		c.unjudged.runs = append(c.unjudged.runs, gateslot.Unjudged{Cause: reasons[0].Cause, Named: label + " (not run)"})
	}
	c.labels = append(c.labels, fmt.Sprintf("%s (%s)", label, outcome))
	if c.code == 0 {
		c.code, c.firstFailed = 1, label
	}
}

// addNoTestSelected fails a call that passed so far though its own targets and words selected no test in any tier run.
// It returns the failed run for the failure report, which names those targets and words, and whether the call fails so.
// Each tier holds its own share of the tests, so a tier that selected none beside one that selected some fails nothing.
func (c *callFailures) addNoTestSelected(request testRequest) (failedRun, bool) {
	if c.code != 0 || c.selectedSome || len(c.unselected) == 0 {
		return failedRun{}, false
	}
	const outcome = "no test selected"
	for _, unselected := range c.unselected {
		c.addLint(unselected, outcome, nil)
	}
	label := strings.Join(c.unselected, ", ")
	var picks []string
	if len(request.targets) > 0 {
		picks = append(picks, "the targets "+renderTargetList(request.targets, " ", "targets"))
	}
	if len(request.args) > 0 {
		picks = append(picks, "the words after \"--\", "+strings.Join(request.args, " "))
	}
	return failedRun{label: label, outcome: outcome, log: c.unselectedLog, causes: []string{fmt.Sprintf(
		"gate test: no test ran, since none matches %s; way forward: check that they name tests that exist and belong to %s, "+
			"and that no ignore or skip mark and no filter of the tier or of the test runner's config leaves them out, then re-run the command",
		strings.Join(picks, " and "), label)}}, true
}

// testSelection says whether a run of the plan selected a test, as far as its counter tells.
type testSelection int

const (
	// selectionNone is for a run that started no test command.
	selectionNone testSelection = iota
	// selectionSome is for a run that selected a test, or whose counter does not tell that it selected none.
	selectionSome
	// selectionEmpty is for a run in which the call's own targets and words selected no test.
	selectionEmpty
)

// selectionOf returns the selection of a run of request's call that ended as result, under a tier of kind.
// A run that selected no test of a scope lym computed counts as one that started no test command.
func selectionOf(result tierResult, request testRequest, kind counterKind) testSelection {
	counts := tierCounts{discovered: result.record.Discovered, skipped: result.record.Skipped}
	switch {
	case result.record.Carried:
		return selectionSome
	case result.record.Command == "":
		return selectionNone
	case !result.selectedNothing && (kind.picksNone == nil || !kind.picksNone(request.args, counts)):
		return selectionSome
	case len(request.targets) > 0 || kind.picksByArgs(request.args):
		return selectionEmpty
	}
	return selectionNone
}

// unjudgedRuns collects a call's failures by whether each judged the code.
type unjudgedRuns struct {
	// runs holds each run and build that judged no code, labelled with its exit code, under one cause.
	// A run that the farm's own state, or a tent that did not start, kept from starting is among them.
	runs []gateslot.Unjudged
	// judged is set once any other failure happened.
	judged bool
}

// closingOrder is the order in which the causes of a call's unjudged runs decide its closing line.
// A tent that did not start comes first, then a missing program and a dependency the farm lacks.
// No wait and no rerun ends any of these.
// A cause it leaves out comes after those it lists.
var closingOrder = []gateslot.UnjudgedCause{
	gateslot.CauseTentRefused, gateslot.CauseMissingToolchain, gateslot.CauseFarmLack, gateslot.CauseFarmFault,
	gateslot.CauseMemoryPressure, gateslot.CausePrebuiltLost, gateslot.CauseRunnerCrash,
}

// add records the run or build labelled label, which ran and failed as end.
func (u *unjudgedRuns) add(label string, end runEnd) {
	if len(end.unjudged) == 0 {
		u.judged = true
		return
	}
	reason := end.unjudged[0]
	outcome := fmt.Sprintf("exit %d", end.code)
	if reason.Named != "" {
		outcome += ", " + reason.Named
	}
	u.runs = append(u.runs, gateslot.Unjudged{Cause: reason.Cause, Named: fmt.Sprintf("%s (%s)", label, outcome)})
}

// labelsOf returns the labels of the runs recorded under cause.
func (u unjudgedRuns) labelsOf(cause gateslot.UnjudgedCause) []string {
	var labels []string
	for _, run := range u.runs {
		if run.Cause == cause {
			labels = append(labels, run.Named)
		}
	}
	return labels
}

// closingLine returns the line saying no failure of the call judged the code, or "" when one did or nothing failed.
// The line gives one cause, the first by closingOrder, and names its runs alone.
func (u unjudgedRuns) closingLine() string {
	if u.judged {
		return ""
	}
	for _, cause := range closingOrder {
		if labels := u.labelsOf(cause); len(labels) > 0 {
			return gateslot.Unjudged{Cause: cause, Named: strings.Join(labels, ", ")}.Line()
		}
	}
	if len(u.runs) > 0 {
		cause := u.runs[0].Cause
		return gateslot.Unjudged{Cause: cause, Named: strings.Join(u.labelsOf(cause), ", ")}.Line()
	}
	return ""
}

// haltExitCode returns the exit code of a call that the run end halted.
// firstFailureCode is the code of the first failed run, the halting run included, or 0 when none failed.
// A run that ran and halted the call exits with firstFailureCode, or 1 when that is 0, since a halt is never green.
// Any other halt keeps its own code.
func haltExitCode(end runEnd, firstFailureCode int) int {
	switch {
	case end.ran && firstFailureCode == 0:
		return 1
	case end.ran:
		return firstFailureCode
	}
	return end.code
}

// printFailedRuns writes the closing line naming every failed run to stderr, and nothing when failures is empty.
// A line written because a run halted the call says the later runs did not run.
func printFailedRuns(stderr io.Writer, failures []string, firstFailed string, halted bool) {
	if len(failures) == 0 {
		return
	}
	suffix := ""
	if halted {
		suffix = "; the call stopped there, so later runs did not run"
	}
	printLine(stderr, fmt.Sprintf("%s%s; the exit code is %s's%s", gateslot.FailedRunsPrefix, strings.Join(failures, ", "), firstFailed, suffix))
}

// printClosing writes the call's closing lines to stderr.
// They name every failed run, count the farm's skips and name the runs that stayed off a farm the call asked for.
// halted says a run halted the call.
func (c callFailures) printClosing(stderr io.Writer, halted bool) {
	printFailedRuns(stderr, c.labels, c.firstFailed, halted)
	for _, line := range []string{c.farmSkips.line(), c.stayedHereLine()} {
		if line != "" {
			printLine(stderr, line)
		}
	}
}

// stayedHereLine returns the closing line naming the runs this machine ran though the call asked for the farm.
// It returns "" when there is none.
// Such a call's exit code would otherwise read as the farm's verdict.
func (c callFailures) stayedHereLine() string {
	if len(c.stayedHere) == 0 {
		return ""
	}
	return "gate test: not on the farm: the call asked for the farm, and this machine ran " + strings.Join(c.stayedHere, ", ")
}

// stayedHereCause returns why this machine ran the run of record though the call's host is farm.
// It returns "" for a run on the farm and one of a call that did not ask for the farm.
// It also returns "" for a run that started neither a command nor a build.
func (e *execution) stayedHereCause(record gateslot.RunRecord) string {
	asked := e.request.host == beamsetting.GateHostFarm || e.farmPinned()
	startedNothing := record.Command == "" && !e.builtHere
	if !asked || record.Carried || startedNothing || e.placement == nil || e.placement.Machine != gateslot.MachineLocal.String() {
		return ""
	}
	return e.placement.Cause
}

// line returns the closing line counting the tests the farm skipped and those of them that did not run on this machine,
// or "" when the farm skipped none.
// A count of tests that ran on neither machine says the call's verdict does not cover them.
// A test that fails here would otherwise pass unnoticed while the farm skips it.
func (t farmSkipTally) line() string {
	if t.skipped == 0 {
		return ""
	}
	tests := "1 test"
	if t.skipped > 1 {
		tests = fmt.Sprintf("%d tests", t.skipped)
	}
	opening := "gate test: farm skips: the farm skipped " + tests + " for a missing program or host capability"
	if t.unrun == 0 {
		return opening + ", and every one of them, or the test above it, ran on this machine"
	}
	return fmt.Sprintf("%s, and %d of them did not run on this machine either, so this call's verdict does not cover them; "+
		"way forward: take the step the lines above name", opening, t.unrun)
}

// stopsCall reports whether a run that ended so stops a --stop-on-fail call.
// A failed or blocked run does, unless it judged no code.
func stopsCall(end runEnd) bool {
	return len(end.unjudged) == 0 && (end.blockedBy != "" || end.ran && end.code != 0)
}

// stopOnFailLine returns the stderr line for a --stop-on-fail stop, naming the failed run and every skipped run.
func stopOnFailLine(failed string, skipped []tierRun) string {
	labels := make([]string, len(skipped))
	for i, run := range skipped {
		labels[i] = runLabel(run)
	}
	return fmt.Sprintf("gate test: --%s ended the call after %s failed, so %s did not run", gateslot.StopOnFailFlag, failed, strings.Join(labels, ", "))
}

// notRunSuffix ends the closing line naming the declared tiers a passing card-scope pass did not run.
const notRunSuffix = " did not run, so this pass is not green for them"

// printNotRunTiers writes the closing line naming the tiers with these numbers that did not run to stderr,
// and nothing when numbers is empty.
// The line keeps a card-scope pass from reading as green for tiers it never ran.
func printNotRunTiers(stderr io.Writer, numbers []int) {
	if len(numbers) == 0 {
		return
	}
	printLine(stderr, "gate test: "+tierNames(numbers)+notRunSuffix)
}

// failedRunLabel returns the label of a run that ran and failed, with the run's exit code.
// It names a resource shortage, a runner crash, a memory guard stop, a farm fault and a NuGet restore failure.
// It also names a dependency the farm lacked twice.
// The way forward follows where one applies.
// A restore error would fail the same way on a rerun with the same packages.
// A cause that needs a second attempt to fail too is named only if that attempt failed.
func failedRunLabel(run tierRun, end runEnd) string {
	if end.shortage != "" {
		return fmt.Sprintf("%s (exit %d, a resource shortage, %q, in its run and its rerun: %s; way forward: re-run the same command once the machine's process load drops)", runLabel(run), end.code, end.shortage, gateslot.ShortageNote)
	}
	// A run that lacked a program on a faulty farm is labelled by the farm fault, so the loop passes over the other causes.
	for _, reason := range end.unjudged {
		switch reason.Cause {
		case gateslot.CauseRunnerCrash:
			return fmt.Sprintf("%s (exit %d, a runner crash, %s, in its run and its rerun with no failing test: the code under test was not judged)", runLabel(run), end.code, reason.Named)
		case gateslot.CauseMemoryPressure:
			return fmt.Sprintf("%s (exit %d, a memory guard kill in its run and its rerun for a memory limit other load filled: an infrastructure stop, not a test failure; way forward: re-run the same command once that load ends)", runLabel(run), end.code)
		case gateslot.CauseFarmLack:
			return fmt.Sprintf("%s (exit %d, the farm lacks the same dependency in its run and its rerun, %s: no test failure, and waiting does not help; way forward: re-run the same command with `--%s %s`)",
				runLabel(run), end.code, reason.Named, hostFlag, beamsetting.GateHostLocal)
		case gateslot.CauseFarmFault:
			return fmt.Sprintf("%s (exit %d, a farm fault in its rerun: an infrastructure fault, not a test failure; way forward: re-run the same command once `lym gate status` shows that the farm takes runs)", runLabel(run), end.code)
		}
	}
	if end.restoreError != "" {
		return fmt.Sprintf("%s (exit %d, a NuGet restore failure, %s: a package source the restore could not reach or a package it lacks, not a resource shortage; "+
			"way forward: run dotnet restore on this machine with its package sources reachable, then re-run the same command)", runLabel(run), end.code, end.restoreError)
	}
	return failureLabel(runLabel(run), end)
}

// failureLabel returns the label of a failed run or build named name, with its exit code.
// It names the program the shell did not find, when that is why it failed.
func failureLabel(name string, end runEnd) string {
	if missing, lacked := end.unjudgedBy(gateslot.CauseMissingToolchain); lacked {
		return fmt.Sprintf("%s (exit %d, %s: an infrastructure stop, not a test failure)", name, end.code, missing.Named)
	}
	return fmt.Sprintf("%s (exit %d)", name, end.code)
}

// runEnd is how one run of the plan ended: its exit code, and whether the call stops there.
// A run halts the call on a refusal, a slot wait that did not end with the slots held and a cancelled context;
// a run whose command failed does not.
type runEnd struct {
	code int
	halt bool
	// ran is whether the run's command reached an outcome, not a refusal or a slot wait that ended the call.
	ran bool
	// blockedBy names the build step the tier opts into when it failed, so no command ran; empty otherwise.
	// code is then the build's exit code.
	blockedBy string
	// shortage is the resource-shortage marker when the run and its rerun both failed on one; empty otherwise.
	shortage string
	// unjudged are the reasons the run, or the build that blocked it, judged no code, none for any other end.
	// The first is the one the call's closing line counts the run under.
	unjudged []gateslot.Unjudged
	// restoreError is the code of the NuGet restore error in the output of a run with no failing test, such as NU1301;
	// empty otherwise, and for a run that failed only on a budget, cost or test-count finding.
	restoreError string
	// log is the log path of the run's record, empty for a run that wrote none.
	log string
	// fallback is why a farm run ran nothing, so the tier still has to run on this machine.
	fallback string
	// stayedHere is why this machine ran the run though the call asked for the farm; empty otherwise.
	stayedHere string
	// localOnly is set with fallback when the run cannot be sent to any farm, so no other peer would take it either.
	localOnly bool
	// budget names the packages the run's budget and cost findings name; empty when it has none.
	budget []string
	// testsChanged names those of budget whose test or fixture files the change under test touches.
	testsChanged []string
	// baselinesBehind names those of budget whose cost finding names a landing the tree lacks.
	baselinesBehind []string
	// budgetOnly is set when the run's only failure is a budget finding.
	budgetOnly bool
	// toolSkipped is set when a test of the run skipped for what its host lacks, so its pass is not carried.
	toolSkipped bool
	// farmSkips counts the tests a farm attempt of the run skipped for what the farm lacks, and those that then ran nowhere.
	farmSkips farmSkipTally
	// budgetUnconfirmed is set when the run's budget re-run confirmed no time, or confirmed a CPU time only on a loaded host.
	// Its pass is then not carried.
	budgetUnconfirmed bool
	// selection says whether the run selected a test.
	selection testSelection
}

// unjudgedBy returns the reason of cause among those the run judged no code for, and false when it is none of them.
func (end runEnd) unjudgedBy(cause gateslot.UnjudgedCause) (reason gateslot.Unjudged, ok bool) {
	for _, reason := range end.unjudged {
		if reason.Cause == cause {
			return reason, true
		}
	}
	return gateslot.Unjudged{}, false
}

// unjudgedReasons returns the reasons result, how run ended, judged no code, the one its closing line counts first.
// A run can have two, such as a program missing on a farm that also lacks a dependency of the run.
func (e *execution) unjudgedReasons(run tierRun, result tierResult) []gateslot.Unjudged {
	reasons := lackedProgram(e.missingToolchainOf(run, result.record, result.log))
	if result.crash != "" {
		reasons = append(reasons, gateslot.Unjudged{Cause: gateslot.CauseRunnerCrash, Named: result.crash})
	}
	if result.pressureStop {
		reasons = append(reasons, gateslot.Unjudged{Cause: gateslot.CauseMemoryPressure})
	}
	if result.prebuiltLost && result.record.ExitCode != 0 {
		reasons = append(reasons, gateslot.Unjudged{Cause: gateslot.CausePrebuiltLost})
	}
	reasons = append(reasons, outsideServiceFault(result)...)
	faulted := faultedOnFarm(result) && e.ctx.Err() == nil
	if faulted && len(result.lackedAgain) > 0 {
		// The closing line that names the reason is read up to its first semicolon.
		named := strings.ReplaceAll(describeFarmLacks(result.lackedAgain), ";", ",")
		return append(reasons, gateslot.Unjudged{Cause: gateslot.CauseFarmLack, Named: named})
	}
	return append(reasons, faultOfFarm(faulted)...)
}

// lackedProgram returns the reason of a run or build that did not find a program.
// missing says which, such as "cc not found"; an empty one gives no reason.
func lackedProgram(missing string) []gateslot.Unjudged {
	if missing == "" {
		return nil
	}
	return []gateslot.Unjudged{{Cause: gateslot.CauseMissingToolchain, Named: missing}}
}

// faultOfFarm returns the reason of a run the farm's own state kept from a verdict, and none when faulted is false.
func faultOfFarm(faulted bool) []gateslot.Unjudged {
	if !faulted {
		return nil
	}
	return []gateslot.Unjudged{{Cause: gateslot.CauseFarmFault}}
}
