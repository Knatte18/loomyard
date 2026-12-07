// redfirsttypescript.go runs `lym gate red-first` under the typescript-checkout red-first kind.
// It runs the test files the diff adds or changes in a checkout of the diff's base, once per vitest tier.
// It judges each changed file from the tier run's JUnit file.

package gatecli

import (
	"context"
	"fmt"
	"io"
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
const typescriptHubGuide = "docs/typescript-hub.md"

// runTypeScript runs the test files the diff adds or changes and the working tree still holds, in a checkout of the base.
// A tier runs them when its command takes {targets} and its counter is vitest;
// it takes the files under its dir, relative to that dir, and a tier whose dir holds none runs nothing.
// It prints the verdict and returns the verb's exit code.
// A diff with no such test file exits gateslot.RedFirstNoTestExit.
// Otherwise the call exits as the checkout run its kinds share does, judging each tier's run by judgeTypeScriptRedFirst.
func (c checkoutRedFirstCall) runTypeScript(ctx context.Context, out io.Writer) int {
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
	if len(files) == 0 {
		return redFirstNoTest(out, c.base)
	}
	return c.run(ctx, out, files, checkoutLanguage{
		testSide:        typescriptimpact.Reader{}.TestSide,
		packagesDir:     typescriptimpact.NodeModulesDirName,
		packagesAbout:   "npm package directory",
		buildWayForward: fmt.Sprintf("make %s install the lock, as %s gives it", keyName(buildKey), typescriptHubGuide),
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
		judge: func(tier gateslot.Tier, _ int, results junitResults) checkoutVerdict {
			return judgeTypeScriptRedFirst(tier, results, files)
		},
		unranNote: ", as when a test file fails to load on the base and vitest records no test case of it, or every test of it is skipped",
	})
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

// judgeTypeScriptRedFirst judges one vitest tier's run of the changed test files from its JUnit file's results.
// files are worktree-relative slash paths.
// vitest names a test case's file, its classname, and a test suite by the file's path from vitest's root.
// That root must be the tier's dir, so each name is joined to that dir before it is matched with files.
// A file is red when a failed or errored test case names it, or a test suite of it records a failure or an error.
// With none red, a run whose test cases and failed suites name none of files ran none of them.
// Its cause then names vitest's root.
// Any other run is green, whatever its exit code, and lists the files a test case names that was not skipped.
func judgeTypeScriptRedFirst(tier gateslot.Tier, results junitResults, files []string) checkoutVerdict {
	dir := path.Clean(filepath.ToSlash(tier.Dir))
	var red, ran []string
	matched := false
	for _, file := range files {
		failed := slices.ContainsFunc(results.failedSuites, func(suite string) bool { return path.Join(dir, suite) == file })
		matched = matched || failed
		for _, testCase := range results.cases {
			if path.Join(dir, testCase.Classname) != file {
				continue
			}
			matched = true
			failed = failed || testCase.Failure != nil || testCase.Error != nil
			if testCase.Skipped == nil && !slices.Contains(ran, file) {
				ran = append(ran, file)
			}
		}
		if failed {
			red = append(red, file)
		}
	}
	switch {
	case len(red) > 0:
		return checkoutVerdict{outcome: redFirstRed, red: red}
	case !matched:
		return checkoutVerdict{outcome: redFirstUnjudged, noTestRan: true, cause: fmt.Sprintf(
			"no test case names a changed test file once its file is read from the tier's dir %s; "+
				"vitest names a test file from its root, so the tier's dir must be vitest's root", dir)}
	}
	return checkoutVerdict{outcome: redFirstGreen, ran: ran}
}
