// verifyparse.go parses a verify command's combined output into failure identities.

package runplan

import (
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
)

// The three legal VerifyFailure.Kind values.
const (
	FailureKindTest    = "test"
	FailureKindPackage = "package"
	FailureKindOpaque  = "opaque"
)

// VerifyFailure names one failing identity from a verify run and the tail of its output.
type VerifyFailure struct {
	// ID is the failure identity: a test name, a package path, or an opaque token.
	ID string `yaml:"id"`
	// Kind is one of FailureKindTest, FailureKindPackage, FailureKindOpaque.
	Kind string `yaml:"kind"`
	// Package is the import path the identity belongs to: the test's package, or the failing package itself.
	// It is empty for an opaque identity.
	Package string `yaml:"package,omitempty"`
	// Tail is the last lines of the identity's output.
	// For an identity a failure report names, it is instead the lines the report holds, which are the first ones.
	Tail string `yaml:"tail"`
}

// OpaqueFailureID is the id of the single identity reported when a red verify run yields nothing parseable.
// It covers a failing go vet, go build, or non-Go command.
const OpaqueFailureID = "verify-command"

// failureTailMaxLines caps every VerifyFailure.Tail.
const failureTailMaxLines = 40

// Line shapes of go test output.
const (
	failHeaderPrefix = "--- FAIL:"
	failPkgPrefix    = "FAIL\t"
	okPkgPrefix      = "ok  \t"
	noTestPkgPrefix  = "?   \t"
	// failSummaryLine is the bare line a test binary prints last when it finishes with failing tests.
	failSummaryLine = "FAIL"
)

// subtestIndent is the number of spaces go test indents each subtest level's "--- FAIL:" header by.
const subtestIndent = 4

// ParseVerifyFailures returns the failure identities of a failed verify run's output, as the verify gate names them.
// Callers that report a failed run use it so they name the same identities the gate does.
func ParseVerifyFailures(output string) []VerifyFailure {
	return ParseVerifyRun(output, false)
}

// ParseVerifyRun returns the failure identities in output, in first-seen order and deduplicated by id.
// It returns nil when passed is true.
// Output holding a gate failure report takes its identities and their tails from that report.
// The report stays correct when concurrent test binaries interleave their output.
// Output with no report is read as go test prints it, one package after another.
// Output whose report may leave a failure out is read that way too.
// Beside a report, that read adds no test above a reported subtest and no package identity for a reported package.
// A test identity is "<package>.<test path>", naming the deepest failing test or subtest as go test prints it.
// So a failing TestX/a and a failing TestX/b are distinct identities.
// A package identity is "<package>" and marks a failure no named test explains.
// That covers a build or setup failure and a failing package with no failing test.
// It also covers a test binary that crashed (a panic, a fatal error, a timeout) or exited before reporting its result.
// Such a binary hides every test it never ran.
// A report names no package beside its failed tests, so a crash there can leave the test identities alone.
// Each test and package identity carries its import path in Package.
// The opaque identity has none.
// When neither is found, one opaque identity (OpaqueFailureID) carries the output tail.
func ParseVerifyRun(output string, passed bool) []VerifyFailure {
	if passed {
		return nil
	}

	output = strings.ReplaceAll(output, "\r\n", "\n")
	lines := strings.Split(output, "\n")

	var failures []VerifyFailure
	seen := map[string]bool{}
	add := func(f VerifyFailure) {
		if seen[f.ID] {
			return
		}
		seen[f.ID] = true
		failures = append(failures, f)
	}

	reported, complete := gateslot.ReportedFailures(output)
	for _, r := range reported {
		f := VerifyFailure{ID: r.Package, Kind: FailureKindPackage, Package: r.Package, Tail: capHead(r.Lines)}
		if r.Test != "" {
			f.ID, f.Kind = r.Package+"."+r.Test, FailureKindTest
		}
		add(f)
	}
	if complete && len(failures) > 0 {
		return failures
	}
	named := slices.Clone(failures)
	for _, f := range parseGoTestOutput(lines) {
		covered := slices.ContainsFunc(named, func(n VerifyFailure) bool {
			return n.Package == f.Package && (f.Kind == FailureKindPackage || strings.HasPrefix(n.ID, f.ID+"/"))
		})
		if !covered {
			add(f)
		}
	}

	if len(failures) == 0 {
		return []VerifyFailure{{ID: OpaqueFailureID, Kind: FailureKindOpaque, Tail: outputTail(lines)}}
	}
	return failures
}

// parseGoTestOutput returns the test and package identities of go test output that prints one package after another.
// An identity may come more than once.
func parseGoTestOutput(lines []string) []VerifyFailure {
	var failures []VerifyFailure
	var block packageBlock
	blockStart := 0
	for i, line := range lines {
		if name, indent, ok := parseFailHeader(line); ok {
			block.addHeader(name, indent, lines[i+1:])
			continue
		}

		switch {
		case line == failSummaryLine:
			block.summarized = true
		case strings.HasPrefix(line, "panic: ") || strings.HasPrefix(line, "fatal error: "):
			block.crashed = true
		case strings.HasPrefix(line, failPkgPrefix):
			fields := strings.Fields(strings.TrimPrefix(line, failPkgPrefix))
			if len(fields) == 0 {
				continue
			}
			pkg := fields[0]
			for _, t := range block.leaves() {
				failures = append(failures, VerifyFailure{ID: pkg + "." + t.name, Kind: FailureKindTest, Package: pkg, Tail: capTail(t.tail)})
			}
			if len(block.tests) == 0 || block.crashed || !block.summarized {
				failures = append(failures, VerifyFailure{ID: pkg, Kind: FailureKindPackage, Package: pkg, Tail: outputTail(lines[blockStart : i+1])})
			}
			block = packageBlock{}
			blockStart = i + 1
		case strings.HasPrefix(line, okPkgPrefix) || strings.HasPrefix(line, noTestPkgPrefix):
			block = packageBlock{}
			blockStart = i + 1
		}
	}
	return failures
}

// failingTest is one "--- FAIL:" header of a package's output: the test path and the lines nested under it.
type failingTest struct {
	name string
	tail []string
}

// packageBlock accumulates one package's go test output until its "FAIL\t<package>" line names the package.
type packageBlock struct {
	tests []failingTest
	// summarized records the bare "FAIL" line a test binary prints when it finishes with failing tests;
	// a block without it ended abnormally.
	summarized bool
	// crashed records a column-0 panic or fatal error, which stops the test binary mid-run.
	crashed bool
}

// addHeader records the failing test name whose header sits at indent.
// The following lines nested deeper than indent become its tail.
// go test prints a top-level header at column 0.
// It nests each subtest header four spaces per level under its parent's block,
// so an indented header is accepted only at exactly its name's nesting depth and under an already-recorded parent.
// Any other indented header is a test's own log output, never a new identity.
func (b *packageBlock) addHeader(name string, indent int, following []string) {
	if indent != 0 {
		slash := strings.LastIndex(name, "/")
		if slash < 0 || indent != subtestIndent*strings.Count(name, "/") || !b.has(name[:slash]) {
			return
		}
	}
	if b.has(name) {
		return
	}

	var tail []string
	for _, l := range following {
		if strings.TrimSpace(l) == "" || leadingWhitespace(l) <= indent {
			break
		}
		tail = append(tail, l)
	}
	b.tests = append(b.tests, failingTest{name: name, tail: tail})
}

// has reports whether name is already recorded in the block.
func (b *packageBlock) has(name string) bool {
	for _, t := range b.tests {
		if t.name == name {
			return true
		}
	}
	return false
}

// leaves returns the recorded tests with no recorded failing subtest, in first-seen order:
// a parent fails whenever a subtest does, so only the deepest failing names identify what broke.
func (b *packageBlock) leaves() []failingTest {
	var out []failingTest
	for _, t := range b.tests {
		leaf := true
		for _, other := range b.tests {
			if strings.HasPrefix(other.name, t.name+"/") {
				leaf = false
				break
			}
		}
		if leaf {
			out = append(out, t)
		}
	}
	return out
}

// parseFailHeader returns the test name and indentation of a "--- FAIL: <name> (<duration>)" line.
func parseFailHeader(line string) (name string, indent int, ok bool) {
	indent = leadingWhitespace(line)
	rest, found := strings.CutPrefix(line[indent:], failHeaderPrefix)
	if !found {
		return "", 0, false
	}
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return "", 0, false
	}
	return fields[0], indent, true
}

// leadingWhitespace returns the number of leading space and tab bytes in line.
func leadingWhitespace(line string) int {
	return len(line) - len(strings.TrimLeft(line, " \t"))
}

// outputTail returns the last failureTailMaxLines lines, ignoring trailing blank lines.
func outputTail(lines []string) string {
	end := len(lines)
	for end > 0 && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	return capTail(lines[:end])
}

// capHead keeps the first failureTailMaxLines of lines and joins them with newlines.
// A failure's opening error and first frames are what a reader needs first.
func capHead(lines []string) string {
	if len(lines) > failureTailMaxLines {
		lines = lines[:failureTailMaxLines]
	}
	return strings.Join(lines, "\n")
}

// capTail keeps the last failureTailMaxLines of lines and joins them with newlines.
func capTail(lines []string) string {
	if len(lines) > failureTailMaxLines {
		lines = lines[len(lines)-failureTailMaxLines:]
	}
	return strings.Join(lines, "\n")
}
