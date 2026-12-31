// verdict.go renders a task's regression check from its committed drift records.
// The result is a markdown section.

package driftengine

import (
	"fmt"
	"strings"
)

// verdictHeading is the heading that opens the regression check section.
const verdictHeading = "## Regression check"

// Verdict renders the task's regression check as a markdown section from its drift records and runs no capture.
// The section names the scope.
// Unless the scope is off, it also names the capture files and keys left out as metadata,
// the open ranges the judge looked into, and the parent's amendments.
// For a scope that is on and not deferred, it says the check was not run when no check is recorded.
// Otherwise it names the commit the counted baseline was captured at, when a commit recorded one,
// the last check's outcome with its counts, or with its exit code for a command diff,
// the expectation entries no cell used outside a command diff,
// and each loosened check with its ruling and cause.
// It returns "" when no scope record exists, so the task carries no section, and it creates no directory.
func Verdict(d Deps) (string, error) {
	records, err := ReadRecords(d)
	if err != nil {
		return "", err
	}
	if !records.ScopeFound {
		return "", nil
	}
	baseline, found, err := d.TrailerCommit(BaselineTrailerKey, false)
	if err != nil {
		return "", fmt.Errorf("drift: find the oldest %s commit for the verdict: %w", BaselineTrailerKey, err)
	}
	baseHead := ""
	if found {
		baseHead = baseline.CodeHead
	}
	return renderVerdict(records, baseHead), nil
}

// renderVerdict renders rec as the markdown regression check section.
// baseHead is the commit the counted baseline was captured at, empty when no commit recorded one.
func renderVerdict(rec Records, baseHead string) string {
	scope := rec.Scope
	lines := []string{verdictHeading, "", "- Scope: " + scopeText(scope)}
	if scope.Scope == ScopeOff {
		return strings.Join(lines, "\n")
	}
	switch {
	case scope.Deferred:
		lines = append(lines, "- Capture: deferred, so no compare ran.")
	case scope.LastCheck.At != "" || scope.LastCheck.Head != "":
		mode := scope.LastCheck.Mode
		if mode == "" {
			mode = scope.Diff
		}
		if baseHead != "" {
			lines = append(lines, fmt.Sprintf("- Baseline: captured at `%s`, the base of this branch.", baseHead))
		}
		lines = append(lines, "- Diff: "+diffText(mode))
		lines = append(lines, checkLines(scope.LastCheck)...)
		lines = append(lines, loosenedLines(scope.LastCheck.Loosened)...)
	default:
		lines = append(lines, "- Check: not run.")
	}
	lines = append(lines, metadataLines(scope.Metadata)...)
	lines = append(lines, rangeLines(rec.Judged.Ranges)...)
	lines = append(lines, amendmentLines(scope.Amendments)...)
	return strings.Join(lines, "\n")
}

// metadataLines renders the capture files and line keys marked as metadata, which no check compared.
func metadataLines(marks Volatile) []string {
	if len(marks.Files)+len(marks.Keys) == 0 {
		return nil
	}
	quote := func(items []string) string {
		quoted := make([]string, len(items))
		for i, item := range items {
			quoted[i] = "`" + item + "`"
		}
		return strings.Join(quoted, ", ")
	}
	var parts []string
	if len(marks.Files) > 0 {
		parts = append(parts, "files "+quote(marks.Files))
	}
	if len(marks.Keys) > 0 {
		parts = append(parts, "keys "+quote(marks.Keys))
	}
	return []string{"- Left out as capture metadata, not results: " + strings.Join(parts, "; ") + "."}
}

// scopeText renders the scope line's value.
func scopeText(scope ScopeRecord) string {
	if scope.Scope != ScopeOff {
		return "full."
	}
	if scope.ScopeSource != "" {
		return fmt.Sprintf("off, set by `%s`; this change is not regression-checked.", scope.ScopeSource)
	}
	return "off; this change is not regression-checked."
}

// diffText renders the diff line's value.
func diffText(mode string) string {
	if mode == DiffCommand {
		return "command; containment was the judge's, which ruled each failing case of the compare."
	}
	return "lines."
}

// checkLines renders the last check's lines: its outcome and counts, then each expectation entry that covered no cell.
func checkLines(check CheckResult) []string {
	outcome := "did not pass"
	if check.Passed {
		outcome = "passed"
	}
	line := fmt.Sprintf("- Last check: %s at `%s`.", outcome, check.Head)
	if check.Mode == DiffCommand {
		return []string{line + fmt.Sprintf(" The compare exited %d.", check.CompareExit)}
	}
	line += fmt.Sprintf(" %d changed cells, %d expected, %d judged as matching, %d reused from stored rulings, %d unexpected.",
		check.Changed, check.Expected, check.Matched, check.Reused, check.Unexpected)
	lines := []string{line}
	if len(check.UncoveredEntries) > 0 {
		lines = append(lines, "- Expectation entries that covered no cell:")
		for _, entry := range check.UncoveredEntries {
			lines = append(lines, fmt.Sprintf("  - `%s`", entry))
		}
	}
	return lines
}

// rangeLines renders each open range with the covering entry's why
// and the judge's sentence on what it checked under it.
func rangeLines(ranges []JudgedRange) []string {
	if len(ranges) == 0 {
		return nil
	}
	lines := []string{"- Open ranges:"}
	for _, r := range ranges {
		lines = append(lines, fmt.Sprintf("  - `%s` of `%s`: why: %s; checked: %s", r.Range, r.Case, r.Why, r.Checked))
	}
	return lines
}

// amendmentLines renders each amendment with who made it.
// An `entries` amendment also shows the entries it added, and a `reject` its why.
func amendmentLines(amendments []Amendment) []string {
	if len(amendments) == 0 {
		return nil
	}
	lines := []string{"- Amendments by the run's parent:"}
	for _, amendment := range amendments {
		if amendment.Entries == "" {
			line := fmt.Sprintf("  - `%s` by %s", amendment.Kind, amendment.By)
			if amendment.Why != "" {
				line += ": " + amendment.Why
			}
			lines = append(lines, line)
			continue
		}
		lines = append(lines, fmt.Sprintf("  - `%s` by %s:", amendment.Kind, amendment.By), "    ```yaml")
		for _, entryLine := range strings.Split(strings.TrimRight(amendment.Entries, "\n"), "\n") {
			lines = append(lines, "    "+entryLine)
		}
		lines = append(lines, "    ```")
	}
	return lines
}
