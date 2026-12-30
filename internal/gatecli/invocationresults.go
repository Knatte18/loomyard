// invocationresults.go holds the results file one invocation of a tier run asks its test runner for:
// where it is made before the command, how it is read into the counter after it, and when it is removed.

package gatecli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/tentrun"
)

// junitFileName is the name of the JUnit XML file the gate asks for in a temp directory of its own.
const junitFileName = "gate.xml"

// invocationResults is the results file handling of one invocation of a tier run.
// The zero value holds no results file and no counter kind that reads one.
// Its finish then only returns the exit code it is given.
type invocationResults struct {
	// tier is the name of the tier whose invocation this is, for the log lines.
	tier   string
	kind   counterKind
	format langtable.ResultsFormat
	// skipsOnly has finish read the results for tool skips alone, and set only for a kind that can.
	skipsOnly bool
	// dir is the temp directory the gate made for the invocation's results, empty when it made none.
	dir string
	// path is where the invocation's results are written: the TRX directory or the JUnit file, empty for none.
	path string
}

// startInvocationResults returns the results handling of one invocation of run, which counter will read.
// It also returns the args the command renders with.
// It marks the invocation's start in counter, which also ends a summary or failure block the last invocation left open.
// For a tier with a results format, the args begin with the counter kind's words that write the results, if it has any.
// Both sides of tent can write the temp directory of the results; tent is nil for a run outside a tent.
// A TRX format writes them into a fresh directory, under `run.trxDir` when the caller set one and else a temp one.
// A JUnit format writes them to `run.junitFile` when the caller set one.
// Otherwise it writes them to `gate.xml` in a fresh temp directory.
// With share set, the invocation runs a narrowed share of the tier.
// The args then also take the kind's share words before their own.
// A counter kind that prepares files for its results does so once the results path is known.
// A failure to make or prepare the results is only logged, and the invocation then runs with no results words.
// dir is the invocation's absolute run directory.
// Where it makes `dotnet test` run on the testing platform, a TRX format takes that runner's own words.
// Such a run writes no TRX files when only the call asked for them:
// the runner refuses the words in a project without its report extension.
func startInvocationResults(run tierRun, counter counter, share bool, dir string, tent *tentrun.Tent) (invocationResults, []string) {
	results := invocationResults{tier: tierName(run.number), kind: counterKindOf(run.tier), format: run.tier.ResultsFormat(), skipsOnly: run.trxForSkips}
	if results.kind.startInvocation != nil {
		results.kind.startInvocation(counter)
	}
	args := run.args
	if share && len(results.kind.shareWords) > 0 {
		args = slices.Concat(results.kind.shareWords, run.args)
	}
	resultsWords := results.kind.resultsWords
	switch results.format {
	case langtable.ResultsTRX:
		if usesTestingPlatform(dir) {
			if run.trxForced {
				return results, args
			}
			resultsWords = platformResultsArgs
		}
		var err error
		if run.trxDir != "" {
			results.path, err = makeNumberedDir(run.trxDir, results.tier)
		} else {
			results.dir, err = tent.MkdirTemp("gate-vstest-")
			results.path = results.dir
		}
		if err != nil {
			logger.Warn("gate test: could not make the vstest results directory; the console counts stand", "tier", results.tier, "cause", err)
			results.dir, results.path = "", ""
			return results, args
		}
	case langtable.ResultsJUnit:
		results.path = run.junitFile
		if results.path == "" {
			made, err := tent.MkdirTemp("gate-junit-")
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
	if resultsWords == nil {
		return results, args
	}
	return results, slices.Concat(resultsWords(results.path), args)
}

// makeNumberedDir makes a new directory under parent, whose name is prefix and the first free number, and returns it.
func makeNumberedDir(parent, prefix string) (string, error) {
	for number := 0; ; number++ {
		dir := filepath.Join(parent, fmt.Sprintf("%s-%d", prefix, number))
		if err := os.Mkdir(dir, 0o755); err == nil {
			return dir, nil
		} else if !errors.Is(err, fs.ErrExist) {
			return "", err
		}
	}
}

// finish reads the results of the invocation whose command ended with exit into counter,
// and returns the exit code the tier is judged by.
// It flushes counter first: a last console line without a newline would otherwise count on top of the file's results.
// A TRX file replaces the counts and failures that the console output gave the invocation.
// A JUnit file gives the counts and failures of its invocation.
// holdsTestFile reports whether the invocation's directory holds a test file its test runner could run.
// The results directory is removed after the counter kind reads it.
// A JUnit file the caller named stays, and so do TRX files under a directory the caller named.
func (r invocationResults) finish(counter counter, exit int, holdsTestFile func() bool) int {
	if r.format == langtable.ResultsNone || r.kind.readInvocation == nil {
		return exit
	}
	if err := counter.Flush(); err != nil {
		logger.Warn("gate test: could not flush the tier's output", "tier", r.tier, "cause", err)
	}
	if r.skipsOnly {
		r.kind.addSkips(counter, r.path)
	} else {
		exit = r.kind.readInvocation(counter, r.path, exit, holdsTestFile)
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
