// junitcounter.go counts a tier's run from the JUnit XML files its invocations write.
// pytest, vitest and cargo-nextest write such files.
// The counter passes the console output through and reads none of it.

package gatecli

import (
	"fmt"
	"io"
	"slices"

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
}

// pytestRunner describes pytest, which ends with exit code 5 when it collected no test.
var pytestRunner = junitRunner{
	name: "pytest", noTestsExit: 5,
	exitMeanings: map[int]string{2: "an interrupt", 3: "an internal error", 4: "a usage error"},
}

// vitestRunner describes vitest, which ends with exit code 1 for a failed test,
// a file that fails to load or no test found.
var vitestRunner = junitRunner{name: "vitest"}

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
// A file that was read gives 0 when exit is the runner's no-tests code and the file holds no test,
// and exit otherwise.
// A file that is missing or cannot be decoded gives 1, so the tier fails,
// when exit is 0 or the runner's no-tests code; otherwise it gives exit.
// An unread file is kept with its cause for the run's messages.
// Each code it returns that is not 0 is kept too, except the 1 an unread file gives.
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
	judged := c.judgedExit(exit, results)
	c.recordExit(judged)
	return judged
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

// RunMessages returns the lines naming why the run's invocations failed, as the tier named tier ran them:
// each exit code that failed an invocation, then each JUnit file that could not be read.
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
