// tierresult.go declares the result of one tier run, on this machine or on the farm.

package gatecli

import (
	"io"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/lymnet/farmwire"
)

// tierResult is how one tier run ended.
type tierResult struct {
	// record is the run record, still to be completed before it is written, with its per-package launch list.
	record gateslot.RunRecord
	// startedTests and startedBinaries count the tests and the test binaries the run's commands started.
	// Both are zero for a counter that does not read packages, and on the merged result of a run of copies.
	startedTests, startedBinaries int
	// log is the run's whole output as the counter passed it on, with the timeout line when the tier timed out.
	log []byte
	// refusal is set instead of an outcome when the tier cannot run at all: prebuild, render or shell start failed.
	refusal string
	// tentRefused is set with refusal when no tent started for the tier or its build, so nothing ran.
	tentRefused bool
	// trimpathNote is the line saying the tier built with `-trimpath`, empty when it did not or ran no command.
	trimpathNote string
	// buildFailed is set when the build step before the tier failed or timed out, so the tier ran no command.
	buildFailed bool
	// shortage is the marker of a tier that failed on a shortage in its run and again in its rerun; empty otherwise.
	shortage string
	// crash names the crash of a tier that crashed its test runner in its run and again in its rerun; empty otherwise.
	crash string
	// runtimeCrash names the fatal error of its own that a runtime of the failed run died of, empty when it printed none.
	runtimeCrash string
	// processCapped is set when the process cap killed the run's processes, which rules out a rerun for a shortage.
	processCapped bool
	// memoryStopped is set when the memory guard or a memory cap of the command's scope killed a process of the run;
	// such a run is never rerun, bar one whose stops were all slice-pressure kills.
	memoryStopped bool
	// slicePressure is set when other load filled the memory limit, so the run judged no code and is rerun once.
	// Every stop was then a slice-pressure kill, with no failed test and no package failed but by a killed binary.
	slicePressure bool
	// pressureStop is set on a rerun when the run and its rerun both ended on slice-pressure kills alone; false otherwise.
	pressureStop bool
	// prebuiltLost is set when the attempt that gave the run its failure noted that its prebuilt lym binary vanished.
	prebuiltLost bool
	// failures, causes and unparsed feed the failure report: failed tests, lines the verb states, and unparsed output.
	failures []runFailure
	causes   []string
	unparsed []string
	// buildErrors are the error lines the failures do not explain, listed after them.
	buildErrors []string
	// unrun are the failure report's lines naming the tests the failure kept from running.
	unrun []string
	// cutShort are the packages with a failed test whose test binary ended before its last test.
	cutShort []string
	// notes are lines the failure report prints that state no cause of the failure.
	notes []string
	// strayLine is the stray-file line the run failed on, empty when it left no new untracked file.
	strayLine string
	// editedLine is the line naming the files a farm run wrote that were edited in the worktree meanwhile, empty for none.
	editedLine string
	// copies holds the result of each copy when the tier ran as --copies copies; empty for a tier run that ran once.
	copies []tierResult
	// noVerdict is the line saying why a farm attempt judged no code, empty for any other result.
	noVerdict string
	// resultsMissing is set when the farm's command failed, was not stopped, and sent back no whole results file.
	// noVerdict is set with it.
	resultsMissing bool
	// failedWithoutResults is set when the farm's command failed of its own and sent back no whole results file.
	// noVerdict is set with it.
	failedWithoutResults bool
	// fallback is why a farm attempt ran nothing and left no record, so the tier can run on this machine.
	fallback string
	// localOnly is set with fallback when the run cannot be sent to any farm, so no other peer would take it either.
	localOnly bool
	// rerunWait is the slot wait of a rerun that took local slots of its own after a farm attempt; zero otherwise.
	rerunWait slotWait
	// sentBase is the base tree a farm attempt that finished sent to the farm; empty when it sent the whole tree.
	sentBase string
	// farmExtraToolchains are the toolchains of languages besides the run's own that a farm attempt's run had on PATH.
	farmExtraToolchains []farmwire.Toolchain
	// farmBusyShare is the busy share of its CPUs' time a farm read around a run that asks for it; 0 when it read none.
	farmBusyShare float64
	// busyInOwnSlots is the busy share of this machine's CPUs read just after a budget re-run that took slots of its own.
	// It is nil for any other run.
	busyInOwnSlots *float64
	// packageTimes holds the measured time of each package the run's counter read; nil for a counter that reads none.
	packageTimes map[string]packageTime
	// budgetOnly is set when the run's only failure is a budget finding.
	budgetOnly bool
	// toolSkips are the tests that skipped for a program not on the PATH, or a host capability, of the host the run ran on.
	toolSkips []toolSkip
	// toolSkipsHere and failedHere say toolSkips skipped, or the run failed, on this machine after a farm attempt passed.
	toolSkipsHere, failedHere bool
	// farmSkips are the tests a farm attempt of the run skipped for a program or host capability the farm lacks.
	farmSkips []toolSkip
	// lackedAgain are the dependencies the farm lacked in this farm rerun and in the attempt it repeats alike.
	lackedAgain []string
	// farmSkipsRanHere says a run on this machine that held farmSkips followed that attempt.
	farmSkipsRanHere bool
	// outcomes holds the counts of each test that ran; nil for a counter that reads none.
	outcomes map[testKey]tierCounts
	// selectedNothing is set when the test runner selected no test in any of the run's invocations.
	selectedNothing bool
}

// failOnStrayFiles fails r for the files its run left in the worktree, which line names.
// The line goes to stderr and the log, joins the causes and is kept in strayLine.
// The exit code turns to 1 when the run was passing, and stays otherwise.
func (r *tierResult) failOnStrayFiles(stderr io.Writer, line string) {
	r.log = append(r.log, line+"\n"...)
	printLine(stderr, line)
	r.causes = append(r.causes, line)
	r.strayLine = line
	if r.record.ExitCode == 0 {
		r.record.ExitCode = 1
		r.record.Outcome = "failed"
	}
}
