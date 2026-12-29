// failedstep.go names what failed in a verify run that names no failing test.
// It also tells a failure that no source edit can fix.

package weaverengine

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// causeExcerptBytes bounds the findings or the log tail a stop's cause quotes,
// so that the failed step and the log path beside it stay within the cause's own bound.
const causeExcerptBytes = 200

// failedStep names the failed step of a verify run whose output names no failing test.
// That is the error the gate call ended on, or its failed runs with the start of their findings.
// It is empty when output names neither.
func failedStep(output string) string {
	if call, ended := verifytree.FindEndedCall(output); ended {
		return "the gate call ended before any run failed: " + call.Error
	}
	step := strings.Join(gateslot.FailedRuns(output), ", ")
	findings := strings.Join(gateslot.ReportFindings(output), " ")
	if step == "" || findings == "" {
		return step
	}
	if len(findings) > causeExcerptBytes {
		findings = strings.ToValidUTF8(findings[:causeExcerptBytes], "") + "..."
	}
	return step + ": " + findings
}

// unfixableCause says why no source edit can fix the failed run res, whose log holds output.
// It is empty for a failure an edit may fix, a refused scope included, since the tree's own code can cause one.
// A resource shortage counts only when the output names no failing test.
func unfixableCause(res verifytree.Result, output string) string {
	if res.TimedOut {
		return ""
	}
	if res.ExitCode < 0 && res.Detail != "" {
		return "its shell could not start: " + res.Detail
	}
	if call, ended := verifytree.FindEndedCall(output); ended && !call.ScopeRefused {
		return "the gate call ended before any run failed: " + call.Error
	}
	failedTest := func(failure runplan.VerifyFailure) bool { return failure.Kind == runplan.FailureKindTest }
	if slices.ContainsFunc(runplan.ParseVerifyRun(output, false), failedTest) {
		return ""
	}
	runs := gateslot.FailedRuns(output)
	judgedCode := func(run string) bool { return !strings.Contains(run, gateslot.ShortageNote) }
	if len(runs) == 0 || slices.ContainsFunc(runs, judgedCode) {
		return ""
	}
	return "its machine ran short of resources: " + strings.Join(runs, ", ")
}

// noCodeJudgedFindings words the failed batch gate run res when it judged no code, and is empty for one that judged some.
// Such a run is an unjudged one, one whose shell could not start,
// or a gate call that ended on its own error with no refused scope.
func noCodeJudgedFindings(res verifytree.Result) (string, error) {
	verdict := res.Verdict()
	if verdict == verifytree.VerdictUnjudged {
		return unjudgedFindings(res), nil
	}
	if verdict == verifytree.VerdictNoExit && res.Detail != "" {
		return fmt.Sprintf("The batch gate failed because its shell could not start: %s. No change to the code mends it; output: %s.", res.Detail, res.Log), nil
	}
	output, err := readVerifyLog(res.Log)
	if err != nil {
		return "", err
	}
	call, ended := verifytree.FindEndedCall(output)
	if !ended || call.ScopeRefused || res.TimedOut {
		return "", nil
	}
	return fmt.Sprintf("The batch gate failed, and the gate call ended before any run failed: %s. No change to the code mends it; output: %s.", call.Error, res.Log), nil
}

// unfixableFindings words the halt of a verify that failed as res for cause, which no source edit can fix.
func unfixableFindings(res verifytree.Result, cause string) string {
	return fmt.Sprintf("The verify command failed twice, and %s. No change to the code mends it, so no fixer starts; way forward: clear that cause, then run the verify again; output: %s.", cause, res.Log)
}
