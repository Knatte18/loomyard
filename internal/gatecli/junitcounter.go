// junitcounter.go counts a tier's run from the JUnit XML files its invocations write.
// pytest, vitest and cargo-nextest write such files, and so may any other command a tier runs.
// The counter passes the console output through and reads none of it.

package gatecli

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
)

// junitRunner holds what is known of a test runner that writes JUnit XML files.
type junitRunner struct {
	// name names the runner in the run's messages.
	name string
	// noTestsExit is the exit code the runner ends with when it collected no test; 0 for a runner with none of its own.
	noTestsExit int
	// exitMeanings name the exit codes that say why a run ended other than by failed tests.
	exitMeanings map[int]string
	// mayHideFailures says the runner may exit 0 over failed tests, so its file's failures fail the run too.
	mayHideFailures bool
}

// pytestRunner describes pytest, which ends with exit code 5 when it collected no test.
var pytestRunner = junitRunner{
	name: "pytest", noTestsExit: 5,
	exitMeanings: map[int]string{2: "an interrupt", 3: "an internal error", 4: "a usage error"},
}

// vitestRunner describes vitest, which ends with exit code 1 for a failed test,
// a file that fails to load or no test found.
var vitestRunner = junitRunner{name: "vitest"}

// anyCommandRunner describes a tier's own command, of whose exit codes lym knows only that 0 means success.
// A script that starts a test runner and then a report step can end with the report step's code.
var anyCommandRunner = junitRunner{name: "the command", mayHideFailures: true}

// unreadJUnitFile is a JUnit XML file an invocation was meant to write and the gate could not read.
type unreadJUnitFile struct {
	path  string
	cause error
}

// junitCounter passes every line through and parses none.
// Its counts and failures come only from the JUnit XML files, one per invocation, added up.
type junitCounter struct {
	runner   junitRunner
	lines    lineReader
	counts   tierCounts
	failures []runFailure
	// exits holds the non-zero exit codes each invocation is judged by, in order.
	exits []int
	// hidden says what the file of each invocation that exited 0 over a failure records, in order.
	hidden []string
	// unread holds the JUnit files that could not be read, in order.
	unread []unreadJUnitFile
}

// newJUnitCounter returns a counter of the JUnit files runner writes, which writes the tier's text output to out.
func newJUnitCounter(runner junitRunner, out io.Writer) *junitCounter {
	c := &junitCounter{runner: runner}
	c.lines = lineReader{out: out, handle: c.handle}
	return c
}

// readInvocation adds the counts and failures of the JUnit XML file at path, which one invocation wrote.
// exit is the invocation's exit code, and it returns the code the invocation is judged by.
// A file that was read gives 0 when exit is the runner's no-tests code and the file holds no test.
// It gives 1 when it records a failure that a runner which may hide failures exited 0 over.
// Any other file that was read gives exit.
// A file that is missing or cannot be decoded gives 1, so the tier fails,
// when exit is 0 or the runner's no-tests code; otherwise it gives exit.
// An unread file is kept with its cause for the run's messages.
// Each code it returns that is not 0 is kept too, except the 1 an unread file or a hidden failure gives.
func (c *junitCounter) readInvocation(path string, exit int) int {
	results, err := readJUnitResults(path)
	c.lines.mu.Lock()
	defer c.lines.mu.Unlock()
	if err != nil {
		c.unread = append(c.unread, unreadJUnitFile{path: path, cause: err})
		if exit == 0 || c.isNoTestsExit(exit) {
			return 1
		}
		c.recordExit(exit)
		return exit
	}
	c.counts.discovered += results.counts.discovered
	c.counts.passed += results.counts.passed
	c.counts.failed += results.counts.failed
	c.counts.skipped += results.counts.skipped
	c.failures = append(c.failures, results.failures...)
	if recorded := results.recordedFailure(); exit == 0 && c.runner.mayHideFailures && recorded != "" {
		c.hidden = append(c.hidden, recorded)
		return 1
	}
	judged := c.judgedExit(exit, results)
	c.recordExit(judged)
	return judged
}

// recordedFailure says what failure the file records.
// It names a failed test first, then the suites that count a failure, then a count on the root element alone.
// It returns "" for a file that records none.
func (r junitResults) recordedFailure() string {
	switch {
	case r.counts.failed > 0:
		return "a failed test"
	case len(r.failedSuites) > 0:
		named := slices.DeleteFunc(slices.Clone(r.failedSuites), func(name string) bool { return name == "" })
		if len(named) == 0 {
			return "a failure of a suite with no name"
		}
		return "a failure of the suite " + strings.Join(named, ", ")
	case r.rootFailed:
		return "a failure"
	}
	return ""
}

// isNoTestsExit reports whether exit is the code the runner ends with when it collected no test.
func (c *junitCounter) isNoTestsExit(exit int) bool {
	return c.runner.noTestsExit != 0 && exit == c.runner.noTestsExit
}

// recordExit keeps exit among the exits the run's messages name, unless it is 0.
func (c *junitCounter) recordExit(exit int) {
	if exit != 0 {
		c.exits = append(c.exits, exit)
	}
}

// judgedExit returns the exit code an invocation is judged by, given the file it wrote.
// The runner's no-tests code reads as 0 when the file holds no test.
// Every other code stands.
func (c *junitCounter) judgedExit(exit int, results junitResults) int {
	if c.isNoTestsExit(exit) && results.counts.discovered == 0 {
		return 0
	}
	return exit
}

// RunMessages returns the lines naming why the run's invocations failed, as the tier named tier ran them.
// The exit codes that failed an invocation come first, and then the failures an exit code of 0 hid.
// The JUnit files that could not be read come last.
func (c *junitCounter) RunMessages(tier string) []string {
	c.lines.mu.Lock()
	defer c.lines.mu.Unlock()
	var messages []string
	for _, exit := range c.exits {
		message := fmt.Sprintf("gate test: %s of %s exited with code %d", c.runner.name, tier, exit)
		if meaning, named := c.runner.exitMeanings[exit]; named {
			message += ", " + meaning
		}
		messages = append(messages, message)
	}
	for _, recorded := range c.hidden {
		messages = append(messages, fmt.Sprintf("gate test: %s of %s exited with code 0, but its JUnit XML file records %s", c.runner.name, tier, recorded))
	}
	for _, file := range c.unread {
		messages = append(messages, fmt.Sprintf("gate test: %s wrote no readable JUnit XML file at %s: %v", tier, file.path, file.cause))
	}
	return messages
}

// Write implements io.Writer.
func (c *junitCounter) Write(p []byte) (int, error) { return c.lines.Write(p) }

func (c *junitCounter) Flush() error { return c.lines.Flush() }

func (c *junitCounter) Counts() tierCounts {
	c.lines.mu.Lock()
	defer c.lines.mu.Unlock()
	return c.counts
}

// TestsRun returns nil: a JUnit run reports no per-package counts.
func (c *junitCounter) TestsRun() map[string]int { return nil }

// Launches returns nil: a JUnit run reports no per-package launch timing.
func (c *junitCounter) Launches() []gateslot.PackageLaunch { return nil }

// Started returns zeros: a JUnit run reports no start of a package's tests.
func (c *junitCounter) Started() (tests, binaries int) { return 0, 0 }

// PackageTimes returns nil: a JUnit run reports no per-package time.
func (c *junitCounter) PackageTimes() map[string]packageTime { return nil }

// Failures returns a copy of the failed tests the JUnit files reported, in file order.
func (c *junitCounter) Failures() []runFailure {
	c.lines.mu.Lock()
	defer c.lines.mu.Unlock()
	return slices.Clone(c.failures)
}

// Unparsed returns nil: a JUnit run's console output is never parsed.
func (c *junitCounter) Unparsed() []string { return nil }

// Unfinished returns nil: a JUnit run reports no start event of a test.
func (c *junitCounter) Unfinished() map[string][]string { return nil }

// ToolSkips returns nil: a JUnit file gives no reason a test skipped for a missing program or host capability.
func (c *junitCounter) ToolSkips() []toolSkip { return nil }

// Outcomes returns nil: a JUnit run reports no test by package.
func (c *junitCounter) Outcomes() map[testKey]tierCounts { return nil }

// handle runs under the line reader's lock, so it takes no lock of its own.
func (c *junitCounter) handle(line []byte, terminated bool) error {
	return c.lines.passThrough(line, terminated)
}
