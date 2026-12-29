// redfirstdotnet.go serves `lym gate red-first` for C# diffs.
// It runs the C# test methods the diff adds or changes, by fully qualified name, in a checkout of the diff's base.
// In that checkout the changed files of the tests' projects keep their working-tree text.
// The tests that fail there run once more with every change in place.

package gatecli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"github.com/Knatte18/loomyard/internal/dotnetimpact"
	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/output"
)

// csharpCompileError matches an MSBuild line that reports a C# compile error.
// Group 1 is the file, and group 2 the error's code and text.
// The line reads `<file>.cs(<line>,<column>): error CS<number>: <text>`, often followed by ` [<project>]`.
var csharpCompileError = regexp.MustCompile(`^\s*(.+?\.cs)\(\d+,\d+\): error (CS\d+: .*?)(?:\s+\[[^\]]*\])?\s*$`)

// vstestAbortedRun is the text VSTest reports when a test host ends before its run does.
const vstestAbortedRun = "The active test run was aborted"

// projectTests are the changed tests of one test project.
type projectTests struct {
	// project is the worktree-relative slash path of the project's `.csproj`.
	project string
	tests   []dotnetimpact.ChangedTest
}

// runDotnet selects the changed C# test methods and runs them once per test project in a checkout of the base.
// A diff with no changed test method exits gateslot.RedFirstNoTestExit.
// It exits gateslot.RedFirstUnjudgedExit when no changed test can be selected by name, as one of an abstract class.
// It exits so too when a test file's project cannot be told.
// It exits so too when no tier of the key takes {targets}.
// It exits so too when a project's tier run discovered no test, as its filter selected none or a restore or build failed.
// A run that started tests and judged none of them exits 1.
// So does a refused one, whatever failed before the refusal.
// It exits gateslot.RedFirstUnjudgedExit too when no test that failed on the base passes with every change in place.
// The tier runs' output and failure reports go to the verb's stderr as they come.
func (c checkoutRedFirstCall) runDotnet(ctx context.Context) redFirstReport {
	tests, err := c.changedDotnetTests()
	if err != nil {
		return redFirstRefusal("find the tests the diff changes: %v; way forward: fix what the error names, then re-run the same command", err)
	}
	selectable := slices.DeleteFunc(slices.Clone(tests), func(test dotnetimpact.ChangedTest) bool { return test.Abstract })
	if len(selectable) == 0 {
		if len(tests) > 0 {
			return redFirstCannotJudge(fmt.Sprintf("the tests the diff changes, %s, are methods of abstract classes, which no filter selects by name", strings.Join(dotnetLabels(tests), ", ")))
		}
		return redFirstNoTest(c.base)
	}
	tiers := c.targetTiers()
	if len(tiers) == 0 {
		return redFirstCannotJudge(fmt.Sprintf("no tier of --gate %q holds {targets}, so no tier can run a test project of the base's checkout", c.request.gate))
	}
	groups, reason := dotnetTestsByProject(c.root, selectable)
	if reason != "" {
		return redFirstCannotJudge(reason)
	}
	onBase := c.runDotnetProjects(ctx, tiers, groups)
	return c.confirmRed(onBase, func(changed checkoutRedFirstCall, red []string) redFirstReport {
		return changed.runDotnetProjects(ctx, tiers, projectTestsNamed(groups, red))
	})
}

// projectTestsNamed returns groups with only the tests that labels name, and without a project that has none of them.
func projectTestsNamed(groups []projectTests, labels []string) []projectTests {
	var named []projectTests
	for _, group := range groups {
		tests := slices.DeleteFunc(slices.Clone(group.tests), func(test dotnetimpact.ChangedTest) bool {
			return !slices.Contains(labels, test.Label())
		})
		if len(tests) > 0 {
			named = append(named, projectTests{project: group.project, tests: tests})
		}
	}
	return named
}

// runDotnetProjects runs the tests of groups through tiers, once per test project, in one checkout of the base.
// groups holds at least one test.
func (c checkoutRedFirstCall) runDotnetProjects(ctx context.Context, tiers []int, groups []projectTests) redFirstReport {
	base, refusal := c.checkOutBase(func(rel string) bool {
		project, reason := dotnetimpact.NearestProject(c.root, rel)
		return reason == "" && slices.ContainsFunc(groups, func(group projectTests) bool { return group.project == project })
	})
	if refusal != "" {
		return redFirstRefusal("%s", refusal)
	}
	defer os.RemoveAll(base.dir)
	checkout := base.checkout

	stderr := c.stderr()
	var labels []string
	for _, group := range groups {
		labels = append(labels, dotnetLabels(group.tests)...)
	}
	printLine(&lockedWriter{w: stderr}, fmt.Sprintf("%s: running %s on the code of %s in a checkout of it; %d changed files keep their working-tree text",
		redFirstVerb, strings.Join(labels, ", "), c.base, base.kept))

	runCtx, caught, stop := catchTerminatingSignals(ctx)
	defer stop()
	var red, ran, buildErrors, noTestRan []string
	unjudgedCode := 0
	for _, group := range groups {
		code, captured := c.runTestProject(runCtx, tiers, group, checkout)
		if caught.Load() != 0 {
			return redFirstCancelled(exitAfterSignal(caught, 1))
		}
		verdict := judgeDotnetRedFirst(code, captured, group.tests, filepath.Join(checkout, filepath.FromSlash(path.Dir(group.project))))
		red = append(red, dotnetLabels(verdict.red)...)
		if verdict.buildError != "" {
			buildErrors = append(buildErrors, fmt.Sprintf("%s: %s", group.project, verdict.buildError))
			printLine(&lockedWriter{w: stderr}, c.buildErrorLine(group.project, verdict.buildError))
		}
		switch {
		case verdict.noTestRan:
			noTestRan = append(noTestRan, noTestRanReason(group.project, filterTerms(group.tests), code))
		case verdict.outcome == redFirstRed && dotnetRunCutShort(code, captured):
			// A run cut short names the tests that failed, but not those that never ran.
		case verdict.outcome != redFirstUnjudged:
			ran = append(ran, dotnetLabels(group.tests)...)
		case unjudgedCode == 0:
			unjudgedCode = code
		}
	}
	if len(red) == 0 && unjudgedCode == 0 && len(noTestRan) > 0 {
		report := redFirstCannotJudge(strings.Join(noTestRan, "; "))
		report.passed = ran
		return report
	}
	var extra map[string]any
	if len(buildErrors) > 0 {
		extra = map[string]any{"build_errors": buildErrors}
	}
	report := redFirstJudged(c.base, labels, red, unjudgedCode, extra)
	report.passed = labelsWithout(ran, red)
	return report
}

// runTestProject runs the tests of group through tiers in checkout.
// It returns the run's exit code and output, which also goes to the verb's stderr.
func (c checkoutRedFirstCall) runTestProject(ctx context.Context, tiers []int, group projectTests, checkout string) (int, string) {
	var captured bytes.Buffer
	sink := &lockedWriter{w: io.MultiWriter(&captured, c.stderr())}
	run := c.request.run
	run.tiers = tiers
	run.targets = []string{filepath.Join(checkout, filepath.FromSlash(group.project))}
	run.terms = filterTerms(group.tests)
	run.checkoutRoot = checkout
	run.noCarry = true
	run.stderr = sink
	code := c.runTiers(ctx, sink, run)
	return code, captured.String()
}

// dotnetRunCutShort reports whether a tier run may have ended before all its tests ran.
// exitCode is the run's exit code, and captured its output.
func dotnetRunCutShort(exitCode int, captured string) bool {
	_, timedOut := gateslot.FindTierTimeout(captured)
	_, unjudged := gateslot.FindUnjudged(captured)
	return timedOut || unjudged || crashSignalOf(exitCode) != "" || strings.Contains(captured, vstestAbortedRun)
}

// buildErrorLine returns the line that says what the compile error buildError of the tests of project means.
func (c checkoutRedFirstCall) buildErrorLine(project, buildError string) string {
	meaning := "do not build on the base, so they count as red"
	if c.everyChange {
		meaning = "do not build in a checkout with every change of the working tree either, so their failure on the base does not count"
	}
	return fmt.Sprintf("%s: the tests of %s %s: %s", redFirstVerb, project, meaning, buildError)
}

// noTestRanReason says why the tier run of project, which exited with exitCode, discovered no test.
// An exit code 0 means the filter terms selected none; any other means a restore or build failure ended the run.
// The reason names the crash signal when exitCode reports one.
func noTestRanReason(project string, terms []string, exitCode int) string {
	if exitCode == 0 {
		return fmt.Sprintf("the filter of %s (%s) selected no test", project, strings.Join(terms, ", "))
	}
	if signal := crashSignalOf(exitCode); signal != "" {
		return fmt.Sprintf("the run of %s ended with exit %d before any test ran, as its toolchain crashed (%s)", project, exitCode, signal)
	}
	return fmt.Sprintf("the run of %s ended with exit %d before any test ran", project, exitCode)
}

// crashSignalOf returns the name of the crash signal an exit code of 128 plus its number reports, as a shell reports it.
// It returns "" for any other exit code.
func crashSignalOf(exitCode int) string {
	return gaterun.CrashSignals[syscall.Signal(exitCode-128)]
}

// changedDotnetTests returns the test methods of the changed `.cs` files that the working tree adds or changes.
func (c checkoutRedFirstCall) changedDotnetTests() ([]dotnetimpact.ChangedTest, error) {
	baseFiles, headFiles := map[string][]byte{}, map[string][]byte{}
	for _, rel := range c.changed {
		if !strings.HasSuffix(rel, ".cs") {
			continue
		}
		data, found, err := c.baseTree.file(rel)
		if err != nil {
			return nil, fmt.Errorf("read %s at the base: %w", rel, err)
		}
		if found {
			baseFiles[rel] = data
		}
		data, err = os.ReadFile(filepath.Join(c.root, filepath.FromSlash(rel)))
		switch {
		case err == nil:
			headFiles[rel] = data
		case !errors.Is(err, fs.ErrNotExist):
			return nil, fmt.Errorf("read %s: %w", rel, err)
		}
	}
	if len(headFiles) == 0 {
		return nil, nil
	}
	declaring, err := dotnetimpact.TestAttributeFiles(c.root)
	if err != nil {
		return nil, fmt.Errorf("read the test attributes the project declares: %w", err)
	}
	for rel, data := range declaring {
		if !slices.Contains(c.changed, rel) {
			baseFiles[rel], headFiles[rel] = data, data
		}
	}
	return dotnetimpact.ChangedTests(baseFiles, headFiles), nil
}

// targetTiers returns the tiers of the call whose command takes {targets}, which alone can run one test project.
func (c checkoutRedFirstCall) targetTiers() []int {
	var numbers []int
	for _, number := range c.tiers {
		if tier, err := c.cfg.Tier(number); err == nil && gateslot.HoldsTargets(tier.Command) {
			numbers = append(numbers, number)
		}
	}
	return numbers
}

// dotnetTestsByProject groups tests by the test project under the worktree root that holds each one's file.
// The groups come in the order of each project's first test.
// The second result is the reason the grouping failed, and is empty when it succeeded.
func dotnetTestsByProject(root string, tests []dotnetimpact.ChangedTest) ([]projectTests, string) {
	var groups []projectTests
	for _, test := range tests {
		project, reason := dotnetimpact.NearestProject(root, test.File)
		if reason != "" {
			return nil, reason
		}
		index := slices.IndexFunc(groups, func(group projectTests) bool { return group.project == project })
		if index < 0 {
			index = len(groups)
			groups = append(groups, projectTests{project: project})
		}
		groups[index].tests = append(groups[index].tests, test)
	}
	return groups, ""
}

// dotnetVerdict is the judgement of a run of one test project's changed tests on the base.
type dotnetVerdict struct {
	outcome redFirstOutcome
	// red are the changed tests that failed on the base or did not build there; set only when the outcome is red.
	red []dotnetimpact.ChangedTest
	// buildError is the first compile error of the project's files when its tests did not build on the base.
	buildError string
	// noTestRan is set for an unjudged run whose tiers discovered no test.
	// It is not when a tier timed out or the gate itself says the run judged no code.
	// Of the gate's reasons, a lost prebuilt binary and a config refusal do not count here.
	// A failing run sets it only when a tier or a build of it ran and failed, and no refusal ended the run.
	noTestRan bool
}

// judgeDotnetRedFirst judges the tier run of one test project's tests on the base.
// projectDir is the absolute directory of that project in the base's checkout.
// An exit code 0 is green, unless the output reports no test discovered, so the filter selected none.
// A test is red when the tier run's output names it as failed.
// A failed name matches when it is the test's method, or ends with `.` and the method, ignoring any argument list.
// With no test named as failed, every test is red if the output reports a C# compile error in a file under projectDir,
// and the verdict carries the first such error as its build error.
// A test that reads a member only the change adds does not build on the base.
// A failing run that makes no test red judges none of them.
// It reports noTestRan when the output's summary lines show a failed tier or build and no test discovered.
// It does not when the run timed out, or when its output gives a reason for judging no code.
// Such a run may have started tests before it ended, or says nothing about the tests.
// Two reasons are exceptions and still report noTestRan: a lost prebuilt binary and a config refusal.
// Nor does a refused run report it, whose output holds an error envelope, even beside an earlier failed tier or build.
func judgeDotnetRedFirst(exitCode int, captured string, tests []dotnetimpact.ChangedTest, projectDir string) dotnetVerdict {
	discovered, summarized := gateslot.TierDiscovered(captured)
	if exitCode == 0 {
		if summarized && discovered == 0 {
			return dotnetVerdict{outcome: redFirstUnjudged, noTestRan: true}
		}
		return dotnetVerdict{outcome: redFirstGreen}
	}
	failed := gateslot.TierFailureNames(captured)
	var red []dotnetimpact.ChangedTest
	for _, test := range tests {
		if slices.ContainsFunc(failed, func(name string) bool { return failedNameMatches(name, test.Method) }) {
			red = append(red, test)
		}
	}
	if len(red) > 0 {
		return dotnetVerdict{outcome: redFirstRed, red: red}
	}
	if buildError := projectCompileError(captured, projectDir); buildError != "" {
		return dotnetVerdict{outcome: redFirstRed, red: tests, buildError: buildError}
	}
	_, timedOut := gateslot.FindTierTimeout(captured)
	_, unjudged := gateslot.FindUnjudged(captured, gateslot.CausePrebuiltLost, gateslot.CauseConfigRefused)
	_, _, commandFailed := gateslot.FailedTier(captured)
	_, refused := output.ErrorEnvelopeLine(captured)
	return dotnetVerdict{outcome: redFirstUnjudged, noTestRan: commandFailed && !refused && discovered == 0 && !timedOut && !unjudged}
}

// failedNameMatches reports whether name, a failed test's name in a VSTest result, names the test method method.
// A parameterized test's name carries its arguments in parentheses, and a fully qualified name carries its class.
func failedNameMatches(name, method string) bool {
	bare, _, _ := strings.Cut(name, "(")
	return bare == method || strings.HasSuffix(bare, "."+method)
}

// projectCompileError returns the text of the first C# compile error in output whose file lies under projectDir, or "".
func projectCompileError(output, projectDir string) string {
	prefix := filepath.Clean(projectDir) + string(filepath.Separator)
	for line := range strings.Lines(output) {
		match := csharpCompileError.FindStringSubmatch(strings.TrimRight(line, "\r\n"))
		if match != nil && strings.HasPrefix(filepath.Clean(filepath.FromSlash(match[1])), prefix) {
			return fmt.Sprintf("%s: %s", filepath.Base(filepath.FromSlash(match[1])), match[2])
		}
	}
	return ""
}

// filterTerms returns the filter term of each of tests, sorted and without repeats.
func filterTerms(tests []dotnetimpact.ChangedTest) []string {
	terms := make([]string, len(tests))
	for i, test := range tests {
		terms[i] = test.FilterTerm()
	}
	slices.Sort(terms)
	return slices.Compact(terms)
}

// dotnetLabels returns each of tests as `<Class>.<Method>`.
func dotnetLabels(tests []dotnetimpact.ChangedTest) []string {
	labels := make([]string, len(tests))
	for i, test := range tests {
		labels[i] = test.Label()
	}
	return labels
}
