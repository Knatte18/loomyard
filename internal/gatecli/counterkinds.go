// counterkinds.go holds the gate's code for each counter kind a tier names, in the one registry `counterKinds`.
// An entry builds the counter and, for a kind with results, gives the words that ask the test run for its results file.
// It names the words a call may not give, and reads a finished invocation's results and exit code.

package gatecli

import (
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/lymnet/farmwire"
)

// counterKind is the gate's code for one counter kind.
// A function field is nil for a kind that has nothing to do there.
type counterKind struct {
	// build returns a counter of the kind, which writes the tier's text output to out.
	build func(out io.Writer) counter
	// resultsWords returns the words that open an invocation's {args} and direct its results to path:
	// the directory of the TRX files of a kind that reads TRX, the file of one that reads JUnit.
	// A word that takes path holds it whole, never split, so path may be shell text the farm's shell expands.
	resultsWords func(path string) []string
	// prepareResults writes, before an invocation runs, the files its results words name beside the results at path.
	prepareResults func(path string) error
	// farmResults returns the results words of an invocation on the farm,
	// and the config file the farm writes beside the run's JUnit file, which the words name.
	// It is nil for a kind whose results words name the JUnit file itself, which a farm run names as shell text.
	farmResults func() ([]string, farmwire.ResultsConfig)
	// farmTRX returns the tier a farm run of run renders to write TRX files that tell why tests skipped.
	// It reports whether such a run can write them.
	// root is the worktree.
	farmTRX func(run tierRun, root string) (gateslot.Tier, bool)
	// readFarmSkips reads into c why the tests of a farm run of run skipped, from joined, its results file.
	// joined is nil for a run that was not asked for one.
	// It returns a line on the skips whose reasons cannot be read, or "".
	// output is what the run printed on the farm machine named machine.
	readFarmSkips func(c counter, run tierRun, joined *farmResultsFile, machine string, output []byte) string
	// addSkips adds to c the tool skips that the results at path tell, and leaves its counts as they are.
	// An empty path, or results it cannot read, add none.
	addSkips func(c counter, path string)
	// shareWords follow the results words in the {args} of an invocation that runs a narrowed share of the tier.
	shareWords []string
	// emptyShare words the line on a passing narrowed share that reported no test.
	// Its zero value is for a kind that gets no such line.
	emptyShare emptyShare
	// ownedResultsWord returns the first word of args that sets the results file the gate sets itself.
	// It returns "" when none does,
	// and a logger word keeps its value, as `--logger trx;LogFileName=a.trx`.
	ownedResultsWord func(args []string) string
	// startInvocation marks in c the start of an invocation's output.
	startInvocation func(c counter)
	// readInvocation reads into c the results at path of an invocation that ended with exit.
	// It returns the exit code the invocation is judged by.
	// path is empty when no place for the results could be made.
	// holdsTestFile reports whether the invocation's directory holds a test file the kind's test runner could run.
	readInvocation func(c counter, path string, exit int, holdsTestFile func() bool) int
	// runMessages returns the lines that name tier and tell why its run failed, as its results files give them.
	runMessages func(c counter, tier string) []string
	// selectTests returns the words that, added to a run's own {args}, limit the test run to the tests in names.
	// A name holds a test's whole path, so a subtest is selected without its siblings.
	selectTests func(names []string) []string
	// passingOutputWords are the shell words that, among a call's words after `--`, print a passing test's own output.
	// It is empty for a kind that needs none or for which the gate knows none.
	passingOutputWords string
	// oneTest is how a call names one test of the kind by its full name.
	oneTest oneTest
	// holdsFilterset reports whether words select tests by a filterset.
	// The runner runs the union of the filtersets it is given.
	// It is nil for a kind whose runner takes none.
	holdsFilterset func(words []string) bool
	// repeatsRunning reports whether an output line only says again that a test still runs.
	// It is nil for a kind whose runner prints no such line.
	repeatsRunning func(line []byte) bool
	// repeatedTest returns the name of the test that a line repeatsRunning accepts says still runs.
	// It is nil exactly when repeatsRunning is.
	repeatedTest func(line []byte) string
	// tellsNoSelection is set for a kind whose counter says of a run that it selected no test.
	tellsNoSelection bool
	// picksNone reports whether args, a call's words after `--`, selected none of the tests that counts totals.
	// It is nil for a kind with no such rule.
	picksNone func(args []string, counts tierCounts) bool
	// shapingWords are the words after `--` that only shape a run's output or pace, and so pick no test.
	// One that ends in "=" stands for the option with any value.
	shapingWords []string
	// peakName returns the package or crate, as a run record names it, whose test binary runs in dir of the worktree at root.
	// It is empty for a dir outside root.
	// It is nil for a kind whose runner starts no test binary of its own per package or crate.
	peakName func(root, dir string) string
	// namesPackages is set for a kind whose counter names the packages it started or answered from the test cache.
	namesPackages bool
}

// mayTellNoSelection reports whether a run under args, a call's words after `--`, can be found to have selected no test.
func (k counterKind) mayTellNoSelection(args []string) bool {
	// A rule on args answers true for a run that reported no test exactly when args are such as it judges.
	return k.tellsNoSelection || k.picksNone != nil && k.picksNone(args, tierCounts{})
}

// picksByArgs reports whether args hold a word that may pick tests.
func (k counterKind) picksByArgs(args []string) bool {
	return slices.ContainsFunc(args, func(arg string) bool {
		return !slices.ContainsFunc(k.shapingWords, func(word string) bool {
			return arg == word || strings.HasSuffix(word, "=") && strings.HasPrefix(arg, word)
		})
	})
}

// emptyShare says why a narrowed share may run no test and what to do about it.
type emptyShare struct {
	// cause is a clause naming what makes the runner report no test.
	cause string
	// wayForward follows the words "way forward: ".
	wayForward string
}

var (
	pytestEmptyShare = emptyShare{
		cause:      "as it does when the files hold nothing its config collects, or the options of the run deselect every test",
		wayForward: "when no other tier runs them, check that the files hold tests the config collects and that neither the tier's command nor the words after \"--\" deselect them all, then re-run the same command",
	}
	vitestEmptyShare = emptyShare{
		cause:      "as it does when the include patterns of its config leave the files out",
		wayForward: "when no other tier runs them, add the files to those patterns, then re-run the same command",
	}
)

// counterKinds holds the gate's code for every counter kind.
var counterKinds = map[langtable.CounterKind]counterKind{
	langtable.CounterGoJSON: {
		build:         func(out io.Writer) counter { return newGoJSONCounter(out) },
		selectTests:   goTestSelection,
		oneTest:       goOneTest,
		peakName:      goPackageOfDir,
		namesPackages: true,
	},
	langtable.CounterVSTest: {
		build: func(out io.Writer) counter {
			c := &vstestCounter{}
			c.lines = lineReader{out: out, handle: c.handle}
			return c
		},
		resultsWords:  vstestResultsArgs,
		farmTRX:       farmTRXTier,
		readFarmSkips: readFarmSkipReasons,
		addSkips: func(c counter, dir string) {
			if dir == "" {
				return
			}
			results, _ := readTRXResults(dir)
			c.(*vstestCounter).addToolSkips(results.toolSkips)
		},
		ownedResultsWord: vstestOwnedResultsWord,
		startInvocation:  func(c counter) { c.(*vstestCounter).startInvocation() },
		readInvocation: func(c counter, dir string, exit int, _ func() bool) int {
			if dir == "" {
				return exit
			}
			vstest := c.(*vstestCounter)
			results, read := readTRXResults(dir)
			if read {
				vstest.replaceInvocation(results)
				return exit
			}
			vstest.addToolSkips(results.toolSkips)
			vstest.addRunMessages(results.runMessages)
			return exit
		},
		runMessages: func(c counter, tier string) []string {
			var lines []string
			for _, message := range c.(*vstestCounter).RunMessages() {
				lines = append(lines, fmt.Sprintf("gate test: the test results file of %s reports: %s", tier, message))
			}
			return lines
		},
		passingOutputWords: `--logger "console;verbosity=detailed"`,
		oneTest:            vstestOneTest,
		picksNone:          vstestPicksNone,
	},
	langtable.CounterPytest:  junitCounterKind(pytestRunner, func(file string) []string { return []string{pytestJUnitArg + file} }, pytestOwnedResultsWord, nil, pytestEmptyShare, pytestOneTest),
	langtable.CounterVitest:  vitestCounterKind(),
	langtable.CounterNextest: nextestCounterKind(),
	langtable.CounterJUnit:   junitCounterKind(anyCommandRunner, nil, nil, nil, emptyShare{}, anyCommandOneTest),
	langtable.CounterExitCode: {
		build:   func(out io.Writer) counter { return newExitCodeCounter(out) },
		oneTest: anyCommandOneTest,
	},
}

// goTestSelection returns the `-run` words that select the tests names, each a top-level test or a subtest's path.
// A subtest beneath another of names adds nothing, since that one runs whole.
func goTestSelection(names []string) []string {
	var whole, patterns []string
	for _, name := range names {
		if slices.ContainsFunc(names, func(other string) bool { return isSubtestOf(name, other) }) {
			continue
		}
		levels := strings.Split(name, "/")
		if len(levels) == 1 {
			whole = append(whole, name)
			continue
		}
		for i, level := range levels {
			levels[i] = "^" + regexp.QuoteMeta(level) + "$"
		}
		patterns = append(patterns, strings.Join(levels, "/"))
	}
	if len(whole) > 0 {
		patterns = slices.Insert(patterns, 0, "^("+strings.Join(whole, "|")+")$")
	}
	return []string{"-run", strings.Join(patterns, "|")}
}

// isSubtestOf reports whether the test path name lies beneath the test path parent.
func isSubtestOf(name, parent string) bool {
	return strings.HasPrefix(name, parent+"/")
}

// junitCounterKind returns the code of a counter kind that reads the JUnit XML file a test run writes.
// resultsWords and ownedResultsWord are the test run's own words, and shareWords those of a narrowed share.
// All three are nil for a test run whose tier command names the file itself.
// empty words the line on a narrowed share that ran no test, and one is how a call names one test of the kind.
func junitCounterKind(runner junitRunner, resultsWords func(string) []string, ownedResultsWord func([]string) string, shareWords []string, empty emptyShare, one oneTest) counterKind {
	return counterKind{
		oneTest:          one,
		build:            func(out io.Writer) counter { return newJUnitCounter(runner, out) },
		resultsWords:     resultsWords,
		shareWords:       shareWords,
		emptyShare:       empty,
		ownedResultsWord: ownedResultsWord,
		startInvocation:  func(c counter) { c.(*junitCounter).startInvocation() },
		readInvocation: func(c counter, file string, exit int, holdsTestFile func() bool) int {
			return c.(*junitCounter).readInvocation(file, exit, holdsTestFile)
		},
		runMessages:      func(c counter, tier string) []string { return c.(*junitCounter).RunMessages(tier) },
		tellsNoSelection: runner.noTestsExit != 0,
		shapingWords:     runner.shapingWords,
	}
}

// vitestCounterKind returns the vitest counter kind's code:
// the JUnit counter, with the rule that tells a test name that matched no test.
func vitestCounterKind() counterKind {
	kind := junitCounterKind(vitestRunner, vitestResultsWords, vitestOwnedResultsWord, []string{vitestPassWithNoTests}, vitestEmptyShare, vitestOneTest)
	kind.picksNone = vitestPicksNone
	return kind
}

// vstestPicksNone reports whether args carry a test filter and the run reported no test.
func vstestPicksNone(args []string, counts tierCounts) bool {
	return holdsCallerFilter(args) && counts.discovered == 0
}

// vitestPicksNone reports whether args pick tests by name and the run skipped every test it reported.
func vitestPicksNone(args []string, counts tierCounts) bool {
	_, names := takeOption(args, "-t", "--testNamePattern", "--test-name-pattern")
	return len(names) > 0 && counts.discovered == counts.skipped
}

// newCounter returns a counter of the counter kind named name, which writes the tier's text output to out.
// name must be a declared counter kind.
func newCounter(name string, out io.Writer) (counter, error) {
	kind, declared := langtable.CounterKindNamed(name)
	if !declared {
		var names []string
		for _, kind := range langtable.CounterKinds() {
			names = append(names, kind.String())
		}
		return nil, fmt.Errorf("gate counter %q is no counter kind lym declares; want one of %s", name, strings.Join(names, ", "))
	}
	return counterKinds[kind].build(out), nil
}

// counterKindOf returns the gate's code for the counter kind tier names.
// A tier whose counter names no declared kind gets the zero `counterKind`.
func counterKindOf(tier gateslot.Tier) counterKind {
	kind, declared := tier.CounterKind()
	if !declared {
		return counterKind{}
	}
	return counterKinds[kind]
}

// pytestJUnitArg opens the word that asks the test run for the JUnit XML file the gate reads.
const pytestJUnitArg = "--junit-xml="

// vitestPassWithNoTests makes the test run pass when it finds no test.
// A narrowed share whose files the tier's include globs do not match finds none.
const vitestPassWithNoTests = "--passWithNoTests"

// vitestRefuseOnly makes the test run fail on a test marked `.only`, which leaves every other test of its file unrun.
// Without it vitest refuses the mark only where CI is set.
const vitestRefuseOnly = "--allowOnly=false"

// vitestResultsWords returns the words that ask the test run for the JUnit XML file at file.
// The console reporter is kept beside it, and a leftover `.only` fails the run.
func vitestResultsWords(file string) []string {
	return []string{"--reporter=default", "--reporter=junit", "--outputFile.junit=" + file, vitestRefuseOnly}
}

// pytestOwnedResultsWord returns the first word of args that names the JUnit XML file, alone or with `=<value>`.
func pytestOwnedResultsWord(args []string) string {
	for _, arg := range args {
		if name, _, _ := splitOptionWord(arg); name == "--junit-xml" || name == "--junitxml" {
			return arg
		}
	}
	return ""
}

// vitestOwnedResultsWord returns the first word of args that names an output file of the test run's reporters:
// `--outputFile`, alone or with `=<value>`, or with a reporter's name after a dot.
func vitestOwnedResultsWord(args []string) string {
	for _, arg := range args {
		if name, _, _ := splitOptionWord(arg); name == "--outputFile" || strings.HasPrefix(name, "--outputFile.") {
			return arg
		}
	}
	return ""
}

// vstestOwnedResultsWord returns the first word of args that names the results directory, a trx logger or a trx report.
// A call's own copy of one could move the file out of the gate's directory.
// A logger word keeps its value, as `--logger trx;LogFileName=a.trx`.
func vstestOwnedResultsWord(args []string) string {
	for i, arg := range args {
		name, value, joined := splitOptionWord(arg)
		switch name {
		case "--results-directory", "--report-trx", "--report-trx-filename":
			return arg
		case "--logger", "-l":
			word := arg
			if !joined && i+1 < len(args) {
				value, word = args[i+1], arg+" "+args[i+1]
			}
			// A tier's command reaches this as raw shell words, and the shell needs quotes around a `;`.
			if strings.HasPrefix(strings.ToLower(strings.TrimLeft(value, `"'`)), "trx") {
				return word
			}
		}
	}
	return ""
}

// splitOptionWord returns the option name in arg and the value after its first `=` or `:`.
// It reports whether arg holds either character.
func splitOptionWord(arg string) (name, value string, joined bool) {
	if cut := strings.IndexAny(arg, "=:"); cut >= 0 {
		return arg[:cut], arg[cut+1:], true
	}
	return arg, "", false
}

// resultsArgsRefusal returns the refusal of a call whose own args hold a word the gate owns for the tier numbered number.
// Only a tier with a results format owns such words,
// and its counter kind says which.
// It returns "" for a call that holds none.
func resultsArgsRefusal(number int, tier gateslot.Tier, args []string) string {
	kind := counterKindOf(tier)
	if tier.ResultsFormat() == langtable.ResultsNone || kind.ownedResultsWord == nil {
		return ""
	}
	word := kind.ownedResultsWord(args)
	if word == "" {
		return ""
	}
	return fmt.Sprintf("gate test: the words after \"--\" hold %s, which the gate sets itself because %s reads its results file; way forward: drop %s from the words after \"--\", then re-run the same command", word, tierName(number), word)
}

// resultsFileLines returns one line per message the results files of run's counter c tell, naming the run's tier.
// It returns nil for a counter kind that reads no results file.
func resultsFileLines(run tierRun, c counter) []string {
	kind := counterKindOf(run.tier)
	if kind.runMessages == nil {
		return nil
	}
	return kind.runMessages(c, tierName(run.number))
}
