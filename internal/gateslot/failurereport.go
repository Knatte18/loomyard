// failurereport.go holds the wording of the failure report a failing gate call prints.
// It also reads the failed tests, packages and runs back from the report in a log.

package gateslot

import (
	"slices"
	"strconv"
	"strings"
)

// FailureReportHeader opens the failure report a failing `lym gate test` call prints before its closing line.
const FailureReportHeader = "gate test: failure report, every failure of this call:"

// failureReportEnd opens each line the gate prints after the failure report's runs, such as the closing line.
const failureReportEnd = "gate test: "

// ReportCutPrefix opens the line that closes a failure report cut at its line cap.
const ReportCutPrefix = "... "

// HiddenLinesMid follows the count in the line that counts a failure's lines the report does not show.
// That line opens with ReportCutPrefix.
const HiddenLinesMid = " more lines of this failure;"

// ReportOutputLine, indented under a run, opens the output lines kept outside any test; it names no failure.
const ReportOutputLine = "its output:"

// ReportOutsideAnyTestSuffix ends the package a failure report names as failed outside any test, before its colon.
const ReportOutsideAnyTestSuffix = ", failed outside any test"

// leakedProcessOpen opens the line a Go package's test main prints for a process its tests left running.
// leakedProcessMid follows that process's id in it.
// Such a line fails a package whose tests all passed, so a rerun of the package need not repeat the failure.
const (
	leakedProcessOpen = "testmain: process "
	leakedProcessMid  = " left running by the package in "
)

// The openings of the package-level output lines that fail a package for nothing of their own:
// go test's exit status line, and the notes a package's test main prints about the machine and its run directory.
const (
	exitStatusOpen         = "exit status "
	machineFindingOpen     = "testmain: machine finding, this package is not failed for it:"
	removeRunDirectoryOpen = "testmain: remove run directory "
)

// IsLeakedProcessLine reports whether line, trimmed of its indent, names a process a package's tests left running.
func IsLeakedProcessLine(line string) bool {
	rest, found := strings.CutPrefix(strings.TrimSpace(line), leakedProcessOpen)
	return found && strings.Contains(rest, leakedProcessMid)
}

// isNonFailingPackageLine reports whether line, trimmed of its indent, is a package-level output line that fails nothing.
// Such a line is go test's exit status, a note on the machine or the run directory, or the count of hidden lines.
func isNonFailingPackageLine(line string) bool {
	text := strings.TrimSpace(line)
	switch {
	case strings.HasPrefix(text, exitStatusOpen), strings.HasPrefix(text, machineFindingOpen), strings.HasPrefix(text, removeRunDirectoryOpen):
		return true
	}
	return strings.HasPrefix(text, ReportCutPrefix) && strings.Contains(text, HiddenLinesMid)
}

// leakedOutsideAnyTest reports whether report[i] names a package failed outside any test by a process left running.
// The package's own output lines must name such a process, and every other line of them must fail nothing.
// A race report, a socket finding or a compile error beside the leak line makes it false.
// report holds a failure report's lines after its header, and report[i] is a line indented two spaces.
func leakedOutsideAnyTest(report []string, i int) bool {
	failure, isFailure := reportFailureLine(report[i])
	if !isFailure || !strings.HasSuffix(failure, ReportOutsideAnyTestSuffix) {
		return false
	}
	leaked := false
	for _, line := range report[i+1:] {
		if !strings.HasPrefix(line, "    ") {
			break
		}
		switch {
		case IsLeakedProcessLine(line):
			leaked = true
		case !isNonFailingPackageLine(line):
			return false
		}
	}
	return leaked
}

// FailedTest is one failed test a failure report names.
type FailedTest struct {
	// Tier is the number of the tier or guard run that failed the test.
	Tier int
	// Package is the test's import path.
	Package string
	// Test is the top-level test, so a failed subtest names the test that holds it.
	Test string
}

// FailedTests returns the failed tests the first failure report in log names, each once, in report order.
// ok is false unless every failure of the report is a named test of a tier or guard run.
// So a build, vet or lint step, a run that names no failed test and a failure outside any test give false.
// So do a cause line such as a timeout, output lines kept outside any test, a cut report and a log with no report.
// A budget finding line names no failure and is passed over, so a run that also failed a test still gives that test.
func FailedTests(log string) (failed []FailedTest, ok bool) {
	return failedTargets(log, false)
}

// RerunTargets returns what a rerun of the first failure report in log runs, each once, in report order.
// Those are the report's failed tests, and each package whose only failure outside any test is a process left running.
// Such a package comes as a FailedTest with no Test, to be run whole.
// ok is false unless every failure of the report is one of those under a tier or guard run.
// A cut report and a log with no report give false, and a budget finding line is passed over.
func RerunTargets(log string) (targets []FailedTest, ok bool) {
	return failedTargets(log, true)
}

// failedTargets returns the failed tests the first failure report in log names, each once, in report order.
// ok is false unless every failure of the report is a named test of a tier or guard run.
// With leakedPackages set, a package failed outside any test by a process left running counts as such a test,
// with no Test name.
func failedTargets(log string, leakedPackages bool) (failed []FailedTest, ok bool) {
	lines := strings.Split(strings.ReplaceAll(log, "\r\n", "\n"), "\n")
	start := slices.Index(lines, FailureReportHeader)
	if start < 0 {
		return nil, false
	}
	report := lines[start+1:]
	tier, named, budgetLines, namedTotal := -1, 0, 0, 0
	for i, line := range report {
		if line == "" || strings.HasPrefix(line, failureReportEnd) {
			break
		}
		switch {
		case strings.HasPrefix(strings.TrimLeft(line, " "), budgetFindingPrefix):
			// A budget finding is no failed test, and it leaves the run's failed tests as they are.
			budgetLines++
		case strings.HasPrefix(line, "    "):
			// A failure's own output.
		case strings.HasPrefix(line, "  "):
			test, isTest := reportTestLine(line)
			if !isTest && leakedPackages && leakedOutsideAnyTest(report, i) {
				failure, _ := reportFailureLine(line)
				test, isTest = FailedTest{Package: strings.TrimSuffix(failure, ReportOutsideAnyTestSuffix)}, true
			}
			if !isTest || tier < 0 {
				return nil, false
			}
			test.Tier = tier
			named++
			namedTotal++
			if !slices.Contains(failed, test) {
				failed = append(failed, test)
			}
		default:
			number, isRun := reportRunTier(line)
			if !isRun || (tier >= 0 && named == 0 && budgetLines == 0) {
				return nil, false
			}
			tier, named, budgetLines = number, 0, 0
		}
	}
	if namedTotal == 0 || (named == 0 && budgetLines == 0) {
		return nil, false
	}
	return failed, true
}

// NamedFailedTests returns the failed tests the first failure report in log names, each once, in report order.
// Only a `  <package> <test>:` line above the report's end or its cut line names one.
// So a report that also holds a cause line or unparsed output still yields its named tests.
// So does one that names a package failed outside any test.
// A test under a run that is no tier or guard run has Tier -1.
// A log with no report yields none.
func NamedFailedTests(log string) []FailedTest {
	lines := strings.Split(strings.ReplaceAll(log, "\r\n", "\n"), "\n")
	start := slices.Index(lines, FailureReportHeader)
	if start < 0 {
		return nil
	}
	var failed []FailedTest
	tier := -1
	for _, line := range lines[start+1:] {
		if line == "" || strings.HasPrefix(line, failureReportEnd) || strings.HasPrefix(line, ReportCutPrefix) {
			break
		}
		switch {
		case strings.HasPrefix(line, "    "):
			// A failure's own output.
		case strings.HasPrefix(line, "  "):
			if test, isTest := reportTestLine(line); isTest {
				test.Tier = tier
				if !slices.Contains(failed, test) {
					failed = append(failed, test)
				}
			}
		default:
			number, isRun := reportRunTier(line)
			if !isRun {
				number = -1
			}
			tier = number
		}
	}
	return failed
}

// ReportedFailure is one failed Go test, or one package failed outside any test, that a failure report names.
type ReportedFailure struct {
	// Package is the import path of the failed package, or of the package holding the failed test.
	Package string
	// Test is the failed test's path, subtests included, and is empty for a package failed outside any test.
	Test string
	// Lines are the failure's own output lines as the report prints them, without their indent.
	Lines []string
}

// ReportedFailures returns, in report order, the Go failures of the first failure report in log.
// It reads only the failures named under a tier or guard run.
// complete is false when the report was cut at its line cap, or one of its tier or guard runs names no such failure.
// It says nothing of a package that has a failed test and also crashed, which a report does not name again.
// A log with no report yields none and false.
func ReportedFailures(log string) (failures []ReportedFailure, complete bool) {
	lines := strings.Split(strings.ReplaceAll(log, "\r\n", "\n"), "\n")
	start := slices.Index(lines, FailureReportHeader)
	if start < 0 {
		return nil, false
	}
	complete = true
	underTier, named, inFailure := false, false, false
	for _, line := range lines[start+1:] {
		if line == "" || strings.HasPrefix(line, failureReportEnd) {
			break
		}
		if strings.HasPrefix(line, ReportCutPrefix) {
			complete = false
			break
		}
		switch {
		case strings.HasPrefix(line, "    "):
			text := strings.TrimPrefix(line, "    ")
			hiddenCount := strings.HasPrefix(text, ReportCutPrefix) && strings.Contains(text, HiddenLinesMid)
			if inFailure && !hiddenCount {
				last := &failures[len(failures)-1]
				last.Lines = append(last.Lines, text)
			}
		case strings.HasPrefix(line, "  "):
			var failure ReportedFailure
			failure, inFailure = reportedFailure(line)
			inFailure = inFailure && underTier
			if inFailure {
				failures = append(failures, failure)
				named = true
			}
		default:
			if underTier && !named {
				complete = false
			}
			_, underTier = reportRunTier(line)
			named, inFailure = false, false
		}
	}
	if underTier && !named {
		complete = false
	}
	return failures, complete
}

// reportedFailure returns the Go failure a failure report's `  <failure>:` line names.
// A test with no package, a test of another language and a cause line name none.
func reportedFailure(line string) (ReportedFailure, bool) {
	text, ok := reportFailureLine(line)
	if !ok {
		return ReportedFailure{}, false
	}
	if pkg, outside := strings.CutSuffix(text, ReportOutsideAnyTestSuffix); outside {
		return ReportedFailure{Package: pkg}, true
	}
	fields := strings.Fields(text)
	if len(fields) != 2 {
		return ReportedFailure{}, false
	}
	for _, prefix := range []string{"Test", "Fuzz", "Example"} {
		if strings.HasPrefix(fields[1], prefix) {
			return ReportedFailure{Package: fields[0], Test: fields[1]}, true
		}
	}
	return ReportedFailure{}, false
}

// reportRunTier returns the tier of a failure report's run header, such as `tier1 (exit 1), log <path>:`.
// A guard run's header names its tier too; any other run, such as a build, vet or lint step, names none.
func reportRunTier(line string) (int, bool) {
	label, _, found := strings.Cut(line, " (")
	digits, isTier := strings.CutPrefix(strings.TrimPrefix(label, "guard "), "tier")
	if !found || !isTier {
		return 0, false
	}
	number, err := strconv.Atoi(digits)
	return number, err == nil && number >= 0
}

// reportTestLine returns the failed test a failure report's `  <package> <test>:` line names.
// Any other line under a run, such as a failure outside any test or a cause, names none.
func reportTestLine(line string) (FailedTest, bool) {
	fields := strings.Fields(line)
	if len(fields) != 2 || !strings.HasSuffix(fields[1], ":") {
		return FailedTest{}, false
	}
	top, _, _ := strings.Cut(strings.TrimSuffix(fields[1], ":"), "/")
	if !strings.HasPrefix(top, "Test") {
		return FailedTest{}, false
	}
	return FailedTest{Package: fields[0], Test: top}, true
}

// TierRunFailures returns the failures the first failure report in log names, each opened by its run's label.
// A failed test reads as `tier0 example.com/m/a TestA` or `tier0 Ns.Tests.A`.
// A run that names no failure is listed by its label and outcome, such as `tier1 (exit 1)`.
// ok is false unless the report lists at least one run and every run it lists is a tier or guard run.
// A build, vet or lint step and a log with no report therefore give false.
// So does a package that failed outside any test, such as by a compile error, which a rerun repeats.
// A package whose only failure there is a process its tests left running is listed instead.
// It reads `tier0 example.com/m/b, failed outside any test`, since a rerun need not repeat a leak.
// A cut report lists the failures above its cut line.
func TierRunFailures(log string) (failures []string, ok bool) {
	lines := strings.Split(strings.ReplaceAll(log, "\r\n", "\n"), "\n")
	start := slices.Index(lines, FailureReportHeader)
	if start < 0 {
		return nil, false
	}
	report := lines[start+1:]
	var label, header string
	named := false
	closeRun := func() {
		if header != "" && !named {
			failures = append(failures, header)
		}
	}
	for i, line := range report {
		if line == "" || strings.HasPrefix(line, failureReportEnd) || strings.HasPrefix(line, ReportCutPrefix) {
			break
		}
		switch {
		case strings.HasPrefix(line, "    "):
			// A failure's own output.
		case strings.HasPrefix(line, "  "):
			if failure, isFailure := reportFailureLine(line); isFailure {
				if strings.HasSuffix(failure, ReportOutsideAnyTestSuffix) && !leakedOutsideAnyTest(report, i) {
					return nil, false
				}
				failures = append(failures, label+" "+failure)
				named = true
			}
		default:
			if _, isRun := reportRunTier(line); !isRun {
				return nil, false
			}
			closeRun()
			label, _, _ = strings.Cut(line, " (")
			outcome, _, _ := strings.Cut(line, ")")
			header, named = outcome+")", false
		}
	}
	closeRun()
	return failures, header != ""
}

// TierFailureNames returns the failures the first failure report in log names under a tier or guard run.
// Each comes once, in report order, as the text of its `  <failure>:` line:
// a Go test reads as `<package> <test>`, and a VSTest test as the name its results give it.
// A package that failed outside any test, a cause line and a failure under any other run name none.
// A log with no report names none, and a cut report names only the failures above its cut line.
func TierFailureNames(log string) []string {
	lines := strings.Split(strings.ReplaceAll(log, "\r\n", "\n"), "\n")
	start := slices.Index(lines, FailureReportHeader)
	if start < 0 {
		return nil
	}
	var names []string
	underTier := false
	for _, line := range lines[start+1:] {
		if line == "" || strings.HasPrefix(line, failureReportEnd) || strings.HasPrefix(line, ReportCutPrefix) {
			break
		}
		switch {
		case strings.HasPrefix(line, "    "):
			// A failure's own output.
		case strings.HasPrefix(line, "  "):
			failure, isFailure := reportFailureLine(line)
			if underTier && isFailure && !strings.HasSuffix(failure, ReportOutsideAnyTestSuffix) && !slices.Contains(names, failure) {
				names = append(names, failure)
			}
		default:
			_, underTier = reportRunTier(line)
		}
	}
	return names
}

// PackagesFailedOutsideTests returns the packages the first failure report in log names as failed outside any test.
// Each comes once, in report order; a compile error of a package's tests is such a failure.
// A log with no report, and a report cut at its line cap past the last such line, name only what they hold.
func PackagesFailedOutsideTests(log string) []string {
	lines := strings.Split(strings.ReplaceAll(log, "\r\n", "\n"), "\n")
	start := slices.Index(lines, FailureReportHeader)
	if start < 0 {
		return nil
	}
	var packages []string
	for _, line := range lines[start+1:] {
		if line == "" || strings.HasPrefix(line, failureReportEnd) || strings.HasPrefix(line, ReportCutPrefix) {
			break
		}
		if !strings.HasPrefix(line, "  ") || strings.HasPrefix(line, "    ") {
			continue
		}
		failure, isFailure := reportFailureLine(line)
		pkg, outside := strings.CutSuffix(failure, ReportOutsideAnyTestSuffix)
		if isFailure && outside && !slices.Contains(packages, pkg) {
			packages = append(packages, pkg)
		}
	}
	return packages
}

// reportFailureLine returns the failure a failure report's `  <failure>:` line under a run names, without its colon.
// A failed test, a test with no package and a package that failed outside any test each end with a colon.
// A cause line and the line that opens unparsed output name none.
func reportFailureLine(line string) (string, bool) {
	text := strings.TrimSpace(line)
	failure, isFailure := strings.CutSuffix(text, ":")
	if !isFailure || text == ReportOutputLine {
		return "", false
	}
	return failure, true
}
