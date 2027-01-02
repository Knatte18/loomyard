// tierretry.go reruns a tier once when its failure judged no code:
// a resource shortage, a crash of its test runner, or a memory limit that other load filled.

package gatecli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

// shortageMarkers are lowercase fragments of the errors a process or thread creation prints.
// They appear when the user's task limit or the machine's process table is momentarily exhausted:
// Go's fork/exec and thread-creation EAGAIN and a shell's failed fork.
var shortageMarkers = []string{"resource temporarily unavailable", "failed to create new os thread", "cannot fork"}

// resourceShortage returns the first of shortageMarkers that log holds, matched without case.
// It returns "" when log holds none.
func resourceShortage(log []byte) string {
	lower := bytes.ToLower(log)
	for _, marker := range shortageMarkers {
		if bytes.Contains(lower, []byte(marker)) {
			return marker
		}
	}
	return ""
}

// failedOnShortage returns the shortage marker of a tier run that failed with no failing test.
// It returns "" for a run that timed out or hit a NuGet restore error, and for one that kept an edited file.
// An error counts whether or not its line calls it one, and any other result gives "" too.
// A run the process cap or a memory guard stopped is among those:
// its shortage is the runaway's own, or its restore's missing package.
// A rerun on the same machine would only repeat either.
// A failing test says something about the code under test, whatever else the log names.
func failedOnShortage(result tierResult) string {
	if result.refusal != "" || result.buildFailed || result.record.ExitCode == 0 || result.record.TimedOut || result.processCapped || result.memoryStopped || result.editedLine != "" || holdsRestoreError(result.log) {
		return ""
	}
	if result.record.Failed > 0 || len(result.record.Failures) > 0 {
		return ""
	}
	return resourceShortage(result.log)
}

// runnerCrash returns the name of the crash that ended a tier run with no failing test.
// It is a crash signal, given by an exit code of 128 plus the signal's number, as a shell reports it.
// Otherwise it is the fatal error of its own that a runtime of the run died of, whatever the exit code.
// It returns "" for any other result.
// A refusal, a blocked or timed-out run and a run with a failing test are no crash:
// each says something about the code under test, or none ran.
// A runtime's error in a run that the process cap or a memory guard stopped is none either.
func runnerCrash(result tierResult) string {
	if result.refusal != "" || result.buildFailed || result.record.TimedOut || result.record.Failed > 0 || len(result.record.Failures) > 0 {
		return ""
	}
	if signal := crashSignalOf(result.record.ExitCode); signal != "" {
		return signal
	}
	if result.processCapped || result.memoryStopped {
		return ""
	}
	return result.runtimeCrash
}

// stoppedOnSlicePressure reports whether a tier run that ran and did not time out ended on slice-pressure kills alone.
func stoppedOnSlicePressure(result tierResult) bool {
	return result.refusal == "" && !result.buildFailed && !result.record.TimedOut && result.slicePressure
}

// retryTier runs attempt, the tier named tier, and returns its result.
// It reruns the tier after delay if the run failed on a shortage, or crashed its test runner, with no failing test.
// It does so too if the memory guard stopped the run for a memory limit other load filled.
// None of them judges the code under test.
// The record of every attempt stopped so, the first or the rerun, carries MemoryPressure.
// The line announcing the rerun goes to stderr and opens the rerun's log.
// Once the delay has passed, recordFirst gets the first run's result,
// so its record stays on file beside the rerun's, which is marked Rerun.
// A rerun that fails on a shortage again carries its marker in shortage,
// and a rerun that crashes after a first run that crashed carries its crash's name in crash and its record's RunnerCrash.
// A rerun that the guard stops so after a first run it stopped so carries pressureStop.
// A rerun that crashes after a first run that failed on a shortage carries no crash:
// only one of the two runs crashed.
// A ctx cancelled before or during the delay returns the first result.
func retryTier(ctx context.Context, stderr io.Writer, tier string, delay time.Duration, attempt func() tierResult, recordFirst func(tierResult)) tierResult {
	result := attempt()
	result.record.MemoryPressure = stoppedOnSlicePressure(result)
	marker := failedOnShortage(result)
	crash := ""
	if marker == "" {
		crash = runnerCrash(result)
	}
	pressured := marker == "" && crash == "" && stoppedOnSlicePressure(result)
	if (marker == "" && crash == "" && !pressured) || ctx.Err() != nil {
		return result
	}
	cause := fmt.Sprintf("failed on a resource shortage (%q in its output), an environment error a rerun clears", marker)
	if crash != "" {
		cause = fmt.Sprintf("crashed its test runner (exit %d, %s) with no failing test, which judges no code", result.record.ExitCode, crash)
		result.record.RunnerCrash = crash
	}
	if pressured {
		cause = "had a test binary killed by the memory guard for a memory limit other load filled, which judges no code"
	}
	line := fmt.Sprintf("gate test: %s %s; running it once more in %s", tier, cause, delay)
	printLine(stderr, line)
	logger.Warn("gate test: rerunning a tier that failed on its environment", "tier", tier, "marker", marker, "crash", crash, "delay", delay)
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return result
	case <-timer.C:
	}
	recordFirst(result)
	retried := attempt()
	markRerun(&retried, line, crash, pressured)
	return retried
}
