// failedruns.go reads which runs of a gate call failed, and what its failure report says of them, from the call's log.

package gateslot

import (
	"slices"
	"strings"
)

// ShortageNote is in the label of a run that failed on a resource shortage of its machine, in its run and its rerun.
const ShortageNote = "an environment error, not a test failure"

// FailedRuns returns the failed runs the last closing line in log names, in the line's order.
// Each comes with its outcome, such as `vet tier0 (exit 1)` or `lint comments (2 findings)`.
// A log with no closing line gives none.
func FailedRuns(log string) []string {
	named := ""
	for line := range strings.Lines(log) {
		if rest, found := strings.CutPrefix(strings.TrimSpace(line), FailedRunsPrefix); found {
			named = rest
		}
	}
	var runs []string
	depth, start := 0, 0
	for i, char := range named {
		switch {
		case char == '(':
			depth++
		case char == ')':
			depth--
		case char == ',' && depth == 0:
			runs = append(runs, strings.TrimSpace(named[start:i]))
			start = i + 1
		case char == ';' && depth == 0:
			return append(runs, strings.TrimSpace(named[start:i]))
		}
	}
	if last := strings.TrimSpace(named[start:]); last != "" {
		runs = append(runs, last)
	}
	return runs
}

// ReportFindings returns the lines the first failure report in log lists under its runs, trimmed, in report order.
// A log with no report gives none, and a cut report gives only the lines above its cut line.
func ReportFindings(log string) []string {
	lines := strings.Split(strings.ReplaceAll(log, "\r\n", "\n"), "\n")
	start := slices.Index(lines, FailureReportHeader)
	if start < 0 {
		return nil
	}
	var findings []string
	for _, line := range lines[start+1:] {
		if line == "" || strings.HasPrefix(line, failureReportEnd) || strings.HasPrefix(line, ReportCutPrefix) {
			break
		}
		text := strings.TrimSpace(line)
		if strings.HasPrefix(line, "  ") && text != ReportOutputLine {
			findings = append(findings, text)
		}
	}
	return findings
}
