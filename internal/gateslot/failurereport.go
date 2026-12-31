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

// KilledBinaryLine is the output go test gives a package whose test binary SIGKILL ended.
const KilledBinaryLine = "signal: killed"

// ReportCutShortSuffix follows a package's import path in the line that says its tests did not all run.
// The line stands indented under a run.
// The package's test binary ended before its last test, as on a panic.
const ReportCutShortSuffix = ", cut short: its test binary ended before all its tests ran"

// The line, indented under a run, that says a failure ended the run before its last command.
// reportUnrunOpen is followed by the targets left, separated by spaces;
// reportUnrunUnnamed stands for targets that no call can name.
const (
	reportUnrunOpen    = "not run, since the failure ended the run first: "
	reportUnrunUnnamed = "the rest of the run did not run, since the failure ended it first"
)

// ReportUnrunLine returns the failure report's line on the targets a failed run did not get to, without its indent.
// No target gives the line that says only that the run ended early.
func ReportUnrunLine(targets []string) string {
	if len(targets) == 0 {
		return reportUnrunUnnamed
	}
	return reportUnrunOpen + strings.Join(targets, " ")
}

// IsUnrunLine reports whether line, indented or not, names the targets a failed run did not get to.
func IsUnrunLine(line string) bool {
	return strings.HasPrefix(strings.TrimLeft(line, " "), reportUnrunOpen)
}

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

// failureReport is what the first failure report of a log says.
type failureReport struct {
	runs []reportRun
	// cut is set when the report was cut at its line cap, so it holds only what stood above the cut.
	cut bool
}

// reportRun is one failed run a failure report lists.
type reportRun struct {
	// header is the run's own line, such as `tier1 (exit 1), log <path>:`.
	header string
	// tier is the number of a tier or guard run, and -1 for any other, such as a build, vet or lint step.
	tier    int
	entries []reportEntry
}

// reportEntry is one line a failure report holds under a run: a failure, a cause or the opening of unparsed output.
type reportEntry struct {
	// text is the line, trimmed.
	text string
	// output holds the lines the report indents under it, without their indent.
	output []string
}

// reportLines returns the lines of the first failure report in log, from below its header up to its end or its cut.
// found is false for a log with no report.
func reportLines(log string) (lines []string, cut, found bool) {
	all := strings.Split(strings.ReplaceAll(log, "\r\n", "\n"), "\n")
	start := slices.Index(all, FailureReportHeader)
	if start < 0 {
		return nil, false, false
	}
	report := all[start+1:]
	for i, line := range report {
		if line == "" || strings.HasPrefix(line, failureReportEnd) {
			return report[:i], false, true
		}
		if strings.HasPrefix(line, ReportCutPrefix) {
			return report[:i], true, true
		}
	}
	return report, false, true
}

// parseFailureReport returns the first failure report in log.
// found is false for a log with no report.
func parseFailureReport(log string) (report failureReport, found bool) {
	lines, cut, found := reportLines(log)
	report.cut = cut
	for _, line := range lines {
		if !strings.HasPrefix(line, "  ") {
			report.runs = append(report.runs, reportRun{header: line, tier: reportRunTier(line)})
			continue
		}
		if len(report.runs) == 0 {
			report.runs = append(report.runs, reportRun{tier: -1})
		}
		run := &report.runs[len(report.runs)-1]
		output, isOutput := strings.CutPrefix(line, "    ")
		switch {
		case !isOutput:
			run.entries = append(run.entries, reportEntry{text: strings.TrimSpace(line)})
		case len(run.entries) > 0:
			entry := &run.entries[len(run.entries)-1]
			entry.output = append(entry.output, output)
		}
	}
	return report, found
}

// appendNew returns list with item at its end, or list as it is when it holds item already.
func appendNew[T comparable](list []T, item T) []T {
	if slices.Contains(list, item) {
		return list
	}
	return append(list, item)
}

// packageOutsideTests returns the package e names as failed outside any test.
func (e reportEntry) packageOutsideTests() (pkg string, ok bool) {
	failure, isFailure := e.failure()
	if !isFailure {
		return "", false
	}
	return strings.CutSuffix(failure, ReportOutsideAnyTestSuffix)
}

// leakedPackage returns the package e names as failed outside any test by a process left running.
// The package's own output lines must name such a process, and every other line of them must fail nothing.
// A race report, a socket finding or a compile error beside the leak line makes ok false.
func (e reportEntry) leakedPackage() (pkg string, ok bool) {
	pkg, outside := e.packageOutsideTests()
	if !outside {
		return "", false
	}
	leaked := false
	for _, line := range e.output {
		switch {
		case IsLeakedProcessLine(line):
			leaked = true
		case !isNonFailingPackageLine(line):
			return "", false
		}
	}
	return pkg, leaked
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
// So is a line on tests the run left unrun.
func FailedTests(log string) (failed []FailedTest, ok bool) {
	return failedTargets(log, false)
}

// RerunTargets returns the failures a rerun of the first failure report in log repeats, each once, in report order.
// Those are the report's failed tests, and each package whose only failure outside any test is a process left running.
// Such a package comes as a FailedTest with no Test, to be run whole.
// ok is false unless every failure of the report is one of those under a tier or guard run.
// A cut report and a log with no report give false.
// A budget finding line and a line on tests the run left unrun are passed over.
func RerunTargets(log string) (targets []FailedTest, ok bool) {
	return failedTargets(log, true)
}

// UnrunTargets returns what the tier and guard runs of the first failure report in log left unrun, each once.
// Those are each package whose test binary ended before its last test, and each target a run did not get to.
// Each comes as a FailedTest with no Test, whose Package is the import path or the target as typed at the worktree root.
// named is false when a report holds a line that says a run ended early and names no target.
// It is false then even where another line of the report names some.
// A log with no report gives none.
func UnrunTargets(log string) (targets []FailedTest, named bool) {
	report, _ := parseFailureReport(log)
	named = true
	for _, run := range report.runs {
		if run.tier < 0 {
			continue
		}
		for _, entry := range run.entries {
			if entry.text == reportUnrunUnnamed {
				named = false
			}
			for _, target := range entry.unrunTargets() {
				targets = appendNew(targets, FailedTest{Tier: run.tier, Package: target})
			}
		}
	}
	return targets, named
}

// unrunTargets returns the package or the targets that e says a run left unrun, none for any other line.
func (e reportEntry) unrunTargets() []string {
	if pkg, cutShort := strings.CutSuffix(e.text, ReportCutShortSuffix); cutShort {
		return []string{pkg}
	}
	if targets, unrun := strings.CutPrefix(e.text, reportUnrunOpen); unrun {
		return strings.Fields(targets)
	}
	return nil
}

// failedTargets returns the failed tests the first failure report in log names, each once, in report order.
// ok is false unless every failure of the report is a named test of a tier or guard run.
// With leakedPackages set, a package failed outside any test by a process left running counts as such a test,
// with no Test name.
func failedTargets(log string, leakedPackages bool) (failed []FailedTest, ok bool) {
	report, _ := parseFailureReport(log)
	if report.cut {
		return nil, false
	}
	for _, run := range report.runs {
		if run.tier < 0 || len(run.entries) == 0 {
			return nil, false
		}
		for _, entry := range run.entries {
			// A budget finding and unrun tests are no failed test, and they leave the run's failed tests as they are.
			if strings.HasPrefix(entry.text, budgetFindingPrefix) || entry.text == reportUnrunUnnamed || len(entry.unrunTargets()) > 0 {
				continue
			}
			test, isTest := entry.failedTest()
			if !isTest && leakedPackages {
				test.Package, isTest = entry.leakedPackage()
			}
			if !isTest {
				return nil, false
			}
			test.Tier = run.tier
			failed = appendNew(failed, test)
		}
	}
	return failed, len(failed) > 0
}

// NamedFailedTests returns the failed tests the first failure report in log names, each once, in report order.
// Only a `  <package> <test>:` line above the report's end or its cut line names one.
// So a report that also holds a cause line or unparsed output still yields its named tests.
// So does one that names a package failed outside any test.
// A test under a run that is no tier or guard run has Tier -1.
// A log with no report yields none.
func NamedFailedTests(log string) []FailedTest {
	report, _ := parseFailureReport(log)
	var failed []FailedTest
	for _, run := range report.runs {
		for _, entry := range run.entries {
			if test, isTest := entry.failedTest(); isTest {
				test.Tier = run.tier
				failed = appendNew(failed, test)
			}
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
	report, found := parseFailureReport(log)
	complete = found && !report.cut
	for _, run := range report.runs {
		if run.tier < 0 {
			continue
		}
		named := false
		for _, entry := range run.entries {
			if failure, isFailure := entry.reportedFailure(); isFailure {
				failures = append(failures, failure)
				named = true
			}
		}
		complete = complete && named
	}
	return failures, complete
}

// reportedFailure returns the Go failure e names, with its output lines but the count of hidden ones.
// A test with no package, a test of another language and a cause line name none.
func (e reportEntry) reportedFailure() (ReportedFailure, bool) {
	var lines []string
	for _, line := range e.output {
		if !strings.HasPrefix(line, ReportCutPrefix) || !strings.Contains(line, HiddenLinesMid) {
			lines = append(lines, line)
		}
	}
	if pkg, outside := e.packageOutsideTests(); outside {
		return ReportedFailure{Package: pkg, Lines: lines}, true
	}
	text, isFailure := e.failure()
	fields := strings.Fields(text)
	if !isFailure || len(fields) != 2 {
		return ReportedFailure{}, false
	}
	for _, prefix := range []string{"Test", "Fuzz", "Example"} {
		if strings.HasPrefix(fields[1], prefix) {
			return ReportedFailure{Package: fields[0], Test: fields[1], Lines: lines}, true
		}
	}
	return ReportedFailure{}, false
}

// reportRunTier returns the tier of a failure report's run header, such as `tier1 (exit 1), log <path>:`.
// A guard run's header names its tier too; any other run, such as a build, vet or lint step, gives -1.
func reportRunTier(line string) int {
	label, _, found := strings.Cut(line, " (")
	digits, isTier := strings.CutPrefix(strings.TrimPrefix(label, "guard "), "tier")
	if !found || !isTier {
		return -1
	}
	number, err := strconv.Atoi(digits)
	if err != nil || number < 0 {
		return -1
	}
	return number
}

// failedTest returns the failed test e names as `<package> <test>:`, with no tier.
// Any other line under a run, such as a failure outside any test or a cause, names none.
func (e reportEntry) failedTest() (FailedTest, bool) {
	fields := strings.Fields(e.text)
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
	report, _ := parseFailureReport(log)
	for _, run := range report.runs {
		if run.tier < 0 {
			return nil, false
		}
		label, _, _ := strings.Cut(run.header, " (")
		named := false
		for _, entry := range run.entries {
			failure, isFailure := entry.failure()
			if !isFailure {
				continue
			}
			_, outside := entry.packageOutsideTests()
			_, leaked := entry.leakedPackage()
			if outside && !leaked {
				return nil, false
			}
			failures = append(failures, label+" "+failure)
			named = true
		}
		if !named {
			outcome, _, _ := strings.Cut(run.header, ")")
			failures = append(failures, outcome+")")
		}
	}
	return failures, len(report.runs) > 0
}

// TierFailureNames returns the failures the first failure report in log names under a tier or guard run.
// Each comes once, in report order, as the text of its `  <failure>:` line:
// a Go test reads as `<package> <test>`, and a VSTest test as the name its results give it.
// A package that failed outside any test, a cause line and a failure under any other run name none.
// A log with no report names none, and a cut report names only the failures above its cut line.
func TierFailureNames(log string) []string {
	report, _ := parseFailureReport(log)
	var names []string
	for _, run := range report.runs {
		if run.tier < 0 {
			continue
		}
		for _, entry := range run.entries {
			failure, isFailure := entry.failure()
			if _, outside := entry.packageOutsideTests(); isFailure && !outside {
				names = appendNew(names, failure)
			}
		}
	}
	return names
}

// PackagesFailedOutsideTests returns the packages the first failure report in log names as failed outside any test.
// Each comes once, in report order; a compile error of a package's tests is such a failure.
// A package whose test binary was killed is left out, since the kill says nothing of the package's code.
// A log with no report, and a report cut at its line cap past the last such line, name only what they hold.
func PackagesFailedOutsideTests(log string) []string {
	report, _ := parseFailureReport(log)
	var packages []string
	for _, run := range report.runs {
		for _, entry := range run.entries {
			if pkg, outside := entry.packageOutsideTests(); outside && !slices.Contains(entry.output, KilledBinaryLine) {
				packages = appendNew(packages, pkg)
			}
		}
	}
	return packages
}

// failure returns the failure e names, without its colon.
// A failed test, a test with no package and a package that failed outside any test each end with a colon.
// A cause line and the line that opens unparsed output name none.
func (e reportEntry) failure() (string, bool) {
	failure, isFailure := strings.CutSuffix(e.text, ":")
	if !isFailure || e.text == ReportOutputLine {
		return "", false
	}
	return failure, true
}
