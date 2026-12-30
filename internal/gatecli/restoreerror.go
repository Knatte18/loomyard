// restoreerror.go recognises the NuGet restore errors in a tier run's output.

package gatecli

import (
	"cmp"
	"regexp"
	"strings"
)

// nugetErrorCode matches the errors of a restore that cannot reach a package source or lacks a package it needs.
// NU1900 is the vulnerability audit's, which reads the source too, and MSB4236 is that of a project SDK from NuGet.
// Their text can hold a resource-shortage marker, as NU1301 holds the socket's "Resource temporarily unavailable",
// but the cause is a package the restore lacks.
// The first group is what the error states, its code first, and the second the code.
var nugetErrorCode = regexp.MustCompile(`\berror ((NU1100|NU1101|NU1102|NU1103|NU1301|NU1900|MSB4236)\b.*)`)

// nugetErrorMessage matches the words of such an error whatever code stands before them.
// An SDK resolver prints them with no code, and a tool restore with no mark of an error either.
// The first group is what the error states, and the second its lead.
var nugetErrorMessage = regexp.MustCompile(`((Unable to find package|Unable to load the service index|Unable to find fallback package folder)\b.*)`)

// nugetWholeMessage matches such words in NuGet's full wording, which a line with no mark of an error must hold.
var nugetWholeMessage = regexp.MustCompile(`^(?:Unable to load the service index for source \S` +
	`|Unable to find package \S+(?:\. No packages exist with this id\b| with version\b)` +
	`|Unable to find fallback package folder '[^']+')`)

// errorMark matches what stands before the message of a line that states an error, with its code when it has one.
var errorMark = regexp.MustCompile(`\berror\s*([A-Z]+[0-9]+)?\s*:`)

// warningMark matches what stands before the message of a line that states a warning.
var warningMark = regexp.MustCompile(`\bwarn(?:ing)?\s*(?:[A-Z]+[0-9]+)?\s*:`)

// restoreErrorOn returns what the NuGet restore error on line states, and false for a line with none.
// name is its code, or the lead of its message when it has no code.
// marked reports whether the line itself calls it an error.
// A warning is no such error, since the restore goes on after it.
// A line that does not call it an error holds one only in NuGet's full wording.
func restoreErrorOn(line string) (stated, name string, marked, found bool) {
	if match := nugetErrorCode.FindStringSubmatch(line); match != nil {
		return match[1], match[2], true, true
	}
	at := nugetErrorMessage.FindStringSubmatchIndex(line)
	if at == nil || warningMark.MatchString(line[:at[0]]) {
		return "", "", false, false
	}
	stated, name = line[at[2]:at[3]], line[at[4]:at[5]]
	if mark := errorMark.FindStringSubmatch(line[:at[0]]); mark != nil {
		return stated, cmp.Or(mark[1], name), true, true
	}
	if !nugetWholeMessage.MatchString(stated) {
		return "", "", false, false
	}
	return stated, name, false, true
}

// holdsRestoreError reports whether a line of log states a NuGet restore error, whether or not it calls it one.
func holdsRestoreError(log []byte) bool {
	for line := range strings.Lines(string(log)) {
		if _, _, _, found := restoreErrorOn(line); found {
			return true
		}
	}
	return false
}

// nugetRestoreError returns the code of the first NuGet restore error that the log of result holds, such as "NU1301",
// or the lead of its message when it has no code.
// It returns "" when the log holds none, and for a run with a failing test, which may have printed the error itself.
// It also returns "" for a run that failed only on a budget, cost or test-count finding:
// its command passed, so no restore failed it.
// A line that only holds the words of such an error counts for none, since a test may print them.
func nugetRestoreError(result tierResult) string {
	if result.budgetOnly || result.record.Failed > 0 || len(result.record.Failures) > 0 {
		return ""
	}
	for line := range strings.Lines(string(result.log)) {
		if _, name, marked, found := restoreErrorOn(line); found && marked {
			return name
		}
	}
	return ""
}
