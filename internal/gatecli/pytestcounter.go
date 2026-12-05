// pytestcounter.go counts a pytest tier's run from the JUnit XML files its invocations write.
// The counter passes the console output through and reads none of it.

package gatecli

import (
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/gateslot"
)

// junitXMLArg opens the word that asks pytest for the JUnit XML file the gate reads.
const junitXMLArg = "--junit-xml="

// pytestNoTestsExit is the exit code pytest ends with when it collected no test.
const pytestNoTestsExit = 5

// pytestExitMeanings name the pytest exit codes that say why a run ended other than by failed tests.
var pytestExitMeanings = map[int]string{2: "an interrupt", 3: "an internal error", 4: "a usage error"}

// unreadJUnitFile is a JUnit XML file an invocation was meant to write and the gate could not read.
type unreadJUnitFile struct {
	path  string
	cause error
}

// pytestCounter passes every line through and parses none.
// Its counts and failures come only from the JUnit XML files readInvocation reads, one per invocation, added up.
type pytestCounter struct {
	lines    lineReader
	counts   tierCounts
	failures []runFailure
	// exits holds the non-zero exit codes readInvocation judged, in order.
	exits []int
	// unread holds the files readInvocation could not read, in order.
	unread []unreadJUnitFile
}

// readInvocation adds the counts and failures of the JUnit XML file at path, which one invocation wrote.
// exit is the invocation's exit code, and it returns the code the invocation is judged by.
// A file that was read judges the code by judgedPytestExit.
// A file that is missing or cannot be decoded keeps the code, and turns 0 and 5 into 1, so the tier fails.
// It records one cause per unread file.
// It also records one per code that failed the invocation other than the 1 an unread file gives.
// RunMessages returns them.
func (c *pytestCounter) readInvocation(path string, exit int) int {
	results, err := readJUnitResults(path)
	c.lines.mu.Lock()
	defer c.lines.mu.Unlock()
	if err != nil {
		c.unread = append(c.unread, unreadJUnitFile{path: path, cause: err})
		if exit == 0 || exit == pytestNoTestsExit {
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
	judged := judgedPytestExit(exit, results)
	c.recordExit(judged)
	return judged
}

// recordExit keeps exit among the exits the run's messages name, unless it is 0.
func (c *pytestCounter) recordExit(exit int) {
	if exit != 0 {
		c.exits = append(c.exits, exit)
	}
}

// judgedPytestExit returns the exit code a pytest invocation is judged by, given the file it wrote.
// Exit code 5, which pytest ends with when it collected no test, reads as 0 when the file holds no test.
// Every other code stands.
func judgedPytestExit(exit int, results junitResults) int {
	if exit == pytestNoTestsExit && results.counts.discovered == 0 {
		return 0
	}
	return exit
}

// RunMessages returns the lines naming why the run's invocations failed, as the tier named tier ran them:
// each exit code that failed an invocation, then each JUnit file that could not be read.
func (c *pytestCounter) RunMessages(tier string) []string {
	c.lines.mu.Lock()
	defer c.lines.mu.Unlock()
	var messages []string
	for _, exit := range c.exits {
		message := fmt.Sprintf("gate test: pytest of %s exited with code %d", tier, exit)
		if meaning, named := pytestExitMeanings[exit]; named {
			message += ", " + meaning
		}
		messages = append(messages, message)
	}
	for _, file := range c.unread {
		messages = append(messages, fmt.Sprintf("gate test: %s wrote no readable JUnit XML file at %s: %v", tier, file.path, file.cause))
	}
	return messages
}

func (c *pytestCounter) Write(p []byte) (int, error) { return c.lines.Write(p) }

func (c *pytestCounter) Flush() error { return c.lines.Flush() }

func (c *pytestCounter) Counts() tierCounts {
	c.lines.mu.Lock()
	defer c.lines.mu.Unlock()
	return c.counts
}

// TestsRun returns nil: a pytest run reports no per-package counts.
func (c *pytestCounter) TestsRun() map[string]int { return nil }

// Launches returns nil: a pytest run reports no per-package launch timing.
func (c *pytestCounter) Launches() []gateslot.PackageLaunch { return nil }

// PackageTimes returns nil: a pytest run reports no per-package time.
func (c *pytestCounter) PackageTimes() map[string]packageTime { return nil }

// Failures returns a copy of the failed tests the JUnit files reported, in file order.
func (c *pytestCounter) Failures() []runFailure {
	c.lines.mu.Lock()
	defer c.lines.mu.Unlock()
	return slices.Clone(c.failures)
}

// Unparsed returns nil: a pytest run's console output is never parsed.
func (c *pytestCounter) Unparsed() []string { return nil }

// Unfinished returns nil: a pytest run reports no start event of a test.
func (c *pytestCounter) Unfinished() map[string][]string { return nil }

// ToolSkips returns nil: a JUnit file gives no reason a test skipped for a missing program.
func (c *pytestCounter) ToolSkips() []toolSkip { return nil }

// handle runs under the line reader's lock.
func (c *pytestCounter) handle(line []byte, terminated bool) error {
	return c.lines.passThrough(line, terminated)
}
