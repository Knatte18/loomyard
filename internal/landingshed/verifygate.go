// verifygate.go holds the clean-tree and verify gate checks the landing producers run around their parent merge-in.
// It adapts internal/verifytree, which owns the clean-tree check, the verified-tree record and the run.
// A dirty tree or a failing verify is a Stuck reason, so nothing leaves the worktree uncommitted or unverified.

package landingshed

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// dirtyPathsShown caps how many dirty paths a Stuck reason names.
const dirtyPathsShown = 10

// verifyGate holds the told values of one gate.
// The dirty, verify and now fields are in-package seams tests replace with fakes,
// so unit tests never spawn git or a shell and the mark's start time is fixed.
// A nil dirty seam skips the clean-tree check, and a nil command skips the landing verify.
// A nil baseCommand names no base command, and a nil waitMark marks nothing.
type verifyGate struct {
	// key is the gate key of the row the gate belongs to: the key command renders and the kind a failure record carries.
	key string
	// command renders the call of a gate key, and baseCommand the call whose record entry every pass keeps.
	command     func(gateKey string) (string, error)
	baseCommand func() (string, error)
	// tiers lists the tier numbers of a named gate key;
	// a failure record takes the highest of them for a log that names no failing tier.
	tiers    func(gate string) ([]int, error)
	waitMark func(label string, start time.Time) error
	// hold is the told pause hold the verifies run under; nil holds nothing.
	hold   *verifytree.PauseHold
	paths  verifytree.Paths
	dirty  func(worktree string) ([]string, error)
	verify func(ctx context.Context, p verifytree.Paths, site verifytree.Site, command string) (verifytree.Result, error)
	now    func() time.Time
	// recorder is set by the landing producers: nil leaves a failed verify unrecorded.
	recorder *failureRecorder
	// onFlakyPass, when set, makes check run a failure of test runs once more on the same head before judging it.
	// It gets each failure that rerun did not repeat; nil runs no rerun.
	onFlakyPass func(flakyPass)
	// onRerun, when set, gets what the first run failed before such a rerun starts.
	// A rerun that fails again may report only part of it.
	onRerun func(gateFailures)
	// tier0Base, when set, narrows tier0 of the gate key's call to the diff from that commit.
	// The narrowed call is built through gateslot.Tier0BaseCall.
	tier0Base string
	// runsWhole reports whether the named gate key has scope all; nil reports no key as such.
	runsWhole func(gateKey string) (bool, error)
}

// gateFailures is what a gate's first run failed, for a gate that then ran its failed tests once more.
// The zero value names no failure.
type gateFailures struct {
	// tests are the failed tests of the first run's report, a package to run whole included.
	tests []gateslot.FailedTest
	// overBudget reports whether that run also found test packages over their time budget, cost baseline or test count.
	overBudget bool
}

// flakyPass is a failed verify that passed when run once more on the same head.
type flakyPass struct {
	// failures name the first run's failures, each opened by its run's label, such as `tier0 example.com/m/a TestA`.
	failures []string
	// log is the first run's verify log.
	log string
}

// failureRecorder holds what the gate needs to write the landing failure record.
// mergeCommit is set by the producer after its merge-in and read when a verify fails.
type failureRecorder struct {
	failingTests func(log string) []verifytree.FailedTest
	// traceFailure traces the log to the plan; nil traces nothing.
	traceFailure func(log, head string) (verifytree.FailureTrace, error)
	head         func() (string, error)
	mergeCommit  string
}

// recordFailure writes the landing failure record for a verify of the row's gate key that ended in result.
// The record's kind is that key, and its tier is the first failing tier the log's summary lines name;
// a log without one, such as a refusal before the first tier, takes the highest tier of the key.
// A result that is not a failed run writes none.
// Nor does a timeout, an unjudged run, a budget-only run or a shell that could not start.
// Those results name no failing test a fixer could mend.
// A gate told a recorder that writes no record removes the one an earlier failed verify left,
// so that record is never read as this verify's failure.
// It reports whether it wrote the record.
// A failed read of the gate's tiers or a failed write is logged and reported as false.
func (g verifyGate) recordFailure(result verifytree.Result) bool {
	if g.recorder == nil {
		return false
	}
	if g.writeFailure(result) {
		return true
	}
	g.clearFailure()
	return false
}

// writeFailure writes the landing failure record recordFailure describes for result, and reports whether it did.
func (g verifyGate) writeFailure(result verifytree.Result) bool {
	kind := verifytree.FailureKind(g.key)
	if result.Status != verifytree.StatusFailed || result.TimedOut || result.Unjudged() || result.BudgetOnly() || result.ExitCode < 0 {
		return false
	}
	failure := verifytree.LandingFailure{
		Kind:        kind,
		LogPath:     result.Log,
		MergeCommit: g.recorder.mergeCommit,
		WrittenAt:   g.now().UTC().Format(time.RFC3339),
	}
	if g.recorder.head != nil {
		head, err := g.recorder.head()
		if err != nil {
			logger.Warn("landingshed: could not read HEAD for the landing failure record", "cause", err)
		}
		failure.Head = head
	}
	var log string
	content, readErr := os.ReadFile(result.Log)
	if readErr == nil {
		log = string(content)
	}
	failedTier, build, tierFound := gateslot.FailedTier(log)
	failure.Build = tierFound && build
	if readErr == nil && !failure.Build && g.recorder.failingTests != nil {
		failure.Tests = g.recorder.failingTests(log)
	}
	if g.recorder.traceFailure != nil && log != "" && failure.Head != "" {
		trace, err := g.recorder.traceFailure(log, failure.Head)
		if err != nil {
			logger.Warn("landingshed: could not trace the failed verify to the plan", "kind", kind, "cause", err)
		} else {
			failure.Cards = trace.Cards
			failure.LaterRange = trace.LaterRange
			failure.Untraced = trace.Untraced
		}
	}
	if tierFound {
		failure.Tier = failedTier
	} else {
		list, err := g.tiers(g.key)
		if err != nil || len(list) == 0 {
			logger.Warn("landingshed: could not read the gate's tiers for the landing failure record", "gate", g.key, "tiers", len(list), "cause", err)
			return false
		}
		failure.Tier = slices.Max(list)
	}
	if err := verifytree.WriteLandingFailure(g.paths, failure); err != nil {
		logger.Warn("landingshed: could not write the landing failure record", "kind", kind, "cause", err)
		return false
	}
	return true
}

// clearFailure removes the landing failure record of an earlier failed verify.
// It does nothing for a gate with no recorder, and a removal failure is logged.
func (g verifyGate) clearFailure() {
	if g.recorder == nil {
		return
	}
	if err := verifytree.RemoveLandingFailure(g.paths); err != nil {
		logger.Warn("landingshed: could not remove the landing failure record", "cause", err)
	}
}

// newLandingGate builds the verify gate of a landing row from deps, with the recorder that writes its failure record.
func newLandingGate(deps Deps) verifyGate {
	gate := newVerifyGate(deps)
	gate.recorder = &failureRecorder{failingTests: deps.FailingTests, traceFailure: deps.TraceFailure, head: deps.TaskHead}
	return gate
}

// newBatchGate builds the gate of a batch's chain commit from deps.
// It writes no failure record, so a failure of the chain is never read as the run's own.
func newBatchGate(deps Deps) verifyGate {
	return newVerifyGate(deps)
}

// newVerifyGate copies the gate's told values from deps and wires the real verifytree functions.
func newVerifyGate(deps Deps) verifyGate {
	paths := verifytree.NewPaths(deps.WorktreeRoot, deps.VerifyDir)
	return verifyGate{
		key:         deps.GateKey,
		command:     deps.VerifyCommand,
		baseCommand: deps.BaseCommand,
		tiers:       deps.GateTiers,
		waitMark:    deps.VerifyWaitMark,
		hold:        deps.VerifyHold,
		paths:       paths,
		dirty:       verifytree.DirtyPaths,
		now:         time.Now,
		verify: func(ctx context.Context, p verifytree.Paths, site verifytree.Site, command string) (verifytree.Result, error) {
			return verifytree.Verify(ctx, p, site, command)
		},
		runsWhole: deps.GateRunsWhole,
	}
}

// keyRunsWhole reports whether the gate's own key has scope all, the one scope the diff form narrows.
// A gate told no lookup reports false, and so does a lookup that fails, which it logs for producer.
func (g verifyGate) keyRunsWhole(producer string) bool {
	if g.runsWhole == nil {
		return false
	}
	whole, err := g.runsWhole(g.key)
	if err != nil {
		logger.Warn("landingshed: could not read the gate key's scope, so the gate runs its call as it is", "producer", producer, "gate", g.key, "cause", err)
		return false
	}
	if !whole {
		logger.Info("landingshed: the gate key's scope is not all, so the gate runs its call as it is", "producer", producer, "gate", g.key)
	}
	return whole
}

// markWait sets the driver strand's pane mark to label, started now, and clears it when label is empty.
// A failure is logged and changes nothing else: the mark is display only.
func (g verifyGate) markWait(label string) {
	if g.waitMark == nil {
		return
	}
	var start time.Time
	if label != "" {
		start = g.now()
	}
	if err := g.waitMark(label, start); err != nil {
		logger.Warn("landingshed: could not set the verify wait mark", "label", label, "cause", err)
	}
}

// clean checks that the task worktree has no uncommitted changes at point, a phrase such as "before the merge-in".
//
// It returns a non-empty Stuck reason naming the dirty paths, or a non-nil error when git cannot report the status.
// It returns ("", nil) when the tree is clean.
func (g verifyGate) clean(producer, point string) (string, error) {
	paths, err := g.dirtyPaths(producer, point)
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return dirtyReason(point, paths), nil
}

// dirtyPaths returns the task worktree's uncommitted or untracked paths at point.
// It returns none for a gate told no dirty check, and a non-nil error when git cannot report the status.
func (g verifyGate) dirtyPaths(producer, point string) ([]string, error) {
	if g.dirty == nil {
		return nil, nil
	}
	paths, err := g.dirty(g.paths.Worktree)
	if err != nil {
		return nil, fmt.Errorf("landingshed: %s: check the worktree is clean %s: %w", producer, point, err)
	}
	return paths, nil
}

// dirtyWayForward ends every dirty-tree reason with what the operator does about it.
const dirtyWayForward = "; commit or remove them on the task branch, then resume"

// dirtyReason is the Stuck reason for a dirty tree found at point.
func dirtyReason(point string, paths []string) string {
	return fmt.Sprintf("the task worktree has uncommitted changes %s: %s%s", point, listShown(paths), dirtyWayForward)
}

// listShown names the first `dirtyPathsShown` of items, comma-separated, and counts the rest.
func listShown(items []string) string {
	shown := items
	if len(shown) > dirtyPathsShown {
		shown = shown[:dirtyPathsShown]
	}
	list := strings.Join(shown, ", ")
	if more := len(items) - len(shown); more > 0 {
		list = fmt.Sprintf("%s and %d more", list, more)
	}
	return list
}

// gateCall reads the call of the row's gate key for producer, and the verify site it runs at.
// The call runs with tier0 over the diff from tier0Base when the gate is told one.
// The site's base command, when the gate is told one, is the command whose record entry every pass keeps.
// ok is false when no command is wired, and when the source carries none for the key;
// the latter logs skipped as a warning, with the producer and fields.
func (g verifyGate) gateCall(producer, skipped string, fields ...any) (command string, site verifytree.Site, ok bool, err error) {
	if g.command == nil {
		return "", verifytree.Site{}, false, nil
	}
	if command, err = g.command(g.key); err != nil {
		return "", verifytree.Site{}, false, fmt.Errorf("landingshed: %s: read gate command: %w", producer, err)
	}
	if command == "" {
		logger.Warn(skipped, append([]any{"producer", producer}, fields...)...)
		return "", verifytree.Site{}, false, nil
	}
	if g.tier0Base != "" {
		command = gateslot.Tier0BaseCall(command, g.tier0Base)
	}
	site = verifytree.Site{Label: producer, Hold: g.hold}
	if g.baseCommand != nil {
		if site.BaseCommand, err = g.baseCommand(); err != nil {
			return "", verifytree.Site{}, false, fmt.Errorf("landingshed: %s: read base command: %w", producer, err)
		}
	}
	return command, site, true, nil
}

// runMarked runs command at site with the driver strand's pane mark showing the verify of producer.
// It clears the mark once the verify ends.
func (g verifyGate) runMarked(ctx context.Context, producer string, site verifytree.Site, command string) (verifytree.Result, error) {
	g.markWait("verify " + producer)
	result, err := g.verify(ctx, g.paths, site, command)
	g.markWait("")
	return result, err
}

// checkResult runs the call of the row's gate key for producer after a merge of parentBranch.
// It returns the verify result it judged beside its verdict, zero when no command ran.
// verifytree skips the run when its record already names the tree and the command,
// so the verify runs exactly when the tree differs from the last verified one:
// after a resolved conflict, after new parent commits and after a crash between a merge and its verify.
// The base command is the site's BaseCommand, so a pass keeps the entry the next round diffs from.
//
// It returns a non-empty Stuck reason naming the gate when the call fails or the tree is dirty.
// It returns a non-nil error for an infrastructure fault or a cancellation.
// It returns ("", false, nil) when the producer may proceed.
// halting is set when the failed call's result is unjudged.
// That is a runner crash, a memory pressure stop, a gate config refusal, a lost prebuilt binary or a farm fault.
// It is also set for a budget-only result, whose only failures are test packages over time budget, cost or test count.
// The reason is then a halt reason opening with `LandingStopPrefix`,
// and the producer halts with it instead of spawning a fixer.
// A pass, and a skip over a tree already recorded as passed, remove a landing failure record an earlier failed call left.
// A gate told onFlakyPass runs a failure once more on the same head when its report lists tier and guard runs alone.
// It then judges the rerun's result in its place.
// A call that ran no test because its gate config did not load also runs once more, whatever the gate was told,
// and the rerun's result is judged in its place:
// the rerun starts on the current lym binary, which reads a config a newer build reconciled during the first call.
// A call whose run lost its prebuilt lym binary while its tests used it runs once more the same way:
// its tests failed on the missing binary whatever the code, and the rerun builds or holds a binary of its own.
// A rerun that refuses or loses its binary again halts the row as an unjudged result, so no fixer turn is spent on it.
func (g verifyGate) checkResult(ctx context.Context, producer, parentBranch string) (reason string, halting bool, result verifytree.Result, err error) {
	command, site, ok, err := g.gateCall(producer, "landingshed: post-merge verify skipped because no verify command is configured", "parentBranch", parentBranch)
	if !ok {
		return "", false, result, err
	}
	g.markWait("")
	result, err = g.runMarked(ctx, producer, site, command)
	if err != nil {
		return "", false, result, fmt.Errorf("landingshed: %s: %w", producer, err)
	}
	if result.Status == verifytree.StatusFailed && (result.ConfigRefused || result.PrebuiltLost) {
		logger.Warn("landingshed: the verify judged no code, as its gate config did not load or its prebuilt lym binary vanished; it runs once more before the row is judged", "producer", producer, "detail", result.Detail, "log", result.Log)
		if result, err = g.runMarked(ctx, producer, site, command); err != nil {
			return "", false, result, fmt.Errorf("landingshed: %s: %w", producer, err)
		}
	}
	if g.onFlakyPass != nil {
		if result, err = g.rerunTestFailure(ctx, producer, site, result); err != nil {
			return "", false, result, fmt.Errorf("landingshed: %s: %w", producer, err)
		}
	}
	g.recordFailure(result)
	reason, err = g.verdict(result, "landing gate", producer, parentBranch)
	if reason == "" && err == nil {
		g.clearFailure()
	}
	return reason, result.Status == verifytree.StatusFailed && (result.Unjudged() || result.BudgetOnly()), result, err
}

// rerunTestFailure runs the failed tests of the failed verify first once more on the same head.
// It returns the result the gate judges.
// A test can fail on a race with another test, so only a failure whose report lists tier and guard runs alone is rerun.
// A timeout, an unjudged run, a budget-only run and a shell that could not start come back as they are.
// So do a build, vet or lint failure and a log with no report.
// So does a package that failed outside any test, unless its only failure there is a process its tests left running.
// The rerun runs the report's failed tests alone, and each such package whole.
// A report whose failures cannot be run that way, such as one naming a test that is not Go, comes back as it is:
// a test failure never runs the whole verify again on the same head.
// A rerun that passes hands first's failures to onFlakyPass and returns the pass.
// When first also carries budget findings, it returns first's budget findings alone on first's log instead, which halts.
// Any other rerun result comes back, so a failure the rerun repeats is judged on the rerun's log.
func (g verifyGate) rerunTestFailure(ctx context.Context, producer string, site verifytree.Site, first verifytree.Result) (verifytree.Result, error) {
	if first.Status != verifytree.StatusFailed || first.TimedOut || first.Unjudged() || first.BudgetOnly() || first.ExitCode < 0 || first.Log == "" {
		return first, nil
	}
	content, err := os.ReadFile(first.Log)
	if err != nil {
		logger.Warn("landingshed: could not read the failed verify's log, so the verify does not run again", "producer", producer, "log", first.Log, "cause", err)
		return first, nil
	}
	failures, testRuns := gateslot.TierRunFailures(string(content))
	if !testRuns {
		return first, nil
	}
	rerun, tests, named := failedTestsRun(producer, string(content))
	if !named {
		logger.Info("landingshed: the verify's failed tests cannot run alone, so it is judged without a rerun", "producer", producer, "failures", strings.Join(failures, "; "), "log", first.Log)
		return first, nil
	}
	if g.onRerun != nil {
		g.onRerun(gateFailures{tests: tests, overBudget: first.BudgetFindings != ""})
	}
	logger.Warn("landingshed: the verify failed in its test runs; its failed tests run once more on the same head before any fixer", "producer", producer, "failures", strings.Join(failures, "; "), "log", first.Log, "rerun", rerun)
	second, err := g.runMarked(ctx, producer, site, rerun)
	if err != nil {
		return verifytree.Result{}, err
	}
	if second.Status == verifytree.StatusPassed || second.Status == verifytree.StatusSkipped {
		logger.Warn("landingshed: the failed verify passed when run once more on the same head, so its failures are flaky", "producer", producer, "failures", strings.Join(failures, "; "), "log", first.Log)
		g.onFlakyPass(flakyPass{failures: failures, log: first.Log})
		if first.BudgetFindings == "" {
			return second, nil
		}
		logger.Warn("landingshed: the verify's other failures passed when run once more, so its budget findings stand alone and the row halts", "producer", producer, "packages", first.BudgetFindings, "log", first.Log)
		return first.CarriedBudget(), nil
	}
	return second, nil
}

// failedTestsRun returns the call that runs the failed tests the failure report in log names alone,
// and each package whose only failure is a process its tests left running whole.
// It also returns those failed tests, and reports false when the report names any other failure.
// It also reports false when the call cannot be rendered, and logs that for producer.
func failedTestsRun(producer, log string) (call string, tests []gateslot.FailedTest, ok bool) {
	tests, named := gateslot.RerunTargets(log)
	if !named {
		return "", nil, false
	}
	call, err := gateslot.FailedTestsCall(runtime.GOOS, tests)
	if err != nil {
		logger.Warn("landingshed: cannot render the run of the failed tests alone", "producer", producer, "cause", err)
		return "", nil, false
	}
	return call, tests, true
}

// testsProbe is a run of the failed tests of a failed verify alone.
// The zero value is no probe.
type testsProbe struct {
	// call is the command that runs tests.
	call string
	// tests are the named tests call runs.
	tests []gateslot.FailedTest
	// coversGate reports whether a run of tests checks every failure of the gate the probe stands in for,
	// so a pass of call stands for a pass of that gate.
	coversGate bool
}

// failedTestsProbe returns the probe that runs the named failed tests of failed, a failed verify, alone.
// A bisection runs it on a prefix before the whole gate: a repeat of those failures fails the prefix.
// A pass passes the prefix only when the probe checks every failure firstRun names, budget findings included.
// firstRun is what the gate's first run failed when failed is a later run's result, and is zero otherwise.
// It returns no probe when failed has no readable log, or its failures cannot run alone as named tests.
// A package failed outside any test is not probed, since a run of it whole is no run of a named test.
func failedTestsProbe(producer string, failed verifytree.Result, firstRun gateFailures) testsProbe {
	if failed.Log == "" {
		return testsProbe{}
	}
	content, err := os.ReadFile(failed.Log)
	if err != nil {
		logger.Warn("landingshed: could not read the failed verify's log, so no probe of its failed tests runs", "producer", producer, "log", failed.Log, "cause", err)
		return testsProbe{}
	}
	call, tests, named := failedTestsRun(producer, string(content))
	if !named || slices.ContainsFunc(tests, func(test gateslot.FailedTest) bool { return test.Test == "" }) {
		return testsProbe{}
	}
	missed := slices.ContainsFunc(firstRun.tests, func(test gateslot.FailedTest) bool { return !slices.Contains(tests, test) })
	return testsProbe{call: call, tests: tests, coversGate: !missed && !firstRun.overBudget}
}

// repeatsFailure runs probe for producer at the site of the row's gate key.
// It returns the probe's result and reports whether the probe failed again:
// a judged failure whose report names at least one of the probed tests.
// A pass, a skip, a timeout, an unjudged or budget-only run and a shell that could not start report false.
// So does a failure whose log is unreadable or names none of the probed tests, such as a build failure.
// That failure is no repeat of the probed tests' failure.
// A gate told no command, which runs nothing, reports false too.
// It returns a non-nil error for an infrastructure fault or a cancellation.
func (g verifyGate) repeatsFailure(ctx context.Context, producer string, probe testsProbe) (verifytree.Result, bool, error) {
	_, site, ok, err := g.gateCall(producer, "landingshed: the probe of the failed tests skipped because no verify command is configured")
	if !ok {
		return verifytree.Result{}, false, err
	}
	result, err := g.runMarked(ctx, producer, site, probe.call)
	if err != nil {
		return result, false, fmt.Errorf("landingshed: %s: %w", producer, err)
	}
	if result.Status != verifytree.StatusFailed || result.TimedOut || result.Unjudged() || result.BudgetOnly() || result.ExitCode <= 0 {
		return result, false, nil
	}
	content, err := os.ReadFile(result.Log)
	if err != nil {
		logger.Warn("landingshed: could not read the probe's log, so its failure is no repeat", "producer", producer, "log", result.Log, "cause", err)
		return result, false, nil
	}
	failed, named := gateslot.RerunTargets(string(content))
	repeated := named && slices.ContainsFunc(failed, func(test gateslot.FailedTest) bool { return slices.Contains(probe.tests, test) })
	return result, repeated, nil
}

// checkHead runs the pr-review gate over the commits made in the task worktree while the review waits:
// the call of the row's gate key over the task head for producer.
// It reads the key's command and base command, and it marks the wait as verifying the producer while the call runs.
// It skips with a warning when no command is configured, and it writes no landing failure record.
//
// It returns the reason the gate refuses the head, written for whoever made the commit to act on in a new one.
// It returns an error for an infrastructure fault or a cancellation, and ("", false, nil) on a pass or a skip.
// A dirty result returns the dirty reason.
// halting is set when the failed call's result is unjudged.
// That is a runner crash, a memory pressure stop, a gate config refusal, a lost prebuilt binary or a farm fault.
// It is also set for a budget-only result, whose only failures are test packages over time budget, cost or test count.
// No commit of a fix mends any of them, so the reason is a halt reason opening with `LandingStopPrefix`.
// The caller halts the row with that reason as it stands.
func (g verifyGate) checkHead(ctx context.Context, producer string) (reason string, halting bool, err error) {
	command, site, ok, err := g.gateCall(producer, "landingshed: the pr-review gate skipped because no verify command is configured")
	if !ok {
		return "", false, err
	}
	g.markWait("")
	result, err := g.runMarked(ctx, producer, site, command)
	if err != nil {
		return "", false, fmt.Errorf("landingshed: %s: %w", producer, err)
	}
	switch result.Status {
	case verifytree.StatusPassed:
		logger.Info("landingshed: the pr-review gate passed", "producer", producer)
	case verifytree.StatusSkipped:
		logger.Info("landingshed: the pr-review gate skipped because the tree is already verified", "producer", producer, "tree", result.Tree)
	case verifytree.StatusDirty:
		return dirtyReason("when the pr-review gate was about to run", result.Dirty), false, nil
	case verifytree.StatusFailed:
		return g.headFailureReason(result), result.Unjudged() || result.BudgetOnly(), nil
	default:
		return "", false, fmt.Errorf("landingshed: %s: unknown pr-review gate status %q", producer, result.Status)
	}
	return "", false, nil
}

// headFailureReason is the reason a failed run of the pr-review gate gives:
// the failing tier or the build, the log and the instruction to fix it in a new commit.
// A timeout, an unjudged run, a budget-only run and a shell that could not start name no tier.
// None of them names a failing test.
// An unjudged run is a halt reason opening with `LandingStopPrefix`:
// no change to the code mends it, and there is no commit to make.
// A budget-only run is one too, naming the packages and the way forward.
// That is a merge of the parent branch for a package whose baseline's landing the branch lacks.
// Otherwise it is cutting their tests or stating a rise.
func (g verifyGate) headFailureReason(result verifytree.Result) string {
	switch {
	case result.TimedOut:
		return fmt.Sprintf("the pr-review gate timed out: %s; output: %s; fix the hanging test or build in a new commit", result.Detail, result.Log)
	case result.Unjudged():
		return fmt.Sprintf("%sthe pr-review gate's %s (%s), so no test judged the head and no change to the code mends it; output: %s; way forward: `lym loom resume`, which runs the gate again, and %s", LandingStopPrefix, result.UnjudgedStop(), result.Detail, result.Log, result.UnjudgedAdvice())
	case result.BudgetOnly():
		return fmt.Sprintf("%sthe pr-review gate's %s, so no fixer gets it; output: %s; way forward: %s", LandingStopPrefix, result.BudgetStop(), result.Log, result.BudgetAdvice())
	case result.ExitCode < 0:
		return fmt.Sprintf("the pr-review gate could not start: %s; output: %s", result.Detail, result.Log)
	}
	var log string
	if content, err := os.ReadFile(result.Log); err == nil {
		log = string(content)
	}
	if tier, build, found := gateslot.FailedTier(log); found {
		if build {
			return fmt.Sprintf("the pr-review gate build failed; output: %s; fix it in a new commit", result.Log)
		}
		return fmt.Sprintf("the pr-review gate failed at tier %d; output: %s; fix it in a new commit", tier, result.Log)
	}
	if g.tiers != nil {
		if list, err := g.tiers(g.key); err == nil && len(list) > 0 {
			return fmt.Sprintf("the pr-review gate failed at tier %d; output: %s; fix it in a new commit", slices.Max(list), result.Log)
		}
	}
	return fmt.Sprintf("the pr-review gate failed; output: %s; fix it in a new commit", result.Log)
}

// watchdogClause returns the clause a failed verify's reason carries when its log holds the CPU watchdog's line.
// It returns empty for an unreadable log or one without the line.
// The clause names the window and says the goroutine stacks are in the log.
// The clause also gives the way forward for a package that is CPU-bound but healthy.
func watchdogClause(logPath string) string {
	log, err := os.ReadFile(logPath)
	if err != nil {
		return ""
	}
	window, quit := gateslot.FindWatchdogQuit(string(log))
	if !quit {
		return ""
	}
	return fmt.Sprintf("; the gate test's CPU watchdog quit a test binary that kept a CPU core busy for %s, with its goroutine stacks in the log; if the package is CPU-bound but healthy, %s, then resume", window, gateslot.BusyQuitWayForward)
}

// verdict maps a verify result to the producer's decision, and `what` names the gate its messages report.
// It returns a non-empty Stuck reason for a dirty tree or a failed command.
// It returns an error for an unknown status, and ("", nil) when the producer may proceed.
// A failed command with an exit code ends its reason with the clause asking to fix forward on the task branch.
// After a CPU watchdog quit the reason names the window and the `gate.busy_quit_sec` way forward before that clause.
// An unjudged run is a halt reason opening with `LandingStopPrefix`.
// The reason names its runs and the way forward of resuming, which runs the gate again.
// A budget-only run is a halt reason opening with `LandingStopPrefix` too.
// It names the over-budget packages and the way forward.
// That is a merge of the parent branch for a package whose baseline's landing the branch lacks.
// Otherwise it is cutting their tests or stating a rise.
// That way forward closes with the goto to producer's row and the resume, which run the row's gate again.
func (g verifyGate) verdict(result verifytree.Result, what, producer, parentBranch string) (string, error) {
	switch result.Status {
	case verifytree.StatusPassed:
		logger.Info("landingshed: post-merge "+what+" passed", "producer", producer, "parentBranch", parentBranch)
	case verifytree.StatusSkipped:
		logger.Info("landingshed: post-merge "+what+" skipped because the tree is already verified", "producer", producer, "parentBranch", parentBranch, "tree", result.Tree)
	case verifytree.StatusDirty:
		return dirtyReason("when the "+what+" was about to run", result.Dirty), nil
	case verifytree.StatusFailed:
		if result.TimedOut && strings.HasPrefix(result.Detail, "gate build ") {
			return fmt.Sprintf("%s timed out after merging parent branch %q: %s; output: %s; fix the hanging build, such as a stalled restore or compile, on the task branch, or, for a build that is slow but healthy, rewrite the build whole from the prime with `lym config gate --set 'build={...}'`, carrying every key of the build and the raised %s, since a dotted key under the build writes an entry the loader refuses; a session that is not the prime reports status: FAILED and the orch runs it; then resume", what, parentBranch, result.Detail, result.Log, gateKeyName("build.timeout_min")), nil
		}
		if result.TimedOut {
			return fmt.Sprintf("%s timed out after merging parent branch %q: %s; output: %s; fix the hanging test on the task branch, or, for a tier that is slow but healthy, rewrite the tier whole from the prime with `lym config gate --set 'tiers.tier<N>={...}'`, carrying every key of the tier and the raised %s, since a dotted key under the tier writes an entry the loader refuses; a session that is not the prime reports status: FAILED and the orch runs it; then resume", what, parentBranch, result.Detail, result.Log, gateKeyName("tiers.tier<N>.timeout_min")), nil
		}
		if result.ExitCode < 0 {
			return fmt.Sprintf("%s could not start after merging parent branch %q: %s; output: %s", what, parentBranch, result.Detail, result.Log), nil
		}
		if result.Unjudged() {
			return fmt.Sprintf("%s%s's %s after merging parent branch %q (%s), so no test judged the code and no fixer runs; output: %s; way forward: `lym loom resume`, which runs the gate again, and %s", LandingStopPrefix, what, result.UnjudgedStop(), parentBranch, result.Detail, result.Log, result.UnjudgedAdvice()), nil
		}
		if result.BudgetOnly() {
			return fmt.Sprintf("%s%s's %s, after merging parent branch %q, so no rerun or fixer runs; output: %s; way forward: %s", LandingStopPrefix, what, result.BudgetStop(), parentBranch, result.Log, result.BudgetAdviceReturning("run "+gotoResumeStep(producer))), nil
		}
		watchdog := watchdogClause(result.Log)
		return fmt.Sprintf("%s failed after merging parent branch %q (exit code %d); output: %s%s; fix forward on the task branch, then resume", what, parentBranch, result.ExitCode, result.Log, watchdog), nil
	default:
		return "", fmt.Errorf("landingshed: %s: unknown %s status %q", producer, what, result.Status)
	}
	return "", nil
}

// gotoResumeStep renders the closing step that sends the run to row and resumes it there, from the task worktree.
// It carries no leading verb, so a caller prefixes "run " where the sentence needs one.
func gotoResumeStep(row string) string {
	return fmt.Sprintf(`"lym loom goto --to %s" and "lym loom resume" in the task worktree`, row)
}

// gateHaltKind returns the landing-halt kind of a failed verify result the row halts on with no fixer.
// Such a result judged no code:
// by a farm fault, a memory pressure stop, a gate config refusal, a runner crash or a lost binary.
// Or its only failures are test packages over their time budget, cost baseline or test count.
// It returns none for any other result.
func gateHaltKind(result verifytree.Result) HaltKind {
	switch {
	case result.FarmFault:
		return HaltNoFailingRun
	case result.MemoryPressure:
		return HaltMemoryPressure
	case result.ConfigRefused:
		return HaltConfigRefused
	case result.RunnerCrash:
		return HaltRunnerCrash
	case result.PrebuiltLost:
		return HaltPrebuiltLost
	case result.BudgetOnly():
		return HaltBudgetOnly
	}
	return ""
}
