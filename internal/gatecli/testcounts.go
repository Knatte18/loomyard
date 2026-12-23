// testcounts.go holds the test count check of a tier run.
// It fails a Go test package whose test files declare more tests than at the merge base with the parent branch.

package gatecli

import (
	"maps"
	"slices"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testreach"
)

// testCount is one Go test package's count of tests at the merge base and in the tree under test.
type testCount struct {
	base, head int
}

// checkTestCounts judges the test counts of result, the run of run whose verdict stands.
// Each package of it that declares more tests than at the merge base is a finding.
// A package whose rise the call's own task stated, and which still holds, is none.
// On a batch's chain commit, whose tree carries other tasks' tests, any task's holding rise passes its package.
// A package of a call that leaves its test counts to a later one passes with a notice line on stderr.
// It judges what the cost ratchet judges, bar a guard run, and writes the findings into the result's record.
// The result then fails as a budget-only result when nothing else failed it, and each finding's line joins its causes.
func (e *execution) checkTestCounts(run tierRun, result tierResult) tierResult {
	if !e.ratchet.on || run.guardStep {
		return result
	}
	counts := e.packageTestCounts()
	label := runLabel(run)
	onChain := len(counts) > 0 && e.onChainCommit()
	for _, pkg := range slices.Sorted(maps.Keys(result.packageTimes)) {
		count, found := counts[pkg]
		if !found || count.head <= count.base {
			continue
		}
		baselines := e.costBaselines()
		if baselines.RaisedBy(pkg, e.slug, e.ratchet.now) || (onChain && baselines.Holds(pkg, e.ratchet.now)) {
			continue
		}
		rise := gateslot.TestCountRise{Package: pkg, Baseline: count.base, Counted: count.head}
		if e.leavesTestCounts() {
			line := gateslot.TestCountNoticeLine(label, rise)
			result.log = append(result.log, line+"\n"...)
			printLine(e.request.stderr, line)
			continue
		}
		result.record.TestCountFindings = append(result.record.TestCountFindings, rise)
		line := gateslot.TestCountFindingLine(label, rise)
		result.log = append(result.log, line+"\n"...)
		result.causes = append(result.causes, line)
	}
	if len(result.record.TestCountFindings) > 0 && result.record.ExitCode == 0 {
		result.record.ExitCode, result.record.Outcome = 1, "failed"
		result.budgetOnly = true
	}
	return result
}

// leavesTestCounts reports whether a later call judges the test counts in place of this one.
// It does for a card gate call over uncommitted work that does not name the plan's last card:
// a later card may still delete the tests that bring a count down.
// A call over a committed tree judges them, as the call over a whole batch's cards does.
// A plan that cannot be read is logged and reports false.
func (e *execution) leavesTestCounts() bool {
	if e.request.gate != gateslot.CardGateKey || !e.uncommitted || len(e.request.cards) == 0 {
		return false
	}
	plan, cards, err := readCards(e.location, e.request.cards)
	if err != nil {
		logger.Warn("gate test: could not read which cards come after the call's own, so the call judges the test counts", "cause", err)
		return false
	}
	last := plan.Cards[len(plan.Cards)-1].Number
	return !slices.ContainsFunc(cards, func(card planparser.Card) bool { return card.Number == last })
}

// onChainCommit reports whether the worktree holds a batch's chain commit:
// a detached HEAD that the detach marker says lym made.
// A state that cannot be read is logged and reports false.
func (e *execution) onChainCommit() bool {
	detached, marked, err := fabricengine.ReadHeadDetached(e.location)
	if err != nil {
		logger.Warn("gate test: could not read whether the worktree holds a batch's chain commit, so only the task's own rise passes a test count", "cause", err)
		return false
	}
	return detached && marked
}

// packageTestCounts returns, by import path, the test counts of the packages whose test files the change touches.
// It reads them once per call.
// The change is the diff from the merge base with the parent branch, so a call with no parent branch counts none.
// A count that cannot be read is logged and counts none, so no package is judged.
func (e *execution) packageTestCounts() map[string]testCount {
	if e.ratchet.testCounts != nil {
		return e.ratchet.testCounts
	}
	e.ratchet.testCounts = map[string]testCount{}
	if !e.inHub {
		return e.ratchet.testCounts
	}
	counts, err := e.readTestCounts()
	if err != nil {
		logger.Warn("gate test: could not count the tests the change touches, so no package's test count is judged", "cause", err)
		return e.ratchet.testCounts
	}
	e.ratchet.testCounts = counts
	return counts
}

// readTestCounts reads what packageTestCounts returns, none when the worktree has no parent branch.
func (e *execution) readTestCounts() (map[string]testCount, error) {
	counts := map[string]testCount{}
	base, found, err := parentMergeBase(e.location)
	if err != nil || !found {
		return counts, err
	}
	changed, err := impactset.ChangedPaths(e.ctx, e.request.root, base)
	if err != nil {
		return nil, err
	}
	module, err := goModuleOf(e.cfg, e.request.root)
	if err != nil {
		return nil, err
	}
	fabric, err := fabricengine.Open(e.location)
	if err != nil {
		return nil, err
	}
	modules, baseFiles, headFiles, err := testFileSets(commitTree{fabric: fabric, rev: base}, workingTree{root: e.request.root}, module, changed)
	if err != nil {
		return nil, err
	}
	renames, err := impactset.RenamedPaths(e.ctx, e.request.root, base)
	if err != nil {
		return nil, err
	}
	// Each renamed test file, with its text at the merge base, under its new path.
	moved := testreach.FileSet{}
	for newPath, oldPath := range renames {
		for _, files := range baseFiles {
			if data, found := files[oldPath]; found {
				moved[newPath] = data
			}
		}
	}
	for i, holder := range modules {
		baseCounts, err := testreach.TestCounts(testreachModule(holder), baseFiles[i])
		if err != nil {
			return nil, err
		}
		headCounts, err := testreach.TestCounts(testreachModule(holder), headFiles[i])
		if err != nil {
			return nil, err
		}
		movedCounts, err := testreach.TestCounts(testreachModule(holder), moved)
		if err != nil {
			return nil, err
		}
		for _, pkg := range slices.Sorted(maps.Keys(headCounts)) {
			count := testCount{base: baseCounts[pkg], head: headCounts[pkg]}
			// A package new at this import path holds no test at the merge base beyond the files renamed into it.
			if _, existed := baseCounts[pkg]; !existed {
				count.base = movedCounts[pkg]
			}
			counts[pkg] = count
		}
	}
	return counts, nil
}
