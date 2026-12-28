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

// vstestSummary matches a VSTest summary line, whose `Passed!` and `Failed!` forms carry the same four counts.
// The minimal console logger, the default of `dotnet test`, prints it.
var vstestSummary = regexp.MustCompile(`(?:Passed|Failed)!\s+-\s+Failed:\s*(\d+),\s*Passed:\s*(\d+),\s*Skipped:\s*(\d+),\s*Total:\s*(\d+)`)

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
	// TestsRun returns, per package the events named, how many tests ran in it.
	// A package that sent events but ran none counts zero. It is nil for a counter that does not read packages.
	TestsRun() map[string]int
	// Launches returns, per package whose test binary ran, its launch and elapsed seconds.
	// They are in the order the packages started; the result is nil for a counter that does not read packages.
	Launches() []gateslot.PackageLaunch
	// Started returns the number of test binaries started and of tests that started in them.
	// A binary that never closed its package counts. Both are zero for a counter that does not read packages.
	Started() (tests, binaries int)
	// PackageTimes returns, per package the events named, its measured time summed over every command the counter read.
	// It is nil for a counter that does not read packages.
	PackageTimes() map[string]packageTime
	// Failures returns the failures so far in the order they failed:
	// the failed tests, leaves only, and the failed packages no failed test of theirs explains.
	// It is nil for a counter that does not read tests.
	Failures() []runFailure
	// Unparsed returns the first non-empty lines of output that no test event carried, at most unparsedLines of them.
	// Such lines include a `go build` or `go vet` step's errors.
	// A counter that reads no events but tells its invocations apart returns the error lines of one that ran no test.
	// A counter that counts no tests returns the last non-empty lines of the whole output instead.
	// It is nil for any other counter.
	Unparsed() []string
	// Unfinished returns, per package, the tests that sent a run event and no pass, fail or skip event.
	// The tests that are not paused come first and the paused ones after them, each group in name order.
	// A test binary killed in the middle of a test leaves such tests.
	// It is nil when none is unfinished, and for a counter that does not read tests.
	Unfinished() map[string][]string
	// ToolSkips returns, in the order they skipped, the tests that skipped for a missing program or host capability.
	// It is nil when none did, and for a counter that reads no skip reason.
	ToolSkips() []toolSkip
	// Outcomes returns the counts of each test that ran, subtests included, every run of it counted.
	// It is nil for a counter that does not read tests by package.
	Outcomes() map[testKey]tierCounts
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
// It may say a package `is not in npm's local cache`, that the cache `cannot resolve` a project,
// or that `cargo-nextest is not installed`.
// It may also say the test was `skipped inside a farm run`, whose sandbox keeps it from judging its code.
// A reason that holds on every machine, such as a missing account or token, matches none of these.
// Its test would skip again on another machine.
var missingCapabilitySkip = regexp.MustCompile(`\bLandlock\b|\buser bus\b|\bno systemd user manager\b|` +
	`\bno uv-managed CPython\b|\bdoes not resolve on this machine\b|\bskipped inside a farm run\b|` +
	`\brefuses an unprivileged PID namespace\b|\bdoes not hand the cpu controller\b|` +
	`\blists no memory\.events\b|\blists no cgroup v2 path\b|` +
	`\bdoes not list a process's children in /proc\b|\bkeeps no dpkg status\b|` +
	`\bgit \S+ is below \S+, which\b|\bcannot create a reftable repository\b|` +
	`\bnot in npm's local cache\b|\bnpm's local cache cannot resolve\b|\bcargo-nextest is not installed\b`)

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

// killedBinaryLine is the output go test adds to a package whose test binary SIGKILL ended.
// The event carries the test that was running, when one was.
const killedBinaryLine = "signal: killed"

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
	// packages holds the launch timing of each package that sent a start event, order lists them in start order.
	packages map[string]*packageTiming
	order    []string
	// testsRun holds, per package any event named, the number of tests that sent a run event.
	testsRun map[string]int
	// testLines holds, per test in flight, its first printed lines except go test's status lines, until it ends.
	testLines map[testKey]keptLines
	// running holds each test that sent a run event and has sent no pass, fail or skip event yet.
	// Its value reports whether the test is paused.
	running map[testKey]bool
	// packageLines and buildLines hold the first lines outside tests and of build output, per package and import path.
	packageLines map[string]keptLines
	buildLines   map[string]keptLines
	// failedPackages holds the packages with a failed test, whose own fail event the test explains.
	failedPackages map[string]bool
	// killedPackages holds the packages whose output said SIGKILL ended their test binary.
	killedPackages map[string]bool
	// failures holds every failed test, parents of failed subtests included, and each failed package no test explains.
	failures []runFailure
	// unparsed holds the first non-empty lines that were no JSON event.
	unparsed []string
	// times holds the measured time of each package any event named.
	times map[string]*packageTime
	// cachedRun holds the packages whose output since their latest start event said the test cache answered them.
	cachedRun map[string]bool
	// pendingTests holds, per package, the top-level test times since its latest start event, until its closing event.
	pendingTests map[string]map[string]float64
	// pendingCosts holds, per package, the cost line its output carried since its latest start event.
	// It holds it until the package's closing event.
	pendingCosts map[string]testcost.Cost
	// toolSkips holds the tests whose skip reason names a missing program or host capability.
	toolSkips []toolSkip
	// latestLines holds, per test in flight, its latest printed line except go test's status lines.
	// When the test skips, that line is its skip reason.
	latestLines map[testKey]string
	// outcomes holds the counts of each test that ran.
	outcomes map[testKey]tierCounts
}

// testKey names one test of one package.
type testKey struct {
	pkg, test string
}

// packageTiming is what the counter has seen of one package's test binary launching.
type packageTiming struct {
	// started is the time of the package's start event, valid when hasStart is set.
	started  time.Time
	hasStart bool
	// gapSeconds is the time from started to the package's next event, valid when hasGap is set.
	gapSeconds float64
	hasGap     bool
	// elapsedSeconds is the elapsed time of the package's closing pass or fail event, valid when closed is set.
	elapsedSeconds float64
	closed         bool
	// noBinary is set when the package's output reports a cached result or no test files, so no test binary ran.
	noBinary bool
	// buildFailed is set when the package's closing fail event names a failed build, so no test binary ran.
	buildFailed bool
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

// TestsRun returns a copy of the per-package count of tests that sent a run event;
// a package whose events carry no test, such as one with only a `TestMain`, counts zero.
func (c *goJSONCounter) TestsRun() map[string]int {
	c.lines.mu.Lock()
	defer c.lines.mu.Unlock()
	return maps.Clone(c.testsRun)
}

// Launches returns the packages whose test binary ran.
// Each launch holds the gap from the package's start event to its next event and the elapsed time of its closing event.
// A package that reported a cached result or no test files, or that never closed, is left out.
func (c *goJSONCounter) Launches() []gateslot.PackageLaunch {
	c.lines.mu.Lock()
	defer c.lines.mu.Unlock()
	var launches []gateslot.PackageLaunch
	for _, name := range c.order {
		timing := c.packages[name]
		if timing.noBinary || !timing.hasGap || !timing.closed {
			continue
		}
		launches = append(launches, gateslot.PackageLaunch{Package: name, LaunchSeconds: timing.gapSeconds, ElapsedSeconds: timing.elapsedSeconds})
	}
	return launches
}

// Started returns the number of test binaries started and of tests that sent a run event in them.
// A binary that never closed its package counts.
// A package the test cache answered, one with no test files and one whose build failed add to neither.
func (c *goJSONCounter) Started() (tests, binaries int) {
	c.lines.mu.Lock()
	defer c.lines.mu.Unlock()
	for name, timing := range c.packages {
		if timing.noBinary || timing.buildFailed {
			continue
		}
		binaries++
		tests += c.testsRun[name]
	}
	return tests, binaries
}

// PackageTimes returns a copy of the measured time of each package any event named.
func (c *goJSONCounter) PackageTimes() map[string]packageTime {
	c.lines.mu.Lock()
	defer c.lines.mu.Unlock()
	if c.times == nil {
		return nil
	}
	times := make(map[string]packageTime, len(c.times))
	for pkg, timing := range c.times {
		copied := *timing
		copied.tests = maps.Clone(timing.tests)
		times[pkg] = copied
	}
	return times
}

// observeBudget folds event into the measured time of its package.
// A package's closing pass marks it measured and adds its elapsed time, the test binary's run time.
// A package whose output since its latest start event said `(cached)` adds no time and stays unmeasured.
// A closing fail marks the package failed.
// A top-level test's pass is held until its package closes, since `(cached)` follows the replayed passes.
// A closing pass outside a cached result adds the held times to the package's tests; a cached or failed close drops them.
// The cost line a test binary prints is held the same way;
// a closing pass outside a cached result adds it to the package's cost.
func (c *goJSONCounter) observeBudget(event goTestEvent) {
	if event.Package == "" {
		return
	}
	if c.times == nil {
		c.times, c.cachedRun, c.pendingTests = map[string]*packageTime{}, map[string]bool{}, map[string]map[string]float64{}
		c.pendingCosts = map[string]testcost.Cost{}
	}
	timing := c.times[event.Package]
	if timing == nil {
		timing = &packageTime{}
		c.times[event.Package] = timing
	}
	cached := c.cachedRun[event.Package]
	switch {
	case event.Test == "" && event.Action == "start":
		c.cachedRun[event.Package] = false
		delete(c.pendingTests, event.Package)
		delete(c.pendingCosts, event.Package)
	case event.Test == "" && event.Action == "output" && strings.Contains(event.Output, "(cached)"):
		c.cachedRun[event.Package] = true
	case event.Test == "" && event.Action == "output":
		if cost, ok := testcost.Parse(event.Output); ok {
			c.pendingCosts[event.Package] = cost
		}
	case event.Test == "" && event.Action == "pass":
		if !cached {
			timing.seconds += event.Elapsed
			timing.measured = true
			if timing.tests == nil {
				timing.tests = map[string]float64{}
			}
			for test, seconds := range c.pendingTests[event.Package] {
				timing.tests[test] += seconds
			}
			if cost, ok := c.pendingCosts[event.Package]; ok {
				timing.cost, timing.costed = timing.cost.Add(cost), true
			}
		}
		delete(c.pendingTests, event.Package)
		delete(c.pendingCosts, event.Package)
	case event.Test == "" && event.Action == "fail":
		timing.failed = true
		delete(c.pendingTests, event.Package)
		delete(c.pendingCosts, event.Package)
	case event.Test != "" && event.Action == "pass" && !strings.Contains(event.Test, "/"):
		if c.pendingTests[event.Package] == nil {
			c.pendingTests[event.Package] = map[string]float64{}
		}
		c.pendingTests[event.Package][event.Test] += event.Elapsed
	}
}

// Failures returns the failures, leaving out a test with a failed subtest in the same package.
// Such a test's own failure carries no line of its own.
func (c *goJSONCounter) Failures() []runFailure {
	c.lines.mu.Lock()
	defer c.lines.mu.Unlock()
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

// Unparsed returns a copy of the first non-empty lines that were no JSON event.
func (c *goJSONCounter) Unparsed() []string {
	c.lines.mu.Lock()
	defer c.lines.mu.Unlock()
	return slices.Clone(c.unparsed)
}

// Unfinished returns the tests that started and have not ended, by package.
// Each package lists the tests that are not paused before the paused ones, by name within each group.
func (c *goJSONCounter) Unfinished() map[string][]string {
	c.lines.mu.Lock()
	defer c.lines.mu.Unlock()
	var unfinished map[string][]string
	for key := range c.running {
		if unfinished == nil {
			unfinished = map[string][]string{}
		}
		unfinished[key.pkg] = append(unfinished[key.pkg], key.test)
	}
	for pkg, tests := range unfinished {
		slices.SortFunc(tests, func(a, b string) int {
			pausedA, pausedB := c.running[testKey{pkg, a}], c.running[testKey{pkg, b}]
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

// ToolSkips returns a copy of the tests that skipped for a program not on the PATH or a missing host capability.
func (c *goJSONCounter) ToolSkips() []toolSkip {
	c.lines.mu.Lock()
	defer c.lines.mu.Unlock()
	return slices.Clone(c.toolSkips)
}

// Outcomes returns a copy of the counts of each test that ran.
func (c *goJSONCounter) Outcomes() map[testKey]tierCounts {
	c.lines.mu.Lock()
	defer c.lines.mu.Unlock()
	return maps.Clone(c.outcomes)
}

// countTest folds a test's event into the counts and into the outcomes.
func (c *goJSONCounter) countTest(event goTestEvent) {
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
	if c.outcomes == nil {
		c.outcomes = map[testKey]tierCounts{}
	}
	key := testKey{event.Package, event.Test}
	c.outcomes[key] = c.outcomes[key].plus(counted)
}

// observeTest folds a test's event into its first lines and, on its fail event, into the failures.
// A skip event adds a tool skip when its test's latest printed line names a missing program or host capability.
func (c *goJSONCounter) observeTest(event goTestEvent) {
	key := testKey{event.Package, event.Test}
	switch event.Action {
	case "run":
		if c.running == nil {
			c.running = map[testKey]bool{}
		}
		c.running[key] = false
	case "pause", "cont":
		if _, open := c.running[key]; open {
			c.running[key] = event.Action == "pause"
		}
	case "output":
		if line := strings.TrimSpace(event.Output); !isStatusLine(line) {
			if c.testLines == nil {
				c.testLines = map[testKey]keptLines{}
			}
			kept := c.testLines[key]
			kept.add(line)
			c.testLines[key] = kept
			if c.latestLines == nil {
				c.latestLines = map[testKey]string{}
			}
			c.latestLines[key] = line
		}
	case "fail":
		kept := c.testLines[key]
		c.failures = append(c.failures, runFailure{pkg: event.Package, test: event.Test, lines: kept.lines, dropped: kept.dropped})
		if c.failedPackages == nil {
			c.failedPackages = map[string]bool{}
		}
		c.failedPackages[event.Package] = true
		delete(c.testLines, key)
		delete(c.latestLines, key)
		delete(c.running, key)
	case "skip":
		if line := c.latestLines[key]; missingToolSkip.MatchString(line) || missingCapabilitySkip.MatchString(line) {
			c.toolSkips = append(c.toolSkips, toolSkip{pkg: event.Package, test: event.Test, reason: line})
		}
		delete(c.testLines, key)
		delete(c.latestLines, key)
		delete(c.running, key)
	case "pass":
		delete(c.testLines, key)
		delete(c.latestLines, key)
		delete(c.running, key)
	}
}

// observePackageOutcome folds a package-level output or build-output event into the first lines of its package or build.
// On a package's fail event that no failed test explains, it adds a failure for the package.
// The failure carries the package's own lines and those of its failed build.
func (c *goJSONCounter) observePackageOutcome(event goTestEvent) {
	if event.Action == "output" && strings.TrimSpace(event.Output) == killedBinaryLine {
		if c.killedPackages == nil {
			c.killedPackages = map[string]bool{}
		}
		c.killedPackages[event.Package] = true
	}
	switch {
	case event.Action == "build-output" && event.ImportPath != "":
		c.buildLines = appendKept(c.buildLines, event.ImportPath, strings.TrimSpace(event.Output))
	case event.Package == "" || event.Test != "":
	case event.Action == "output":
		c.packageLines = appendKept(c.packageLines, event.Package, strings.TrimSpace(event.Output))
	case event.Action == "fail" && !c.failedPackages[event.Package]:
		own, build := c.packageLines[event.Package], c.buildLines[event.FailedBuild]
		lines := slices.Concat(own.lines, build.lines)
		dropped := own.dropped + build.dropped
		if len(lines) > failureKeptLines {
			dropped += len(lines) - failureKeptLines
			lines = lines[:failureKeptLines]
		}
		c.failures = append(c.failures, runFailure{pkg: event.Package, lines: lines, dropped: dropped, killed: c.killedPackages[event.Package], build: event.FailedBuild != ""})
	}
}

// appendKept adds line to the lines kept under key and returns the map, made when nil.
// It drops a status or summary line and a line that starts with `# `.
func appendKept(held map[string]keptLines, key, line string) map[string]keptLines {
	if isStatusLine(line) || strings.HasPrefix(line, "# ") {
		return held
	}
	if held == nil {
		held = map[string]keptLines{}
	}
	kept := held[key]
	kept.add(line)
	held[key] = kept
	return held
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

// observePackage folds event into the launch timing of its package.
func (c *goJSONCounter) observePackage(event goTestEvent) {
	if event.Package == "" {
		return
	}
	at, timeErr := time.Parse(time.RFC3339Nano, event.Time)
	if event.Action == "start" && event.Test == "" {
		if c.packages == nil {
			c.packages = map[string]*packageTiming{}
		}
		if _, seen := c.packages[event.Package]; !seen {
			c.order = append(c.order, event.Package)
		}
		c.packages[event.Package] = &packageTiming{started: at, hasStart: timeErr == nil}
		return
	}
	timing := c.packages[event.Package]
	if timing == nil {
		return
	}
	if timing.hasStart && !timing.hasGap && timeErr == nil {
		timing.gapSeconds, timing.hasGap = at.Sub(timing.started).Seconds(), true
	}
	if event.Test != "" {
		return
	}
	switch event.Action {
	case "output":
		if strings.Contains(event.Output, "(cached)") || strings.Contains(event.Output, "[no test files]") {
			timing.noBinary = true
		}
	case "pass", "fail":
		timing.elapsedSeconds, timing.closed = event.Elapsed, true
		timing.buildFailed = event.FailedBuild != ""
	}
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
	c.observePackage(event)
	c.observePackageOutcome(event)
	c.observeBudget(event)
	if event.Package != "" {
		if c.testsRun == nil {
			c.testsRun = map[string]int{}
		}
		if _, seen := c.testsRun[event.Package]; !seen {
			c.testsRun[event.Package] = 0
		}
		if event.Test != "" && event.Action == "run" {
			c.testsRun[event.Package]++
		}
	}
	if event.Test != "" {
		c.observeTest(event)
		c.countTest(event)
	}
	if event.Output == "" {
		return nil
	}
	_, err := io.WriteString(c.lines.out, event.Output)
	return err
}

// vstestCounter passes every line through and sums the counts of the VSTest summaries.
// It reads the minimal logger's one-line summary and the normal and detailed loggers' summary of several lines.
// It also reads each failed test's block, which opens with the `Failed <name> [<duration>]` line.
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
	// invocationCounts and invocationFailures are the counts and the number of failures before the invocation in progress.
	// Its results file replaces whatever its console output added past them.
	invocationCounts   tierCounts
	invocationFailures int
	// invocationErrors are the distinct lines of the invocation in progress that state an error, at most unparsedLines.
	invocationErrors []string
	// runMessages holds the run-level messages of every results file read, in order.
	runMessages []string
}

// startInvocation marks the counts and failures so far as those before the invocation about to run.
// It forgets the error lines of the invocation before it.
func (c *vstestCounter) startInvocation() {
	c.lines.mu.Lock()
	defer c.lines.mu.Unlock()
	c.invocationCounts, c.invocationFailures, c.invocationErrors = c.counts, len(c.failures), nil
	c.inFailure, c.inTotals = false, false
}

// replaceInvocation replaces what the invocation since startInvocation counted from its console output with results,
// and adds the run messages of results to those kept.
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
	c.inFailure, c.inTotals = false, false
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

// TestsRun returns nil: a VSTest run reports no per-package counts.
func (c *vstestCounter) TestsRun() map[string]int { return nil }

// Launches returns nil: a VSTest run reports no per-package launch timing.
func (c *vstestCounter) Launches() []gateslot.PackageLaunch { return nil }

// Started returns zeros: a VSTest run reports no start of a package's tests.
func (c *vstestCounter) Started() (tests, binaries int) { return 0, 0 }

// PackageTimes returns nil: a VSTest run reports no per-package time.
func (c *vstestCounter) PackageTimes() map[string]packageTime { return nil }

// Failures returns a copy of the failed tests read so far.
// Each keeps the first lines of its block up to a fixed cap, section headings left out, and counts the rest.
func (c *vstestCounter) Failures() []runFailure {
	c.lines.mu.Lock()
	defer c.lines.mu.Unlock()
	return slices.Clone(c.failures)
}

// Unparsed returns the error lines of the invocation in progress when that invocation counted no test, else nil.
// An invocation that fails before its tests run, as on a compile error, so shows why after others ran theirs.
func (c *vstestCounter) Unparsed() []string {
	c.lines.mu.Lock()
	defer c.lines.mu.Unlock()
	if c.counts.discovered > c.invocationCounts.discovered {
		return nil
	}
	return slices.Clone(c.invocationErrors)
}

// Unfinished returns nil: a VSTest run reports no start event of a test.
func (c *vstestCounter) Unfinished() map[string][]string { return nil }

// ToolSkips returns nil: a VSTest console summary gives no reason for a skipped test.
func (c *vstestCounter) ToolSkips() []toolSkip { return nil }

// Outcomes returns nil: a VSTest run names no package of a test.
func (c *vstestCounter) Outcomes() map[testKey]tierCounts { return nil }

// handle counts what line reports and passes it through.
// The caller must hold the line reader's lock.
func (c *vstestCounter) handle(line []byte, terminated bool) error {
	c.invocationErrors = addErrorLine(c.invocationErrors, string(line))
	c.observeFailure(string(line))
	c.observeSummary(line)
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
		c.inTotals = false
		return
	}
	if match := vstestTotalTests.FindSubmatch(line); match != nil {
		total, _ := strconv.Atoi(string(match[1]))
		c.counts.discovered += total
		c.inTotals = true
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
// A line inside the block is kept, trimmed, unless it is a section heading;
// past the cap on kept lines it is counted instead.
func (c *vstestCounter) observeFailure(line string) {
	text := strings.TrimSpace(line)
	if match := vstestResult.FindStringSubmatch(line); match != nil {
		c.inFailure = match[1] == "Failed"
		if c.inFailure {
			c.failures = append(c.failures, runFailure{test: match[2]})
		}
		return
	}
	if text == "" || vstestSummary.MatchString(text) || vstestTotalTests.MatchString(text) {
		c.inFailure = false
		return
	}
	if !c.inFailure || slices.Contains(vstestSections, text) {
		return
	}
	failure := &c.failures[len(c.failures)-1]
	if len(failure.lines) < failureKeptLines {
		failure.lines = append(failure.lines, text)
		return
	}
	failure.dropped++
}
