// verifygate.go holds the clean-tree and verify gate checks run around a landing's parent merge-in.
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

// verifyFunc runs command at site over the worktree p names and returns how the verify ended.
type verifyFunc func(ctx context.Context, p verifytree.Paths, site verifytree.Site, command string) (verifytree.Result, error)

// verifyGate holds the told values of one gate.
// The dirty, verify and now fields are in-package seams for fakes.
// A nil dirty seam skips the clean-tree check, and a nil command skips the landing verify.
// A nil baseCommand names no base command.
type verifyGate struct {
	// key is the gate key of the row the gate belongs to: the key command renders and the kind a failure record carries.
	key string
	// command renders the call of a gate key, and baseCommand the call whose record entry every pass keeps.
	command     func(gateKey string) (string, error)
	baseCommand func() (string, error)
	// tiers lists the tier numbers of a named gate key;
	// a failure record takes the highest of them for a log that names no failing tier.
	tiers func(gate string) ([]int, error)
	// hold is the told pause hold the verifies run under; nil holds nothing.
	hold *verifytree.PauseHold
	// gateConfig is the told reader of the gate config the verifies run under; nil reads none.
	gateConfig func() (gateslot.Config, error)

	paths  verifytree.Paths
	dirty  func(worktree string) ([]string, error)
	verify verifyFunc
	now    func() time.Time
	// A nil recorder leaves a failed verify unrecorded.
	recorder *failureRecorder
	// onFlakyPass, when set, makes the gate run a failure of test runs once more on the same head before judging it.
	// It gets each failure that rerun did not repeat; nil runs no rerun.
	onFlakyPass func(flakyPass)
	// onRerun, when set, gets what the first run failed before such a rerun starts.
	// A rerun that fails again may report only part of it.
	onRerun func(gateFailures)
	// tier0Base, when set, narrows tier0 of the gate key's call to the diff from that commit.
	tier0Base string
	// runsWhole reports whether the named gate key has scope all; nil reports no key as such.
	runsWhole func(gateKey string) (bool, error)
}

// gateFailures is what a gate's first run failed, for a gate that then ran its failed tests once more.
// The zero value names no failure.
type gateFailures struct {
	// tests are the failed tests of the first run's report.
	// A package that failed only for a process its tests left running stands among them with no Test.
	tests []gateslot.FailedTest
	// unrun are the packages and targets that report left unrun, each with no Test.
	unrun []gateslot.FailedTest
	// overBudget reports whether that run also found test packages over their time budget, cost baseline or test count.
	overBudget bool
	// log is the first run's verify log.
	log string
}

// flakyPass is a failed verify that passed when run once more on the same head.
type flakyPass struct {
	// failures name the first run's failures, each opened by its run's label, such as `tier0 example.com/m/a TestA`.
	failures []string
	// log is the first run's verify log.
	log string
}

// failureRecorder holds what the gate needs to write the landing failure record.
// mergeCommit is set after the merge-in and read when a verify fails.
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
// Nor does a timeout, an unjudged run, a budget-only run or a shell that gave no exit code.
// Those results name no failing test a fixer could mend.
// A gate told a recorder that writes no record removes the one an earlier failed verify left,
// so that record is never read as this verify's failure.
// It reports whether it wrote the record.
// A failure to write it is only logged.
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

// writeFailure writes the landing failure record for a failed verify result, and reports whether it did.
// A timeout, an unjudged run, a budget-only run and a shell that gave no exit code write none.
func (g verifyGate) writeFailure(result verifytree.Result) bool {
	kind := verifytree.FailureKind(g.key)
	if result.Status != verifytree.StatusFailed || result.Verdict() != verifytree.VerdictFailed {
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

// newVerifyGate builds a gate from deps, with the real clean-tree check and verify.
func newVerifyGate(deps Deps) verifyGate {
	paths := verifytree.NewPaths(deps.WorktreeRoot, deps.VerifyDir)
	return verifyGate{
		key:         deps.GateKey,
		command:     deps.VerifyCommand,
		baseCommand: deps.BaseCommand,
		tiers:       deps.GateTiers,
		hold:        deps.VerifyHold,
		gateConfig:  deps.GateConfig,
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

// clean checks that the task worktree has no uncommitted changes at point, a phrase such as "before the merge-in".
//
// It returns a non-empty Stuck reason naming the dirty paths.
// It returns ("", nil) when the tree is clean.
func (g verifyGate) clean(producer, point string) (string, error) {
	paths, err := g.dirtyPaths(producer, point)
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return dirtyReason(point, paths), nil
}

// dirtyPaths returns the task worktree's uncommitted or untracked paths at point.
// It returns none for a gate told no dirty check.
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

// dirtyReason returns the Stuck reason for a dirty tree found at point.
func dirtyReason(point string, paths []string) string {
	return fmt.Sprintf("the task worktree has uncommitted changes %s: %s%s", point, listShown(paths), dirtyWayForward)
}

// listShown names as many of the first items as a Stuck reason shows, comma-separated, and counts the rest.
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
	site = verifytree.Site{Label: producer, Hold: g.hold, GateConfig: g.gateConfig}
	if g.baseCommand != nil {
		if site.BaseCommand, err = g.baseCommand(); err != nil {
			return "", verifytree.Site{}, false, fmt.Errorf("landingshed: %s: read base command: %w", producer, err)
		}
	}
	return command, site, true, nil
}

// runJudged runs command at site for producer, and returns the result to judge.
// A run that judged no code because its gate config did not load runs once more, and the rerun's result comes back.
// So does a run that lost its prebuilt lym binary while its tests used it:
// its tests failed on the missing binary whatever the code.
func (g verifyGate) runJudged(ctx context.Context, producer string, site verifytree.Site, command string) (verifytree.Result, error) {
	result, err := g.verify(ctx, g.paths, site, command)
	if err != nil || result.Cause != gateslot.CauseConfigRefused && result.Cause != gateslot.CausePrebuiltLost {
		return result, err
	}
	logger.Warn("landingshed: the verify judged no code, as its gate config did not load or its prebuilt lym binary vanished; it runs once more before the row is judged", "producer", producer, "detail", result.Detail, "log", result.Log)
	return g.verify(ctx, g.paths, site, command)
}

// checkResult runs the call of the row's gate key for producer after a merge of parentBranch.
// It returns the verify result it judged beside its verdict, zero when no command ran.
// The verify runs exactly when no recorded pass of the same command on the tree stands for it:
// after a resolved conflict, after new parent commits and after a crash between a merge and its verify.
// It also runs after a change of what the gate config declares for the command.
// It always runs for a key that sets reuse to false.
// A pass keeps the base command's record entry, which the next round diffs from.
//
// It returns a non-empty Stuck reason naming the gate when the call fails or the tree is dirty.
// It returns ("", false, nil) when the producer may proceed.
// halting is set when the failed call's result is unjudged.
// It is also set for a budget-only result, whose only failures are test packages over time budget, cost or test count.
// The reason is then a halt reason opening with `LandingStopPrefix`, for a halt with no fixer.
// A pass, and a skip over a tree already recorded as passed, remove a landing failure record an earlier failed call left.
// A gate told onFlakyPass runs a failure once more on the same head when its report lists tier and guard runs alone.
// It then judges the rerun's result in its place.
// Whatever the gate was told, a call runs once more when its gate config did not load.
// So does one whose run lost its prebuilt lym binary.
// A rerun that refuses or loses its binary again halts the row as an unjudged result, so no fixer turn is spent on it.
func (g verifyGate) checkResult(ctx context.Context, producer, parentBranch string) (reason string, halting bool, result verifytree.Result, err error) {
	command, site, ok, err := g.gateCall(producer, "landingshed: post-merge verify skipped because no verify command is configured", "parentBranch", parentBranch)
	if !ok {
		return "", false, result, err
	}
	if result, err = g.runJudged(ctx, producer, site, command); err != nil {
		return "", false, result, fmt.Errorf("landingshed: %s: %w", producer, err)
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
	return reason, haltsRow(result), result, err
}

// haltsRow reports whether result halts its row with no fixer: it judged no code, or failed on test budgets alone.
func haltsRow(result verifytree.Result) bool {
	verdict := result.Verdict()
	return verdict == verifytree.VerdictUnjudged || verdict == verifytree.VerdictBudgetOnly
}

// rerunTestFailure runs the failed tests of the failed verify first once more on the same head.
// It returns the result the gate judges.
// A test can fail on a race with another test, so only a failure whose report lists tier and guard runs alone is rerun.
// A timeout, an unjudged run, a budget-only run and a shell that gave no exit code come back as they are.
// So do a build, vet or lint failure and a log with no report.
// So does a package that failed outside any test, unless its only failure there is a process its tests left running.
// The rerun runs the report's failed tests alone, and each such package whole.
// It also runs what the failure kept from running, so a pass of it covers every test of first.
// A report that does not name what was left unrun comes back as it is.
// So does one whose failures cannot be run that way, such as one naming a test that is not Go:
// a test failure never runs the whole verify again on the same head.
// A rerun that passes hands first's failures to onFlakyPass and returns the pass.
// When first also carries budget findings, it returns first's budget findings alone on first's log instead, which halts.
// Any other rerun result comes back, so a failure the rerun repeats is judged on the rerun's log.
func (g verifyGate) rerunTestFailure(ctx context.Context, producer string, site verifytree.Site, first verifytree.Result) (verifytree.Result, error) {
	if first.Status != verifytree.StatusFailed || first.Verdict() != verifytree.VerdictFailed || first.Log == "" {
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
	rerun, tests, unrun, named := failureRerun(producer, string(content))
	if !named {
		logger.Info("landingshed: the verify's failed and unrun tests cannot run alone, so it is judged without a rerun", "producer", producer, "failures", strings.Join(failures, "; "), "log", first.Log)
		return first, nil
	}
	if g.onRerun != nil {
		g.onRerun(gateFailures{tests: tests, unrun: unrun, overBudget: first.BudgetFindings != "", log: first.Log})
	}
	logger.Warn("landingshed: the verify failed in its test runs; its failed tests run once more on the same head before any fixer", "producer", producer, "failures", strings.Join(failures, "; "), "log", first.Log, "rerun", rerun)
	second, err := g.verify(ctx, g.paths, site, rerun)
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

// failureRerun returns the call whose pass covers every test the failure report in log names as failed or left unrun.
// A package whose test binary ended early runs whole in place of its failed tests, and so does each target left unrun.
// It also returns the report's failed tests, and apart from them each package and target the report left unrun.
// It reports false when the report names another failure or does not name what was left unrun.
// It also reports false when the call cannot be rendered, and logs that for producer.
func failureRerun(producer, log string) (call string, failed, unrun []gateslot.FailedTest, ok bool) {
	failed, named := gateslot.RerunTargets(log)
	unrun, unrunNamed := gateslot.UnrunTargets(log)
	if !named || !unrunNamed {
		return "", nil, nil, false
	}
	var targets []gateslot.FailedTest
	for _, test := range failed {
		if !slices.Contains(unrun, gateslot.FailedTest{Tier: test.Tier, Package: test.Package}) {
			targets = append(targets, test)
		}
	}
	call, _, ok = renderTestsRun(producer, append(targets, unrun...))
	if !ok {
		return "", nil, nil, false
	}
	return call, failed, unrun, true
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
	return renderTestsRun(producer, tests)
}

// renderTestsRun returns the call that runs tests alone, and tests.
// It reports false when the call cannot be rendered, and logs that for producer.
func renderTestsRun(producer string, tests []gateslot.FailedTest) (string, []gateslot.FailedTest, bool) {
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
	// firstRun is what a result of call stands for having failed first, when it takes the place of the gate's result.
	firstRun gateFailures
}

// failedTestsProbe returns the probe that runs the named failed tests of failed, a failed verify, alone.
// A pass of the probe stands for a pass of the gate only when it checks every failure firstRun names,
// budget findings included, and neither firstRun nor failed left a test unrun.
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
	unrun, unrunNamed := gateslot.UnrunTargets(string(content))
	ranToEnd := unrunNamed && len(unrun) == 0
	coversGate := !missed && len(firstRun.unrun) == 0 && !firstRun.overBudget && ranToEnd
	return testsProbe{call: call, tests: tests, coversGate: coversGate}
}

// repeatsFailure runs probe for producer at the site of the row's gate key.
// It returns the probe's result and the probed tests that failed again, as the report of a judged failure names them.
// A pass, a skip, a timeout, an unjudged or budget-only run and a shell that gave no exit code give none.
// So does a failure whose log is unreadable or names none of the probed tests, such as a build failure.
// A gate told no command, which runs nothing, gives none too.
func (g verifyGate) repeatsFailure(ctx context.Context, producer string, probe testsProbe) (result verifytree.Result, again []gateslot.FailedTest, err error) {
	_, site, ok, err := g.gateCall(producer, "landingshed: the probe of the failed tests skipped because no verify command is configured")
	if !ok {
		return verifytree.Result{}, nil, err
	}
	result, err = g.verify(ctx, g.paths, site, probe.call)
	if err != nil {
		return result, nil, fmt.Errorf("landingshed: %s: %w", producer, err)
	}
	if result.Status != verifytree.StatusFailed || result.Verdict() != verifytree.VerdictFailed || result.ExitCode == 0 {
		return result, nil, nil
	}
	content, err := os.ReadFile(result.Log)
	if err != nil {
		logger.Warn("landingshed: could not read the probe's log, so its failure is no repeat", "producer", producer, "log", result.Log, "cause", err)
		return result, nil, nil
	}
	failed, named := gateslot.RerunTargets(string(content))
	if !named {
		return result, nil, nil
	}
	for _, test := range probe.tests {
		if slices.Contains(failed, test) {
			again = append(again, test)
		}
	}
	return result, again, nil
}

// checkHead runs the pr-review gate over the commits made in the task worktree while the review waits:
// the call of the row's gate key over the task head for producer.
// It skips when no command is configured, and it writes no landing failure record.
// A call whose gate config did not load or whose run lost its prebuilt lym binary runs once more,
// and the rerun's result is judged.
//
// It returns the reason the gate refuses the head, written for whoever made the commit to act on in a new one.
// It returns ("", false, nil) on a pass or a skip.
// A dirty result returns the dirty reason.
// halting is set when the failed call's result is unjudged.
// It is also set for a budget-only result, whose only failures are test packages over time budget, cost or test count.
// No commit of a fix mends any of them, so the reason is a halt reason opening with `LandingStopPrefix`,
// to halt the row with as it stands.
func (g verifyGate) checkHead(ctx context.Context, producer string) (reason string, halting bool, err error) {
	command, site, ok, err := g.gateCall(producer, "landingshed: the pr-review gate skipped because no verify command is configured")
	if !ok {
		return "", false, err
	}
	result, err := g.runJudged(ctx, producer, site, command)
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
		return g.headFailureReason(result), haltsRow(result), nil
	default:
		return "", false, fmt.Errorf("landingshed: %s: unknown pr-review gate status %q", producer, result.Status)
	}
	return "", false, nil
}

// headFailureReason is the reason a failed run of the pr-review gate gives:
// the failing tier or the build, the log and the instruction to fix it in a new commit.
// After a CPU watchdog quit it also names the window and the `gate.busy_quit_sec` way forward.
// A timeout, an unjudged run, a budget-only run and a shell that gave no exit code name no tier.
// None of them names a failing test.
// An unjudged run is a halt reason opening with `LandingStopPrefix`:
// no change to the code mends it, and there is no commit to make.
// A budget-only run is one too, naming the packages and the way forward.
func (g verifyGate) headFailureReason(result verifytree.Result) string {
	if result.TimedOut {
		return fmt.Sprintf("the pr-review gate timed out: %s; output: %s; fix the hanging test or build in a new commit", result.Detail, result.Log)
	}
	switch result.Verdict() {
	case verifytree.VerdictUnjudged:
		return fmt.Sprintf("%sthe pr-review gate's %s (%s), so no test judged the head and no change to the code mends it; output: %s; way forward: `lym loom resume`, which runs the gate again, and %s", LandingStopPrefix, result.UnjudgedStop(), result.Detail, result.Log, result.Cause.Advice())
	case verifytree.VerdictBudgetOnly:
		return fmt.Sprintf("%sthe pr-review gate's %s, so no fixer gets it; output: %s; way forward: %s", LandingStopPrefix, result.BudgetStop(), result.Log, result.BudgetAdvice())
	case verifytree.VerdictNoExit:
		return noExitReason(result, "the pr-review gate", "")
	}
	var log string
	if content, err := os.ReadFile(result.Log); err == nil {
		log = string(content)
	}
	what := "failed"
	if tier, build, found := gateslot.FailedTier(log); found && build {
		what = "build failed"
	} else if found {
		what = fmt.Sprintf("failed at tier %d", tier)
	} else if g.tiers != nil {
		if list, err := g.tiers(g.key); err == nil && len(list) > 0 {
			what = fmt.Sprintf("failed at tier %d", slices.Max(list))
		}
	}
	return fmt.Sprintf("the pr-review gate %s; output: %s%s; fix it in a new commit", what, result.Log, watchdogClause(result.Log))
}

// noExitReason returns the reason for result, a failed run whose shell gave no exit code and whose log names no cause.
// It says that the shell could not start, and why, or that a signal ended it.
// `what` names the gate, and `when` is a clause that follows what happened, opening with a space, or empty.
func noExitReason(result verifytree.Result, what, when string) string {
	if result.Detail == "" {
		return fmt.Sprintf("%s's shell was ended by a signal%s; output: %s", what, when, result.Log)
	}
	return fmt.Sprintf("%s could not start%s: %s; output: %s", what, when, result.Detail, result.Log)
}

// watchdogClause returns the clause a failed verify's reason carries when its log holds the CPU watchdog's line.
// It returns empty for an unreadable log or one without the line.
// The clause names the window and says the goroutine stacks are in the log.
// The clause also gives the way forward for a package that is CPU-bound but healthy, up to running the gate again.
func watchdogClause(logPath string) string {
	log, err := os.ReadFile(logPath)
	if err != nil {
		return ""
	}
	window, quit := gateslot.FindWatchdogQuit(string(log))
	if !quit {
		return ""
	}
	return fmt.Sprintf("; the gate test's CPU watchdog quit a test binary that kept a CPU core busy for %s, with its goroutine stacks in the log; if the package is CPU-bound but healthy, %s", window, gateslot.BusyQuitWayForward)
}

// verdict maps a verify result to the producer's decision, and `what` names the gate its messages report.
// It returns a non-empty Stuck reason for a dirty tree or a failed command.
// It returns ("", nil) when the producer may proceed.
// A failed command with an exit code ends its reason with the clause asking to fix forward on the task branch.
// After a CPU watchdog quit the reason names the window and the `gate.busy_quit_sec` way forward before that clause.
// An unjudged run is a halt reason opening with `LandingStopPrefix`.
// The reason names its runs and the way forward of resuming, which runs the gate again.
// A budget-only run is a halt reason opening with `LandingStopPrefix` too.
// It names the over-budget packages and the way forward.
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
		switch result.Verdict() {
		case verifytree.VerdictNoExit:
			return noExitReason(result, what, fmt.Sprintf(" after merging parent branch %q", parentBranch)), nil
		case verifytree.VerdictUnjudged:
			return fmt.Sprintf("%s%s's %s after merging parent branch %q (%s), so no test judged the code and no fixer runs; output: %s; way forward: `lym loom resume`, which runs the gate again, and %s", LandingStopPrefix, what, result.UnjudgedStop(), parentBranch, result.Detail, result.Log, result.Cause.Advice()), nil
		case verifytree.VerdictBudgetOnly:
			return fmt.Sprintf("%s%s's %s, after merging parent branch %q, so no rerun or fixer runs; output: %s; way forward: %s", LandingStopPrefix, what, result.BudgetStop(), parentBranch, result.Log, result.BudgetAdviceReturning("run "+gotoResumeStep(producer))), nil
		}
		watchdog := watchdogClause(result.Log)
		if watchdog != "" {
			watchdog += ", then resume"
		}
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
// Such a result judged no code,
// or its only failures are test packages over their time budget, cost baseline or test count.
// It returns none for any other result.
func gateHaltKind(result verifytree.Result) HaltKind {
	switch result.Cause {
	case gateslot.CauseFarmFault:
		return HaltNoFailingRun
	case gateslot.CauseMemoryPressure:
		return HaltMemoryPressure
	case gateslot.CauseTempSpace:
		return HaltTempSpace
	case gateslot.CauseConfigRefused:
		return HaltConfigRefused
	case gateslot.CauseRunnerCrash:
		return HaltRunnerCrash
	case gateslot.CausePrebuiltLost:
		return HaltPrebuiltLost
	case gateslot.CauseMissingToolchain:
		return HaltMissingToolchain
	case gateslot.CauseFarmLack:
		return HaltFarmLack
	case gateslot.CauseTentRefused:
		return HaltTentRefused
	case gateslot.CauseQuotaUsedUp:
		return HaltQuotaUsedUp
	case gateslot.CauseServiceDown:
		return HaltServiceDown
	}
	if result.Verdict() == verifytree.VerdictBudgetOnly {
		return HaltBudgetOnly
	}
	return ""
}
