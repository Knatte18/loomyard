// tierrun.go runs one tier whose gate slots are already held:
// its prebuild, its command per invocation, its counter, its timeout and the record of how it ended.

package gatecli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/lymnet/farmwire"
)

// tierResult is how one tier run ended.
type tierResult struct {
	// record is the run record, still to be completed before it is written, with its per-package launch list.
	record gateslot.RunRecord
	// startedTests and startedBinaries count the tests and the test binaries the run's commands started.
	// Both are zero for a counter that does not read packages, and on the merged result of a run of copies.
	startedTests, startedBinaries int
	// log is the run's whole output as the counter passed it on, with the timeout line when the tier timed out.
	log []byte
	// refusal is set instead of an outcome when the tier cannot run at all: prebuild, render or shell start failed.
	refusal string
	// trimpathNote is the line saying the tier built with `-trimpath`, empty when it did not or ran no command.
	trimpathNote string
	// buildFailed is set when the build step before the tier failed or timed out, so the tier ran no command.
	buildFailed bool
	// shortage is the marker of a tier that failed on a shortage in its run and again in its rerun; empty otherwise.
	shortage string
	// crash is the signal of a tier that crashed its test runner in its run and again in its rerun; empty otherwise.
	crash string
	// processCapped is set when the process cap killed the run's processes, which rules out a rerun for a shortage.
	processCapped bool
	// memoryStopped is set when the memory guard or a memory cap of the command's scope killed a process of the run;
	// such a run is never rerun, bar one whose stops were all slice-pressure kills.
	memoryStopped bool
	// slicePressure is set when other load filled the memory limit, so the run judged no code and is rerun once.
	// Every stop was then a slice-pressure kill, with no failed test and no package failed but by a killed binary.
	slicePressure bool
	// pressureStop is set on a rerun when the run and its rerun both ended on slice-pressure kills alone; false otherwise.
	pressureStop bool
	// prebuiltLost is set when the attempt that gave the run its failure noted that its prebuilt lym binary vanished.
	prebuiltLost bool
	// failures, causes and unparsed feed the failure report: failed tests, lines the verb states, and unparsed output.
	failures []runFailure
	causes   []string
	unparsed []string
	// notes are lines the failure report prints that state no cause of the failure.
	notes []string
	// strayLine is the stray-file line the run failed on, empty when it left no new untracked file.
	strayLine string
	// copies holds the result of each copy when the tier ran as --copies copies; empty for a tier run that ran once.
	copies []tierResult
	// noVerdict is the line saying why a farm attempt judged no code, empty for any other result.
	noVerdict string
	// failedWithoutResults is set when the farm's command failed of its own and sent back no whole results file.
	// noVerdict is set with it.
	failedWithoutResults bool
	// fallback is why a farm attempt ran nothing and left no record, so the tier can run on this machine.
	fallback string
	// localOnly is set with fallback when the run cannot be sent to any farm, so no other peer would take it either.
	localOnly bool
	// rerunWait is the slot wait of a rerun that took local slots of its own after a farm attempt; zero otherwise.
	rerunWait slotWait
	// sentBase is the base tree a farm attempt that finished sent to the farm; empty when it sent the whole tree.
	sentBase string
	// farmExtraToolchains are the toolchains of languages besides the run's own that a farm attempt's run had on PATH.
	farmExtraToolchains []farmwire.Toolchain
	// farmBusyShare is the busy share of its CPUs' time a farm read around a run that asks for it; 0 when it read none.
	farmBusyShare float64
	// packageTimes holds the measured time of each package the run's counter read; nil for a counter that reads none.
	packageTimes map[string]packageTime
	// budgetOnly is set when the run's only failure is a budget finding.
	budgetOnly bool
	// toolSkips are the tests that skipped for a program not on the PATH, or a host capability, of the host the run ran on.
	toolSkips []toolSkip
	// toolSkipsHere and failedHere say toolSkips skipped, or the run failed, on this machine after a farm attempt passed.
	toolSkipsHere, failedHere bool
	// farmSkips are the tests a farm attempt of the run skipped for a program or host capability the farm lacks.
	farmSkips []toolSkip
	// farmSkipsRanHere says a run on this machine that held farmSkips followed that attempt.
	farmSkipsRanHere bool
	// outcomes holds the counts of each test that ran; nil for a counter that reads none.
	outcomes map[testKey]tierCounts
}

// needsPrebuiltLym reports whether run's tier asks for a prebuilt `lym` and a test the run executes may use it.
// The invocations' run directories resolve against request.root.
// A command that takes no targets, or a run under a scope kind that reads no Go test files, counts as using it.
// A tier that asks for one but whose targets' tests cannot use it logs that it builds none.
func needsPrebuiltLym(run tierRun, request testRequest) bool {
	if !run.tier.PrebuiltLym {
		return false
	}
	if !gateslot.HoldsTargets(run.tier.Command) || !run.readsGoTests(request) || invocationsUseLymBinary(request.root, run.invocations) {
		return true
	}
	logger.Info("gate test: no targeted package's tests use the lym binary, so the tier builds none", "tier", tierName(run.number))
	return false
}

// invocationsUseLymBinary reports whether a test the invocations run may use the prebuilt `lym`.
// An invocation with no target, or with a target that holds `...` or is no relative or absolute directory,
// counts as using it, since its tests may be in any package.
// A directory target resolves against its invocation's run directory under root.
// It counts when the tests in that directory use the binary.
func invocationsUseLymBinary(root string, invocations []invocation) bool {
	for _, invocation := range invocations {
		if len(invocation.targets) == 0 {
			return true
		}
		dir := resolveRunDir(root, invocation.dir)
		for _, target := range invocation.targets {
			if strings.Contains(target, "...") || !isDirectoryTarget(target) {
				return true
			}
			if impactset.TestsUseLymBinary(resolveRunDir(dir, target)) {
				return true
			}
		}
	}
	return false
}

// isDirectoryTarget reports whether target names a directory as `go` reads a package argument:
// `.` or `..`, a path opening with one of them and a slash, or an absolute path.
func isDirectoryTarget(target string) bool {
	return target == "." || target == ".." || strings.HasPrefix(target, "./") || strings.HasPrefix(target, "../") || filepath.IsAbs(target)
}

// untrackedBeforeRun returns the listing a tier run is checked against, taken before its first attempt.
// A run with no invocation runs no command, so it takes no listing and reports false.
// The third value is the warning of a failed listing, empty otherwise.
func untrackedBeforeRun(run tierRun, request testRequest) (map[string]bool, bool, string) {
	if len(run.invocations) == 0 {
		return nil, false, ""
	}
	return listUntrackedOrWarn(gaterun.UntrackedFiles, request, tierName(run.number))
}

// listUntrackedOrWarn returns the untracked, non-ignored files under the request's root, as list lists them.
// When list fails it reports false.
// It then prints to stderr and logs the warning that the tier's run is not checked, and returns the warning.
// The warning is empty when list succeeds.
func listUntrackedOrWarn(list func(root string) (map[string]bool, error), request testRequest, tier string) (map[string]bool, bool, string) {
	files, err := list(request.root)
	if err != nil {
		return nil, false, warnUnchecked(request, tier, err)
	}
	return files, true, ""
}

// withUncheckedWarning returns result with the warning line that its run is not checked at the head of its log.
// An empty warning leaves result as it is.
func withUncheckedWarning(result tierResult, warning string) tierResult {
	if warning != "" {
		result.log = append([]byte(warning+"\n"), result.log...)
	}
	return result
}

// warnUnchecked prints to stderr and logs the warning that the tier's run is not checked for the files it leaves.
// It returns the warning.
// cause is why the untracked files of the request's root could not be listed.
func warnUnchecked(request testRequest, tier string, cause error) string {
	line := gaterun.UncheckedLine(tier, request.root, cause)
	logger.Warn(line)
	printLine(request.stderr, line)
	return line
}

// runTier runs the tier of run in ctx with its slots held, once or as copies.
// A request with copiesRun above 0 runs that many copies of the tier side by side, each under the same bounds.
// A run with an invocation fails when it leaves a new untracked, non-ignored file in the worktree.
// A worktree whose untracked files cannot be listed goes unchecked, with a warning on stderr.
// A run with an invocation first prints which variables of the tier's env the session sets to another value.
// The line is printed once, whatever the copies, and heads the result's log.
func runTier(ctx context.Context, out io.Writer, run tierRun, env []string, request testRequest) tierResult {
	before, listed, warning := untrackedBeforeRun(run, request)
	return withUncheckedWarning(runTierChecked(ctx, out, run, env, request, before, listed), warning)
}

// runTierChecked runs the tier of run in ctx with its slots held, once or as copies, and fails it on a stray file.
// before is the worktree's untracked, non-ignored files from before the tier's first attempt.
// listed is false when that listing could not be taken, and the run then goes unchecked.
// A caller that reruns the tier passes the same listing to every attempt,
// so a file an earlier attempt left still fails the run.
// A stray file is one the listing did not hold.
// The line naming them goes to stderr and the log, joins the causes and is kept in strayLine.
// The run's exit code turns to 1 when it was passing, and stays otherwise.
// A listing that cannot be taken after the run leaves the result's outcome as it is;
// the warning that the run is not checked then goes to stderr and the log.
func runTierChecked(ctx context.Context, out io.Writer, run tierRun, env []string, request testRequest, before map[string]bool, listed bool) tierResult {
	envLine := ""
	if len(run.invocations) > 0 {
		envLine = envOverrideLine(tierName(run.number), renderTierEnv(run.tier), request.sessionEnv)
	}
	if envLine != "" {
		printLine(request.stderr, envLine)
	}
	var result tierResult
	if request.copiesRun > 0 {
		result = runTierCopies(ctx, run, env, request)
	} else {
		result = runTierCommands(ctx, out, run, env, request)
	}
	if envLine != "" && result.refusal == "" {
		result.log = append([]byte(envLine+"\n"), result.log...)
	}
	if !listed || result.refusal != "" {
		return result
	}
	line, err := gaterun.StrayLine(before, request.root, tierName(run.number))
	if err != nil {
		result.log = append(result.log, warnUnchecked(request, tierName(run.number), err)+"\n"...)
		return result
	}
	if line == "" {
		return result
	}
	result.failOnStrayFiles(request.stderr, line)
	return result
}

// failOnStrayFiles fails r for the files its run left in the worktree, which line names.
// The line goes to stderr and the log, joins the causes and is kept in strayLine.
// The exit code turns to 1 when the run was passing, and stays otherwise.
func (r *tierResult) failOnStrayFiles(stderr io.Writer, line string) {
	r.log = append(r.log, line+"\n"...)
	printLine(stderr, line)
	r.causes = append(r.causes, line)
	r.strayLine = line
	if r.record.ExitCode == 0 {
		r.record.ExitCode = 1
		r.record.Outcome = "failed"
	}
}

// runTierCommands runs the tier of run once in ctx with its slots held.
// It prebuilds `lym` when the tier asks and a test the run executes may use it.
// Each invocation's command then runs through the platform shell as a tied child.
// The run stops at the first non-zero exit.
// The tier's gate.tiers.<tier>.timeout_min bounds the prebuild and every invocation together, counted from the call;
// a tier that outlives it has its process tree killed, exits 1 and prints and logs the line saying it timed out.
// env is the environment every command gets, before the tier's own env is added.
// When the resulting GOFLAGS of a tier Go's extras act on carries `-trimpath`, it logs a line saying so.
// That line, logged before the first command, is left in the result's trimpathNote, not printed.
// The tier's own command, and each covered tier's share, gets env with its tier's env and test cache flag.
// A passing `vstest` invocation that reported no test prints the line naming it to stderr and the log.
// A failed run prints and logs each run-level message its test results files report, such as a test host crash.
// It counts each among the causes.
// A run with no invocation passes at once with nothing discovered.
func runTierCommands(ctx context.Context, out io.Writer, run tierRun, env []string, request testRequest) tierResult {
	started := time.Now()
	timeout := tierTimeout(run, request)

	var logBuffer bytes.Buffer
	counter, err := newCounter(run.tier.Counter, io.MultiWriter(out, &logBuffer))
	if err != nil {
		return tierResult{refusal: fmt.Sprintf("gate test: %v; way forward: fix the counter of %s with \"lym config gate\" from the prime%s", err, tierName(run.number), roleClause)}
	}

	tierCtx, cancel := withTimeoutMin(ctx, timeout, elapsedSinceNow(), time.After)
	defer cancel()

	tierEnv := slices.Concat(env, renderTierEnv(run.tier))
	trimpathNote := ""
	if len(run.invocations) > 0 && run.getsGoNotices(request) {
		trimpathNote = trimpathLine(tierName(run.number), tierEnv)
	}
	if trimpathNote != "" {
		logBuffer.WriteString(trimpathNote + "\n")
	}
	notice := func(line string) {
		logBuffer.WriteString(line + "\n")
		printLine(request.stderr, line)
	}
	lastQuiet := ""
	quiet := quietWatch(request, tierName(run.number), counter, counterKindOf(run.tier).repeatsRunning, localCommandsClause,
		func(line string) { lastQuiet = line })
	exit, commands, stops, refusal := runInvocations(tierCtx, run, counter, env, request, quiet, notice)
	if refusal != "" {
		return tierResult{refusal: refusal}
	}
	timedOut := gatecore.TimedOut(gatecore.TimeoutFacts{
		CallCancelled: ctx.Err() != nil, CauseIsTimeout: errors.Is(context.Cause(tierCtx), errTimeoutMinPassed), Exit: exit,
	})
	return finishTierRun(run, request, counter, tierEnd{
		started: started, exit: exit, commands: commands, stops: stops,
		timedOut: timedOut, timeout: timeout, trimpathNote: trimpathNote, lastQuiet: lastQuiet,
	}, &logBuffer)
}

// tierCommandEnv returns the environment the tier's own command of run gets, on this machine or the farm:
// env, then the tier's own env, with a GOFLAGS that opens with the tier's test cache flag.
// A tier without `gate.tiers.<tier>.test_cache` keeps no test result cache, nor does a run that must start its tests;
// any other run keeps the results under an entry of the tier's own.
func tierCommandEnv(run tierRun, env []string, request testRequest) []string {
	return numberedTierEnv(run.number, run.tier, env, request)
}

// numberedTierEnv returns env, then the own env of tier number.
// Its GOFLAGS opens with the tier's test cache flag.
// A run that must start its tests gets the flag that keeps no cache.
func numberedTierEnv(number int, tier gateslot.Tier, env []string, request testRequest) []string {
	if mustStartTests(number, tier, request) {
		tier.TestCache = false
	}
	return gateslot.TierEnv(slices.Concat(env, renderTierEnv(tier)), number, tier)
}

// mustStartTests reports whether a run of tier number in a call of request starts every test.
// It does so whatever the tier's test_cache says.
func mustStartTests(number int, tier gateslot.Tier, request testRequest) bool {
	return gatecore.StartsTests(gatecore.StartFacts{RunsLive: request.runsLive, Tier: tierDeclaration(number, tier)})
}

// tierDeclaration returns what tier number declares that decides whether its runs start their tests or reuse a pass.
func tierDeclaration(number int, tier gateslot.Tier) gatecore.TierDeclaration {
	return gatecore.TierDeclaration{NoCarry: tier.NoCarry, Manual: tier.Manual, Billed: tier.Billed(number)}
}

// cachedCoveredTiers returns the tiers run's tier covers whose runs keep the `go test` result cache, ascending.
// Each has the run's counter and a command that takes targets and {args},
// so it can run a share of the run's packages and the share keeps the run's args.
// A run that must start its tests gets none, since every test it covers must start too.
func cachedCoveredTiers(run tierRun, request testRequest) []int {
	if mustStartTests(run.number, run.tier, request) {
		return nil
	}
	var cached []int
	for number, tier := range run.coveredTiers {
		if tier.TestCache && !mustStartTests(number, tier, request) && tier.Counter == run.tier.Counter && gateslot.HoldsTargets(tier.Command) && strings.Contains(tier.Command, "{args}") {
			cached = append(cached, number)
		}
	}
	slices.Sort(cached)
	return cached
}

// coveredShare is the packages of one invocation that run under the command of a tier the run's tier covers.
type coveredShare struct {
	number   int
	packages []string
}

// splitCachedCovered splits testTargets, the packages of one invocation in the module at moduleDir.
// A package that holds a test of one tier of cached and of no other tier the run executes goes to that tier's share.
// The shares come in the order of cached.
// Every other target, one that names no directory such as an import path included, stays in rest, in its order.
func splitCachedCovered(moduleDir string, run tierRun, cached []int, testTargets []string) (shares []coveredShare, rest []string) {
	if len(cached) == 0 {
		return nil, testTargets
	}
	executed := append([]int{run.number}, run.tier.Covers...)
	byTier := map[int][]string{}
	for _, target := range testTargets {
		number, alone := 0, false
		if strings.HasPrefix(target, ".") {
			number, alone = soleCachedTier(filepath.Join(moduleDir, filepath.FromSlash(target)), executed, cached)
		}
		if !alone {
			rest = append(rest, target)
			continue
		}
		byTier[number] = append(byTier[number], target)
	}
	for _, number := range cached {
		if packages := byTier[number]; len(packages) > 0 {
			shares = append(shares, coveredShare{number: number, packages: packages})
		}
	}
	return shares, rest
}

// soleCachedTier returns the tier of cached that the package in dir holds tests of.
// It also reports whether those are its only tests among the tiers of executed.
func soleCachedTier(dir string, executed, cached []int) (int, bool) {
	for _, number := range cached {
		others := slices.DeleteFunc(slices.Clone(executed), func(other int) bool { return other == number })
		if impactset.HoldsTierTest(dir, []int{number}) && !impactset.HoldsTierTest(dir, others) {
			return number, true
		}
	}
	return 0, false
}

// commandStep is one command an invocation runs: the tier whose command it renders, the words its placeholders take,
// and the environment it runs with.
type commandStep struct {
	number int
	tier   gateslot.Tier
	// targets fill {targets},
	// and testTargets fill {test_targets}.
	targets     []string
	testTargets []string
	env         []string
}

// invocationSteps returns the commands invocation inv of run makes in dir.
// That is the tier's own command over all the invocation's targets.
// A command that holds {test_targets}, in a run whose scope kind reads Go test files, takes the narrowed targets instead.
// A line on request.stderr says so when no command runs there.
// A package whose tests belong to one tier of cached alone may run under that tier's command; a nil cached allows none.
// env is the call's environment before any tier's env, and commandEnv is the one the tier's own command gets.
func invocationSteps(ctx context.Context, run tierRun, inv invocation, dir string, cached []int, env, commandEnv []string, request testRequest) []commandStep {
	if !strings.Contains(run.tier.Command, gateslot.TestTargetsPlaceholder) || !run.readsGoTests(request) {
		return []commandStep{{number: run.number, tier: run.tier, targets: inv.targets, testTargets: inv.targets, env: commandEnv}}
	}
	steps, skipped := narrowedSteps(ctx, run, inv, dir, cached, env, commandEnv, request)
	if skipped != "" {
		printLine(request.stderr, skipped)
	}
	return steps
}

// narrowedSteps returns the commands one invocation of run makes when the tier's command holds {test_targets}.
// It also returns the line saying why no command runs there, empty when one does.
// The tier's own command takes the packages of the invocation's targets that hold a test of a tier the run executes.
// A package whose tests belong to one tier of cached alone runs first, under that tier's own command and env,
// so `go test` reuses the results the tier's own runs keep.
// When that would leave the tier's own command no package, the invocation is not split:
// the tier's own command runs over every kept package, so whatever else it runs still covers them.
// env is the call's environment before any tier's env,
// and commandEnv is the one the tier's own command gets.
func narrowedSteps(ctx context.Context, run tierRun, inv invocation, dir string, cached []int, env, commandEnv []string, request testRequest) ([]commandStep, string) {
	testTargets := tierTestTargets(ctx, request.goBinary, dir, run, inv.targets, commandEnv)
	shares, rest := splitCachedCovered(dir, run, cached, testTargets)
	steps := make([]commandStep, 0, len(shares)+1)
	for _, share := range shares {
		tier := run.coveredTiers[share.number]
		steps = append(steps, commandStep{number: share.number, tier: tier, targets: share.packages, testTargets: share.packages, env: numberedTierEnv(share.number, tier, env, request)})
	}
	targets, own := renderTargetList(inv.targets, " ", "targets"), tierName(run.number)
	switch {
	case len(rest) > 0:
		return append(steps, commandStep{number: run.number, tier: run.tier, targets: inv.targets, testTargets: rest, env: commandEnv}), ""
	case len(shares) == 0:
		return nil, fmt.Sprintf("gate test: no package of %s in %s holds a %s test, so the command of %s does not run there", targets, dir, own, own)
	default:
		return []commandStep{{number: run.number, tier: run.tier, targets: inv.targets, testTargets: testTargets, env: commandEnv}}, ""
	}
}

// tierEnd is how the commands of a tier run ended.
type tierEnd struct {
	// started is when the attempt began, which the record's wall time counts from.
	started time.Time
	// exit is the exit code of the commands.
	exit int
	// commands are the commands as rendered.
	commands []string
	// stops is what the guards stopped.
	stops gaterun.Stops
	// timedOut is set when the tier's timeout ended the commands.
	timedOut bool
	// timeout is the tier's timeout.
	timeout time.Duration
	// trimpathNote is the line saying the tier built with `-trimpath`, empty when it did not.
	trimpathNote string
	// lastQuiet names what the last command still ran in a silence that lasted to its end, empty for none.
	lastQuiet string
}

// finishTierRun turns how the commands of run ended into the run's result.
// counter must already have read their output, and logBuffer holds the run's log so far.
// It prints and logs the lines of a timeout and of what the guards stopped.
// After a timeout or a memory kill it logs the tests that never reported a result and counts them among the causes.
// After a timeout with no such test known, the last line on what a quiet command still ran takes their place.
// It fails a passing run in which a package that holds a test of the tier ran none.
// The record keeps the slowest tests of each package the run ran whole.
func finishTierRun(run tierRun, request testRequest, counter counter, end tierEnd, logBuffer *bytes.Buffer) tierResult {
	exit, stops := end.exit, end.stops
	record := gateslot.RunRecord{Tier: run.number, ScopeForm: run.scopeForm, Slots: run.tier.Slots, GuardStep: run.guardStep, Start: end.started}
	if err := counter.Flush(); err != nil {
		logger.Warn("gate test: could not flush the tier's output", "tier", tierName(run.number), "cause", err)
	}
	counted := counter.result()

	var causes []string
	if exit != 0 {
		// A crashed test host fails the run with no failed test, so its results file's message is the only cause.
		for _, line := range resultsFileLines(run, counter) {
			logBuffer.WriteString(line + "\n")
			printLine(request.stderr, line)
			causes = append(causes, line)
		}
	}
	if end.timedOut {
		line := gateslot.TierTimeoutLine(tierName(run.number), end.timeout)
		logBuffer.WriteString(line + "\n")
		printLine(request.stderr, line)
		causes = append(causes, line)
	}
	if stops.ProcessCap != "" {
		logBuffer.WriteString(stops.ProcessCap + "\n")
		printLine(request.stderr, stops.ProcessCap)
		causes = append(causes, stops.ProcessCap)
	}
	// Of the memory lines only the cap line is printed here: each kill's line is already on stderr.
	if stops.MemoryCap != "" {
		printLine(request.stderr, stops.MemoryCap)
	}
	memoryLines := stops.MemoryLines()
	for _, line := range memoryLines {
		logBuffer.WriteString(line + "\n")
		causes = append(causes, line)
	}
	if end.timedOut || len(memoryLines) > 0 {
		opening := openingAfterTimeout
		if len(memoryLines) > 0 {
			opening = openingAfterMemoryKill
		}
		line := unfinishedTestsLine(counted.unfinished, opening)
		if line == "" && end.timedOut {
			line = end.lastQuiet
		}
		if line != "" {
			logBuffer.WriteString(line + "\n")
			causes = append(causes, line)
		}
	}
	exit = gatecore.ForcedExit(gatecore.ExitFacts{Exit: exit, TimedOut: end.timedOut, ProcessCapped: stops.ProcessCap != "", MemoryStopped: len(memoryLines) > 0})

	if exit == 0 {
		if line := emptyTierFailure(run, request.root, counted.testsRun, request.args); line != "" {
			exit = gatecore.FailedExit
			logBuffer.WriteString(line + "\n")
			printLine(request.stderr, line)
			causes = append(causes, line)
		}
	}

	counts := counter.Counts()
	ended := time.Now()
	record.Command = strings.Join(end.commands, "; ")
	if len(run.invocations) > 0 {
		record.RunDir = resolveRunDir(request.root, run.invocations[0].dir)
	}
	record.End = ended
	record.WallSec = ended.Sub(end.started).Seconds()
	record.ExitCode = exit
	record.TimedOut = end.timedOut
	record.Outcome = gatecore.RunOutcome(exit)
	record.Discovered, record.Passed, record.Failed, record.Skipped = counts.discovered, counts.passed, counts.failed, counts.skipped
	record.Uncounted = run.tier.CountsNoTests()
	record.Launches = counted.launches
	// The filter is judged on the call's own words, since the gate's own skip of held tests leaves a run whole.
	// Neither a skip of watched tests nor a test skipped for what the host lacks does.
	if !run.guardStep && len(run.skip) <= len(run.held) {
		whole := maps.Clone(counted.packageTimes)
		for _, skip := range counted.toolSkips {
			delete(whole, skip.pkg)
		}
		record.SlowestTests = wholeSlowestTests(whole, request.args)
	}
	record.Failures = testFailures(counted.failures)
	record.GuardKills = killedBinaries(stops.GuardKills)
	_, lost := gateslot.FindPrebuiltLostNotice(logBuffer.String())
	return tierResult{
		startedTests: counted.startedTests, startedBinaries: counted.startedBinaries,
		record: record, log: logBuffer.Bytes(), trimpathNote: end.trimpathNote, prebuiltLost: lost,
		processCapped: stops.ProcessCap != "", memoryStopped: len(stops.MemoryLines()) > 0,
		slicePressure: stops.SlicePressureOnly() && record.Failed == 0 && !failedBeyondKills(counted.failures),
		failures:      counted.failures, causes: causes, unparsed: counted.unparsed, packageTimes: counted.packageTimes,
		toolSkips: counted.toolSkips, outcomes: counted.outcomes,
	}
}

// killedBinaries returns what a run record says of each of kills.
func killedBinaries(kills []gaterun.GuardKill) []gateslot.GuardKill {
	var killed []gateslot.GuardKill
	for _, kill := range kills {
		killed = append(killed, kill.Killed)
	}
	return killed
}

// timeoutMinPoll is the longest a gate.tiers.<tier>.timeout_min bound goes without reading the clock.
const timeoutMinPoll = 10 * time.Second

// errTimeoutMinPassed is the cause of a context its gate.tiers.<tier>.timeout_min bound ended.
var errTimeoutMinPassed = errors.New("the timeout_min bound passed")

// withTimeoutMin returns a context under ctx that is bounded by timeout of the time the host is awake.
// The context ends with the cause errTimeoutMinPassed once that much time has passed.
// Time spent suspended, when no command runs, does not count, even where the monotonic clock counts it;
// a suspend no longer than timeoutMinPoll may count.
// elapsed must read the monotonic time passed since the call,
// and after must wait as time.After does.
// The cancel it returns ends the context and releases what the bound holds.
func withTimeoutMin(ctx context.Context, timeout time.Duration, elapsed func() time.Duration, after func(time.Duration) <-chan time.Time) (context.Context, context.CancelFunc) {
	bounded, cancel := context.WithCancelCause(ctx)
	go func() {
		var awake, last, wait time.Duration
		for {
			now := elapsed()
			step := now - last
			last = now
			// Some platforms' monotonic clock goes on counting through a suspend,
			// so a step that ran this far past its wait counts only the wait.
			if step > wait+timeoutMinPoll {
				step = wait
			}
			awake += step
			left := timeout - awake
			if left <= 0 {
				cancel(errTimeoutMinPassed)
				return
			}
			wait = min(left, timeoutMinPoll)
			select {
			case <-bounded.Done():
				return
			case <-after(wait):
			}
		}
	}()
	return bounded, func() { cancel(context.Canceled) }
}

// elapsedSinceNow returns a reading of the monotonic time passed since this call.
func elapsedSinceNow() func() time.Duration {
	start := time.Now()
	return func() time.Duration { return time.Since(start) }
}

// envOverrideLine returns the line naming each entry of tierEnv whose variable session sets to another value.
// tierEnv and session are the tier's own env entries and the environment of the session that started the call.
// A result the tier gives reflects the tier's values, so a session that measures through the gate must know them.
// The line names each variable with the tier's value only, since the session's value may be a secret the tier overrides.
// A variable the session leaves unset is not named, since the session reads no value of its own for it.
// Variable names compare without case on Windows, where the environment does.
// It returns "" when no entry differs.
func envOverrideLine(tier string, tierEnv, session []string) string {
	envName := func(name string) string {
		if runtime.GOOS == "windows" {
			return strings.ToUpper(name)
		}
		return name
	}
	sessionValues := make(map[string]string, len(session))
	for _, entry := range session {
		if name, value, ok := strings.Cut(entry, "="); ok {
			sessionValues[envName(name)] = value
		}
	}
	var differing []string
	for _, entry := range tierEnv {
		name, value, _ := strings.Cut(entry, "=")
		if held, set := sessionValues[envName(name)]; set && held != value {
			differing = append(differing, name+"="+value)
		}
	}
	if len(differing) == 0 {
		return ""
	}
	return fmt.Sprintf("gate test: %s runs with env values that differ from this session's environment: %s; "+
		"a result of %s reflects the tier's values, not the session's; "+
		"way forward: read the result under those values, or change tiers.%s.env with \"lym config gate\" from the prime",
		tier, strings.Join(differing, ", "), tier, tier)
}

// shortageMarkers are lowercase fragments of the errors a process or thread creation prints.
// They appear when the user's task limit or the machine's process table is momentarily exhausted:
// Go's fork/exec and thread-creation EAGAIN and a shell's failed fork.
var shortageMarkers = []string{"resource temporarily unavailable", "failed to create new os thread", "cannot fork"}

// resourceShortage returns the first of shortageMarkers that log holds, matched without case.
// It returns "" when log holds none.
func resourceShortage(log []byte) string {
	lower := bytes.ToLower(log)
	for _, marker := range shortageMarkers {
		if bytes.Contains(lower, []byte(marker)) {
			return marker
		}
	}
	return ""
}

// failedOnShortage returns the shortage marker of a tier run that failed with no failing test.
// It returns "" for a run that timed out or hit a NuGet restore error, and for any other result.
// A run the process cap or a memory guard stopped is among those:
// its shortage is the runaway's own, or its restore's missing package.
// A rerun on the same machine would only repeat either.
// A failing test says something about the code under test, whatever else the log names.
func failedOnShortage(result tierResult) string {
	if result.refusal != "" || result.buildFailed || result.record.ExitCode == 0 || result.record.TimedOut || result.processCapped || result.memoryStopped || nugetRestoreError(result.log) != "" {
		return ""
	}
	if result.record.Failed > 0 || len(result.record.Failures) > 0 {
		return ""
	}
	return resourceShortage(result.log)
}

// runnerCrash returns the name of the crash signal that ended a tier run with no failing test.
// It reads the signal from an exit code of 128 plus the signal's number, as a shell reports it.
// It returns "" for any other result.
// A refusal, a blocked or timed-out run and a run with a failing test are no crash:
// each says something about the code under test, or none ran.
func runnerCrash(result tierResult) string {
	if result.refusal != "" || result.buildFailed || result.record.TimedOut || result.record.Failed > 0 || len(result.record.Failures) > 0 {
		return ""
	}
	return crashSignalOf(result.record.ExitCode)
}

// stoppedOnSlicePressure reports whether a tier run that ran and did not time out ended on slice-pressure kills alone.
func stoppedOnSlicePressure(result tierResult) bool {
	return result.refusal == "" && !result.buildFailed && !result.record.TimedOut && result.slicePressure
}

// retryTier runs attempt, the tier named tier, and returns its result.
// It reruns the tier after delay if the run failed on a shortage, or crashed its test runner, with no failing test.
// It does so too if the memory guard stopped the run for a memory limit other load filled.
// None of them judges the code under test.
// The record of every attempt stopped so, the first or the rerun, carries MemoryPressure.
// The line announcing the rerun goes to stderr and opens the rerun's log.
// Once the delay has passed, recordFirst gets the first run's result,
// so its record stays on file beside the rerun's, which is marked Rerun.
// A rerun that fails on a shortage again carries its marker in shortage,
// and a rerun that crashes after a first run that crashed carries its signal in crash and its record's RunnerCrash.
// A rerun that the guard stops so after a first run it stopped so carries pressureStop.
// A rerun that crashes after a first run that failed on a shortage carries no crash:
// only one of the two runs crashed.
// A ctx cancelled before or during the delay returns the first result.
func retryTier(ctx context.Context, stderr io.Writer, tier string, delay time.Duration, attempt func() tierResult, recordFirst func(tierResult)) tierResult {
	result := attempt()
	result.record.MemoryPressure = stoppedOnSlicePressure(result)
	marker := failedOnShortage(result)
	signal := ""
	if marker == "" {
		signal = runnerCrash(result)
	}
	pressured := marker == "" && signal == "" && stoppedOnSlicePressure(result)
	if (marker == "" && signal == "" && !pressured) || ctx.Err() != nil {
		return result
	}
	cause := fmt.Sprintf("failed on a resource shortage (%q in its output), an environment error a rerun clears", marker)
	if signal != "" {
		cause = fmt.Sprintf("crashed its test runner (exit %d, %s) with no failing test, which judges no code", result.record.ExitCode, signal)
		result.record.RunnerCrash = signal
	}
	if pressured {
		cause = "had a test binary killed by the memory guard for a memory limit other load filled, which judges no code"
	}
	line := fmt.Sprintf("gate test: %s %s; running it once more in %s", tier, cause, delay)
	printLine(stderr, line)
	logger.Warn("gate test: rerunning a tier that failed on its environment", "tier", tier, "marker", marker, "signal", signal, "delay", delay)
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return result
	case <-timer.C:
	}
	recordFirst(result)
	retried := attempt()
	markRerun(&retried, line, signal, pressured)
	return retried
}

// runInvocations prebuilds `lym` when the tier asks and a test the run executes may use it.
// It then runs each invocation of run in order under ctx, stopping at the first non-zero exit.
// env is the call's environment before the tier's own env is added.
// Under a scope kind that reads Go test files, a command holding {test_targets} first narrows each invocation's targets.
// It keeps the packages holding a test of the tier.
// It runs those whose tests belong to one covered tier that keeps its test results under that tier's command.
// An invocation whose every package would go to covered tiers runs unsplit under the tier's own command.
// An invocation with no package holding a test the run executes runs no command.
// A line on request.stderr says so.
// While a command runs, the process cap watches every process carrying env's run marker, when env sets one,
// and the memory guard watches its test binaries, when the request turns it on.
// A tier with memory_mb runs each command under that cap, refusing one it cannot start under it.
// A kill at that cap, or at the session's cap a tier without one keeps, is among the stops.
// It refuses a call whose own args hold a word that sets the results file, since the gate owns those words.
// After each passing `vstest` invocation that reported no test, it hands notice the line naming it.
// A failed run whose prebuilt binary is gone once its commands end hands notice the line saying so.
// quiet hears of a command that prints nothing for a while.
// It returns that exit code, the commands it rendered, what the guards stopped,
// and a refusal when a command could not be run at all.
func runInvocations(ctx context.Context, run tierRun, counter counter, env []string, request testRequest, quiet gaterun.QuietWatch, notice func(string)) (exit int, commands []string, stops gaterun.Stops, refusal string) {
	if len(run.invocations) == 0 {
		return 0, nil, gaterun.Stops{}, ""
	}
	if refusal := resultsArgsRefusal(run.number, run.tier, run.args); refusal != "" {
		return 0, nil, gaterun.Stops{}, refusal
	}
	if needsPrebuiltLym(run, request) {
		bin, cleanup, err := gaterun.PrebuildLym(ctx, lymBuild(run, request))
		if err != nil {
			if ctx.Err() != nil {
				return 1, nil, gaterun.Stops{}, ""
			}
			return 0, nil, gaterun.Stops{}, fmt.Sprintf("gate test: cannot build lym for the tier: %v; way forward: fix the build, then re-run the same command", err)
		}
		defer cleanup()
		if bin != "" {
			env = append(slices.Clone(env), gateslot.PrebuiltLymEnv+"="+bin)
			defer func() {
				if line := gaterun.LostPrebuiltLine(tierName(run.number), bin); exit != 0 && line != "" {
					notice(line)
				}
			}()
		}
	}

	commandEnv := tierCommandEnv(run, env, request)
	cached := cachedCoveredTiers(run, request)
	guards := gaterun.Guards{
		PipeWaitDelay: request.pipeWaitDelay, Niceness: request.niceness, SamplePeriod: request.samplePeriod,
		BusyQuit: request.busyQuit, Watching: request.watching,
		MemoryQuit: request.memoryQuit, MemoryGuarding: request.memoryGuarding,
		Stderr: request.stderr, ProcessCap: request.processCapFor, MemoryGuard: request.memoryGuardFor, Quiet: quiet,
	}
	for _, invocation := range run.invocations {
		dir := resolveRunDir(request.root, invocation.dir)
		for _, step := range invocationSteps(ctx, run, invocation, dir, cached, env, commandEnv, request) {
			command, stepExit, stepStops, stepRefusal := runCommandStep(ctx, run, step, invocation, dir, counter, guards, request, notice)
			if command != "" {
				commands = append(commands, command)
			}
			if stepRefusal != "" {
				return 0, commands, gaterun.Stops{}, stepRefusal
			}
			if stepExit != 0 || ctx.Err() != nil || stepStops.Stopped() {
				return stepExit, commands, stepStops, ""
			}
		}
	}
	return 0, commands, gaterun.Stops{}, ""
}

// runCommandStep renders the command of step for invocation inv of run and runs it in dir under ctx, into counter.
// It returns the rendered command, empty when it could not be rendered, its exit code, what the guards stopped,
// and a refusal when the command could not be run at all.
// After a passing `vstest` command that reported no test, it hands notice the line naming it.
func runCommandStep(ctx context.Context, run tierRun, step commandStep, inv invocation, dir string, counter counter, guards gaterun.Guards, request testRequest, notice func(string)) (command string, exit int, stops gaterun.Stops, refusal string) {
	results, args := startInvocationResults(run, counter, inv.share)
	resultsFile, err := quoteAll([]string{results.path})
	if err == nil {
		command, err = renderTierCommand(step.number, step.tier, step.targets, step.testTargets, inv.terms, gateShellText{resultsFile: resultsFile[0]}, args)
	}
	if err != nil {
		results.discard()
		return "", 0, gaterun.Stops{}, err.Error()
	}
	discoveredBefore := counter.Counts().discovered

	outcome := gaterun.RunCommand(ctx, gaterun.Command{
		Tier: tierName(run.number), Line: command, Dir: dir, Env: step.env, Output: counter,
		MemoryLimit: run.tier.MemoryLimit(), MemoryMB: run.tier.MemoryMB,
		SessionCapKey: configengine.KeyName(reedengine.ConfigSpec().Name, reedengine.PaneMemoryMaxKey),
	}, guards)
	stops = outcome.Stops
	runErr := outcome.WaitErr
	exit = gaterun.TierExitCode(runErr)
	logger.Info("gate test: tier command ended", "tier", tierName(run.number), "exit", exit, "error", runErr, "memory_cap_kill", outcome.CapKilled, "session_cap_kill", outcome.CarriedCapKilled)
	exit = results.finish(counter, exit)
	if errors.Is(runErr, proc.ErrMemoryCap) && ctx.Err() == nil {
		if run.tier.MemoryMB == 0 {
			return command, 0, gaterun.Stops{}, gaterun.ScopeStartRefusal("the command of "+tierName(run.number), dir, runErr)
		}
		return command, 0, gaterun.Stops{}, gaterun.TierMemoryCapRefusal(tierName(run.number), run.tier.MemoryMB, dir, runErr)
	}
	if !outcome.Started && ctx.Err() == nil {
		return command, 0, gaterun.Stops{}, fmt.Sprintf("gate test: could not start the shell for %s in %s: %v; way forward: make the tier's dir an existing directory and put the platform shell on PATH, then re-run the same command", tierName(run.number), dir, runErr)
	}
	if exit != 0 || ctx.Err() != nil || stops.Stopped() {
		return command, exit, stops, ""
	}
	if line := noTestNotice(run, inv, dir, counter.Counts().discovered-discoveredBefore); line != "" {
		notice(line)
	}
	return command, 0, gaterun.Stops{}, ""
}

// noTestNotice returns the line of a passing invocation of a kind that names one with no test, or "" for any other.
// discovered and dir are the invocation's reported test count and its run directory.
// A test project that sets IsTestProject false unless an MSBuild property is passed builds and exits 0 this way,
// so the line names the project, the class filter the scope gave it, and how to run its tests by hand.
// The line reads only the invocation's total, so it names no MSBuild property.
// It sees no skip inside an invocation that ran some test.
// The hand run is offered only while the hub's `gate.refuse_raw` does not list `dotnet test`.
// A run whose args carry a test filter gets a line about the filter instead.
func noTestNotice(run tierRun, inv invocation, dir string, discovered int) string {
	if !run.tier.NamesEmptyInvocation() || discovered > 0 {
		return ""
	}
	project := dir
	if len(inv.targets) > 0 {
		project = strings.Join(inv.targets, " ")
	}
	classes := ""
	if len(inv.terms) > 0 {
		classes = " under the class filter " + strings.Join(inv.terms, "|")
	}
	if holdsCallerFilter(run.args) {
		return filteredNoTestNotice(run, project, classes)
	}
	return fmt.Sprintf("gate test: %s ran no test of %s%s: dotnet test exited 0 and reported no test, as a test project does that sets IsTestProject false unless an MSBuild property is passed, so the gate's pass covers none of its tests; the gate reads only the invocation's total, so it names no property and sees no skip inside an invocation that ran some test; way forward: when those tests must run and the hub's %s does not list dotnet test, run them by hand with dotnet test <project> -p:<property>=true, the property its project file's IsTestProject condition names, and check that the run's summary line reports them; otherwise report the skipped tests to your parent", tierName(run.number), project, classes, keyName(refuseRawKey))
}

// filteredNoTestNotice returns the line of a passing `vstest` invocation of project that reported no test.
// It covers the case where the call's own words carried a test filter.
// classes is the clause naming the scope's class filter, empty when it set none.
// The filter most likely names a test of a tier the call does not run,
// so the line names the declared tiers of run.otherTiers and the call that runs the test through its own tier.
func filteredNoTestNotice(run tierRun, project, classes string) string {
	tier := tierName(run.number)
	others := "the hub declares no tier besides those this call runs"
	wayForward := "check that the filter selects a test of the project, then re-run the same command"
	if len(run.otherTiers) > 0 {
		others = fmt.Sprintf("the hub also declares %s, which this call does not run, and the test may belong to one of them", tierNames(run.otherTiers))
		wayForward = "run the test through the tier that holds it, with lym gate test --tier <N> <its package or test project> -- <args> and the same words after \"--\""
	}
	return fmt.Sprintf("gate test: %s ran no test of %s%s: dotnet test exited 0 and no test of %s matched the filter among the words after \"--\"; %s; way forward: %s",
		tier, project, classes, project, others, wayForward)
}

// tierTestTargets returns the packages of targets in the module at moduleDir that hold a test run's tier executes.
// The tiers counted are run's own and those it covers.
// A target that names no directory, such as an import path, is kept.
// It returns targets unnarrowed when their packages cannot be listed or the narrowed list exceeds the command budget:
// the narrowing only saves time, so a failure around it runs every target.
func tierTestTargets(ctx context.Context, goBinary, moduleDir string, run tierRun, targets, env []string) []string {
	packages, err := expandPackages(ctx, goBinary, moduleDir, run.tier, targets, env)
	if err != nil {
		logger.Warn("gate test: could not list the packages to keep those with a test of the tier; every target runs", "tier", tierName(run.number), "dir", moduleDir, "cause", err)
		return targets
	}
	tiers := append([]int{run.number}, run.tier.Covers...)
	kept := slices.DeleteFunc(packages, func(pkg string) bool {
		return strings.HasPrefix(pkg, ".") && !impactset.HoldsTierTest(filepath.Join(moduleDir, filepath.FromSlash(pkg)), tiers)
	})
	if len(strings.Join(kept, " ")) > greenCommandBudget {
		logger.Info("gate test: the packages with a test of the tier exceed the command budget; every target runs", "tier", tierName(run.number), "packages", len(kept))
		return targets
	}
	return kept
}

// guardStepRun returns the guard step of one tier group for the module at moduleDir.
// The step runs the command of the tier numbered number, with the guard packages of guards as {targets}.
// Its {args} are the call's own words followed by `-run '^(<names>)$'`.
func guardStepRun(cfg gateslot.Config, moduleDir string, number int, guards map[string][]string, request testRequest) (tierRun, error) {
	tier, err := cfg.Tier(number)
	if err != nil {
		return tierRun{}, fmt.Errorf("gate test: %w", err)
	}
	packages, args := gatecore.GuardStepArgs(guards, request.args)
	return tierRun{
		number:      number,
		tier:        tier,
		scopeForm:   scopeGuard,
		invocations: []invocation{{dir: moduleDir, targets: packages}},
		args:        args,
		guardStep:   true,
	}, nil
}

// resolveRunDir returns dir as an absolute path: itself when absolute, else joined to root.
func resolveRunDir(root, dir string) string {
	if filepath.IsAbs(dir) {
		return dir
	}
	return filepath.Join(root, dir)
}

// printLine writes line and a newline to w, doing nothing for a nil w.
func printLine(w io.Writer, line string) {
	if w == nil {
		return
	}
	if _, err := io.WriteString(w, line+"\n"); err != nil {
		logger.Warn("gate test: could not write a line to stderr", "cause", err)
	}
}
