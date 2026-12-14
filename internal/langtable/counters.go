// counters.go declares the counter kinds a gate tier names and the results formats their tiers set.
// Beside each kind it declares the facts the gate's tier validation and farm placement read.

package langtable

import "slices"

// CounterKind names the code that counts a tier's tests and judges its run from what the tier's command writes.
// A hub's tier names one by its counter value, whatever row the hub names.
type CounterKind int

// The counter kinds a tier may name.
const (
	// CounterGoJSON reads the test events `go test -json` prints.
	CounterGoJSON CounterKind = iota
	// CounterVSTest reads VSTest's console summaries, or the TRX results files its tier asks for.
	CounterVSTest
	// CounterPytest reads the JUnit XML file pytest writes.
	CounterPytest
	// CounterVitest reads the JUnit XML file vitest's junit reporter writes.
	CounterVitest
	// CounterNextest reads the JUnit XML file cargo-nextest writes under a profile the gate declares in a tool config file.
	CounterNextest
)

// counterKindNames are the counter kinds' names as a tier's counter spells them, indexed by kind.
var counterKindNames = []string{"go-json", "vstest", "pytest", "vitest", "nextest"}

// ResultsFormat names the results file a tier asks its test runner for, which the tier's counter then reads.
type ResultsFormat int

// The results formats a tier may set.
const (
	// ResultsNone asks for no results file, so the counts come from the command's output.
	ResultsNone ResultsFormat = iota
	// ResultsTRX asks for VSTest's TRX results files, written into a directory the gate names.
	ResultsTRX
	// ResultsJUnit asks for one JUnit XML file, at a path the gate names.
	ResultsJUnit
)

// resultsFormatNames are the results formats' names as a tier's results spells them, indexed by format.
// No results is spelled as no value.
var resultsFormatNames = []string{"", "trx", "junit"}

// Counter is what lym declares about one counter kind:
// the results its tier sets, whether the tier may keep a test cache, and the facts that keep a tier run off the farm.
type Counter struct {
	// Results is the results format the kind reads.
	Results ResultsFormat
	// ResultsOptional lets a tier of the kind set no results, and its counts then come from the command's output.
	ResultsOptional bool
	// TestCache lets a tier of the kind keep the test runner's result cache.
	TestCache bool
	// CountsPerInvocation says the kind counts each invocation's output apart.
	// A farm run sends its output back as one stream, so a run of more than one invocation stays on the calling machine.
	CountsPerInvocation bool
	// ResultsFileStaysLocal says a results file of the kind is one a farm run cannot write or send back,
	// so a tier that asks for one stays on the calling machine.
	ResultsFileStaysLocal bool
	// OneInvocationPerResultsFile says the kind's results file holds one invocation,
	// and the farm sends back one file per run, so a farm run of more than one invocation stays on the calling machine.
	OneInvocationPerResultsFile bool
}

// counterDeclarations are the counter kinds' declarations, indexed by kind.
var counterDeclarations = []Counter{
	CounterGoJSON: {Results: ResultsNone, TestCache: true},
	CounterVSTest: {Results: ResultsTRX, ResultsOptional: true, CountsPerInvocation: true, ResultsFileStaysLocal: true},
	CounterPytest: {Results: ResultsJUnit, OneInvocationPerResultsFile: true},
	CounterVitest: {Results: ResultsJUnit, OneInvocationPerResultsFile: true},
	// The tool config file that names the JUnit file is written on the calling machine, where no farm run reads it.
	CounterNextest: {Results: ResultsJUnit, ResultsFileStaysLocal: true, OneInvocationPerResultsFile: true},
}

// CounterKinds returns every counter kind: the names a tier may spell, and the kinds a registry must cover.
func CounterKinds() []CounterKind {
	return kindsOf[CounterKind](counterKindNames)
}

// String returns the kind's name as a tier's counter spells it.
func (k CounterKind) String() string { return counterKindNames[k] }

// Declaration returns what lym declares about the kind.
func (k CounterKind) Declaration() Counter { return counterDeclarations[k] }

// CounterKindNamed returns the counter kind a tier's counter value names, and whether one does.
func CounterKindNamed(name string) (CounterKind, bool) {
	index := slices.Index(counterKindNames, name)
	return CounterKind(max(index, 0)), index >= 0
}

// String returns the format's name as a tier's results spells it, empty for ResultsNone.
func (f ResultsFormat) String() string { return resultsFormatNames[f] }

// ResultsFormatNamed returns the results format a tier's results value names, and whether one does.
// An empty value names ResultsNone.
func ResultsFormatNamed(name string) (ResultsFormat, bool) {
	index := slices.Index(resultsFormatNames, name)
	return ResultsFormat(max(index, 0)), index >= 0
}
