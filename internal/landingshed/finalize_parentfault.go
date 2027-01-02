// finalize_parentfault.go keeps a failure the parent branch already has from being blamed on the run that lands on it.
// The failed tests run alone on the parent commit before any fixer works on them.

package landingshed

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// parentFailure runs the failed tests of a failed landing gate alone on parentCommit.
// Those are the tests that failed, a failed verify result, names.
// They include the tests firstRun names that the run behind failed did not reach.
// It returns the halt that names them as the parent's when every one of them fails there too, subtests included.
// It returns a halt that blames no run when the run on the parent got no verdict.
// It returns nil when the run stays to blame: a test passes on the parent, or the tests cannot be run there.
// They cannot when the gate failed on more than named tests or left the worktree dirty.
// Nor can they when a failed gate's log cannot be read, or when no commit or no checkout is told.
// The task worktree is back on the task branch afterwards.
func (fz *Finalize) parentFailure(ctx context.Context, parentCommit string, failed verifytree.Result, firstRun gateFailures) *ending {
	if parentCommit == "" || fz.deps.Detach.Checkout == nil {
		return nil
	}
	last := failedTestsProbe(finalizeName, failed, gateFailures{})
	if last.call == "" {
		return nil
	}
	unreached := unreachedTests(last.tests, firstRun.tests, firstRun.unrun)
	probes := parentProbes(append(slices.Clone(last.tests), unreached...))
	if len(probes) == 0 {
		return nil
	}
	// The gate's logs are read before the runs on the parent, which write logs of their own.
	gated, read := gatedNames(failed.Log, firstRun.log, unreached)
	if !read {
		return nil
	}
	dirty, err := fz.gate.dirtyPaths(finalizeName, "before the failed tests run on the parent commit")
	if err != nil {
		return fail(ctx, finalizeName, err)
	}
	if len(dirty) > 0 {
		logger.Warn("landingshed: the failed gate left the task worktree dirty, so its failed tests do not run on the parent commit", "producer", finalizeName, "paths", listShown(dirty))
		return nil
	}

	defer fz.removeDetachMarker()
	var onParent verifytree.Result
	var again []gateslot.FailedTest
	var logs, repeated []string
	allRepeated := false
	end := fz.atCommit(ctx, parentCommit, func(gate verifyGate) *ending {
		// A run of two tiers stops at the first that fails, so each tier is run on its own.
		for _, probe := range probes {
			result, failedAgain, err := gate.repeatsFailure(ctx, finalizeName, probe)
			if err != nil {
				return fail(ctx, finalizeName, err)
			}
			onParent = result
			if len(failedAgain) < len(probe.tests) {
				return nil
			}
			failures, read := reportedTests(result.Log)
			if !read {
				return nil
			}
			for _, failure := range failures {
				repeated = append(repeated, failureName(failure))
			}
			again, logs = append(again, failedAgain...), append(logs, result.Log)
		}
		allRepeated = true
		return nil
	})
	if end != nil {
		return end
	}
	if onParent.Verdict() == verifytree.VerdictUnjudged || failedWithNoFailingRun(onParent) {
		reason := fmt.Sprintf("%sthe failed tests of the landing gate got no verdict on parent branch %q alone, at %s, so no run is blamed and no fixer runs; "+
			"output of the parent's run: %s; way forward: `lym loom resume`, which merges the parent and gates again",
			LandingStopPrefix, fz.deps.ParentBranch, parentCommit, onParent.Log)
		// A run that failed with no failing run has no cause, and so no advice.
		if onParent.Cause != "" {
			reason += ", and " + onParent.Cause.Advice()
		}
		return landingHalt(ctx, finalizeName, cmp.Or(gateHaltKind(onParent), HaltNoFailingRun), reason)
	}
	if !allRepeated || slices.ContainsFunc(gated, func(name string) bool { return !slices.Contains(repeated, name) }) {
		logger.Info("landingshed: the parent commit does not fail every failed test of the landing gate, so the run is blamed", "producer", finalizeName,
			"commit", parentCommit, "failed", strings.Join(gated, "; "), "failed_on_parent", strings.Join(repeated, "; "), "log", onParent.Log)
		return nil
	}
	return landingHalt(ctx, finalizeName, HaltParentFails, fz.parentFailureReason(parentCommit, again, strings.Join(logs, ", ")))
}

// unreachedTests returns the tests of first that a later run naming rerun as failed says nothing about.
// Such a run stops at the first tier that fails, so every other test of the tiers up to that one passed it.
// A package or target run whole follows its tier's named tests, and unrun holds those the first run left.
// So a test of the failing tier in such a package was not reached, unless a package run whole there failed again.
// A package of that tier with no Test in first was not reached either, unless rerun names a failed test of it.
// The entries of unrun name no failure, and none of them is returned.
func unreachedTests(rerun, first, unrun []gateslot.FailedTest) []gateslot.FailedTest {
	stoppedAt := 0
	for _, test := range rerun {
		stoppedAt = max(stoppedAt, test.Tier)
	}
	leftUnrun := func(test gateslot.FailedTest) bool {
		return slices.Contains(unrun, gateslot.FailedTest{Tier: test.Tier, Package: test.Package})
	}
	// A target left unrun may be a pattern, so a failure of a run whole is one outside the packages of the named tests.
	wholeRan := slices.ContainsFunc(rerun, func(failed gateslot.FailedTest) bool {
		return failed.Tier == stoppedAt && !slices.ContainsFunc(first, func(named gateslot.FailedTest) bool {
			return named.Tier == failed.Tier && named.Package == failed.Package && named.Test != "" && !leftUnrun(named)
		})
	})
	var unreached []gateslot.FailedTest
	for _, test := range first {
		if slices.Contains(unrun, test) {
			continue
		}
		failedAgain := slices.ContainsFunc(rerun, func(failed gateslot.FailedTest) bool {
			return failed.Tier == test.Tier && failed.Package == test.Package
		})
		missed := test.Test == "" && !failedAgain || leftUnrun(test) && !wholeRan
		if test.Tier > stoppedAt || test.Tier == stoppedAt && missed {
			unreached = append(unreached, test)
		}
	}
	return unreached
}

// parentProbes returns one probe for each tier of tests, in ascending tier order.
// It returns none when one of the tests cannot run alone.
func parentProbes(tests []gateslot.FailedTest) []testsProbe {
	tiers := map[int][]gateslot.FailedTest{}
	var numbers []int
	for _, test := range tests {
		if test.Test == "" {
			return nil
		}
		if _, found := tiers[test.Tier]; !found {
			numbers = append(numbers, test.Tier)
		}
		if !slices.Contains(tiers[test.Tier], test) {
			tiers[test.Tier] = append(tiers[test.Tier], test)
		}
	}
	slices.Sort(numbers)
	probes := make([]testsProbe, 0, len(numbers))
	for _, tier := range numbers {
		call, err := gateslot.FailedTestsCall(runtime.GOOS, tiers[tier])
		if err != nil {
			logger.Warn("landingshed: cannot render the run of the failed tests alone", "producer", finalizeName, "cause", err)
			return nil
		}
		probes = append(probes, testsProbe{call: call, tests: tiers[tier]})
	}
	return probes
}

// gatedNames returns the names of the failures a run on the parent commit must repeat.
// Those are every failure the report in the log at failedLog names,
// and each failure of the report at firstLog that belongs to one of the unreached tests.
// It reports false when a log it needs cannot be read.
func gatedNames(failedLog, firstLog string, unreached []gateslot.FailedTest) (names []string, read bool) {
	failures, read := reportedTests(failedLog)
	if !read {
		return nil, false
	}
	for _, failure := range failures {
		names = append(names, failureName(failure))
	}
	if len(unreached) == 0 {
		return names, true
	}
	first, read := reportedTests(firstLog)
	if !read {
		return nil, false
	}
	for _, failure := range first {
		top, _, _ := strings.Cut(failure.Test, "/")
		if slices.ContainsFunc(unreached, func(test gateslot.FailedTest) bool {
			return test.Package == failure.Package && test.Test == top
		}) {
			names = append(names, failureName(failure))
		}
	}
	return names, true
}

// reportedTests returns each failure the failure report in the log at path names, subtests included.
// It reports false for a log that cannot be read.
func reportedTests(path string) (failures []gateslot.ReportedFailure, read bool) {
	content, err := os.ReadFile(path)
	if err != nil {
		logger.Warn("landingshed: could not read a failed verify's log, so the run is blamed", "producer", finalizeName, "log", path, "cause", err)
		return nil, false
	}
	// The report also counts as incomplete for a run that holds budget findings alone, which names no failed test.
	failures, _ = gateslot.ReportedFailures(string(content))
	return failures, true
}

// failureName returns the package and test path of failure as one name.
func failureName(failure gateslot.ReportedFailure) string {
	return failure.Package + " " + failure.Test
}

// parentFailureReason words the halt over tests that fail on parentCommit, where log names that run's output.
func (fz *Finalize) parentFailureReason(parentCommit string, tests []gateslot.FailedTest, log string) string {
	names := make([]string, len(tests))
	for i, test := range tests {
		names[i] = fmt.Sprintf("tier%d %s %s", test.Tier, test.Package, test.Test)
	}
	return fmt.Sprintf("%severy failed test of the landing gate also fails on parent branch %q alone, at %s: %s; so no run is blamed and no fixer runs; "+
		"output of the parent's run: %s; way forward: fix them on the parent branch with a task of their own, or on this task branch, "+
		"then `lym loom resume`, which merges the parent and gates again",
		LandingStopPrefix, fz.deps.ParentBranch, parentCommit, listShown(names), log)
}

// gatedParentFailure returns the halt of a failed landing gate that no run of the gated parent commit blames on the run:
// its failed tests all fail there too, or their run there got no verdict.
// That commit is the one the latest merge-in brought into the gated tree.
// firstRun is what the gate's first run failed when failed is a later run's result, and is zero otherwise.
// It returns nil when the run stays to blame, or when a batch landed the run or took it in meanwhile.
// A failed check, or a worktree that could not be put back, ends the call also while a batch holds the run.
func (fz *Finalize) gatedParentFailure(ctx context.Context, failed verifytree.Result, firstRun gateFailures) *ending {
	record, _, err := ReadMergeRecord(fz.deps.MergeRecordPath)
	if err != nil {
		return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: read the merge record: %w", finalizeName, err))
	}
	end := fz.parentFailure(ctx, record.MergedTip, failed, firstRun)
	// Only a halt with a kind judges the failure, which a batch holding the run settles itself.
	if end == nil || end.out.HaltKind != "" && fz.leavesFailureToBatch() {
		return nil
	}
	// The record names a failure for a fixer of this run to mend, and the run has none.
	fz.gate.clearFailure()
	return end
}
