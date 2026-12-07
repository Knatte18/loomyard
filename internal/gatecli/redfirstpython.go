// redfirstpython.go runs `lym gate red-first` under the python scoper.
// It runs the pytest test functions the diff adds or changes, by node id, in a checkout of the diff's base.
// In that checkout the changed test-side files keep their working-tree text.
// The worktree's virtual environment is linked in.

package gatecli

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/pythonimpact"
)

// pythonRedFirstCall is one run of a Python diff's changed tests on its base, once the diff is resolved.
type pythonRedFirstCall struct {
	request redFirstRequest
	cfg     gateslot.Config
	// tiers are the tier numbers of the gate key.
	tiers []int
	// root is the worktree root.
	root string
	// base is the commit whose code the tests run on.
	base string
	// changed are the worktree-relative slash paths that differ between base and the working tree.
	changed []string
	// baseTree reads the files of the base commit.
	baseTree sourceTree
	// exportBase writes every file of the base commit under its directory.
	exportBase func(dest string) error
	// runTiers runs the changed tests through one tier and returns the exit code.
	// A test replaces it to stand in for the real tier runs.
	runTiers func(ctx context.Context, out io.Writer, request testRequest) int
}

// run selects the changed test functions and runs them once per tier in a checkout of the base.
// Each tier run writes a JUnit file of its own, outside the checkout, and the verdict reads it.
// It prints the verdict and returns the verb's exit code.
// A diff with no changed test function exits gateslot.RedFirstNoTestExit.
// It exits gateslot.RedFirstUnjudgedExit when no tier of the key holds {targets} and sets results junit.
// It exits so too when no tier's run ran a test, as when every tier's markers deselect the changed tests.
// It exits so too when no test is red and no tier's run ran one of the changed tests.
// A run that judged none of its tests exits 1, as one that wrote no readable JUnit file or timed out.
// The tier runs' output and failure reports go to the verb's stderr as they come.
func (c pythonRedFirstCall) run(ctx context.Context, out io.Writer) int {
	tests, err := pythonimpact.ChangedTests(c.changed, c.baseTree.file, workingTree{root: c.root}.file)
	if err != nil {
		return output.Err(out, fmt.Sprintf("%s: find the tests the diff changes: %v; way forward: re-run the same command", redFirstVerb, err))
	}
	if len(tests) == 0 {
		return redFirstNoTest(out, c.base)
	}
	tiers := c.nodeTiers()
	if len(tiers) == 0 {
		return redFirstCannotJudge(out, fmt.Sprintf("no tier of --gate %q holds {targets} and sets results %s, so no tier can run a test of the base's checkout by node id",
			c.request.gate, langtable.ResultsJUnit))
	}

	dir, err := lymtemp.MkdirTemp("red-first-")
	if err != nil {
		return output.Err(out, fmt.Sprintf("%s: cannot make the checkout directory: %v; way forward: re-run the same command", redFirstVerb, err))
	}
	defer os.RemoveAll(dir)
	checkout := filepath.Join(dir, "base")
	if err := c.exportBase(checkout); err != nil {
		return output.Err(out, fmt.Sprintf("%s: cannot check out the base %s: %v; way forward: re-run the same command", redFirstVerb, c.base, err))
	}
	kept, err := c.keepHeadTestSide(checkout)
	if err != nil {
		return output.Err(out, fmt.Sprintf("%s: %v; way forward: re-run the same command", redFirstVerb, err))
	}
	links, err := c.linkVirtualEnvironments(checkout, tiers)
	defer removeLinks(links)
	if err != nil {
		return output.Err(out, fmt.Sprintf("%s: %v; way forward: re-run the same command", redFirstVerb, err))
	}

	stderr := c.request.run.stderr
	if stderr == nil {
		stderr = io.Discard
	}
	labels := pythonLabels(tests)
	printLine(&lockedWriter{w: stderr}, fmt.Sprintf("%s: running %s on the code of %s in a checkout of it; "+
		"%d changed test-side files keep their working-tree text, and %d virtual environments are linked in",
		redFirstVerb, strings.Join(labels, ", "), c.base, kept, len(links)))

	targets := make([]string, len(tests))
	for i, test := range tests {
		targets[i] = filepath.Join(checkout, filepath.FromSlash(test.Node()))
	}
	runCtx, caught, stop := catchTerminatingSignals(ctx)
	defer stop()
	var red, noTestRan []string
	var ranTests []pythonimpact.ChangedTest
	ran := false
	unjudgedCode := 0
	for _, number := range tiers {
		sink := &lockedWriter{w: stderr}
		junitPath := filepath.Join(dir, tierName(number)+".xml")
		run := c.request.run
		run.tiers = []int{number}
		run.targets = targets
		run.checkoutRoot = checkout
		run.noCarry = true
		run.junitFile = junitPath
		run.stderr = sink
		code := c.runTiers(runCtx, sink, run)
		if caught.Load() != 0 {
			output.Err(out, redFirstVerb+": the call was cancelled; way forward: re-run the same command")
			return exitAfterSignal(caught, 1)
		}
		verdict := judgePythonRedFirst(code, junitPath, tests)
		for _, label := range pythonLabels(verdict.red) {
			if !slices.Contains(red, label) {
				red = append(red, label)
			}
		}
		switch {
		case verdict.noTestRan:
			reason := fmt.Sprintf("the run of %s ran none of them", tierName(number))
			if code != 0 {
				reason = fmt.Sprintf("the run of %s exited %d before any test ran", tierName(number), code)
			}
			noTestRan = append(noTestRan, reason)
		case verdict.outcome == redFirstUnjudged:
			if unjudgedCode == 0 {
				unjudgedCode = cmp.Or(code, 1)
			}
		default:
			ran = true
			ranTests = append(ranTests, verdict.ran...)
		}
	}
	if len(red) == 0 && unjudgedCode == 0 {
		if !ran {
			return redFirstCannotJudge(out, strings.Join(noTestRan, "; "))
		}
		unran := slices.DeleteFunc(slices.Clone(tests), func(test pythonimpact.ChangedTest) bool {
			return slices.ContainsFunc(ranTests, func(ranTest pythonimpact.ChangedTest) bool { return ranTest.Node() == test.Node() })
		})
		if len(unran) > 0 {
			return redFirstCannotJudge(out, "no tier's run ran "+strings.Join(pythonLabels(unran), ", "))
		}
	}
	return redFirstVerdictExit(out, c.base, labels, red, unjudgedCode, nil)
}

// nodeTiers returns the tiers of the call whose command takes {targets} and that set results junit.
// Only such a tier can run one test by node id and write the JUnit file its verdict reads.
func (c pythonRedFirstCall) nodeTiers() []int {
	var numbers []int
	for _, number := range c.tiers {
		if tier, err := c.cfg.Tier(number); err == nil && gateslot.HoldsTargets(tier.Command) && tier.ResultsFormat() == langtable.ResultsJUnit {
			numbers = append(numbers, number)
		}
	}
	return numbers
}

// keepHeadTestSide puts the working-tree text of each changed test-side file into checkout.
// It removes from checkout such a file the working tree no longer holds.
// Every other file keeps the base's text there.
// It returns how many files it wrote or removed.
func (c pythonRedFirstCall) keepHeadTestSide(checkout string) (int, error) {
	row := c.cfg.Language()
	kept := 0
	for _, rel := range c.changed {
		if !isTestSide(row, rel) {
			continue
		}
		if err := keepWorkingTreeText(c.root, checkout, rel); err != nil {
			return 0, err
		}
		kept++
	}
	return kept, nil
}

// isTestSide reports whether rel, a worktree-relative slash path, belongs to the tests rather than the code they test.
// It does when row names it a test file, when it is a conftest file, or when it lies under a test directory of row.
// A test directory is one whose name ends in one of row's test directory suffixes, and every file under it counts.
func isTestSide(row langtable.Row, rel string) bool {
	if row.IsTestFile(rel) || path.Base(rel) == pythonimpact.ConftestName {
		return true
	}
	return slices.ContainsFunc(strings.Split(path.Dir(rel), "/"), func(dir string) bool {
		return slices.ContainsFunc(row.Plan.TestFiles.DirSuffixes, func(suffix string) bool { return strings.HasSuffix(dir, suffix) })
	})
}

// linkVirtualEnvironments links into checkout the virtual environments of the worktree root and of tiers' directories.
// A directory that holds no virtual environment, or whose checkout already holds the name, gets none.
// The checkout holds only what git tracks, so its tests reach their interpreter and packages through the link.
// It returns the links it made, the ones made before an error included.
func (c pythonRedFirstCall) linkVirtualEnvironments(checkout string, tiers []int) ([]string, error) {
	dirs := []string{"."}
	for _, number := range tiers {
		tier, err := c.cfg.Tier(number)
		if err != nil || filepath.IsAbs(tier.Dir) {
			continue
		}
		if dir := path.Clean(filepath.ToSlash(tier.Dir)); !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	var links []string
	for _, dir := range dirs {
		target := filepath.Join(c.root, filepath.FromSlash(dir), pythonimpact.VenvDirName)
		if info, err := os.Stat(target); err != nil || !info.IsDir() {
			continue
		}
		link := filepath.Join(checkout, filepath.FromSlash(dir), pythonimpact.VenvDirName)
		if _, err := os.Lstat(link); err == nil {
			continue
		}
		if err := fslink.CreateDirLink(link, target); err != nil {
			return links, fmt.Errorf("link the virtual environment %s into the base's checkout: %w", target, err)
		}
		links = append(links, link)
	}
	return links, nil
}

// removeLinks removes each of links, so the removal of the checkout never reaches through one into the worktree.
// A link that cannot be removed is logged.
func removeLinks(links []string) {
	for _, link := range links {
		if err := fslink.Remove(link); err != nil {
			logger.Warn("gate red-first: could not remove a virtual environment link", "link", link, "cause", err)
		}
	}
}

// pythonVerdict is the judgement of one tier's run of the changed tests on the base.
type pythonVerdict struct {
	outcome redFirstOutcome
	// red are the changed tests that failed on the base; set for redFirstRed.
	red []pythonimpact.ChangedTest
	// noTestRan is set for an unjudged run whose JUnit file holds no test case.
	noTestRan bool
	// ran are the changed tests a test case of the run names that was not skipped; set for redFirstGreen.
	ran []pythonimpact.ChangedTest
}

// judgePythonRedFirst judges one tier's run of tests on the base from the JUnit file it wrote at junitPath.
// It reads the file whatever the exit code, since the tier's exit reads pytest's exit for no collected test as 0.
// A file that cannot be read judged none of the tests, and one that holds no test case ran none of them.
// A test is red when a failed or errored test case names it, or when a collection error names its file.
// A test that imports a name only the change adds fails to collect on the base.
// With none red, a run that exited 0 is green, and any other judged none of the tests.
// A green verdict lists the changed tests a test case of the run names that was not skipped.
func judgePythonRedFirst(exitCode int, junitPath string, tests []pythonimpact.ChangedTest) pythonVerdict {
	results, err := readJUnitResults(junitPath)
	if err != nil {
		return pythonVerdict{outcome: redFirstUnjudged}
	}
	if results.counts.discovered == 0 {
		return pythonVerdict{outcome: redFirstUnjudged, noTestRan: true}
	}
	var red []pythonimpact.ChangedTest
	for _, test := range tests {
		if slices.ContainsFunc(results.failures, func(failure runFailure) bool { return junitNamesTest(failure.test, test) }) {
			red = append(red, test)
		}
	}
	switch {
	case len(red) > 0:
		return pythonVerdict{outcome: redFirstRed, red: red}
	case exitCode == 0:
		ran := slices.DeleteFunc(slices.Clone(tests), func(test pythonimpact.ChangedTest) bool {
			return !slices.ContainsFunc(results.nodes, func(node string) bool { return junitNamesTest(node, test) })
		})
		return pythonVerdict{outcome: redFirstGreen, ran: ran}
	}
	return pythonVerdict{outcome: redFirstUnjudged}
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
