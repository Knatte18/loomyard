// counters.go declares the counter kinds a gate tier names and the results formats their tiers set.
// Beside each kind it declares what its tier may set and what keeps a tier run off the farm.

package langtable

import (
	"fmt"
	"slices"
)

// CounterKind names the code that counts a tier's tests and judges its run from what the tier's command writes.
// A hub's tier names one by its counter value, whatever row the hub names.
// A row lists the kinds that read its own language's test runners.
// A kind that reads any command's run is of no language, and no row lists it.
type CounterKind int

// The counter kinds a tier may name.
const (
	// CounterGoJSON reads the test events `go test -json` prints.
	CounterGoJSON CounterKind = iota
	// CounterVSTest reads the console summaries `dotnet test` prints, or the TRX results files its tier asks for.
	CounterVSTest
	// CounterPytest reads the JUnit XML file pytest writes.
	CounterPytest
	// CounterVitest reads the JUnit XML file vitest's junit reporter writes.
	CounterVitest
	// CounterNextest reads the JUnit XML file cargo-nextest writes under a profile the gate declares in a tool config file.
	CounterNextest
	// CounterJUnit reads the JUnit XML file the tier's own command writes, whatever its test runner.
	CounterJUnit
	// CounterExitCode reads the command's exit code alone and counts no test.
	CounterExitCode
)

// counterKindNames are the counter kinds' names as a tier's counter spells them, indexed by kind.
var counterKindNames = []string{"go-json", "vstest", "pytest", "vitest", "nextest", "junit", "exit-code"}

// ResultsFormat names the results file a tier asks its test runner for.
type ResultsFormat int

// The results formats a tier may set.
const (
	// ResultsNone asks for no results file, so the counts come from the command's output.
	ResultsNone ResultsFormat = iota
	// ResultsTRX asks for the TRX results files of `dotnet test`, written into a directory the gate names.
	ResultsTRX
	// ResultsJUnit asks for one JUnit XML file, at a path the gate names.
	ResultsJUnit
)

// resultsFormatNames are the results formats' names as a tier's results spells them, indexed by format.
// No results is spelled as no value.
var resultsFormatNames = []string{"", "trx", "junit"}

// Counter is what lym declares about one counter kind:
// the results its tier sets, whether the tier may keep a test cache, and the facts that keep a tier run off the farm.
// It also says whether a passing run names a project that ran no test.
// It says whether the kind is of a language, and whether it counts tests at all.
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
	// NamesEmptyInvocation covers a run whose target is a project that may skip its tests or be left unbuilt:
	// a passing invocation whose output reported no test then prints a line naming it.
	// The kind's test run exits 0 over such a project, so the gate's pass would cover none of its tests.
	NamesEmptyInvocation bool
	// NamesOneTestByTargetAlone says the kind's runner runs a path its command holds beside the test a later word names,
	// so a call names one test alone only through a target.
	NamesOneTestByTargetAlone bool
	// OfNoLanguage says the kind reads the run of any command, so no row lists it.
	// No words are known by which such a command runs one named test.
	OfNoLanguage bool
	// CommandNamesResultsFile says the tier's command itself says where the results file's path goes.
	// lym knows no option that makes such a command write one.
	CommandNamesResultsFile bool
	// CountsNoTests says a run of the kind reports no count, so its zero counts say nothing of what ran.
	CountsNoTests bool
}

// counterDeclarations are the counter kinds' declarations, indexed by kind.
var counterDeclarations = []Counter{
	CounterGoJSON:   {Results: ResultsNone, TestCache: true},
	CounterVSTest:   {Results: ResultsTRX, ResultsOptional: true, CountsPerInvocation: true, ResultsFileStaysLocal: true, NamesEmptyInvocation: true},
	CounterPytest:   {Results: ResultsJUnit, OneInvocationPerResultsFile: true, NamesOneTestByTargetAlone: true},
	CounterVitest:   {Results: ResultsJUnit, OneInvocationPerResultsFile: true},
	CounterNextest:  {Results: ResultsJUnit, OneInvocationPerResultsFile: true},
	CounterJUnit:    {Results: ResultsJUnit, OneInvocationPerResultsFile: true, OfNoLanguage: true, CommandNamesResultsFile: true},
	CounterExitCode: {Results: ResultsNone, OfNoLanguage: true, CountsNoTests: true},
}

// CounterKinds returns every counter kind a tier may name.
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

// CounterOwner returns the row whose language's test runners kind reads, and whether a row lists kind.
func (t Table) CounterOwner(kind CounterKind) (Row, bool) {
	index := slices.IndexFunc(t.rows, func(row Row) bool { return slices.Contains(row.Gate.Counters, kind) })
	if index < 0 {
		return Row{}, false
	}
	return t.rows[index], true
}

// countersNamed returns the counter kinds a row's counters name.
func countersNamed(names []string) ([]CounterKind, error) {
	var kinds []CounterKind
	for _, name := range names {
		kind, err := kindNamed("counters", CounterKinds(), name)
		if err != nil {
			return nil, err
		}
		kinds = append(kinds, kind)
	}
	return kinds, nil
}

// checkCounterOwners refuses a counter kind that two of rows list.
func checkCounterOwners(rows []Row) error {
	owners := map[CounterKind]string{}
	for _, row := range rows {
		for _, kind := range row.Gate.Counters {
			if owner, shared := owners[kind]; shared {
				return fmt.Errorf("language table: rows %q and %q both list the counter %s; want each counter in one row", owner, row.Name, kind)
			}
			owners[kind] = row.Name
		}
	}
	return nil
}

// String returns the format's name as a tier's results spells it, empty for ResultsNone.
func (f ResultsFormat) String() string { return resultsFormatNames[f] }

// ResultsFormatNamed returns the results format a tier's results value names, and whether one does.
// An empty value names ResultsNone.
func ResultsFormatNamed(name string) (ResultsFormat, bool) {
	index := slices.Index(resultsFormatNames, name)
	return ResultsFormat(max(index, 0)), index >= 0
}
