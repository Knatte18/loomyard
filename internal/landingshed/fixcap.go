// fixcap.go implements FixCap, which judges a merge fixer's change against the caps on its size and kind.
// The caps bound what an unreviewed fix can let through.

package landingshed

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/langtable"
)

// FixCap bounds one fixer change: its size, and the kinds of path and line it may touch.
type FixCap struct {
	// MaxLines is the added plus deleted lines a change may hold.
	MaxLines int
	// IsTestFile reports whether a slash-separated repository-relative path is a test file of the run's language.
	// It also holds for a source file of any language that holds tests beside its code.
	IsTestFile func(path string) bool
	// Languages is the language table whose every row's build and fix cap configuration files the change may not touch.
	// Nor may it touch a code file of any row, or a file a row names for it, under a directory named for tests.
	Languages langtable.Table
}

// testDirWord matches a directory path that holds the word test, tests, spec or specs in a directory's name.
// A capitalized word, such as Test, may start anywhere in the name.
// A word in all lowercase or all capital letters starts the name or follows a character that is no letter.
// Every word ends the name or stands before a character that is no lowercase letter.
// So MyApp.Test, APITests and __tests__ match, and latest and Testing do not.
var testDirWord = regexp.MustCompile(`(?:(?:^|[^A-Za-z])(?:tests?|specs?|TESTS?|SPECS?)|Tests?|Specs?)(?:[^a-z]|$)`)

// snapshotDirName is the directory a snapshot test runner keeps its expected output in.
const snapshotDirName = "__snapshots__"

// snapshotNameParts are the fragments of a base name that mark a file as a snapshot test's expected or received output.
var snapshotNameParts = []string{".verified.", ".approved.", ".received."}

// snapshotExtension is the extension that marks a file as a snapshot in any directory.
const snapshotExtension = ".snap"

// scenarioExtension is the extension of a Gherkin file, whose scenarios are tests in any language and any directory.
const scenarioExtension = ".feature"

// buildConfigNames are the base names of the gate and build configuration files of every hub, whatever its language.
var buildConfigNames = []string{"Makefile", "gate.yaml"}

// testSkipMarkers are the fragments that make an added line skip a test, as they read with the line's spaces removed.
// A C# attribute may follow another in one pair of brackets, so its name counts after a comma too.
var testSkipMarkers = []string{
	"t.Skip", "Skip=", "[Ignore", ",Ignore(", ",Ignore]", ",Ignore,", ",IgnoreAttribute", ".Ignore(", "Assert.Inconclusive(",
}

// rustIgnoreAttribute matches a Rust attribute that ignores a test, as it reads with the line's spaces removed.
// It may stand alone, with a reason, or among the attributes a cfg_attr applies.
var rustIgnoreAttribute = regexp.MustCompile(`#\[(?:ignore[\]=]|cfg_attr\(.*,ignore[,)=])`)

// buildConstraintPrefixes are the openings of an added line that adds a build constraint.
var buildConstraintPrefixes = []string{"//go:build", "// +build", "#if"}

// Exceeded returns the reason change is over the caps, or "" when it is within them.
// A change is over when its lines exceed MaxLines.
// Otherwise it is over when it touches a test file, a testdata path, or a gate or build configuration file.
// IsTestFile says what is a test file, which takes in a source file that holds tests beside its code.
// A code file or a test component under a directory named for tests counts as a test file in every language.
// So do a Gherkin scenario file and a snapshot test's output in any directory.
// It is also over when an added line skips a test or adds a build constraint.
// The reason names the first offending path or line.
func (c FixCap) Exceeded(change fabriclayout.LineChange) string {
	if change.Lines > c.MaxLines {
		return fmt.Sprintf("the change holds %d lines, over the cap of %d", change.Lines, c.MaxLines)
	}
	for _, p := range change.Paths {
		if c.IsTestFile(p) || c.isCodeInTestDir(p) || path.Ext(p) == scenarioExtension || isSnapshot(p) {
			return fmt.Sprintf("the change touches the test file %s", p)
		}
		if hasPathSegment(p, "testdata") {
			return fmt.Sprintf("the change touches the testdata file %s", p)
		}
		if c.isBuildConfigPath(p) {
			return fmt.Sprintf("the change touches the gate or build configuration file %s", p)
		}
	}
	for _, line := range change.AddedLines {
		trimmed := strings.TrimSpace(line)
		unspaced := strings.Join(strings.Fields(line), "")
		if rustIgnoreAttribute.MatchString(unspaced) ||
			slices.ContainsFunc(testSkipMarkers, func(marker string) bool { return strings.Contains(unspaced, marker) }) {
			return fmt.Sprintf("the change adds a line that skips a test: %s", trimmed)
		}
		for _, prefix := range buildConstraintPrefixes {
			if strings.HasPrefix(trimmed, prefix) {
				return fmt.Sprintf("the change adds a build constraint: %s", trimmed)
			}
		}
	}
	return ""
}

// isCodeInTestDir reports whether p lies under a directory named for tests and is a code file of any language row,
// or a file such a row counts as a test there.
func (c FixCap) isCodeInTestDir(p string) bool {
	return testDirWord.MatchString(path.Dir(p)) && slices.ContainsFunc(c.Languages.Rows(), func(row langtable.Row) bool {
		return row.IsCodeFile(p) || slices.Contains(row.Files.FixCap.TestDirExtensions, path.Ext(p))
	})
}

// isSnapshot reports whether p is a file a snapshot test compares its output with or writes that output to.
func isSnapshot(p string) bool {
	base := path.Base(p)
	return hasPathSegment(p, snapshotDirName) || path.Ext(base) == snapshotExtension ||
		slices.ContainsFunc(snapshotNameParts, func(part string) bool { return strings.Contains(base, part) })
}

// hasPathSegment reports whether any slash-separated segment of p is segment.
func hasPathSegment(p, segment string) bool {
	for _, s := range strings.Split(p, "/") {
		if s == segment {
			return true
		}
	}
	return false
}

// isBuildConfigPath reports whether p is a gate or build configuration file, or lies under .github.
// The build configuration files are those of every hub and those every language row names.
func (c FixCap) isBuildConfigPath(p string) bool {
	if hasPathSegment(p, ".github") {
		return true
	}
	base := path.Base(p)
	if slices.Contains(buildConfigNames, base) || strings.HasPrefix(base, "Directory.Build.") {
		return true
	}
	return slices.ContainsFunc(c.Languages.Rows(), func(row langtable.Row) bool { return row.IsFixCapConfig(p) })
}
