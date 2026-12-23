// unruntests.go holds the stderr line on which a gate call names the changed tests it leaves unrun, and its readers.

package gateslot

import (
	"slices"
	"strings"
)

// UnrunTestsPrefix opens the stderr line on which a gate call names tests of one tier and package.
// They are tests the change adds or edits that the call does not run.
// A reader of the call's output finds those lines by it.
const UnrunTestsPrefix = "gate test: the change adds or edits "

// The fixed words of such a line, in the order they follow UnrunTestsPrefix and the tier:
// the package's directory, the test names joined by ", " and the call that runs them.
// That call may end in a filter that joins the names with "|".
const (
	UnrunTestsIn          = " tests in "
	UnrunTestsNotRun      = " that this call does not run: "
	UnrunTestsWayForward  = "; way forward: "
	UnrunTestsFilterOpen  = "-run '^("
	UnrunTestsFilterClose = ")$'"
)

// WithoutPassedTests returns lines, each an unrun-tests line, without the tests log shows as passed in their package.
// A test passed when its `--- PASS` line opens a line of log in the block that the `ok` line of its package closes.
// A line with no test name left is left out.
// importPathOf returns the import path of the package in a directory an unrun-tests line names, or "" when it has none.
func WithoutPassedTests(lines []string, log string, importPathOf func(dir string) string) []string {
	passed := passedTestsByPackage(log)
	var kept []string
	for _, line := range lines {
		head, rest, _ := strings.Cut(line, UnrunTestsNotRun)
		_, dir, _ := strings.Cut(head, UnrunTestsIn)
		joined, call, hasCall := strings.Cut(rest, UnrunTestsWayForward)
		names := strings.Split(joined, ", ")
		var left []string
		for _, name := range names {
			if !slices.Contains(passed[importPathOf(dir)], name) {
				left = append(left, name)
			}
		}
		if len(left) == 0 {
			continue
		}
		line = head + UnrunTestsNotRun + strings.Join(left, ", ")
		if hasCall {
			filter := func(tests []string) string {
				return UnrunTestsFilterOpen + strings.Join(tests, "|") + UnrunTestsFilterClose
			}
			line += UnrunTestsWayForward + strings.Replace(call, filter(names), filter(left), 1)
		}
		kept = append(kept, line)
	}
	return kept
}

// passedTestsByPackage maps the import path of each package log closes with `ok` to the top-level tests it passed.
func passedTestsByPackage(log string) map[string][]string {
	passed := map[string][]string{}
	var block []string
	for _, line := range strings.Split(strings.ReplaceAll(log, "\r\n", "\n"), "\n") {
		if rest, ok := strings.CutPrefix(line, "--- PASS: "); ok {
			name, _, _ := strings.Cut(rest, " ")
			block = append(block, name)
		} else if rest, ok := strings.CutPrefix(line, "ok  \t"); ok {
			importPath, _, _ := strings.Cut(rest, "\t")
			passed[importPath] = append(passed[importPath], block...)
			block = nil
		} else if strings.HasPrefix(line, "FAIL\t") {
			block = nil
		}
	}
	return passed
}

// UnrunTestLines returns the lines of log that UnrunTestsPrefix opens, trimmed, each once, in log order.
func UnrunTestLines(log string) []string {
	var lines []string
	for _, line := range strings.Split(strings.ReplaceAll(log, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, UnrunTestsPrefix) && !slices.Contains(lines, line) {
			lines = append(lines, line)
		}
	}
	return lines
}
