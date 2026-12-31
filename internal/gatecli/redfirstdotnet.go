// redfirstdotnet.go serves `lym gate red-first` for C# diffs.
// It runs the C# test methods the diff adds or changes, by fully qualified name, in a checkout of the diff's base.
// In that checkout the changed tests and the projects that serve tests alone keep their working-tree text.
// The tests that fail there run once more with every change in place.

package gatecli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"maps"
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
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/output"
)

// csharpCompileError matches an MSBuild line that reports a C# compile error.
// Group 1 is the file, and group 2 the error's code and text.
// The line reads `<file>.cs(<line>,<column>): error CS<number>: <text>`, often followed by ` [<project>]`.
var csharpCompileError = regexp.MustCompile(`^\s*(.+?\.cs)\(\d+,\d+\): error (CS\d+: .*?)(?:\s+\[[^\]]*\])?\s*$`)

// vstestAbortedRun is the text VSTest reports when a test host ends before its run does.
const vstestAbortedRun = "The active test run was aborted"

// packageVersionsFile is the build file that gives the package versions of the projects below its directory.
const packageVersionsFile = "Directory.Packages.props"

// projectTests are the changed tests of one test project.
type projectTests struct {
	// project is the worktree-relative slash path of the project's `.csproj`.
	project string
	tests   []dotnetimpact.ChangedTest
}

// runDotnet selects the changed C# test methods and runs them once per test project in a checkout of the base.
// A diff with no changed test method exits gateslot.RedFirstNoTestExit.
// It exits gateslot.RedFirstUnjudgedExit instead when it changes a file of a test project that may hold a test's data,
// or a test project's code in another .NET language.
// It exits so too when no changed test can be selected by name, as one of an abstract class.
// It exits so too when a test file's project cannot be told.
// It exits so too when no tier of the key takes {targets}.
// It exits so too when a project's tier run discovered no test, as its filter selected none or a restore or build failed.
// Such a run exits 1 instead when nothing tells why no test ran: a passing one whose output held no test summary,
// and a failing one that reported no restore or build error, with no crash or other known end.
// A project the diff adds that was never built in the checkout is no such run.
// It exits so too when the tests pass only beside a changed file that may be the fix or a test helper.
// A run that started tests and judged none of them exits 1.
// So does a refused one, whatever failed before the refusal.
// It exits gateslot.RedFirstUnjudgedExit too when no test that failed on the base passes with every change in place.
// The tier runs' output and failure reports go to the verb's stderr as they come.
func (c checkoutRedFirstCall) runDotnet(ctx context.Context) redFirstReport {
	diff, err := c.dotnetDiff()
	if err != nil {
		return redFirstRefusal("find the tests the diff changes: %v; way forward: fix what the error names, then re-run the same command", err)
	}
	tests := diff.Tests()
	selectable := slices.DeleteFunc(slices.Clone(tests), func(test dotnetimpact.ChangedTest) bool { return test.Abstract })
	if len(selectable) == 0 {
		if len(tests) > 0 {
			return redFirstCannotJudge(fmt.Sprintf("the tests the diff changes, %s, are methods of abstract classes, which no filter selects by name", strings.Join(dotnetLabels(tests), ", ")))
		}
		unread, err := c.unreadTestFiles()
		if err != nil {
			return redFirstRefusal("find the test projects of the changed files: %v; way forward: fix what the error names, then re-run the same command", err)
		}
		if len(unread) > 0 {
			return redFirstCannotJudge(fmt.Sprintf("the diff changes no C# test method, but it changes files of test projects whose tests cannot be told: %s", strings.Join(unread, ", ")))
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
	files, err := c.dotnetFiles(diff, groups)
	if err != nil {
		return redFirstRefusal("sort the changed files: %v; way forward: re-run the same command", err)
	}
	onBase := c.runDotnetProjects(ctx, tiers, groups, files)
	return c.confirmRed(onBase, func(changed checkoutRedFirstCall, red []string) redFirstReport {
		// With every change in place no file's text is left to try a second time.
		settled := files
		settled.uncertain = nil
		return changed.runDotnetProjects(ctx, tiers, projectTestsNamed(groups, red), settled)
	})
}

// testSDKPackage is the package that a VSTest project references whatever its language.
const testSDKPackage = "Microsoft.NET.Test.Sdk"

// unreadTestFiles returns the changed files of test projects that may change a test although no C# test method changed.
// Such a file is still in the working tree and is no `.cs` file.
// It is not inert, Markdown or the code or build configuration of another of the hub's languages.
func (c checkoutRedFirstCall) unreadTestFiles() ([]string, error) {
	inert := inertIn(c.cfg, c.root)
	candidates := slices.DeleteFunc(slices.Clone(c.changed), func(rel string) bool {
		info, err := os.Stat(filepath.Join(c.root, filepath.FromSlash(rel)))
		return err != nil || info.IsDir() || strings.HasSuffix(rel, ".cs") || !c.mayHoldProductionData(inert, rel)
	})
	if len(candidates) == 0 {
		return nil, nil
	}
	csharp, err := dotnetimpact.TestProjects(c.root, ".")
	if err != nil {
		return nil, err
	}
	var unread []string
	for _, rel := range candidates {
		projects, err := nearestProjectFiles(c.root, rel)
		if err != nil {
			return nil, err
		}
		for _, project := range projects {
			holdsTests := slices.Contains(csharp, project)
			if path.Ext(project) != ".csproj" && !holdsTests {
				data, err := os.ReadFile(filepath.Join(c.root, filepath.FromSlash(project)))
				if err != nil {
					return nil, fmt.Errorf("read %s: %w", project, err)
				}
				holdsTests = impactset.NamesTests(project) || strings.Contains(string(data), testSDKPackage)
			}
			if holdsTests {
				unread = append(unread, rel)
				break
			}
		}
	}
	return unread, nil
}

// nearestProjectFiles returns the project files, of any .NET language, in the nearest directory above rel that holds one.
// rel and the results are slash paths relative to root.
func nearestProjectFiles(root, rel string) ([]string, error) {
	for dir := path.Dir(rel); ; dir = path.Dir(dir) {
		entries, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(dir)))
		if err != nil {
			return nil, err
		}
		var projects []string
		for _, entry := range entries {
			if !entry.IsDir() && slices.Contains(projectFileExtensions, strings.ToLower(path.Ext(entry.Name()))) {
				projects = append(projects, path.Join(dir, entry.Name()))
			}
		}
		if len(projects) > 0 || dir == "." {
			return projects, nil
		}
	}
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

// runDotnetProjects runs the tests of groups through tiers in one checkout of the base.
// groups holds at least one test, and files says which text each changed file takes there.
func (c checkoutRedFirstCall) runDotnetProjects(ctx context.Context, tiers []int, groups []projectTests, files dotnetFiles) redFirstReport {
	base, refusal := c.checkOutBase(func(rel string) bool { return files.kept[rel] })
	if refusal != "" {
		return redFirstRefusal("%s", refusal)
	}
	defer os.RemoveAll(base.dir)
	var labels []string
	for _, group := range groups {
		labels = append(labels, dotnetLabels(group.tests)...)
	}
	printLine(&lockedWriter{w: c.stderr()}, fmt.Sprintf("%s: running %s on the code of %s in a checkout of it; %d changed files keep their working-tree text",
		redFirstVerb, strings.Join(labels, ", "), c.base, base.kept))

	runCtx, caught, stop := catchTerminatingSignals(ctx)
	defer stop()
	run := dotnetBaseRun{call: c, tiers: tiers, base: base, files: files, stopped: func() bool { return caught.Load() != 0 }}
	verdicts, err := run.judge(runCtx, groups)
	if run.stopped() {
		return redFirstCancelled(exitAfterSignal(caught, 1))
	}
	if err != nil {
		return redFirstRefusal("%v; way forward: re-run the same command", err)
	}
	return joinDotnetVerdicts(c.base, labels, verdicts)
}

// joinDotnetVerdicts returns the report of the runs that gave verdicts, over the changed tests labels on base.
func joinDotnetVerdicts(base string, labels []string, verdicts []dotnetVerdict) redFirstReport {
	var red, ran, buildErrors, reasons, faults, crashes []string
	unjudgedCode := 0
	for _, verdict := range verdicts {
		red = append(red, dotnetLabels(verdict.red)...)
		ran = append(ran, dotnetLabels(verdict.ran)...)
		if verdict.buildError != "" {
			buildErrors = append(buildErrors, fmt.Sprintf("%s: %s", verdict.project, verdict.buildError))
		}
		switch {
		case verdict.unread:
			faults = append(faults, verdict.reason)
		case verdict.crashed:
			crashes = append(crashes, crashedHostReason(verdict.project, base, verdict.running))
		case verdict.reason != "":
			reasons = append(reasons, verdict.reason)
		case verdict.outcome == redFirstUnjudged && unjudgedCode == 0:
			unjudgedCode = verdict.exitCode
		}
	}
	if len(red) == 0 && len(faults) > 0 {
		report := redFirstRefusal("%s; way forward: read the run's output above and change the tier's command so that dotnet test runs the project's tests and prints their summary, then re-run the same command",
			strings.Join(faults, "; "))
		report.passed = ran
		return report
	}
	if len(red) == 0 && len(crashes) > 0 {
		report := redFirstRefusal("%s; way forward: read the crash in the run's output above and keep it from ending the run of the changed tests, "+
			"or give a test that shows the bug without a crash, then re-run the same command", strings.Join(crashes, "; "))
		report.passed = ran
		return report
	}
	if len(red) == 0 && unjudgedCode == 0 && len(reasons) > 0 {
		report := redFirstCannotJudge(strings.Join(reasons, "; "))
		report.passed = ran
		return report
	}
	var extra map[string]any
	if len(buildErrors) > 0 {
		extra = map[string]any{"build_errors": buildErrors}
	}
	report := redFirstJudged(base, labels, red, unjudgedCode, extra)
	report.passed = labelsWithout(ran, red)
	return report
}

// crashedHostReason says that the test host of project died on base before the changed tests were judged.
// running are the tests it was running, none when nothing names them.
func crashedHostReason(project, base string, running []string) string {
	if len(running) == 0 {
		return fmt.Sprintf("the test host of %s crashed on the base %s, and no results file names the test it was running", project, base)
	}
	return fmt.Sprintf("the test host of %s crashed on the base %s while it ran %s, which is none of the changed tests", project, base, strings.Join(running, ", "))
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

// unreadRunReason says that the output of project's tier run, which exited with exitCode, tells nothing of its tests.
func unreadRunReason(project string, exitCode int) string {
	if exitCode == 0 {
		return fmt.Sprintf("the run of %s exited 0, but %s, so nothing says whether its tests ran", project, noSummaryClause)
	}
	return fmt.Sprintf("the run of %s exited %d and ran no test, and no error line of its output shows that the code did not restore or build", project, exitCode)
}

// commandLineErrorCode matches the code of an error by which MSBuild refuses its command line, such as `MSB1001`.
var commandLineErrorCode = regexp.MustCompile(`^MSB1\d{3}$`)

// showsUnbuiltCode reports whether an MSBuild error line of output shows that the code did not restore or build.
// A refused command line and a failed test run show no such thing.
func showsUnbuiltCode(output string) bool {
	for line := range strings.Lines(output) {
		match := vstestBuildError.FindStringSubmatch(line)
		if match != nil && match[1] != "run failed" && !commandLineErrorCode.MatchString(match[1]) {
			return true
		}
	}
	return false
}

// crashSignalOf returns the name of the crash signal an exit code of 128 plus its number reports, as a shell reports it.
// It returns "" for any other exit code.
func crashSignalOf(exitCode int) string {
	return gaterun.CrashSignals[syscall.Signal(exitCode-128)]
}

// dotnetDiff reads the C# difference between the base and the working tree.
// It is empty when the working tree holds none of the changed paths as a `.cs` file.
func (c checkoutRedFirstCall) dotnetDiff() (dotnetimpact.Diff, error) {
	inHead := slices.ContainsFunc(c.changed, func(rel string) bool {
		if !strings.HasSuffix(rel, ".cs") {
			return false
		}
		_, err := os.Stat(filepath.Join(c.root, filepath.FromSlash(rel)))
		return err == nil
	})
	if !inHead {
		return dotnetimpact.Diff{}, nil
	}
	return dotnetimpact.ReadDiff(c.root, c.changed, c.baseTree.file)
}

// dotnetFiles sorts the changed files of a C# diff by the text they take in the base's checkout.
type dotnetFiles struct {
	// kept are the files that take their working-tree text.
	kept map[string]bool
	// uncertain maps a project to its changed files that may be a test helper or the code under test.
	// The source does not tell the two apart.
	// They are the `.cs` files of a test project that declare no test, whether or not it holds a changed test.
	// Those kept for the data of a changed test are not among them.
	// When the diff changes no production code, they are every changed file of the support projects too.
	uncertain map[string][]string
	// changesProduction reports whether the diff changes production code.
	// Such code is a `.cs` file that declares no test and lies outside two kinds of project:
	// the support projects and test projects whose path names tests.
	// So is a file of another kind that may hold production data, in a project of neither kind and of no changed test.
	changesProduction bool
	// supportDirs are the worktree-relative slash directories of the support projects.
	supportDirs []string
}

// dotnetFiles sorts the changed files of diff, whose changed tests lie in the projects of groups.
// No changed file of another test project whose path names tests is kept or counts as production code.
// The files of the projects that serve tests alone are kept only when the diff changes production code too.
// Without any, they may be what the diff fixes:
// they are uncertain beside an uncertain file of a test project, and else take the base's text.
// A package versions file that only gains versions is kept and is no production code, wherever it lies.
// A file with a changed source of a changed test's data is kept too, in a test project or one that serves tests alone.
// A source is changed when the text of the type, of a part of it or of a type it derives from differs from the base's.
// In a code project that holds tests of its own, such a file that declares no test is still production code.
// In any other project such a file may be the fix, and is treated as production code.
func (c checkoutRedFirstCall) dotnetFiles(diff dotnetimpact.Diff, groups []projectTests) (dotnetFiles, error) {
	files := dotnetFiles{kept: map[string]bool{}, uncertain: map[string][]string{}}
	support, testProjects := diff.SupportProjects(), diff.TestProjects()
	supportFiles := map[string][]string{}
	inert := inertIn(c.cfg, c.root)
	holdsNewData := filesWithNewData(groups)
	for _, rel := range c.changed {
		addsVersions, err := c.addsOnlyPackageVersions(rel)
		if err != nil {
			return dotnetFiles{}, err
		}
		project, reason := dotnetimpact.NearestProject(c.root, rel)
		isSource := strings.HasSuffix(rel, ".cs")
		servesTests := reason == "" && (slices.Contains(testProjects, project) || slices.Contains(support, project))
		switch {
		case addsVersions, servesTests && holdsNewData[rel]:
			files.kept[rel] = true
			// A code project that holds tests of its own is a test project too, and its path does not name tests.
			files.changesProduction = files.changesProduction || !addsVersions && isSource && !diff.DeclaresTests(rel) && !impactset.NamesTests(project)
		case reason == "" && slices.ContainsFunc(groups, func(group projectTests) bool { return group.project == project }):
			if isSource && !diff.DeclaresTests(rel) {
				files.uncertain[project] = append(files.uncertain[project], rel)
				// A code project that holds tests of its own is a test project too, and its path does not name tests.
				files.changesProduction = files.changesProduction || !impactset.NamesTests(project)
			} else {
				files.kept[rel] = true
			}
		case reason == "" && slices.Contains(support, project):
			supportFiles[project] = append(supportFiles[project], rel)
		// A code project that holds tests of its own is a test project too, and its path does not name tests.
		case reason == "" && slices.Contains(testProjects, project) && impactset.NamesTests(project):
			if isSource && !diff.DeclaresTests(rel) {
				files.uncertain[project] = append(files.uncertain[project], rel)
			}
		case isSource && !diff.DeclaresTests(rel), !isSource && reason == "" && c.mayHoldProductionData(inert, rel):
			files.changesProduction = true
		}
	}
	switch {
	case files.changesProduction:
		for _, rels := range supportFiles {
			for _, rel := range rels {
				files.kept[rel] = true
			}
		}
	case len(files.uncertain) > 0:
		maps.Copy(files.uncertain, supportFiles)
	}
	for _, project := range support {
		files.supportDirs = append(files.supportDirs, path.Dir(project))
	}
	return files, nil
}

// filesWithNewData returns the set of the files that hold changed sources of the data of the tests of groups.
func filesWithNewData(groups []projectTests) map[string]bool {
	files := map[string]bool{}
	for _, group := range groups {
		for _, test := range group.tests {
			for _, rel := range test.DataFiles {
				files[rel] = true
			}
		}
	}
	return files
}

// addsOnlyPackageVersions reports whether the changed file rel is a package versions file that only gains versions.
func (c checkoutRedFirstCall) addsOnlyPackageVersions(rel string) (bool, error) {
	if path.Base(rel) != packageVersionsFile {
		return false, nil
	}
	before, held, err := c.baseTree.file(rel)
	if err != nil {
		return false, fmt.Errorf("read %s of the base: %w", rel, err)
	}
	after, err := os.ReadFile(filepath.Join(c.root, filepath.FromSlash(rel)))
	if !held || isMissing(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read %s: %w", rel, err)
	}
	return dotnetimpact.AddsOnlyPackageVersions(before, after), nil
}

// dotnetBaseRun runs the changed tests of a C# diff in a checkout of its base.
type dotnetBaseRun struct {
	call  checkoutRedFirstCall
	tiers []int
	base  baseCheckout
	files dotnetFiles
	// stopped reports whether a terminating signal ended the run.
	stopped func() bool
}

// judge runs the tests of each of groups on the base and returns the verdicts in the same order.
// The uncertain files have the base's text at first.
// When the tests of a project do not build so, the files of every project take their working-tree text in the checkout,
// and each group whose tests did not build or were not judged runs again.
// Such a group judges none of its tests when they then pass, since those files may be the fix.
// The verdicts are incomplete once the run is stopped.
func (r dotnetBaseRun) judge(ctx context.Context, groups []projectTests) ([]dotnetVerdict, error) {
	verdicts := make([]dotnetVerdict, len(groups))
	needsUncertain := false
	for i, group := range groups {
		var err error
		if verdicts[i], err = r.judgeGroup(ctx, group); err != nil || r.stopped() {
			return verdicts, err
		}
		needsUncertain = needsUncertain || verdicts[i].buildError != "" && len(r.files.uncertain) > 0
	}
	if needsUncertain {
		for _, files := range r.files.uncertain {
			for _, rel := range files {
				if err := keepWorkingTreeText(r.call.root, r.base.checkout, rel); err != nil {
					return nil, err
				}
			}
		}
		printLine(&lockedWriter{w: r.call.stderr()}, redFirstVerb+": the changed tests do not build without the changed files beside them, so they run again with those files' working-tree text")
		for i, group := range groups {
			if verdicts[i].outcome == redFirstGreen || verdicts[i].outcome == redFirstRed && verdicts[i].buildError == "" {
				continue
			}
			var err error
			if verdicts[i], err = r.judgeGroup(ctx, group); err != nil || r.stopped() {
				return verdicts, err
			}
			if verdicts[i].outcome == redFirstGreen {
				verdicts[i] = r.judgeBesideUncertain(group, verdicts[i])
			}
		}
	}
	for _, verdict := range verdicts {
		if verdict.buildError != "" {
			printLine(&lockedWriter{w: r.call.stderr()}, r.call.buildErrorLine(verdict.project, verdict.buildError))
		}
	}
	return verdicts, nil
}

// judgeBesideUncertain returns the verdict of group whose tests passed with the uncertain files' working-tree text.
// verdict is the green verdict of that run.
// Those files may be test helpers or the fix itself, so the run judges none of the tests.
func (r dotnetBaseRun) judgeBesideUncertain(group projectTests, verdict dotnetVerdict) dotnetVerdict {
	uncertain := slices.Concat(slices.Collect(maps.Values(r.files.uncertain))...)
	slices.Sort(uncertain)
	verdict.outcome, verdict.ran = redFirstUnjudged, nil
	verdict.reason = fmt.Sprintf("the changed tests of %s passed on the base only in a run with the diff's text of %s, which may be a test helper or the fix itself", group.project, strings.Join(uncertain, ", "))
	return verdict
}

// judgeGroup runs the tests of group once in the checkout as it stands and returns their verdict.
func (r dotnetBaseRun) judgeGroup(ctx context.Context, group projectTests) (dotnetVerdict, error) {
	trxDir, err := makeNumberedDir(r.base.dir, "trx")
	if err != nil {
		return dotnetVerdict{}, fmt.Errorf("make the results directory: %w", err)
	}
	inCheckout := func(rel string) string { return filepath.Join(r.base.checkout, filepath.FromSlash(rel)) }
	var captured bytes.Buffer
	sink := &lockedWriter{w: io.MultiWriter(&captured, r.call.stderr())}
	run := r.call.request.run
	run.tiers = r.tiers
	run.targets = []string{inCheckout(group.project)}
	run.terms = filterTerms(group.tests)
	run.checkoutRoot = r.base.checkout
	run.noCarry = true
	run.trxDir = trxDir
	run.stderr = sink
	code := r.call.runTiers(ctx, sink, run)

	testDirs := []string{inCheckout(path.Dir(group.project))}
	for _, dir := range r.files.supportDirs {
		testDirs = append(testDirs, inCheckout(dir))
	}
	verdict := judgeDotnetRedFirst(code, captured.String(), readMethodResults(trxDir), testsRunningAtCrash(trxDir), group.tests, testDirs)
	verdict.project, verdict.exitCode = group.project, code
	leftUnbuilt := false
	if verdict.unread {
		if leftUnbuilt, err = r.call.leftAddedProjectUnbuilt(group.project, inCheckout(group.project), captured.String()); err != nil {
			return dotnetVerdict{}, err
		}
		verdict.unread = !leftUnbuilt
	}
	switch {
	case verdict.unread:
		verdict.reason = unreadRunReason(group.project, code)
	case leftUnbuilt:
		verdict.reason = fmt.Sprintf("no build of the base reached %s, a test project the diff adds", group.project)
	case verdict.noTestRan:
		verdict.reason = noTestRanReason(group.project, run.terms, code)
	case verdict.outcome == redFirstRed && dotnetRunCutShort(code, captured.String()):
		// A run cut short names the tests that failed, but not those that never ran.
	case verdict.outcome != redFirstUnjudged:
		verdict.ran = group.tests
	}
	return verdict, nil
}

// leftAddedProjectUnbuilt reports whether the base holds no such project as project and nothing shows a build of it:
// output says that the project was never built,
// or that a passing run held no test summary while the checkout holds no restore output of the project.
// checkoutProject is the project's absolute path in the checkout.
// A project whose restore output is moved holds none beside it, so its passing run with no summary counts as unbuilt.
// The base's solution cannot list a project the diff adds, so nothing in the diff gets it built there.
func (c checkoutRedFirstCall) leftAddedProjectUnbuilt(project, checkoutProject, output string) (bool, error) {
	if !strings.Contains(output, neverBuiltClause) {
		if !strings.Contains(output, noSummaryClause) {
			return false, nil
		}
		if _, err := os.Stat(filepath.Join(filepath.Dir(checkoutProject), restoredMarker)); err == nil {
			return false, nil
		}
	}
	_, held, err := c.baseTree.file(project)
	if err != nil {
		return false, fmt.Errorf("read %s of the base: %w", project, err)
	}
	return !held, nil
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
	// project is the worktree-relative slash path of the test project, and exitCode what its run exited with.
	project  string
	exitCode int
	// red are the changed tests that failed on the base or did not build there; set only when the outcome is red.
	red []dotnetimpact.ChangedTest
	// ran are the changed tests of a judged run that ended only after all its tests; none for any other run.
	ran []dotnetimpact.ChangedTest
	// buildError is the first compile error of the tests' files when the tests did not build on the base.
	buildError string
	// noTestRan is set for an unjudged run whose tiers ran none of the tests.
	// It is not when a tier timed out or the gate itself says the run judged no code.
	// Of the gate's reasons, a lost prebuilt binary and a config refusal do not count here.
	// A failing run sets it only when a tier or a build of it ran and failed, and no refusal ended the run.
	noTestRan bool
	// unread is set for a run with noTestRan that nothing explains, which is a fault.
	// A passing one held no test summary.
	// A failing one reported no restore or build error, and no crash, lost prebuilt binary or config refusal ended it.
	unread bool
	// crashed is set for an unjudged run whose test host died, and running names the tests it was then running.
	crashed bool
	running []string
	// reason says why the tests cannot be judged on the base; empty for any other verdict.
	reason string
}

// judgeDotnetRedFirst judges the tier run of one test project's tests on the base.
// results are the run's results by test method, none when it wrote no results file or they cannot all be read.
// running are the full names of the tests that a test host of the run was running when it died.
// testDirs are the absolute directories in the checkout of that project and of the projects that serve tests alone.
// An exit code 0 is green, unless the output reports no test discovered, so the filter selected none.
// Nor is it green when results name other tests and none of tests, whose filter terms then selected only the others.
// A test is red when a failed result ran its method, or when it was running as the test host died.
// A running test does not count so when the run timed out, was refused or gives a reason for judging no code.
// A result of a renamed test's fixture that names no test method there counts as a run of that test.
// A test no result names is red when the output names it as failed.
// A failed name matches when it is the test's method, or ends with `.` and the method, ignoring any argument list.
// With no test failed, every test is red if the output reports a C# compile error in a file under testDirs,
// and the verdict carries the first such error as its build error.
// A test that reads a member only the change adds does not build on the base.
// A failing run in which every one of tests passed, and only others failed, is green.
// Any other failing run judges none of them.
// It reports crashed when its test host died.
// It does not when the run timed out, was refused or gives a reason for judging no code.
// Otherwise it reports noTestRan when the output's summary lines show a failed tier or build and no test discovered.
// It does not when the run timed out, or when its output gives a reason for judging no code.
// Such a run may have started tests before it ended, or says nothing about the tests.
// Two reasons are exceptions and still report noTestRan: a lost prebuilt binary and a config refusal.
// Nor does a refused run report it, whose output holds an error envelope, even beside an earlier failed tier or build.
// A passing run that reports it is unread too when its output held no test summary.
// A failing one is unread too, bar two kinds of run.
// One reports an MSBuild error code showing that the code did not restore or build.
// The other was ended by a crash, a lost prebuilt binary or a config refusal.
// The codes of a refused command line and the words of a failed test run show no such thing.
func judgeDotnetRedFirst(exitCode int, captured string, results []methodResult, running []string, tests []dotnetimpact.ChangedTest, testDirs []string) dotnetVerdict {
	discovered, summarized := gateslot.TierDiscovered(captured)
	if exitCode == 0 {
		if summarized && discovered == 0 || ranOnlyOthers(results, tests) {
			unread := discovered == 0 && strings.Contains(captured, noSummaryClause)
			return dotnetVerdict{outcome: redFirstUnjudged, noTestRan: true, unread: unread}
		}
		return dotnetVerdict{outcome: redFirstGreen}
	}
	failed := gateslot.TierFailureNames(captured)
	_, timedOut := gateslot.FindTierTimeout(captured)
	_, unjudged := gateslot.FindUnjudged(captured, gateslot.CausePrebuiltLost, gateslot.CauseConfigRefused)
	_, refused := output.ErrorEnvelopeLine(captured)
	cutShort := timedOut || unjudged || refused
	var red []dotnetimpact.ChangedTest
	allPassed := true
	for _, test := range tests {
		named, isRed, passed := methodOutcome(results, test)
		if !named {
			isRed = slices.ContainsFunc(failed, func(name string) bool { return failedNameMatches(name, test.Method) })
		}
		wasRunning := func(name string) bool { return test.NamedBy(name) || test.NamesRenamedRun(name) }
		if isRed || !cutShort && slices.ContainsFunc(running, wasRunning) {
			red = append(red, test)
		}
		allPassed = allPassed && passed
	}
	if len(red) > 0 {
		return dotnetVerdict{outcome: redFirstRed, red: red}
	}
	if buildError := projectCompileError(captured, testDirs); buildError != "" {
		return dotnetVerdict{outcome: redFirstRed, red: tests, buildError: buildError}
	}
	_, _, commandFailed := gateslot.FailedTier(captured)
	anotherFailed := slices.ContainsFunc(results, func(result methodResult) bool { return result.failed })
	if allPassed && anotherFailed && !cutShort {
		return dotnetVerdict{outcome: redFirstGreen}
	}
	if (len(running) > 0 || strings.Contains(captured, vstestAbortedRun)) && !cutShort {
		return dotnetVerdict{outcome: redFirstUnjudged, crashed: true, running: running}
	}
	noTestRan := commandFailed && !refused && discovered == 0 && !timedOut && !unjudged
	// A run that reports no test is left with no unjudged reason bar a lost prebuilt binary and a config refusal.
	_, excused := gateslot.FindUnjudged(captured)
	unread := noTestRan && !excused && crashSignalOf(exitCode) == "" && !showsUnbuiltCode(captured)
	return dotnetVerdict{outcome: redFirstUnjudged, noTestRan: noTestRan, unread: unread}
}

// methodOutcome returns whether results name test, and whether a run of it failed and one passed.
// The runs of a renamed test include the results under a name of their own.
func methodOutcome(results []methodResult, test dotnetimpact.ChangedTest) (named, failed, passed bool) {
	for _, result := range results {
		if test.NamedBy(result.name) || test.NamesRenamedRun(result.name) {
			named = true
			failed = failed || result.failed
			passed = passed || result.passed
		}
	}
	return named, failed, passed
}

// ranOnlyOthers reports whether results name none of tests although the filter term of one selects its whole class.
func ranOnlyOthers(results []methodResult, tests []dotnetimpact.ChangedTest) bool {
	open := slices.ContainsFunc(tests, func(test dotnetimpact.ChangedTest) bool { return test.Open })
	return open && len(results) > 0 && !slices.ContainsFunc(tests, func(test dotnetimpact.ChangedTest) bool {
		named, _, _ := methodOutcome(results, test)
		return named
	})
}

// failedNameMatches reports whether name, a failed test's name in a VSTest result, names the test method method.
// A parameterized test's name carries its arguments in parentheses, and a fully qualified name carries its class.
func failedNameMatches(name, method string) bool {
	bare, _, _ := strings.Cut(name, "(")
	// MSTest puts a space before the arguments.
	bare = strings.TrimSpace(bare)
	return bare == method || strings.HasSuffix(bare, "."+method)
}

// projectCompileError returns the text of the first C# compile error in output whose file lies under one of dirs, or "".
func projectCompileError(output string, dirs []string) string {
	for line := range strings.Lines(output) {
		match := csharpCompileError.FindStringSubmatch(strings.TrimRight(line, "\r\n"))
		if match == nil {
			continue
		}
		file := filepath.Clean(filepath.FromSlash(match[1]))
		if slices.ContainsFunc(dirs, func(dir string) bool {
			return strings.HasPrefix(file, filepath.Clean(dir)+string(filepath.Separator))
		}) {
			return fmt.Sprintf("%s: %s", filepath.Base(file), match[2])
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
