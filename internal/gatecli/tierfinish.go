// tierfinish.go turns how the commands of a tier run ended into the run's result:
// its exit code, run record, causes and the tests it left unrun.

package gatecli

import (
	"bytes"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
)

// tierEnd is how the commands of a tier run ended.
type tierEnd struct {
	// started is when the attempt began, which the record's wall time counts from.
	started time.Time
	// exit is the exit code of the commands.
	exit int
	// commands are the commands as rendered.
	commands []string
	// stops is what the guards stopped.
	stops gaterun.Stops
	// peaks is the most memory each of the tier's own commands that ran held.
	peaks []commandPeaks
	// left are the invocations with a command that may not have run, since one before it ended the run.
	left []invocation
	// causes are the lines, already printed and logged, that say why an invocation whose command passed failed the run.
	causes []string
	// timedOut is set when the tier's timeout ended the commands.
	timedOut bool
	// timeout is the tier's timeout.
	timeout time.Duration
	// trimpathNote is the line saying the tier built with `-trimpath`, empty when it did not.
	trimpathNote string
	// lastQuiet names what the last command still ran in a silence that lasted to its end, empty for none.
	lastQuiet string
	// tentRefused is set when the refusal that comes with the end is for want of a tent.
	tentRefused bool
}

// finishTierRun turns how the commands of run ended into the run's result.
// counter must already have read their output, and logBuffer holds the run's log so far.
// It prints and logs the lines of a test filter that was not used, of a timeout and of what the guards stopped.
// After a timeout or a memory kill it logs the tests that never reported a result and counts them among the causes.
// After a timeout with no such test known, the last line on what a quiet command still ran takes their place.
// It fails a passing run in which a package that holds a test of the tier ran none.
// The result of a failed run names the Go tests the failure kept from running.
// The record keeps the slowest tests of each package the run ran whole, and the most memory each package held.
func finishTierRun(run tierRun, request testRequest, counter counter, end tierEnd, logBuffer *bytes.Buffer) tierResult {
	exit, stops := end.exit, end.stops
	record := gateslot.RunRecord{Tier: run.number, ScopeForm: run.scopeForm, Slots: run.tier.Slots, GuardStep: run.guardStep, Start: end.started}
	if err := counter.Flush(); err != nil {
		logger.Warn("gate test: could not flush the tier's output", "tier", tierName(run.number), "cause", err)
	}
	counted := counter.result()

	causes := slices.Clone(end.causes)
	if counted.ignoredFilter {
		line := ignoredFilterLine(run.number)
		logBuffer.WriteString(line + "\n")
		printLine(request.stderr, line)
		if exit != 0 {
			causes = append(causes, line)
		}
	}
	if exit != 0 {
		// A crashed test host fails the run with no failed test, so its results file's message is the only cause.
		for _, line := range resultsFileLines(run, counter) {
			logBuffer.WriteString(line + "\n")
			printLine(request.stderr, line)
			causes = append(causes, line)
		}
	}
	if end.timedOut {
		line := gateslot.TierTimeoutLine(tierName(run.number), end.timeout)
		logBuffer.WriteString(line + "\n")
		printLine(request.stderr, line)
		causes = append(causes, line)
	}
	if stops.ProcessCap != "" {
		logBuffer.WriteString(stops.ProcessCap + "\n")
		printLine(request.stderr, stops.ProcessCap)
		causes = append(causes, stops.ProcessCap)
	}
	// Of the memory lines only the cap line is printed here: each kill's line is already on stderr.
	if stops.MemoryCap != "" {
		printLine(request.stderr, stops.MemoryCap)
	}
	memoryLines := stops.MemoryLines()
	for _, line := range memoryLines {
		logBuffer.WriteString(line + "\n")
		causes = append(causes, line)
	}
	if end.timedOut || len(memoryLines) > 0 {
		opening := openingAfterTimeout
		if len(memoryLines) > 0 {
			opening = openingAfterMemoryKill
		}
		line := unfinishedTestsLine(counted.unfinished, opening)
		if line == "" && end.timedOut {
			line = end.lastQuiet
		}
		if line != "" {
			logBuffer.WriteString(line + "\n")
			causes = append(causes, line)
		}
	}
	exit = gatecore.ForcedExit(gatecore.ExitFacts{Exit: exit, TimedOut: end.timedOut, ProcessCapped: stops.ProcessCap != "", MemoryStopped: len(memoryLines) > 0})

	if exit == 0 {
		if line := emptyTierFailure(run, request.root, counted.testsRun, request.args); line != "" {
			exit = gatecore.FailedExit
			logBuffer.WriteString(line + "\n")
			printLine(request.stderr, line)
			causes = append(causes, line)
		}
	}

	var unrun []string
	if exit != 0 {
		unrun = unrunTestLines(run, request, counted.cutShort, end.left)
	}
	counts := counter.Counts()
	ended := time.Now()
	record.Command = strings.Join(end.commands, "; ")
	if len(run.invocations) > 0 {
		record.RunDir = resolveRunDir(request.root, run.invocations[0].dir)
	}
	record.End = ended
	record.WallSec = ended.Sub(end.started).Seconds()
	record.ExitCode = exit
	record.TimedOut = end.timedOut
	record.Outcome = gatecore.RunOutcome(exit)
	record.Discovered, record.Passed, record.Failed, record.Skipped = counts.discovered, counts.passed, counts.failed, counts.skipped
	record.Uncounted = run.tier.CountsNoTests()
	record.Launches = counted.launches
	recordPeaks(&record, run, request.root, end.peaks, counted)
	record.PeaksPartial = holdsPartialPeaks(run, request)
	// The filter is judged on the call's own words, since the gate's own skip of held tests leaves a package whole.
	// Neither a skip of a watched test nor a test skipped for what the host lacks does.
	if !run.guardStep {
		whole := maps.Clone(counted.packageTimes)
		maps.DeleteFunc(whole, func(pkg string, _ packageTime) bool { return run.skipsWatchedIn(pkg) })
		for _, skip := range counted.toolSkips {
			delete(whole, skip.pkg)
		}
		record.SlowestTests = wholeSlowestTests(whole, request.args)
	}
	record.Failures = testFailures(counted.failures)
	record.GuardKills = killedBinaries(stops.GuardKills)
	_, lost := gateslot.FindPrebuiltLostNotice(logBuffer.String())
	runtimeCrash := ""
	if exit != 0 {
		runtimeCrash = counted.runtimeCrash
	}
	return tierResult{
		runtimeCrash: runtimeCrash,
		startedTests: counted.startedTests, startedBinaries: counted.startedBinaries,
		record: record, log: logBuffer.Bytes(), trimpathNote: end.trimpathNote, prebuiltLost: lost,
		processCapped: stops.ProcessCap != "", memoryStopped: len(stops.MemoryLines()) > 0,
		slicePressure: stops.SlicePressureOnly() && record.Failed == 0 && !failedBeyondKills(counted.failures),
		failures:      counted.failures, causes: causes, unparsed: counted.unparsed, packageTimes: counted.packageTimes,
		buildErrors: counted.buildErrors, unrun: unrun, toolSkips: counted.toolSkips, outcomes: counted.outcomes,
		selectedNothing: counted.selectedNothing, cutShort: counted.cutShort,
	}
}

// killedBinaries returns what a run record says of each of kills.
func killedBinaries(kills []gaterun.GuardKill) []gateslot.GuardKill {
	var killed []gateslot.GuardKill
	for _, kill := range kills {
		killed = append(killed, kill.Killed)
	}
	return killed
}
