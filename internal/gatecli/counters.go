// counters.go declares the counters a tier names: writers a tier command's output goes through.
// They pass the output on as text and count the tests it reports.

package gatecli

import (
	"bytes"
	"encoding/json"
	"io"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testcost"
)

// vstestSummary matches a VSTest summary line.
// Its `Passed!`, `Failed!` and `Skipped!` forms carry the same four counts.
// The minimal console logger, the default of `dotnet test`, prints it.
var vstestSummary = regexp.MustCompile(`(?:Passed|Failed|Skipped)!\s+-\s+Failed:\s*(\d+),\s*Passed:\s*(\d+),\s*Skipped:\s*(\d+),\s*Total:\s*(\d+)`)

// vstestTotalTests matches the line `Total tests: N` that opens the summary of the normal and detailed console loggers.
var vstestTotalTests = regexp.MustCompile(`^\s*Total tests:\s*(\d+)\s*$`)

// vstestOutcomeCount matches one outcome's line of that summary, such as `     Passed: 1`.
// Its first group is the outcome and its second the count.
var vstestOutcomeCount = regexp.MustCompile(`^\s*(Passed|Failed|Skipped):\s*(\d+)\s*$`)

// vstestTotalTime matches the `Total time:` line that closes that summary.
var vstestTotalTime = regexp.MustCompile(`^\s*Total time:`)

// vstestResult matches the VSTest console line that reports one test's result, such as `  Failed Ns.Tests.A [12 ms]`.
// Its first group is the result and its second the test's display name.
var vstestResult = regexp.MustCompile(`^\s*(Passed|Failed|Skipped)\s+(\S.*?)\s+\[[^\]]*\]\s*$`)

// vstestNoTest matches the line VSTest prints in place of a summary when a run finds no test to run.
var vstestNoTest = regexp.MustCompile(`^\s*No test (?:matches the given testcase filter|is available in)\b`)

// vstestBuildError matches a line by which MSBuild reports an error with a code, such as `error CS0117:`,
// or a project whose tests failed on the testing platform, as `error run failed:`.
// Its first group is the code, or the words `run failed`.
var vstestBuildError = regexp.MustCompile(`:\s+error\s+([A-Za-z]+\d+|run failed)\s*:`)

// msbuildProjectSuffix matches the project MSBuild names at the end of an error line, such as `[/r/U/U.csproj]`,
// or `[/r/U/U.csproj::TargetFramework=net10.0]` for a project of several frameworks.
var msbuildProjectSuffix = regexp.MustCompile(`\[[^\]]*\.\w*proj(?:::[^\]]*)?\]\s*$`)

// clrInternalError is what the .NET runtime prints when it aborts its process on a fault of its own.
// A crash report of any aborted .NET process holds the number, so the number alone says nothing.
const clrInternalError = "Internal CLR error. (0x80131506)"

// vstestSections are the headings VSTest prints inside a failed test's block, which state no cause themselves.
var vstestSections = []string{"Error Message:", "Stack Trace:", "Standard Output Messages:", "Standard Error Messages:"}

// tierCounts is the number of tests a tier run discovered and how each ended.
type tierCounts struct {
	discovered int
	passed     int
	failed     int
	skipped    int
}

// plus returns the counts of c and other together.
func (c tierCounts) plus(other tierCounts) tierCounts {
	return tierCounts{c.discovered + other.discovered, c.passed + other.passed, c.failed + other.failed, c.skipped + other.skipped}
}

// minus returns the counts of c without those of other.
func (c tierCounts) minus(other tierCounts) tierCounts {
	return tierCounts{c.discovered - other.discovered, c.passed - other.passed, c.failed - other.failed, c.skipped - other.skipped}
}

// ended reports whether c counts a pass, a fail or a skip.
func (c tierCounts) ended() bool {
	return c.passed+c.failed+c.skipped > 0
}

// onlySkipped reports whether c counts a skip and neither a pass nor a fail.
func (c tierCounts) onlySkipped() bool {
	return c.skipped > 0 && c.passed == 0 && c.failed == 0
}

// counter is the writer a tier command's stdout and stderr go through.
// It passes the output on as text and counts the tests it reports.
// The totals decide nothing about the run's outcome;
// in a go-json tier, a package that ran none of its tests can fail on its per-package count.
type counter interface {
	io.Writer
	// Flush emits a trailing partial line that no newline ended.
	Flush() error
	// Counts returns the counts so far.
	Counts() tierCounts
	// result returns what the output so far reported besides the counts.
	result() counterResult
}

// counterResult is what a counter read from a run's output besides its counts.
// A zero field says the output reported nothing of the kind, or that the counter does not read it.
type counterResult struct {
	// testsRun holds, per package the events named, how many tests ran in it.
	// A package that sent events but ran none counts zero.
	testsRun map[string]int
	// launches holds the launch and elapsed seconds of each package whose test binary ran, in the order they started.
	// A package that reported a cached result or no test files, or that never closed, is left out.
	launches []gateslot.PackageLaunch
	// startedBinaries is the number of test binaries started, and startedTests that of the tests started in them.
	// A binary that never closed its package counts.
	// A package the test cache answered, one with no test files and one whose build failed add to neither.
	startedTests, startedBinaries int
	// started names the packages of those binaries.
	// cached names those the test cache answered, and unbuilt those whose build failed.
	started, cached, unbuilt []string
	// packageTimes holds, per package the events named, its measured time summed over every command the counter read.
	packageTimes map[string]packageTime
	// failures holds the failures in the order they failed:
	// the failed tests, leaves only, and the failed packages no failed test of theirs explains.
	failures []runFailure
	// unparsed holds the first non-empty lines of output that no test event carried, up to a fixed cap.
	// Such lines include a `go build` or `go vet` step's errors.
	// A counter that reads no events but tells its invocations apart gives error lines, when no failed test was read.
	// A counter that counts no tests gives the last non-empty lines of the whole output instead.
	unparsed []string
	// buildErrors holds the error lines the failures do not explain, such as another project's compile error.
	// It is empty when there is no failure, since unparsed holds the error lines then.
	buildErrors []string
	// noSummary is set when the invocation in progress printed no test summary the counter can read.
	noSummary bool
	// ignoredFilter is set when the output said that the test filter of the run was not used.
	ignoredFilter bool
	// endedEarly names the test assemblies of the invocation in progress that passed without a summary of their tests.
	endedEarly []string
	// runtimeCrash names the fatal error of its own that a runtime of the run died of, empty when the output holds none.
	runtimeCrash string
	// unfinished holds, per package, the tests that sent a run event and no pass, fail or skip event.
	// The tests that are not paused come first and the paused ones after them, each group in name order.
	// A test binary killed in the middle of a test leaves such tests.
	unfinished map[string][]string
	// cutShort holds, in the order they failed, the packages with a failed test whose test binary ended before its last test.
	// A panic in a test ends the binary so.
	cutShort []string
	// toolSkips holds, in the order they skipped, the tests that skipped for a missing program or host capability.
	toolSkips []toolSkip
	// outcomes holds the counts of each test that ran, subtests included, every run of it counted.
	outcomes map[testKey]tierCounts
	// selectedNothing is set when the test runner said of every invocation that it selected no test.
	selectedNothing bool
}

// missingToolSkip matches the line a test prints when it skips for a program the host's PATH lacks.
// Such a line reads like `dotnet is not on PATH`, `tmux not found on PATH` or `no tmux binary on PATH`.
// It may also read `no bash found on PATH` or the lookup error `executable file not found in $PATH`.
var missingToolSkip = regexp.MustCompile(`\bnot (?:found )?(?:on|in) \$?PATH\b|\bno \S+ (?:binary |program |found )?on PATH\b`)

// missingCapabilitySkip matches the line a test prints when it skips for a host capability the kernel or session lacks.
// Such a line names Landlock, as `an area needs Landlock ABI 9, and this kernel answers ABI 3`,
// or the user bus, as `an area needs the user bus, which busctl --user cannot reach`.
// It may say the host has `no systemd user manager` to cap a scope's memory, or `no uv-managed CPython`.
// It may say a host name `does not resolve on this machine`.
// It may say the host `refuses an unprivileged PID namespace`.
// It may say its user manager `does not hand the cpu controller` to a scope.
// It may say the host `lists no memory.events` or `lists no cgroup v2 path` for a process.
// It may say the kernel `does not list a process's children in /proc`, or the host `keeps no dpkg status`.
// It may say the host's git `is below` a version, or `cannot create a reftable repository`.
// It may say a package `is not in npm's local cache` or `not in uv's local cache`.
// It may say that npm's cache `cannot resolve` a project, or that `cargo-nextest is not installed`.
// It may also say the test was `skipped inside a farm run`, whose sandbox keeps it from judging its code.
// A reason that holds on every machine, such as a missing account or token, matches none of these.
// Its test would skip again on another machine.
var missingCapabilitySkip = regexp.MustCompile(`\bLandlock\b|\buser bus\b|\bno systemd user manager\b|` +
	`\bno uv-managed CPython\b|\bdoes not resolve on this machine\b|\bskipped inside a farm run\b|` +
	`\brefuses an unprivileged PID namespace\b|\bdoes not hand the cpu controller\b|` +
	`\blists no memory\.events\b|\blists no cgroup v2 path\b|` +
	`\bdoes not list a process's children in /proc\b|\bkeeps no dpkg status\b|` +
	`\bgit \S+ is below \S+, which\b|\bcannot create a reftable repository\b|` +
	`\bnot in npm's local cache\b|\bnpm's local cache cannot resolve\b|\bcargo-nextest is not installed\b|` +
	`\bnot in uv's local cache\b`)

// missingProgramPatterns read the missing program's name out of a line saying the PATH lacks it, tried in order.
// Each one's first group is the name, perhaps quoted.
// It is the program of a lookup error or of `no <program> on PATH`.
// Otherwise it is the word before `not on PATH`, past a `toolchain`, `binary` or `program` that follows it.
var missingProgramPatterns = []*regexp.Regexp{
	regexp.MustCompile(`\bexec: "([^"]+)": executable file not found in \$PATH`),
	regexp.MustCompile(`\bno (\S+) (?:binary |program |found )?on PATH\b`),
	regexp.MustCompile(`(?:^|\s)(\S+)(?: toolchain| binary| program)? (?:is )?not (?:found )?(?:on|in) \$?PATH\b`),
}

// skippedProgram returns the base name of the program a tool skip's reason says the PATH lacks.
// It returns "" for a reason that names none.
func skippedProgram(reason string) string {
	for _, pattern := range missingProgramPatterns {
		if match := pattern.FindStringSubmatch(reason); match != nil {
			return filepath.Base(strings.Trim(match[1], "\"'`"))
		}
	}
	return ""
}

// toolSkip is one test that skipped for a program or a host capability that the host it ran on lacks.
type toolSkip struct {
	pkg, test string
	// reason is the test's own line that names the missing program or capability, trimmed.
	reason string
	// onFarm marks a skip of the farm in a result whose other tool skips are this machine's.
	onFarm bool
	// absentHere marks a skip that a run on this machine did not end, so this machine may have no test of that name.
	absentHere bool
}

// name returns the test's name after its package, or the name alone for a test with no package.
func (s toolSkip) name() string {
	return strings.TrimSpace(s.pkg + " " + s.test)
}

// toolSkipOf returns the tool skip of test in pkg, a test that skipped for the reason reasons give.
// It reports false when no line of them names a missing program or host capability.
func toolSkipOf(pkg, test string, reasons ...string) (toolSkip, bool) {
	for _, line := range nonEmptyLines(reasons...) {
		if missingToolSkip.MatchString(line) || missingCapabilitySkip.MatchString(line) {
			return toolSkip{pkg: pkg, test: test, reason: line}, true
		}
	}
	return toolSkip{}, false
}

// runFailure is one failure the failure report lists: a failed test, a failed package no failed test of it explains, or one lint finding.
type runFailure struct {
	// pkg is the import path of the package the failed test or failed package belongs to, empty for a lint finding.
	pkg string
	// test is the failed test's path, subtests included; empty for a package failure and a lint finding.
	test string
	// lines are the failure's first printed lines, trimmed and without go test's status lines, up to a fixed cap.
	// A lint finding has its one line.
	lines []string
	// dropped counts the printed lines past those kept, which only the run's log holds.
	dropped int
	// killed is set on a package failure whose test binary go test reported as ended by SIGKILL.
	killed bool
	// build is set on a package failure that a failed build or vet step caused.
	build bool
}

// failedBeyondKills reports whether failures holds a failure a killed test binary does not explain:
// a failed test, or a package that failed outside any test with its binary not killed.
func failedBeyondKills(failures []runFailure) bool {
	return slices.ContainsFunc(failures, func(failure runFailure) bool {
		return failure.test != "" || !failure.killed
	})
}

// testFailures returns the failed tests of failures as the run record carries them.
// It keeps each failed test's first line and leaves out package failures.
func testFailures(failures []runFailure) []gateslot.TestFailure {
	var tests []gateslot.TestFailure
	for _, failure := range failures {
		if failure.test == "" {
			continue
		}
		first := ""
		if len(failure.lines) > 0 {
			first = failure.lines[0]
		}
		tests = append(tests, gateslot.TestFailure{Package: failure.pkg, Test: failure.test, FirstLine: first})
	}
	return tests
}

const (
	// failureKeptLines caps the lines one failure keeps.
	failureKeptLines = failureReportLines
	// unparsedLines caps the lines a counter keeps of output no test event carried.
	unparsedLines = 12
)

// keptLines holds the first lines of one failure's output, up to a fixed cap, and counts the lines past them.
type keptLines struct {
	lines   []string
	dropped int
}

// add keeps line, or only counts it once the cap on kept lines is reached.
func (k *keptLines) add(line string) {
	if len(k.lines) < failureKeptLines {
		k.lines = append(k.lines, line)
		return
	}
	k.dropped++
}

// addCause adds line, already trimmed, unless it is a status or summary line or starts with `# `.
func (k *keptLines) addCause(line string) {
	if !isStatusLine(line) && !strings.HasPrefix(line, "# ") {
		k.add(line)
	}
}

// lineReader splits written bytes into lines and hands each to handle, serialising concurrent writers.
// A line is handed over without its newline, and terminated says whether a newline ended it.
type lineReader struct {
	mu      sync.Mutex
	out     io.Writer
	pending []byte
	handle  func(line []byte, terminated bool) error
}

// Write implements io.Writer.
func (r *lineReader) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pending = append(r.pending, p...)
	for {
		end := bytes.IndexByte(r.pending, '\n')
		if end < 0 {
			return len(p), nil
		}
		line := r.pending[:end]
		err := r.handle(line, true)
		r.pending = r.pending[end+1:]
		if err != nil {
			return len(p), err
		}
	}
}

// Flush hands a trailing partial line, when there is one, to handle as unterminated.
func (r *lineReader) Flush() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.pending) == 0 {
		return nil
	}
	line := r.pending
	r.pending = nil
	return r.handle(line, false)
}

// passThrough writes line to out, with its newline when terminated.
func (r *lineReader) passThrough(line []byte, terminated bool) error {
	if terminated {
		line = append(line[:len(line):len(line)], '\n')
	}
	_, err := r.out.Write(line)
	return err
}

// goJSONCounter reads `go test -json` events and writes their output text.
// Failures, panics and build errors read as plain `go test` prints them.
// A line that is no JSON event, such as a `go build` or `go vet` step's output, passes through verbatim,
// and its first lines are kept.
type goJSONCounter struct {
	lines  lineReader
	counts tierCounts
	// packages holds each package any event named, and started lists those that sent a start event, in start order.
	packages map[string]*packageState
	started  []*packageState
	// tests holds each test any event named.
	tests map[testKey]*testState
	// buildLines holds the first lines of build output, per import path.
	buildLines map[string]keptLines
	// failures holds every failed test, parents of failed subtests included, and each failed package no test explains.
	failures []runFailure
	// unparsed holds the first non-empty lines that were no JSON event.
	unparsed []string
	// toolSkips holds the tests whose skip reason names a missing program or host capability.
	toolSkips []toolSkip
	// cutShort holds the packages with a failed test whose test binary ended before its last test.
	cutShort []string
}

// newGoJSONCounter returns a counter that writes the tier's text output to out.
func newGoJSONCounter(out io.Writer) *goJSONCounter {
	c := &goJSONCounter{packages: map[string]*packageState{}, tests: map[testKey]*testState{}, buildLines: map[string]keptLines{}}
	c.lines = lineReader{out: out, handle: c.handle}
	return c
}

// testKey names one test of one package.
type testKey struct {
	pkg, test string
}

// testState is what the counter has seen of one test.
type testState struct {
	// counts holds the counts of every run of the test.
	counts tierCounts
	// running is set from the test's run event to its pass, fail or skip event, and paused while it is paused.
	running, paused bool
	// lines holds the first printed lines of the run in progress, and latest its newest one, go test's status lines left out.
	// When the test skips, latest is its skip reason.
	lines  keptLines
	latest string
}

// packageState is what the counter has seen of one package over every command it read.
type packageState struct {
	name string
	// testsRun is the number of tests that sent a run event.
	testsRun int
	// testFailed is set once a test of the package failed, which explains the package's own fail event.
	testFailed bool
	// killed is set once the package's output said SIGKILL ended its test binary.
	killed bool
	// lines holds the first lines the package printed outside its tests.
	lines keptLines
	time  packageTime
	run   packageRun
}

// packageRun is what the counter has seen of one package since its latest start event.
type packageRun struct {
	// started is set when the package sent a start event, and startedAt is that event's time, zero when it had none.
	started   bool
	startedAt time.Time
	// gapSeconds is the time from startedAt to the package's next event, valid when hasGap is set.
	gapSeconds float64
	hasGap     bool
	// elapsedSeconds is the elapsed time of the package's closing pass or fail event, valid when closed is set.
	elapsedSeconds float64
	closed         bool
	// cached is set when the package's output said the test cache answered it, and noTestFiles when it has no test files.
	// No test binary ran in either case.
	cached, noTestFiles bool
	// buildFailed is set when the package's closing fail event names a failed build, so no test binary ran.
	buildFailed bool
	// ranToEnd is set once the test binary printed its closing `PASS` or `FAIL`, which comes after the last test it started.
	ranToEnd bool
	// tests holds the times of the top-level tests that passed, and cost the cost line the output carried, nil for none.
	// Both are held until the package's closing event.
	tests map[string]float64
	cost  *testcost.Cost
}

// goTestEvent is the part of a `go test -json` event the counter reads.
type goTestEvent struct {
	Action  string
	Package string
	Test    string
	Output  string
	// Time is the event's RFC 3339 timestamp, kept as text so a missing or odd one never turns the line into plain output.
	Time    string
	Elapsed float64
	// ImportPath names a `build-output` event's package; FailedBuild, on a fail event, names the failed import path.
	ImportPath  string
	FailedBuild string
}

// Write implements io.Writer.
func (c *goJSONCounter) Write(p []byte) (int, error) { return c.lines.Write(p) }

func (c *goJSONCounter) Flush() error { return c.lines.Flush() }

func (c *goJSONCounter) Counts() tierCounts {
	c.lines.mu.Lock()
	defer c.lines.mu.Unlock()
	return c.counts
}

// result returns the failures, unfinished tests, tool skips, package figures, test outcomes and other output lines.
// A package whose events carry no test, such as one with only a `TestMain`, counts zero tests run.
func (c *goJSONCounter) result() counterResult {
	c.lines.mu.Lock()
	defer c.lines.mu.Unlock()
	result := counterResult{
		failures: c.leafFailures(), unparsed: slices.Clone(c.unparsed), unfinished: c.unfinishedTests(), toolSkips: slices.Clone(c.toolSkips),
		cutShort: slices.Clone(c.cutShort),
	}
	if len(c.packages) > 0 {
		result.testsRun = make(map[string]int, len(c.packages))
		result.packageTimes = make(map[string]packageTime, len(c.packages))
	}
	for name, pkg := range c.packages {
		result.testsRun[name] = pkg.testsRun
		measured := pkg.time
		measured.tests = maps.Clone(pkg.time.tests)
		result.packageTimes[name] = measured
	}
	for _, pkg := range c.started {
		run := pkg.run
		if run.noTestFiles {
			continue
		}
		if run.cached {
			result.cached = append(result.cached, pkg.name)
			continue
		}
		if run.hasGap && run.closed {
			result.launches = append(result.launches, gateslot.PackageLaunch{Package: pkg.name, LaunchSeconds: run.gapSeconds, ElapsedSeconds: run.elapsedSeconds})
		}
		if !run.buildFailed {
			result.startedBinaries++
			result.startedTests += pkg.testsRun
			result.started = append(result.started, pkg.name)
		} else {
			result.unbuilt = append(result.unbuilt, pkg.name)
		}
	}
	for key, test := range c.tests {
		if test.counts == (tierCounts{}) {
			continue
		}
		if result.outcomes == nil {
			result.outcomes = make(map[testKey]tierCounts, len(c.tests))
		}
		result.outcomes[key] = test.counts
	}
	return result
}

// observePackage folds event, which names pkg, into pkg.
// A start event begins a new run of the package, and drops what the run before it left unfinished.
// On a package's fail event that no failed test explains, it adds a failure for the package.
// On one that a failed test explains, it adds the package to those cut short unless its test binary ran to its end.
func (c *goJSONCounter) observePackage(pkg *packageState, event goTestEvent) {
	at, timeErr := time.Parse(time.RFC3339Nano, event.Time)
	if event.Action == "start" && event.Test == "" {
		if !pkg.run.started {
			c.started = append(c.started, pkg)
		}
		pkg.run = packageRun{started: true, startedAt: at}
		return
	}
	run := &pkg.run
	if !run.startedAt.IsZero() && !run.hasGap && timeErr == nil {
		run.gapSeconds, run.hasGap = at.Sub(run.startedAt).Seconds(), true
	}
	// The event carries the test that was running, when one was.
	if event.Action == "output" && strings.TrimSpace(event.Output) == gateslot.KilledBinaryLine {
		pkg.killed = true
	}
	if event.Test != "" {
		pkg.observeTest(event)
		return
	}
	switch event.Action {
	case "output":
		pkg.observeOutput(event.Output)
	case "pass", "fail":
		run.elapsedSeconds, run.closed = event.Elapsed, true
		run.buildFailed = event.FailedBuild != ""
		switch {
		case event.Action != "fail":
		case !pkg.testFailed:
			c.failures = append(c.failures, pkg.failure(c.buildLines[event.FailedBuild], event.FailedBuild != ""))
		case !run.buildFailed && !run.ranToEnd && !slices.Contains(c.cutShort, pkg.name):
			c.cutShort = append(c.cutShort, pkg.name)
		}
		pkg.close(event)
	}
}

// observeTest folds the event of one of p's tests into p.
// A top-level test's time is held until the package closes, since `(cached)` follows the replayed passes.
func (p *packageState) observeTest(event goTestEvent) {
	switch {
	case event.Action == "run":
		p.testsRun++
	case event.Action == "fail":
		p.testFailed = true
	case event.Action == "pass" && !strings.Contains(event.Test, "/"):
		if p.run.tests == nil {
			p.run.tests = map[string]float64{}
		}
		p.run.tests[event.Test] += event.Elapsed
	}
}

// observeOutput folds a line p printed outside its tests into p.
func (p *packageState) observeOutput(output string) {
	line := strings.TrimSpace(output)
	p.lines.addCause(line)
	if line == "PASS" || line == "FAIL" {
		p.run.ranToEnd = true
	}
	if strings.Contains(output, "[no test files]") {
		p.run.noTestFiles = true
	}
	if strings.Contains(output, "(cached)") {
		p.run.cached = true
	} else if cost, ok := testcost.Parse(output); ok {
		p.run.cost = &cost
	}
}

// close folds event, the pass or fail event that closes p's run, into the measured time of p.
// A pass marks p measured and adds its elapsed time, the test binary's run time, with the held test times and cost line.
// A pass the test cache answered adds nothing, and a fail marks p failed.
func (p *packageState) close(event goTestEvent) {
	switch {
	case event.Action == "fail":
		p.time.failed = true
	case !p.run.cached:
		p.time.seconds += event.Elapsed
		p.time.measured = true
		if p.time.tests == nil {
			p.time.tests = map[string]float64{}
		}
		for test, seconds := range p.run.tests {
			p.time.tests[test] += seconds
		}
		if p.run.cost != nil {
			p.time.cost, p.time.costed = p.time.cost.Add(*p.run.cost), true
		}
	}
	p.run.tests, p.run.cost = nil, nil
}

// failure returns the failure of p, whose fail event no failed test explains.
// It carries p's own lines and then build, the lines of the failed build buildFailed says the event named.
// The line on a killed test binary comes first, so no cap on the lines hides it.
func (p *packageState) failure(build keptLines, buildFailed bool) runFailure {
	lines := slices.Concat(p.lines.lines, build.lines)
	if p.killed {
		lines = slices.DeleteFunc(lines, func(line string) bool { return line == gateslot.KilledBinaryLine })
		lines = slices.Insert(lines, 0, gateslot.KilledBinaryLine)
	}
	dropped := p.lines.dropped + build.dropped
	if len(lines) > failureKeptLines {
		dropped += len(lines) - failureKeptLines
		lines = lines[:failureKeptLines]
	}
	return runFailure{pkg: p.name, lines: lines, dropped: dropped, killed: p.killed, build: buildFailed}
}

// leafFailures returns the failures, leaving out a test with a failed subtest in the same package.
// Such a test's own failure carries no line of its own.
// The caller must hold the line reader's lock.
func (c *goJSONCounter) leafFailures() []runFailure {
	var leaves []runFailure
	for _, failure := range c.failures {
		parent := failure.test != "" && slices.ContainsFunc(c.failures, func(other runFailure) bool {
			return other.pkg == failure.pkg && strings.HasPrefix(other.test, failure.test+"/")
		})
		if !parent {
			leaves = append(leaves, failure)
		}
	}
	return leaves
}

// unfinishedTests returns the tests that started and have not ended, by package.
// Each package lists the tests that are not paused before the paused ones, by name within each group.
// The caller must hold the line reader's lock.
func (c *goJSONCounter) unfinishedTests() map[string][]string {
	var unfinished map[string][]string
	for key, test := range c.tests {
		if !test.running {
			continue
		}
		if unfinished == nil {
			unfinished = map[string][]string{}
		}
		unfinished[key.pkg] = append(unfinished[key.pkg], key.test)
	}
	for pkg, tests := range unfinished {
		slices.SortFunc(tests, func(a, b string) int {
			pausedA, pausedB := c.tests[testKey{pkg, a}].paused, c.tests[testKey{pkg, b}].paused
			switch {
			case pausedA == pausedB:
				return strings.Compare(a, b)
			case pausedA:
				return 1
			}
			return -1
		})
	}
	return unfinished
}

// countTest folds the event of test into the counts and into the test's own.
func (c *goJSONCounter) countTest(test *testState, event goTestEvent) {
	var counted tierCounts
	switch event.Action {
	case "run":
		counted.discovered = 1
	case "pass":
		counted.passed = 1
	case "fail":
		counted.failed = 1
	case "skip":
		counted.skipped = 1
	default:
		return
	}
	c.counts = c.counts.plus(counted)
	test.counts = test.counts.plus(counted)
}

// observeTest folds the event of test into its state and, on its fail event, into the failures.
// A skip event adds a tool skip when the test's latest printed line names a missing program or host capability.
func (c *goJSONCounter) observeTest(test *testState, event goTestEvent) {
	switch event.Action {
	case "run":
		test.running, test.paused = true, false
	case "pause", "cont":
		test.paused = event.Action == "pause"
	case "output":
		if line := strings.TrimSpace(event.Output); !isStatusLine(line) {
			test.lines.add(line)
			test.latest = line
		}
	case "pass", "fail", "skip":
		if event.Action == "fail" {
			c.failures = append(c.failures, runFailure{pkg: event.Package, test: event.Test, lines: test.lines.lines, dropped: test.lines.dropped})
		}
		if event.Action == "skip" {
			if skip, lacks := toolSkipOf(event.Package, event.Test, test.latest); lacks {
				c.toolSkips = append(c.toolSkips, skip)
			}
		}
		*test = testState{counts: test.counts}
	}
}

// isStatusLine reports whether line, already trimmed, is empty or one of go test's own status or summary lines.
// Such a line names no cause.
// It is a `=== ` or `--- ` test status, a bare `PASS` or `FAIL`, or a package's `ok`, `FAIL` or `?` result line,
// or the cost line a test binary prints once its tests have run.
func isStatusLine(line string) bool {
	switch {
	case line == "", line == "PASS", line == "FAIL", strings.HasPrefix(line, testcost.Prefix):
		return true
	case strings.HasPrefix(line, "=== "), strings.HasPrefix(line, "--- "), strings.HasPrefix(line, "ok  "), strings.HasPrefix(line, "FAIL\t"), strings.HasPrefix(line, "?   "):
		return true
	}
	return false
}

// handle counts the event on line and writes its output text; a line that is no JSON event passes through verbatim.
// The caller must hold the line reader's lock.
func (c *goJSONCounter) handle(line []byte, terminated bool) error {
	var event goTestEvent
	if len(line) == 0 || line[0] != '{' || json.Unmarshal(line, &event) != nil || event.Action == "" {
		if text := strings.TrimSpace(string(line)); !isStatusLine(text) && len(c.unparsed) < unparsedLines {
			c.unparsed = append(c.unparsed, text)
		}
		return c.lines.passThrough(line, terminated)
	}
	if event.Action == "build-output" && event.ImportPath != "" {
		kept := c.buildLines[event.ImportPath]
		kept.addCause(strings.TrimSpace(event.Output))
		c.buildLines[event.ImportPath] = kept
	}
	if event.Package != "" {
		pkg := c.packages[event.Package]
		if pkg == nil {
			pkg = &packageState{name: event.Package}
			c.packages[event.Package] = pkg
		}
		c.observePackage(pkg, event)
	}
	if event.Test != "" {
		key := testKey{event.Package, event.Test}
		test := c.tests[key]
		if test == nil {
			test = &testState{}
			c.tests[key] = test
		}
		c.observeTest(test, event)
		c.countTest(test, event)
	}
	if event.Output == "" {
		return nil
	}
	_, err := io.WriteString(c.lines.out, event.Output)
	return err
}

// vstestCounter passes every line through and sums the counts of the summaries `dotnet test` prints.
// It reads the minimal logger's one-line summary and the normal and detailed loggers' summary of several lines.
// It reads the testing platform's summary too.
// It also reads each failed test's block, which opens with the `Failed <name> [<duration>]` line,
// or on the testing platform with `failed <name> (<duration>)`.
// The block runs up to a blank line, the next result line or a summary line.
// The console counts and failures of an invocation can be replaced by those of its results file.
type vstestCounter struct {
	lines  lineReader
	counts tierCounts
	// failures holds every failed test in the order its result line came, with no package.
	failures []runFailure
	// inFailure is set while the lines read belong to the block of the last failed test.
	inFailure bool
	// inTotals is set while the lines read belong to a summary that opened with `Total tests: N`.
	inTotals bool
	// inPlatformTotals is set while the lines read belong to a summary of the testing platform.
	inPlatformTotals bool
	// property holds the runs that the invocation in progress made through the testing platform's MSBuild property.
	property propertyRuns
	// summarized is set once the invocation in progress reported a total, or said that it found no test.
	summarized bool
	// ignoredFilter is set once the output said that a test filter was not used.
	ignoredFilter bool
	// runtimeCrash names the runtime's own fatal error once the output held it.
	runtimeCrash string
	// buildErrors are the distinct lines of every invocation that report a build error, at most unparsedLines.
	buildErrors []string
	// invocationCounts and invocationFailures are the counts and the number of failures before the invocation in progress.
	// Its results file replaces whatever its console output added past them.
	invocationCounts   tierCounts
	invocationFailures int
	// invocationErrors are the distinct lines of the invocation in progress that state an error, at most unparsedLines.
	invocationErrors []string
	// runMessages holds the run-level messages of every results file read, in order, and toolSkips their tool skips.
	runMessages []string
	toolSkips   []toolSkip
}

// startInvocation marks the counts and failures so far as those before the invocation about to run.
// Of the error lines of the invocation before it, it keeps those that report a build error.
func (c *vstestCounter) startInvocation() {
	c.lines.mu.Lock()
	defer c.lines.mu.Unlock()
	c.invocationCounts, c.invocationFailures, c.invocationErrors, c.property = c.counts, len(c.failures), nil, propertyRuns{}
	c.inFailure, c.inTotals, c.inPlatformTotals, c.summarized = false, false, false, false
}

// replaceInvocation replaces what the invocation since startInvocation counted from its console output with results,
// and adds the run messages and tool skips of results to those kept.
func (c *vstestCounter) replaceInvocation(results trxResults) {
	c.lines.mu.Lock()
	defer c.lines.mu.Unlock()
	before := c.invocationCounts
	c.counts = tierCounts{
		discovered: before.discovered + results.counts.discovered,
		passed:     before.passed + results.counts.passed,
		failed:     before.failed + results.counts.failed,
		skipped:    before.skipped + results.counts.skipped,
	}
	c.failures = append(c.failures[:c.invocationFailures:c.invocationFailures], results.failures...)
	c.runMessages = append(c.runMessages, results.runMessages...)
	c.toolSkips = append(c.toolSkips, results.toolSkips...)
	c.inFailure, c.inTotals, c.inPlatformTotals, c.summarized = false, false, false, true
}

// RunMessages returns a copy of the run-level messages of every results file read.
func (c *vstestCounter) RunMessages() []string {
	c.lines.mu.Lock()
	defer c.lines.mu.Unlock()
	return slices.Clone(c.runMessages)
}

// Write implements io.Writer.
func (c *vstestCounter) Write(p []byte) (int, error) { return c.lines.Write(p) }

func (c *vstestCounter) Flush() error { return c.lines.Flush() }

func (c *vstestCounter) Counts() tierCounts {
	c.lines.mu.Lock()
	defer c.lines.mu.Unlock()
	return c.counts
}

// result returns the failed tests, the tool skips of the results files and the error lines.
// With no failed test, those are every build error.
// The latest error lines of the invocation in progress that the cap leaves room for follow them.
// Beside a failed test they are the build errors,
// and those latest lines when the invocation in progress counted no test.
// So a project that does not build shows why, whatever the tests of another did.
func (c *vstestCounter) result() counterResult {
	c.lines.mu.Lock()
	defer c.lines.mu.Unlock()
	result := counterResult{
		failures: slices.Clone(c.failures), toolSkips: slices.Clone(c.toolSkips),
		noSummary: !c.summarized, ignoredFilter: c.ignoredFilter, runtimeCrash: c.runtimeCrash, endedEarly: slices.Clone(c.property.endedEarly),
	}
	errorLines := slices.Clone(c.buildErrors)
	if len(c.failures) == 0 || c.counts.discovered <= c.invocationCounts.discovered {
		errorLines = appendLatestLines(errorLines, c.invocationErrors)
	}
	if len(c.failures) == 0 {
		result.unparsed = errorLines
	} else {
		result.buildErrors = errorLines
	}
	return result
}

// appendLatestLines returns lines followed by the last of those in more that lines does not hold.
// It adds as many as keep the result within unparsedLines, and lines holds at most that many.
func appendLatestLines(lines, more []string) []string {
	added := slices.DeleteFunc(slices.Clone(more), func(line string) bool { return slices.Contains(lines, line) })
	return append(lines, added[max(0, len(added)-(unparsedLines-len(lines))):]...)
}

// handle counts what line reports and passes it through.
// The caller must hold the line reader's lock.
func (c *vstestCounter) handle(line []byte, terminated bool) error {
	text := string(line)
	c.observeFailure(text)
	c.property.observe(text)
	if !c.observePlatformSummary(text) {
		c.observeSummary(line)
	}
	// The testing platform's summary may hold a count line `error: 1`, which states no error.
	if !c.inPlatformTotals {
		c.invocationErrors = addErrorLine(c.invocationErrors, text)
	}
	// A failed test may print a build error of its own.
	// Another project's build can write one into the test's block, and MSBuild then names that project.
	if vstestBuildError.MatchString(text) && (!c.inFailure || msbuildProjectSuffix.MatchString(text)) {
		c.buildErrors = addErrorLine(c.buildErrors, text)
	}
	c.ignoredFilter = c.ignoredFilter || ignoresFilter(text)
	if strings.Contains(text, clrInternalError) {
		c.runtimeCrash = "internal CLR error 0x80131506"
	}
	return c.lines.passThrough(line, terminated)
}

// observeSummary folds a summary line into the counts.
// A one-line summary carries all four counts.
// A `Total tests: N` line adds N tests and opens a summary.
// Each following outcome line of that summary adds its count.
// The summary ends at its `Total time:` line, at a one-line summary or at an invocation boundary.
// Any other line, such as one another project writes into the same stream, is passed over.
// The patterns hold only digit groups, so the conversions cannot fail.
func (c *vstestCounter) observeSummary(line []byte) {
	if match := vstestSummary.FindSubmatch(line); match != nil {
		failed, _ := strconv.Atoi(string(match[1]))
		passed, _ := strconv.Atoi(string(match[2]))
		skipped, _ := strconv.Atoi(string(match[3]))
		total, _ := strconv.Atoi(string(match[4]))
		c.counts.failed += failed
		c.counts.passed += passed
		c.counts.skipped += skipped
		c.counts.discovered += total
		c.inTotals, c.summarized = false, true
		return
	}
	if vstestNoTest.Match(line) {
		c.summarized = true
		return
	}
	if match := vstestTotalTests.FindSubmatch(line); match != nil {
		total, _ := strconv.Atoi(string(match[1]))
		c.counts.discovered += total
		c.inTotals, c.summarized = true, true
		return
	}
	if !c.inTotals {
		return
	}
	if vstestTotalTime.Match(line) {
		c.inTotals = false
		return
	}
	match := vstestOutcomeCount.FindSubmatch(line)
	if match == nil {
		return
	}
	count, _ := strconv.Atoi(string(match[2]))
	switch string(match[1]) {
	case "Passed":
		c.counts.passed += count
	case "Failed":
		c.counts.failed += count
	case "Skipped":
		c.counts.skipped += count
	}
}

// observeFailure folds line into the failed tests.
// A `Failed` result line opens a failed test's block;
// any other result line, a blank line or a summary line closes it.
// A line inside the block is kept, trimmed, unless it is a section heading or names the test's assembly;
// past the cap on kept lines it is counted instead.
func (c *vstestCounter) observeFailure(line string) {
	text := strings.TrimSpace(line)
	match := vstestResult.FindStringSubmatch(line)
	if match == nil {
		match = platformResult.FindStringSubmatch(line)
	}
	if match != nil {
		c.inFailure = strings.EqualFold(match[1], "failed")
		if c.inFailure {
			c.failures = append(c.failures, runFailure{test: match[2]})
		}
		return
	}
	if text == "" || vstestSummary.MatchString(text) || vstestTotalTests.MatchString(text) {
		c.inFailure = false
		return
	}
	if !c.inFailure || slices.Contains(vstestSections, text) || platformOrigin.MatchString(text) {
		return
	}
	failure := &c.failures[len(c.failures)-1]
	if len(failure.lines) < failureKeptLines {
		failure.lines = append(failure.lines, text)
		return
	}
	failure.dropped++
}
