// redfirstpython.go holds the red-first check for Python diffs.
// It judges whether the tests a diff adds or changes fail on the diff's base.

package gatecli

import (
	"context"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/pythonimpact"
)

// pythonHubGuide is the repository doc that sets up a Python hub.
const pythonHubGuide = "docs/languages/python-hub.md"

// runPython runs the test functions the diff changes by node id, in a checkout of the base.
// A tier runs them when its command takes {targets} and it sets results junit.
// It leaves out those whose file belongs to another tier's folder alone.
// A diff with no changed test function exits gateslot.RedFirstNoTestExit.
func (c checkoutRedFirstCall) runPython(ctx context.Context) redFirstReport {
	testSide, err := c.testSideWithSupport(pythonimpact.Reader{}.TestSide, pythonimpact.TestSupport)
	if err != nil {
		return redFirstRefusal("find the files that serve tests alone: %v; way forward: re-run the same command", err)
	}
	row := c.cfg.Language()
	helpers, err := pythonimpact.ChangedHelpers(c.root, c.changed, row, func(rel string) bool { return testSide(row, rel) })
	if err != nil {
		return redFirstRefusal("find the test files that use a changed helper: %v; way forward: re-run the same command", err)
	}
	tests, err := pythonimpact.ChangedTests(c.changed, helpers, c.baseTree.file, workingTree{root: c.root}.file)
	if err != nil {
		return redFirstRefusal("find the tests the diff changes: %v; way forward: re-run the same command", err)
	}
	if len(tests) == 0 {
		return redFirstNoTest(c.base)
	}
	elsewhereByDir := map[string]func(rel string) bool{}
	testsOf := func(tier gateslot.Tier) []pythonimpact.ChangedTest {
		elsewhere, known := elsewhereByDir[tier.Dir]
		if !known {
			elsewhere = inOtherFolder(c.cfg, c.root, tier.Dir, nil)
			elsewhereByDir[tier.Dir] = elsewhere
		}
		return slices.DeleteFunc(slices.Clone(tests), func(test pythonimpact.ChangedTest) bool { return elsewhere(test.File) })
	}
	return c.run(ctx, pythonLabels(tests), func(labels []string) checkoutLanguage {
		return pythonCheckoutLanguage(testSide, func(tier gateslot.Tier) []pythonimpact.ChangedTest {
			return slices.DeleteFunc(testsOf(tier), func(test pythonimpact.ChangedTest) bool {
				return !slices.Contains(labels, test.Node())
			})
		})
	})
}

// pythonCheckoutLanguage returns the parts of a checkout run in which each tier runs what testsOf gives it, by node id.
// testSide reports whether a changed file keeps its working-tree text in the checkout.
func pythonCheckoutLanguage(testSide func(row langtable.Row, rel string) bool,
	testsOf func(tier gateslot.Tier) []pythonimpact.ChangedTest) checkoutLanguage {
	return checkoutLanguage{
		testSide:      testSide,
		packagesDir:   pythonimpact.VenvDirName,
		packagesAbout: "virtual environment",
		buildWayForward: func(key string) string {
			return fmt.Sprintf("make %s create the virtual environment in the worktree, as %s gives it", key, pythonHubGuide)
		},
		fits: func(tier gateslot.Tier) bool {
			return gateslot.HoldsTargets(tier.Command) && tier.ResultsFormat() == langtable.ResultsJUnit
		},
		noFitReason: "no tier of --gate %q holds {targets} and sets results " + langtable.ResultsJUnit.String() +
			", so no tier can run a test of the base's checkout by node id",
		targets: func(tier gateslot.Tier, checkout string) []string {
			tests := testsOf(tier)
			targets := make([]string, len(tests))
			for i, test := range tests {
				targets[i] = filepath.Join(checkout, filepath.FromSlash(test.Node()))
			}
			return targets
		},
		judge: func(tier gateslot.Tier, exitCode int, results junitResults, _ []string) checkoutVerdict {
			return judgePythonRedFirst(exitCode, results, testsOf(tier))
		},
	}
}

// judgePythonRedFirst judges the changed tests on the base from one run's exit code and results.
// A test is red when a failed or errored test case names it, or when a collection error names its file.
// With none red, a run that exited 0 is green, and any other judged none of the tests.
// A red or green verdict lists the changed tests a test case of the run names that was not skipped.
func judgePythonRedFirst(exitCode int, results junitResults, tests []pythonimpact.ChangedTest) checkoutVerdict {
	var red []pythonimpact.ChangedTest
	for _, test := range tests {
		if slices.ContainsFunc(results.failures, func(failure runFailure) bool { return junitNamesTest(failure.test, test) }) {
			red = append(red, test)
		}
	}
	ran := slices.DeleteFunc(slices.Clone(tests), func(test pythonimpact.ChangedTest) bool {
		return !slices.ContainsFunc(results.nodes, func(node string) bool { return junitNamesTest(node, test) })
	})
	switch {
	case len(red) > 0:
		return checkoutVerdict{outcome: redFirstRed, red: pythonLabels(red), ran: pythonLabels(ran)}
	case exitCode == 0:
		return checkoutVerdict{outcome: redFirstGreen, ran: pythonLabels(ran)}
	}
	return checkoutVerdict{outcome: redFirstUnjudged}
}

// junitNamesTest reports whether name, a test case's name, names test.
// A test's dotted path is its file's path from the worktree's root,
// with dots for separators and no extension, then its classes and the function.
// A parametrized case adds its id in brackets, which the match leaves out.
// The name matches when it is a dotted suffix of the test's own dotted path that holds at least the file's module name.
// A collection error is named by the file's dotted path alone, and it names every test of that file.
func junitNamesTest(name string, test pythonimpact.ChangedTest) bool {
	bare, _, _ := strings.Cut(name, "[")
	module := strings.ReplaceAll(strings.TrimSuffix(test.File, path.Ext(test.File)), "/", ".")
	stem := module[strings.LastIndex(module, ".")+1:]
	members := slices.Concat(test.Classes, []string{test.Name})
	full := strings.Join(slices.Concat([]string{module}, members), ".")
	own := strings.Join(slices.Concat([]string{stem}, members), ".")
	return isDottedSuffix(full, bare) && len(bare) >= len(own) || isDottedSuffix(module, bare) && len(bare) >= len(stem)
}

// isDottedSuffix reports whether suffix is s, or ends s after a dot.
func isDottedSuffix(s, suffix string) bool {
	return s == suffix || strings.HasSuffix(s, "."+suffix)
}

// pythonLabels returns each of tests as the id `Node` gives it, from the worktree's root.
func pythonLabels(tests []pythonimpact.ChangedTest) []string {
	labels := make([]string, len(tests))
	for i, test := range tests {
		labels[i] = test.Node()
	}
	return labels
}
