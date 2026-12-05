// invocationresults.go holds the results file one invocation of a tier run asks its test runner for:
// where it is made before the command, how it is read into the counter after it, and when it is removed.

package gatecli

import (
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymtemp"
)

// junitFileName is the name of the JUnit XML file the gate asks for in a temp directory of its own.
const junitFileName = "gate.xml"

// invocationResults is the results file handling of one invocation of a tier run.
// The zero value holds no results file and no counter that reads one.
// Its finish then only returns the exit code it is given.
type invocationResults struct {
	// tier is the name of the tier whose invocation this is, for the log lines.
	tier string
	// vstest is the run's vstest counter, nil for any other counter.
	vstest *vstestCounter
	// pytest is the run's pytest counter, nil for any other counter.
	pytest *pytestCounter
	// dir is the temp directory holding the invocation's results files, empty when the invocation has none.
	dir string
	// junitFile is the JUnit XML file the invocation's command writes, empty for a tier that asks for none.
	junitFile string
}

// startInvocationResults prepares the results of one invocation of run, which counter will read.
// A vstest counter's invocation opens first, with or without a results file,
// so a summary or a failure block the last invocation left open ends here.
// A tier with `results: trx` opens the invocation's {args} with vstestResultsArgs over a fresh temp directory.
// A tier with `results: junit` opens them with the one word `--junit-xml=<file>`.
// The file is run.junitFile when the caller set one, and otherwise gate.xml in a fresh temp directory.
// It refuses nothing: a call whose own args hold a word the gate owns is refused before the run.
// It returns the args the command renders with, which are run.args unchanged for any other tier.
// A directory that cannot be made is logged.
// A vstest run then keeps its console counts, and a pytest run fails for want of a results file.
func startInvocationResults(run tierRun, counter counter) (invocationResults, []string) {
	results := invocationResults{tier: tierName(run.number)}
	results.vstest, _ = counter.(*vstestCounter)
	results.pytest, _ = counter.(*pytestCounter)
	if results.vstest != nil {
		results.vstest.startInvocation()
	}
	switch run.tier.Results {
	case gateslot.ResultsTRX:
		made, err := lymtemp.MkdirTemp("gate-vstest-")
		if err != nil {
			logger.Warn("gate test: could not make the vstest results directory; the console counts stand", "tier", results.tier, "cause", err)
			return results, run.args
		}
		results.dir = made
		return results, append(vstestResultsArgs(made), run.args...)
	case gateslot.ResultsJUnit:
		results.junitFile = run.junitFile
		if results.junitFile == "" {
			made, err := lymtemp.MkdirTemp("gate-pytest-")
			if err != nil {
				logger.Warn("gate test: could not make the pytest results directory; the run has no results file", "tier", results.tier, "cause", err)
				return results, run.args
			}
			results.dir = made
			results.junitFile = filepath.Join(made, junitFileName)
		}
		return results, append([]string{junitXMLArg + results.junitFile}, run.args...)
	}
	return results, run.args
}

// finish reads the results of the invocation whose command ended with exit into counter, and removes what it made.
// It flushes counter first.
// A last console line without a newline is still pending, and would count on top of the file's results.
// The vstest results files then replace the counts and failures the console output gave.
// The pytest results file gives the counts and failures of a pytest run.
// It returns the exit code the tier is judged by.
// That is exit for a vstest invocation, and the counter's judgment of exit for a pytest invocation.
// A JUnit file the caller named stays.
func (r invocationResults) finish(counter counter, exit int) int {
	if r.dir == "" && r.junitFile == "" && r.pytest == nil {
		return exit
	}
	if err := counter.Flush(); err != nil {
		logger.Warn("gate test: could not flush the tier's output", "tier", r.tier, "cause", err)
	}
	if r.vstest != nil && r.dir != "" {
		if results, read := readTRXResults(r.dir); read {
			r.vstest.replaceInvocation(results)
		}
	}
	if r.pytest != nil {
		exit = r.pytest.readInvocation(r.junitFile, exit)
	}
	r.discard()
	return exit
}

// discard removes the results directory of an invocation, doing nothing when it made none.
// A command that was never run leaves it unread.
func (r invocationResults) discard() {
	if r.dir == "" {
		return
	}
	if err := os.RemoveAll(r.dir); err != nil {
		logger.Warn("gate test: could not remove the results directory", "dir", r.dir, "cause", err)
	}
}
