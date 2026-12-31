// trx.go reads the VSTest results files a vstest tier's invocation writes into a directory the gate names.
// The tier's counts, failures and run messages then come from a file the gate asked for.
// They never come from console text whose shape a logger among the call's own args changes.

package gatecli

import (
	"encoding/xml"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
)

// trxLogFilePrefix opens the name of every results file the gate asks for.
// VSTest adds the rest of each name, so the projects of one invocation never share a file.
const trxLogFilePrefix = "gate"

// vstestResultsArgs returns the arguments a vstest invocation takes ahead of the call's own,
// so the run writes its results into dir.
// They make it write one TRX results file per test project,
// and the blame collector's report of the test a crashed test host was running.
func vstestResultsArgs(dir string) []string {
	return []string{"--results-directory", dir, "--logger", "trx;LogFilePrefix=" + trxLogFilePrefix, "--blame"}
}

// writingTRX returns tier set to write TRX results files, whether or not it is declared to.
// A command with no `{args}` takes the words that ask for them right after its targets.
// A tier whose counter reads no such file is returned as it is.
// So is one whose command sets a results directory, a TRX logger or a TRX report of its own.
func writingTRX(tier gateslot.Tier) gateslot.Tier {
	if tier.Counter != langtable.CounterVSTest.String() || vstestOwnedResultsWord(strings.Fields(tier.Command)) != "" {
		return tier
	}
	tier.Results = langtable.ResultsTRX.String()
	if !strings.Contains(tier.Command, "{args}") {
		tier.Command = strings.Replace(tier.Command, "{targets}", "{targets} {args}", 1)
	}
	return tier
}

// trxResults is what the results files of one invocation report.
type trxResults struct {
	counts   tierCounts
	failures []runFailure
	// toolSkips are the skipped tests whose reason names a missing program or host capability, with no package.
	toolSkips []toolSkip
	// runMessages are the texts of the run-level messages of outcome Error, such as a test host crash and its running test.
	runMessages []string
}

// trxFile is the part of a TRX results file the gate reads.
type trxFile struct {
	Results  []trxTestResult `xml:"Results>UnitTestResult"`
	RunInfos []trxRunInfo    `xml:"ResultSummary>RunInfos>RunInfo"`
	// Definitions tell which method each result ran, whatever name the test displays.
	Definitions []trxDefinition `xml:"TestDefinitions>UnitTest"`
}

// trxDefinition is one test's definition in a TRX results file.
type trxDefinition struct {
	ID     string `xml:"id,attr"`
	Method struct {
		Class string `xml:"className,attr"`
		Name  string `xml:"name,attr"`
	} `xml:"TestMethod"`
}

// trxRunInfo is one run-level message in a TRX results file, with the outcome that says how serious it is.
type trxRunInfo struct {
	Outcome string `xml:"outcome,attr"`
	Text    string `xml:"Text"`
}

// trxTestResult is one test's result in a TRX results file.
// A skipped test's reason is in its error message or its standard output, by the test framework's adapter.
type trxTestResult struct {
	// TestID is the ID of the test's definition.
	TestID     string `xml:"testId,attr"`
	TestName   string `xml:"testName,attr"`
	Outcome    string `xml:"outcome,attr"`
	Message    string `xml:"Output>ErrorInfo>Message"`
	StackTrace string `xml:"Output>ErrorInfo>StackTrace"`
	StdOut     string `xml:"Output>StdOut"`
}

// passed reports whether the test passed.
func (r trxTestResult) passed() bool {
	return r.Outcome == "Passed"
}

// failed reports whether the test failed or was cut short.
func (r trxTestResult) failed() bool {
	return slices.Contains([]string{"Failed", "Error", "Timeout", "Aborted"}, r.Outcome)
}

// readTRXResults sums the `.trx` files directly under dir.
// It reports whether the sum holds every result, which takes at least one file and none that cannot be read.
// A test counts as passed for the outcome Passed.
// It counts as failed for Failed, Error, Timeout and Aborted, and as skipped otherwise.
// A failed test keeps the first non-empty lines of its error message and stack trace, up to a fixed limit;
// it counts the rest.
// Beside a file that cannot be read, the others give their tool skips and run messages alone.
func readTRXResults(dir string) (trxResults, bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		logger.Warn("gate test: could not list the vstest results directory; the console counts stand", "dir", dir, "cause", err)
		return trxResults{}, false
	}
	var results trxResults
	read, unreadable := false, false
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".trx" {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		file, err := parseTRXFile(path)
		if err != nil {
			logger.Warn("gate test: could not read a vstest results file; the console counts stand", "path", path, "cause", err)
			unreadable = true
			continue
		}
		read = true
		results.add(file)
	}
	if unreadable {
		return trxResults{toolSkips: results.toolSkips, runMessages: results.runMessages}, false
	}
	return results, read
}

// addRunMessages adds messages to the run-level messages the counter reports.
func (c *vstestCounter) addRunMessages(messages []string) {
	c.lines.mu.Lock()
	defer c.lines.mu.Unlock()
	c.runMessages = append(c.runMessages, messages...)
}

// methodResult is the result of one run of a test method.
type methodResult struct {
	// name is the method's fully qualified name, with the arguments the test runner puts in it.
	name           string
	passed, failed bool
}

// readMethodResults returns the results in every `.trx` file under dir, by the method each ran.
// A result whose definition its file lacks is left out.
// It returns none when a file cannot be read or a directory cannot be listed.
// The results read do not tell how the other tests ended.
func readMethodResults(dir string) []methodResult {
	var results []methodResult
	unreadable := false
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || filepath.Ext(path) != ".trx" {
			return err
		}
		file, err := parseTRXFile(path)
		if err != nil {
			logger.Warn("gate red-first: could not read a vstest results file; the failure report stands", "path", path, "cause", err)
			unreadable = true
			return nil
		}
		names := map[string]string{}
		for _, definition := range file.Definitions {
			names[definition.ID] = definition.Method.Class + "." + definition.Method.Name
		}
		for _, result := range file.Results {
			if name, found := names[result.TestID]; found {
				results = append(results, methodResult{name: name, passed: result.passed(), failed: result.failed()})
			}
		}
		return nil
	})
	if err != nil {
		logger.Warn("gate red-first: could not list the vstest results; the failure report stands", "dir", dir, "cause", err)
		return nil
	}
	if unreadable {
		return nil
	}
	return results
}

// blameSequenceFile is the pattern of the names of the files in which VSTest lists the tests a dead test host started.
const blameSequenceFile = "Sequence_*.xml"

// stackFrame matches a line of a .NET stack trace, and its first group is the method with its parameter types.
var stackFrame = regexp.MustCompile(`^\s*at (\S.*?)\s*$`)

// reflectionFrame matches the method of a frame by which the runtime calls a method through reflection.
var reflectionFrame = regexp.MustCompile(`^(?:System\.Reflection\.|System\.RuntimeMethodHandle\.|(?:DynamicClass\.)?InvokeStub_)`)

// testsRunningAtCrash returns the names of the tests that a test host was running when it died, sorted.
// The names are fully qualified, with the arguments or the parameter types of the test.
// dir is the results directory of the run.
// A crash that comes soon after the start may leave no list of the tests;
// the names are then those of the methods that a test runner had called in the stack trace of the aborted run.
// A file that cannot be read is left out.
func testsRunningAtCrash(dir string) []string {
	var listed, traced []string
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		isSequence, _ := filepath.Match(blameSequenceFile, entry.Name())
		switch {
		case isSequence:
			var names []string
			names, err = unfinishedTestsOf(path)
			listed = append(listed, names...)
		case filepath.Ext(path) == ".trx":
			var file trxFile
			file, err = parseTRXFile(path)
			for _, info := range file.RunInfos {
				// An adapter or a fixture reports its own errors the same way, with a trace and no crash.
				if info.Outcome == "Error" && strings.Contains(info.Text, vstestAbortedRun) {
					traced = append(traced, methodsCalledByReflection(info.Text)...)
				}
			}
		}
		if err != nil {
			logger.Warn("gate red-first: could not read which test a crashed test host was running", "path", path, "cause", err)
		}
		return nil
	})
	if err != nil {
		logger.Warn("gate red-first: could not list the vstest results of a crashed test host", "dir", dir, "cause", err)
	}
	running := listed
	if len(running) == 0 {
		running = traced
	}
	slices.Sort(running)
	return slices.Compact(running)
}

// unfinishedTestsOf returns the full names of the tests that the blame file at path lists as started and not completed.
func unfinishedTestsOf(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var sequence struct {
		Tests []struct {
			Name      string `xml:"Name,attr"`
			Completed string `xml:"Completed,attr"`
		} `xml:"Test"`
	}
	if err := xml.Unmarshal(data, &sequence); err != nil {
		return nil, fmt.Errorf("decode %s: %w", path, err)
	}
	var unfinished []string
	for _, test := range sequence.Tests {
		if strings.EqualFold(test.Completed, "false") {
			unfinished = append(unfinished, test.Name)
		}
	}
	return unfinished, nil
}

// methodsCalledByReflection returns the methods that a stack trace shows as called through reflection.
// Each has its parameter types in parentheses, and trace is text that holds a .NET stack trace.
func methodsCalledByReflection(trace string) []string {
	var methods []string
	called := ""
	for line := range strings.Lines(trace) {
		match := stackFrame.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		if !reflectionFrame.MatchString(match[1]) {
			called = match[1]
			continue
		}
		if called != "" {
			methods = append(methods, called)
		}
		called = ""
	}
	return methods
}

// parseTRXFile reads and decodes the TRX results file at path.
func parseTRXFile(path string) (trxFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return trxFile{}, err
	}
	var file trxFile
	if err := xml.Unmarshal(data, &file); err != nil {
		return trxFile{}, fmt.Errorf("decode %s: %w", path, err)
	}
	return file, nil
}

// add folds one results file into r.
func (r *trxResults) add(file trxFile) {
	for _, result := range file.Results {
		r.counts.discovered++
		switch {
		case result.passed():
			r.counts.passed++
		case result.failed():
			r.counts.failed++
			lines := nonEmptyLines(result.Message, result.StackTrace)
			kept := min(len(lines), failureKeptLines)
			r.failures = append(r.failures, runFailure{test: result.TestName, lines: lines[:kept], dropped: len(lines) - kept})
		default:
			r.counts.skipped++
			if skip, lacks := toolSkipOf("", result.TestName, result.Message, result.StdOut); lacks {
				r.toolSkips = append(r.toolSkips, skip)
			}
		}
	}
	for _, info := range file.RunInfos {
		if info.Outcome != "Error" {
			continue
		}
		if lines := nonEmptyLines(info.Text); len(lines) > 0 {
			r.runMessages = append(r.runMessages, strings.Join(lines, "; "))
		}
	}
}

// nonEmptyLines returns the trimmed non-empty lines of texts in order.
func nonEmptyLines(texts ...string) []string {
	var lines []string
	for _, text := range texts {
		for _, line := range strings.Split(text, "\n") {
			if line = strings.TrimSpace(line); line != "" {
				lines = append(lines, line)
			}
		}
	}
	return lines
}
