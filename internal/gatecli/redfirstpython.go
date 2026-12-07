// redfirstpython.go runs `lym gate red-first` under the python-checkout red-first kind.
// It selects the pytest test functions the diff adds or changes.
// It runs them by node id in a checkout of the diff's base.
// In that checkout the changed test-side files keep their working-tree text.
// The worktree's virtual environment is linked in.

package gatecli

import (
	"context"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/pythonimpact"
)

// pythonHubGuide is the repository doc that sets up a Python hub.
const pythonHubGuide = "docs/python-hub.md"

// runPython selects the changed test functions and runs them by node id, once per tier, in a checkout of the base.
// A tier runs them when its command takes {targets} and it sets results junit.
// It prints the verdict and returns the verb's exit code.
// A diff with no changed test function exits gateslot.RedFirstNoTestExit.
// A changed test is red when a failed or errored test case names it, or when a collection error names its file.
// Otherwise the call exits as the checkout run its kinds share does.
func (c checkoutRedFirstCall) runPython(ctx context.Context, out io.Writer) int {
	tests, err := pythonimpact.ChangedTests(c.changed, c.baseTree.file, workingTree{root: c.root}.file)
	if err != nil {
		return output.Err(out, fmt.Sprintf("%s: find the tests the diff changes: %v; way forward: re-run the same command", redFirstVerb, err))
	}
	if len(tests) == 0 {
		return redFirstNoTest(out, c.base)
	}
	return c.run(ctx, out, pythonLabels(tests), checkoutLanguage{
		testSide:      pythonimpact.Reader{}.TestSide,
		packagesDir:   pythonimpact.VenvDirName,
		packagesAbout: "virtual environment",
		buildWayForward: fmt.Sprintf("make %s create the virtual environment in the worktree, as %s gives it",
			keyName(buildKey), pythonHubGuide),
		fits: func(tier gateslot.Tier) bool {
			return gateslot.HoldsTargets(tier.Command) && tier.ResultsFormat() == langtable.ResultsJUnit
		},
		noFitReason: "no tier of --gate %q holds {targets} and sets results " + langtable.ResultsJUnit.String() +
			", so no tier can run a test of the base's checkout by node id",
		targets: func(_ gateslot.Tier, checkout string) []string {
			targets := make([]string, len(tests))
			for i, test := range tests {
				targets[i] = filepath.Join(checkout, filepath.FromSlash(test.Node()))
			}
			return targets
		},
		judge: func(_ gateslot.Tier, exitCode int, results junitResults) checkoutVerdict {
			return judgePythonRedFirst(exitCode, results, tests)
		},
	})
}

// judgePythonRedFirst judges one tier's run of tests on the base from its exit code and its JUnit file's results.
// A test is red when a failed or errored test case names it, or when a collection error names its file.
// A test that imports a name only the change adds fails to collect on the base.
// With none red, a run that exited 0 is green, and any other judged none of the tests.
// A green verdict lists the changed tests a test case of the run names that was not skipped.
func judgePythonRedFirst(exitCode int, results junitResults, tests []pythonimpact.ChangedTest) checkoutVerdict {
	var red []pythonimpact.ChangedTest
	for _, test := range tests {
		if slices.ContainsFunc(results.failures, func(failure runFailure) bool { return junitNamesTest(failure.test, test) }) {
			red = append(red, test)
		}
	}
	switch {
	case len(red) > 0:
		return checkoutVerdict{outcome: redFirstRed, red: pythonLabels(red)}
	case exitCode == 0:
		ran := slices.DeleteFunc(slices.Clone(tests), func(test pythonimpact.ChangedTest) bool {
			return !slices.ContainsFunc(results.nodes, func(node string) bool { return junitNamesTest(node, test) })
		})
		return checkoutVerdict{outcome: redFirstGreen, ran: pythonLabels(ran)}
	}
	return checkoutVerdict{outcome: redFirstUnjudged}
}

// junitNamesTest reports whether name, a failed test case's name as readJUnitResults gives it, names test.
// pytest names a test case by its file's dotted path from the run's rootdir, then its classes and the function.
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

// pythonLabels returns each of tests as its pytest node id from the worktree's root.
func pythonLabels(tests []pythonimpact.ChangedTest) []string {
	labels := make([]string, len(tests))
	for i, test := range tests {
		labels[i] = test.Node()
	}
	return labels
}
