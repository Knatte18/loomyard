// junitcounter.go counts a tier's run from the JUnit XML files its invocations write.
// pytest, vitest and cargo-nextest write such files, and so may any other command a tier runs.
// The counter passes the console output through and counts none of it.

package gatecli

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
)

// junitRunner holds what is known of a test runner that writes JUnit XML files.
type junitRunner struct {
	// name names the runner in the run's messages.
	name string
	// noTestsExit is the exit code the runner ends with when it collected no test; 0 for a runner with none of its own.
	noTestsExit int
	// noTestsExitCoversSkips is set for a runner that ends with noTestsExit too when what it collected skipped itself whole.
	// Its file then holds skipped tests alone.
	noTestsExitCoversSkips bool
	// noTestFileExit is the exit code the runner ends with when it found no test file, which it uses for failures too.
	// It is 0 for a runner with none.
	noTestFileExit int
	// shapingWords are the runner's options that only shape its output or pace, and so pick no test.
	// One that ends in "=" stands for the option with any value.
	shapingWords []string
	// exitMeanings name the exit codes that say why a run ended other than by failed tests.
	exitMeanings map[int]string
}

// pytestRunner describes pytest, which ends with exit code 5 when it collected no test.
var pytestRunner = junitRunner{
	name: "pytest", noTestsExit: 5, noTestsExitCoversSkips: true,
	shapingWords: []string{"-v", "-vv", "-q", "-s", "-x", "--tb="},
	exitMeanings: map[int]string{2: "an interrupt", 3: "an internal error", 4: "a usage error"},
}

// vitestRunner describes vitest, which ends with exit code 1 for a failed test,
// a file that fails to load or no test found.
var vitestRunner = junitRunner{name: "vitest", noTestFileExit: 1}

// anyCommandRunner describes a tier's own command, of whose exit codes lym knows only that 0 means success.
var anyCommandRunner = junitRunner{name: "the command"}

// failedExit is a non-zero exit code an invocation is judged by.
type failedExit struct {
	code int
	// noTest says the invocation's file holds no test and no failure, and the code is the runner's for no test file.
	noTest bool
}

// unreadJUnitFile is a JUnit XML file an invocation was meant to write and the gate could not read.
type unreadJUnitFile struct {
	path  string
	cause error
}

// junitCounter passes every line through.
// Its counts and failures come only from the JUnit XML files, one per invocation, added up.
// Of the output, it keeps the lines that say why an invocation left no such file.
type junitCounter struct {
	runner    junitRunner
	lines     lineReader
	counts    tierCounts
	failures  []runFailure
	toolSkips []toolSkip
	// invocations counts the invocations read, and unselected those of them that passed with no test selected.
	invocations, unselected int
	// exits holds the non-zero exit codes the invocations are judged by, in order.
	exits []failedExit
	// hidden says what the file of each invocation that exited 0 over a failure records, in order.
	hidden []string
	// unread holds the JUnit files that could not be read, in order.
	unread []unreadJUnitFile
	// latest and stated are the last lines and the errors of the output of the invocation in progress.
	latest lastLines
	stated statedErrors
	// unparsed holds, for each invocation whose file could not be read, its errors and then its last lines.
	unparsed []string
}

// newJUnitCounter returns a counter of the JUnit files runner writes, which writes the tier's text output to out.
func newJUnitCounter(runner junitRunner, out io.Writer) *junitCounter {
	c := &junitCounter{runner: runner}
	c.lines = lineReader{out: out, handle: c.handle}
	return c
}

// startInvocation marks the start of an invocation's output, so that no earlier line is kept as one of its own.
func (c *junitCounter) startInvocation() {
	c.lines.mu.Lock()
	defer c.lines.mu.Unlock()
	c.latest, c.stated = nil, statedErrors{}
}

// readInvocation adds the counts, failures and tool skips of the JUnit XML file at path, which one invocation wrote.
// exit is the invocation's exit code, and it returns the code the invocation is judged by.
// A file that was read gives 0 when exit is the runner's no-tests code,
// and the file holds no test but skipped ones and records no failure.
// An exit of 0 over such a file counts as selecting no test too, for a runner with a no-tests code.
// holdsTestFile reports whether the invocation's directory holds a test file.
// When it does not, a file with no test and no failure gives 0 for the runner's code for no test file too.
// A file that was read gives 1 when it records a failure that the invocation exited 0 over:
// a command that runs another step after the test runner ends with that step's code.
// Any other file that was read gives exit.
// A file that is missing, cannot be decoded or is XML of another format gives 1, so the tier fails,
// when exit is 0 or the runner's no-tests code; otherwise it gives exit.
// An unread file is kept with its cause for the run's messages, and so are the lines that say why there is none.
// Each code it returns that is not 0 is kept too, except the 1 an unread file or a hidden failure gives.
func (c *junitCounter) readInvocation(path string, exit int, holdsTestFile func() bool) int {
	results, err := readJUnitResults(path)
	c.lines.mu.Lock()
	defer c.lines.mu.Unlock()
	c.invocations++
	if err != nil {
		c.unread = append(c.unread, unreadJUnitFile{path: path, cause: err})
		for _, line := range c.stated.lines {
			if !slices.Contains(c.latest, line) {
				c.unparsed = append(c.unparsed, line)
			}
		}
		c.unparsed = append(c.unparsed, c.latest...)
		if exit == 0 || c.isNoTestsExit(exit) {
			return 1
		}
		c.exits = append(c.exits, failedExit{code: exit})
		return exit
	}
	c.counts.discovered += results.counts.discovered
	c.counts.passed += results.counts.passed
	c.counts.failed += results.counts.failed
	c.counts.skipped += results.counts.skipped
	c.failures = append(c.failures, results.failures...)
	c.toolSkips = append(c.toolSkips, results.toolSkips...)
	recorded := results.recordedFailure()
	noTest := exit != 0 && exit == c.runner.noTestFileExit && results.counts.discovered == 0 && recorded == ""
	switch {
	case exit == 0 && recorded != "":
		c.hidden = append(c.hidden, recorded)
		return 1
	case (c.isNoTestsExit(exit) || exit == 0 && c.runner.noTestsExit != 0) && results.counts.discovered == results.counts.skipped && recorded == "":
		if results.counts.skipped == 0 || !c.runner.noTestsExitCoversSkips {
			c.unselected++
		}
		return 0
	case exit == 0, noTest && !holdsTestFile():
		return 0
	}
	c.exits = append(c.exits, failedExit{code: exit, noTest: noTest})
	return exit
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

// RunMessages returns the lines naming why the run's invocations failed, as the tier named tier ran them.
// The exit codes that failed an invocation come first, and then the failures an exit code of 0 hid.
// The JUnit files that could not be read come last, and one of another XML format names the setting to change.
func (c *junitCounter) RunMessages(tier string) []string {
	c.lines.mu.Lock()
	defer c.lines.mu.Unlock()
	var messages []string
	for _, exit := range c.exits {
		message := fmt.Sprintf("gate test: %s of %s exited with code %d", c.runner.name, tier, exit.code)
		if meaning, named := c.runner.exitMeanings[exit.code]; named {
			message += ", " + meaning
		}
		if exit.noTest {
			message += fmt.Sprintf(", and its JUnit XML file holds no test, as when its targets match no test file; "+
				"way forward: name targets that hold test files, in the call or in %s", tierKeyName(tier, tierAllTargetsLeaf))
		}
		messages = append(messages, message)
	}
	for _, recorded := range c.hidden {
		messages = append(messages, fmt.Sprintf("gate test: %s of %s exited with code 0, but its JUnit XML file records %s", c.runner.name, tier, recorded))
	}
	for _, file := range c.unread {
		message := fmt.Sprintf("gate test: %s wrote no readable JUnit XML file at %s: %v", tier, file.path, file.cause)
		var foreign foreignRootError
		if errors.As(file.cause, &foreign) {
			message += fmt.Sprintf("; way forward: change %s so that its test runner writes its results as JUnit XML", tierKeyName(tier, tierCommandLeaf))
		}
		messages = append(messages, message)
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

// result returns the failed tests and the tool skips the JUnit files reported, in file order.
// It also returns the output lines kept of each invocation whose file could not be read.
// It says too whether every invocation passed with no test selected.
func (c *junitCounter) result() counterResult {
	c.lines.mu.Lock()
	defer c.lines.mu.Unlock()
	return counterResult{
		failures: slices.Clone(c.failures), toolSkips: slices.Clone(c.toolSkips), unparsed: slices.Clone(c.unparsed),
		selectedNothing: c.invocations > 0 && c.unselected == c.invocations,
	}
}

// handle runs under the line reader's lock, so it takes no lock of its own.
func (c *junitCounter) handle(line []byte, terminated bool) error {
	c.latest.add(line)
	c.stated.add(string(line))
	return c.lines.passThrough(line, terminated)
}
