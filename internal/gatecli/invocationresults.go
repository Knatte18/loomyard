// invocationresults.go holds the results file one invocation of a tier run asks its test runner for:
// where it is made before the command, how it is read into the counter after it, and when it is removed.

package gatecli

import (
	"os"
	"path/filepath"
	"slices"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymtemp"
)

// junitFileName is the name of the JUnit XML file the gate asks for in a temp directory of its own.
const junitFileName = "gate.xml"

// invocationResults is the results file handling of one invocation of a tier run.
// The zero value holds no results file and no counter kind that reads one.
// Its finish then only returns the exit code it is given.
type invocationResults struct {
	// tier is the name of the tier whose invocation this is, for the log lines.
	tier string
	// kind is the gate's code for the run's counter kind.
	kind counterKind
	// format is the results format the tier sets.
	format langtable.ResultsFormat
	// dir is the temp directory the gate made for the invocation's results, empty when it made none.
	dir string
	// path is where the invocation's results are written: the TRX directory or the JUnit file, empty for none.
	path string
}

// startInvocationResults prepares the results of one invocation of run, which counter will read.
// The counter kind marks the invocation's start first.
// A summary or a failure block the last invocation left open then ends here.
// A tier with a results format opens the invocation's {args} with the words of its counter kind that write the results.
// A TRX format writes them into a fresh temp directory.
// A JUnit format writes them to run.junitFile when the caller set one.
// Otherwise it writes them to gate.xml in a fresh temp directory.
// share marks an invocation that runs a narrowed share of the tier, whose {args} then take the kind's share words too.
// It refuses nothing: a call whose own args hold a word the gate owns is refused before the run.
// A kind that prepares its results, as nextest writes a tool config file, does so once the path is known.
// It returns the args the command renders with.
// A directory that cannot be made, or results that cannot be prepared, is logged,
// and the invocation runs with no results words.
// A vstest run then keeps its console counts, and a JUnit run fails for want of a results file.
func startInvocationResults(run tierRun, counter counter, share bool) (invocationResults, []string) {
	results := invocationResults{tier: tierName(run.number), kind: counterKindOf(run.tier), format: run.tier.ResultsFormat()}
	if results.kind.startInvocation != nil {
		results.kind.startInvocation(counter)
	}
	args := run.args
	if share && len(results.kind.shareWords) > 0 {
		args = slices.Concat(results.kind.shareWords, run.args)
	}
	switch results.format {
	case langtable.ResultsTRX:
		made, err := lymtemp.MkdirTemp("gate-vstest-")
		if err != nil {
			logger.Warn("gate test: could not make the vstest results directory; the console counts stand", "tier", results.tier, "cause", err)
			return results, args
		}
		results.dir, results.path = made, made
	case langtable.ResultsJUnit:
		results.path = run.junitFile
		if results.path == "" {
			made, err := lymtemp.MkdirTemp("gate-junit-")
			if err != nil {
				logger.Warn("gate test: could not make the JUnit results directory; the run has no results file", "tier", results.tier, "cause", err)
				return results, args
			}
			results.dir, results.path = made, filepath.Join(made, junitFileName)
		}
	default:
		return results, args
	}
	if results.kind.prepareResults != nil {
		if err := results.kind.prepareResults(results.path); err != nil {
			logger.Warn("gate test: could not write the files the results words name; the run has no results file", "tier", results.tier, "cause", err)
			return results, args
		}
	}
	return results, slices.Concat(results.kind.resultsWords(results.path), args)
}

// finish reads the results of the invocation whose command ended with exit into counter, and removes what it made.
// It flushes counter first.
// A last console line without a newline is still pending, and would count on top of the file's results.
// The counter kind then reads the results and judges exit:
// the TRX files replace the counts and failures a vstest invocation's console output gave,
// and a JUnit file gives the counts and failures of its invocation.
// It returns the exit code the tier is judged by.
// A JUnit file the caller named stays.
func (r invocationResults) finish(counter counter, exit int) int {
	if r.format == langtable.ResultsNone || r.kind.readInvocation == nil {
		return exit
	}
	if err := counter.Flush(); err != nil {
		logger.Warn("gate test: could not flush the tier's output", "tier", r.tier, "cause", err)
	}
	exit = r.kind.readInvocation(counter, r.path, exit)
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
