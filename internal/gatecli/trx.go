// trx.go reads the VSTest results files a vstest tier's invocation writes into a directory the gate names.
// The tier's counts, failures and run messages then come from a file the gate asked for.
// They never come from console text whose shape a logger among the call's own args changes.

package gatecli

import (
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"strings"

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
}

// trxRunInfo is one run-level message in a TRX results file, with the outcome that says how serious it is.
type trxRunInfo struct {
	Outcome string `xml:"outcome,attr"`
	Text    string `xml:"Text"`
}

// trxTestResult is one test's result in a TRX results file.
// A skipped test's reason is in its error message or its standard output, by the test framework's adapter.
type trxTestResult struct {
	TestName   string `xml:"testName,attr"`
	Outcome    string `xml:"outcome,attr"`
	Message    string `xml:"Output>ErrorInfo>Message"`
	StackTrace string `xml:"Output>ErrorInfo>StackTrace"`
	StdOut     string `xml:"Output>StdOut"`
}

// readTRXResults sums the `.trx` files directly under dir and reports whether any of them could be read.
// A test counts as passed for the outcome Passed.
// It counts as failed for Failed, Error, Timeout and Aborted, and as skipped otherwise.
// A failed test keeps the first non-empty lines of its error message and stack trace, up to a fixed limit;
// it counts the rest.
// Only a file that is read and parsed adds results.
func readTRXResults(dir string) (trxResults, bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		logger.Warn("gate test: could not list the vstest results directory; the console counts stand", "dir", dir, "cause", err)
		return trxResults{}, false
	}
	var results trxResults
	read := false
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".trx" {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		file, err := parseTRXFile(path)
		if err != nil {
			logger.Warn("gate test: could not read a vstest results file; it is left out", "path", path, "cause", err)
			continue
		}
		read = true
		results.add(file)
	}
	return results, read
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
		switch result.Outcome {
		case "Passed":
			r.counts.passed++
		case "Failed", "Error", "Timeout", "Aborted":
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
