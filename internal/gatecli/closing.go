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
	} else if end.farmFault {
		c.unjudged.faulted = append(c.unjudged.faulted, runLabel(run)+" (not run)")
	}
}

// addLint records a lint step that found something, which judged the code.
// The step fails the call with exit 1 when nothing failed before it.
func (c *callFailures) addLint(label, outcome string) {
	c.unjudged.judged = true
	c.labels = append(c.labels, fmt.Sprintf("%s (%s)", label, outcome))
	if c.code == 0 {
		c.code, c.firstFailed = 1, label
	}
}

// unjudgedRuns collects a call's failures by whether each judged the code.
type unjudgedRuns struct {
	// crashed names the failed runs that crashed their test runner twice.
	crashed []string
	// pressured names the failed runs the memory guard stopped twice for a memory limit other load filled.
	pressured []string
	// lost names the failed runs whose prebuilt lym binary vanished while their tests used it.
	lost []string
	// faulted names the runs the farm's own state kept from a verdict, those that never ran included.
	faulted []string
	// lacking names the failed builds and runs whose shell found no such program, each with the program.
	lacking []string
	// judged is set once any other failure happened.
	judged bool
}

// add records the run or build labelled label, which ran and failed as end.
func (u *unjudgedRuns) add(label string, end runEnd) {
	switch {
	case end.missingToolchain != "":
		u.lacking = append(u.lacking, fmt.Sprintf("%s (exit %d, %s)", label, end.code, end.missingToolchain))
	case end.crash != "":
		u.crashed = append(u.crashed, fmt.Sprintf("%s (exit %d, %s)", label, end.code, end.crash))
	case end.pressureStop:
		u.pressured = append(u.pressured, fmt.Sprintf("%s (exit %d)", label, end.code))
	case end.prebuiltLost:
		u.lost = append(u.lost, fmt.Sprintf("%s (exit %d)", label, end.code))
	case end.farmFault:
		u.faulted = append(u.faulted, fmt.Sprintf("%s (exit %d)", label, end.code))
	default:
		u.judged = true
	}
}

// closingLine returns the line saying no failure of the call judged the code, or "" when one did or nothing failed.
// Otherwise it is the missing toolchain line when a run lacked a program, since no wait and no rerun ends that.
// Failing that, it is the first applicable of the farm fault, memory pressure, prebuilt-lost and runner crash lines,
// in that order.
func (u unjudgedRuns) closingLine() string {
	switch {
	case u.judged:
		return ""
	case len(u.lacking) > 0:
		return gateslot.MissingToolchainLine(strings.Join(u.lacking, ", "))
	case len(u.faulted) > 0:
		return gateslot.FarmFaultLine(strings.Join(u.faulted, ", "))
	case len(u.pressured) > 0:
		return gateslot.MemoryPressureLine(strings.Join(u.pressured, ", "))
	case len(u.lost) > 0:
		return gateslot.PrebuiltLostLine(strings.Join(u.lost, ", "))
	case len(u.crashed) > 0:
		return gateslot.RunnerCrashLine(strings.Join(u.crashed, ", "))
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
		return opening + ", and every one of them ran on this machine"
	}
	return fmt.Sprintf("%s, and %d of them did not run on this machine either, so this call's verdict does not cover them; "+
		"way forward: take the step the lines above name", opening, t.unrun)
}

// stopsCall reports whether a run that ended so stops a --stop-on-fail call.
// A failed or blocked run does.
// A run that crashed its test runner in its run and its rerun judged no code, so it does not.
// Nor does a run the memory guard stopped in its run and its rerun for a memory limit other load filled.
// Nor does one whose prebuilt lym binary vanished while its tests used it, or one the farm gave no verdict.
// Nor does one whose own shell, or whose build's, found no such program.
func stopsCall(end runEnd) bool {
	if end.missingToolchain != "" {
		return false
	}
	return end.blockedBy != "" || (end.ran && end.code != 0 && end.crash == "" && !end.pressureStop && !end.prebuiltLost && !end.farmFault)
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
// A resource shortage, a runner crash, a memory guard stop, a farm fault and a NuGet restore failure are named,
// with the way forward where one applies.
// A restore error would fail the same way on a rerun with the same packages.
// A cause that needs a second attempt to fail too is named only if that attempt failed.
func failedRunLabel(run tierRun, end runEnd) string {
	switch {
	case end.shortage != "":
		return fmt.Sprintf("%s (exit %d, a resource shortage, %q, in its run and its rerun: %s; way forward: re-run the same command once the machine's process load drops)", runLabel(run), end.code, end.shortage, gateslot.ShortageNote)
	case end.crash != "":
		return fmt.Sprintf("%s (exit %d, a runner crash, %s, in its run and its rerun with no failing test: the code under test was not judged)", runLabel(run), end.code, end.crash)
	case end.pressureStop:
		return fmt.Sprintf("%s (exit %d, a memory guard kill in its run and its rerun for a memory limit other load filled: an infrastructure stop, not a test failure; way forward: re-run the same command once that load ends)", runLabel(run), end.code)
	case end.farmFault:
		return fmt.Sprintf("%s (exit %d, a farm fault in its rerun: an infrastructure fault, not a test failure; way forward: re-run the same command once `lym gate status` shows that the farm takes runs)", runLabel(run), end.code)
	case end.restoreError != "":
		return fmt.Sprintf("%s (exit %d, a NuGet restore failure, %s: a package source the restore could not reach or a package it lacks, not a resource shortage; "+
			"way forward: run dotnet restore on this machine with its package sources reachable, then re-run the same command)", runLabel(run), end.code, end.restoreError)
	}
	return failureLabel(runLabel(run), end)
}

// failureLabel returns the label of a failed run or build named name, with its exit code.
// It names the program the shell did not find, when that is why it failed.
func failureLabel(name string, end runEnd) string {
	if end.missingToolchain != "" {
		return fmt.Sprintf("%s (exit %d, %s: an infrastructure stop, not a test failure)", name, end.code, end.missingToolchain)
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
	// crash is the signal name of a test runner that crashed in the run and its rerun with no failing test; empty otherwise.
	crash string
	// pressureStop is set when the memory guard stopped the run and its rerun for a memory limit other load filled.
	pressureStop bool
	// prebuiltLost is set when the run failed and the attempt that failed it lost its prebuilt lym binary.
	prebuiltLost bool
	// farmFault is set when the farm's own state failed the run's rerun with no code judged,
	// or no peer took the run.
	farmFault bool
	// missingToolchain says which program the run's command, or the build that blocked it, needed and did not find.
	// It is empty for any other end.
	missingToolchain string
	// restoreError is the code of the NuGet restore error the run's output holds, such as NU1301; empty otherwise.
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
}
