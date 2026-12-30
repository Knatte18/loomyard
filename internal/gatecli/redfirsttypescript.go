// redfirsttypescript.go runs `lym gate red-first` under the typescript-checkout red-first kind.
// It runs the test files the diff adds or changes in a checkout of the diff's base, once per vitest tier.
// It judges each changed file from the tier run's JUnit file.

package gatecli

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/typescriptimpact"
)

// typescriptHubGuide is the repository doc that sets up a TypeScript hub.
const typescriptHubGuide = "docs/languages/typescript-hub.md"

// vitestUnhandledErrors is the name vitest's JUnit file gives the suite and the class of the errors no test caught.
const vitestUnhandledErrors = "vitest unhandled errors"

// runTypeScript runs the test files the diff adds or changes and the working tree still holds, in a checkout of the base.
// A test file that imports a changed test-side file, directly or through others, counts as changed too.
// A tier runs the files under its dir, relative to that dir, when its command takes `{targets}` and its counter is vitest.
// A tier with none of them under its dir runs nothing.
// A diff with no such test file exits `gateslot.RedFirstNoTestExit`.
func (c checkoutRedFirstCall) runTypeScript(ctx context.Context) redFirstReport {
	row := c.cfg.Language()
	var files []string
	for _, rel := range c.changed {
		if !row.IsTestFile(rel) {
			continue
		}
		if info, err := os.Stat(filepath.Join(c.root, filepath.FromSlash(rel))); err == nil && !info.IsDir() {
			files = append(files, rel)
		}
	}
	testSide, err := c.testSideWithSupport(typescriptimpact.Reader{}.TestSide, typescriptimpact.TestSupport)
	if err != nil {
		return redFirstRefusal("find the files that serve tests alone: %v; way forward: re-run the same command", err)
	}
	helpers, err := typescriptimpact.ChangedHelpers(c.root, c.changed, row, func(rel string) bool { return testSide(row, rel) })
	if err != nil {
		return redFirstRefusal("find the test files that use a changed helper: %v; way forward: re-run the same command", err)
	}
	for _, file := range slices.Sorted(maps.Keys(helpers)) {
		if !slices.Contains(files, file) {
			files = append(files, file)
		}
	}
	if len(files) == 0 {
		return redFirstNoTest(c.base)
	}
	return c.run(ctx, files, func(files []string) checkoutLanguage { return typescriptCheckoutLanguage(testSide, files) })
}

// typescriptCheckoutLanguage returns the parts of a checkout run that runs files, worktree-relative slash paths.
// testSide reports whether a changed file keeps its working-tree text in the checkout.
func typescriptCheckoutLanguage(testSide func(row langtable.Row, rel string) bool, files []string) checkoutLanguage {
	return checkoutLanguage{
		testSide:      testSide,
		packagesDir:   typescriptimpact.NodeModulesDirName,
		manifest:      typescriptimpact.PackageJSONName,
		packagesAbout: "npm package directory",
		buildWayForward: func(key string) string {
			return fmt.Sprintf("make %s install the lock, as %s gives it", key, typescriptHubGuide)
		},
		fits: func(tier gateslot.Tier) bool {
			kind, known := tier.CounterKind()
			return known && kind == langtable.CounterVitest && gateslot.HoldsTargets(tier.Command)
		},
		noFitReason: "no tier of --gate %q holds {targets} and has counter " + langtable.CounterVitest.String() +
			", so no tier can run a test file of the base's checkout",
		targets: func(tier gateslot.Tier, _ string) []string {
			return filesUnderTierDir(tier, files)
		},
		noCaseCause: "vitest recorded no test case, as when a changed test file fails to load on the base and vitest records no failing test suite for it",
		judge: func(tier gateslot.Tier, exitCode int, results junitResults, byExit []string) checkoutVerdict {
			return judgeTypeScriptRedFirst(tier, exitCode, results, files, byExit)
		},
		unranNote: ", as when a test file fails to load on the base and vitest records no test case of it, or every test of it is skipped",
	}
}

// filesUnderTierDir returns each of files that lies under tier's dir, relative to that dir.
// files are worktree-relative slash paths.
// A tier whose dir is absolute holds none.
func filesUnderTierDir(tier gateslot.Tier, files []string) []string {
	if filepath.IsAbs(tier.Dir) {
		return nil
	}
	dir := path.Clean(filepath.ToSlash(tier.Dir))
	var under []string
	for _, file := range files {
		if dir == "." {
			under = append(under, file)
		} else if rest, found := strings.CutPrefix(file, dir+"/"); found {
			under = append(under, rest)
		}
	}
	return under
}

// judgeTypeScriptRedFirst judges one vitest tier's run of the changed test files.
// It reads the run's exit code and its JUnit file's results.
// files are worktree-relative slash paths.
// The results name a file relative to the tier's dir, which must be vitest's root.
// A file is red when a failed or errored test case names it, or a test suite of it records a failure or an error.
// With none red, a run whose test cases and failed suites name none of files ran none of them, and is unjudged.
// Its cause names the tier's dir as vitest's root.
// A run can fail with none red, as for a rejected promise no test caught.
// byExit are the files such a failure may make red, and it counts only for a tier whose dir holds one of them.
// One that counts leaves the run unjudged when it held another file than files.
// When it held files alone and a test case names each of them under the tier's dir, those of byExit it ran are red.
// That verdict has redByExit set, and lists in skippedBesideExit the files a test case names but none ran.
// Any other run is green.
// A red or green verdict lists the files a test case names that was not skipped.
func judgeTypeScriptRedFirst(tier gateslot.Tier, exitCode int, results junitResults, files, byExit []string) checkoutVerdict {
	dir := path.Clean(filepath.ToSlash(tier.Dir))
	isOther := func(name string) bool {
		return name != vitestUnhandledErrors && !slices.Contains(files, path.Join(dir, name))
	}
	heldOthers := slices.ContainsFunc(results.failedSuites, isOther) ||
		slices.ContainsFunc(results.cases, func(testCase junitTestCase) bool { return isOther(testCase.Classname) })
	var red, ran, skipped []string
	matched := false
	for _, file := range files {
		failed := slices.ContainsFunc(results.failedSuites, func(suite string) bool { return path.Join(dir, suite) == file })
		matched = matched || failed
		hasCase := false
		for _, testCase := range results.cases {
			if path.Join(dir, testCase.Classname) != file {
				continue
			}
			hasCase = true
			failed = failed || testCase.problem() != nil
			if testCase.Skipped == nil && !slices.Contains(ran, file) {
				ran = append(ran, file)
			}
		}
		if hasCase {
			matched = true
			if !slices.Contains(ran, file) {
				skipped = append(skipped, file)
			}
		}
		if failed {
			red = append(red, file)
		}
	}
	exitCounts := exitCode != 0 && len(filesUnderTierDir(tier, byExit)) > 0
	failedByExit := slices.DeleteFunc(slices.Clone(ran), func(file string) bool { return !slices.Contains(byExit, file) })
	switch {
	case len(red) > 0:
		return checkoutVerdict{outcome: redFirstRed, red: red, ran: ran}
	case !matched:
		return checkoutVerdict{outcome: redFirstUnjudged, noTestRan: true, cause: fmt.Sprintf(
			"no test case names a changed test file once its file is read from the tier's dir %s; "+
				"vitest names a test file from its root, so the tier's dir must be vitest's root", dir)}
	case exitCounts && heldOthers:
		return checkoutVerdict{outcome: redFirstUnjudged}
	case exitCounts && len(failedByExit) > 0 && len(ran)+len(skipped) == len(filesUnderTierDir(tier, files)):
		return checkoutVerdict{outcome: redFirstRed, red: failedByExit, ran: ran, redByExit: true, skippedBesideExit: skipped}
	}
	return checkoutVerdict{outcome: redFirstGreen, ran: ran}
}
