// budget.go holds the gate config's package time budget and judges a tier run's measured Go test package times by it.
// It also judges the run's test counts and costs, re-runs the touched packages past their budget or baseline once,
// and renders the budget line that closes a call.

package gatecli

import (
	"cmp"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/testcost"
	"github.com/Knatte18/lymnet/farmwire"
)

// packageTime is one Go test package's measured time in a tier run.
type packageTime struct {
	// seconds sums the elapsed time of the package's test binary runs;
	// builds and cached results add nothing.
	seconds float64
	// measured is set once a test binary of the package ran and passed outside the test cache.
	measured bool
	// failed is set when a run of the package failed.
	failed bool
	// tests sums each top-level test's elapsed time over its passes outside the test cache.
	tests map[string]float64
	// cost sums the cost lines of the test binary runs that added to seconds;
	// costed is set once one of them printed a line.
	cost   testcost.Cost
	costed bool
}

// slowestTestsListed caps the tests a budget finding names.
const slowestTestsListed = 5

// budgetPolicy is a call's package time budget.
type budgetPolicy struct {
	// off is set when the call checks no budget: the default budget is 0,
	// or the call runs copies or a temp checkout.
	off        bool
	defaultSec int
	// exempt maps each package with a budget of its own to that budget.
	exempt map[string]int
	// droppable is set for a finalize call over the whole tree, which notices an exempt package within the default.
	// Such a call gives no notice for a package it skipped a watched test of that its tier would have run.
	droppable bool
}

// newBudgetPolicy returns the package time budget of a call of request under cfg.
func newBudgetPolicy(cfg gateslot.Config, request testRequest) budgetPolicy {
	exempt := map[string]int{}
	for _, entry := range cfg.PackageBudgetExempt {
		exempt[entry.Package] = entry.BudgetSec
	}
	return budgetPolicy{
		off:        cfg.PackageBudgetSec == 0 || request.copies > 0 || request.checkoutRoot != "",
		defaultSec: cfg.PackageBudgetSec,
		exempt:     exempt,
		droppable:  request.gate == gateslot.FinalizeGateKey && !request.diff && request.tier0Base == "",
	}
}

// budgetOf returns the budget of pkg in seconds, and whether it is the package's own exemption.
func (p budgetPolicy) budgetOf(pkg string) (int, bool) {
	if seconds, ok := p.exempt[pkg]; ok {
		return seconds, true
	}
	return p.defaultSec, false
}

// overBudget returns the packages of times measured past their budget in a run with no failed package run, sorted.
func (p budgetPolicy) overBudget(times map[string]packageTime) []string {
	var over []string
	for pkg, measured := range times {
		budget, _ := p.budgetOf(pkg)
		if measured.measured && !measured.failed && measured.seconds > float64(budget) {
			over = append(over, pkg)
		}
	}
	slices.Sort(over)
	return over
}

// measurement is the package times of one run of a tier and the machine it ran on.
type measurement struct {
	times map[string]packageTime
	host  string
	// farm is set for a run on a farm, and farmCPUs are the CPUs that farm named for it.
	farm     bool
	farmCPUs farmwire.CPUs
	// void says why the run judged no package's time, such as a kill; empty when it judged them.
	void string
	// farmUnconfirmed is set on a void re-run of a farm run that neither the farm nor this machine could run.
	// It is set too on a re-run that outlived the tier's timeout on a loaded farm.
	farmUnconfirmed bool
	// hostBusy is the larger busy share of the time of the CPUs a run may use on its machine, read around a re-run:
	// just after it, and just before it unless it ran on this machine after a farm run.
	// On a farm it is at least the share of the CPUs a re-run yielded to a landing.
	// It is 0 where the share does not read, as on a farm of an earlier build.
	hostBusy float64
}

// judgeBudget judges the packages of first, a tier run's measurement, against policy.
// touched holds the packages over their budget that the change under test touches.
// rerun is their budget re-run, nil when none ran.
// A package that failed or was never measured is not judged.
// An untouched package over its budget gets a notice,
// and so does a touched one whose re-run came in within it.
// A touched package whose lower time is over its budget is a finding;
// a re-run that judged no time of it leaves the first time standing.
// A farm time whose re-run neither machine could run is unconfirmed, and gets a notice instead.
// So is a farm time whose re-run outlived the tier's timeout on a loaded farm.
// So is a re-run time over the budget when the CPUs a run may use there were at least half busy.
// Other work keeps them busy, and so does a landing the re-run yields to.
// An exempt package a droppable policy measured within the default budget gets a notice that its exemption can go.
// Both lists come sorted by package.
func judgeBudget(policy budgetPolicy, first measurement, touched map[string]bool, rerun *measurement) ([]gateslot.BudgetFinding, []gateslot.BudgetNotice) {
	var findings []gateslot.BudgetFinding
	var notices []gateslot.BudgetNotice
	for _, pkg := range slices.Sorted(maps.Keys(first.times)) {
		measured := first.times[pkg]
		if !measured.measured || measured.failed {
			continue
		}
		budget, exempt := policy.budgetOf(pkg)
		notice := gateslot.BudgetNotice{Package: pkg, Seconds: measured.seconds, Host: first.host, BudgetSec: budget, Exempt: exempt}
		switch {
		case policy.droppable && exempt && measured.seconds <= float64(policy.defaultSec):
			notice.Kind = gateslot.BudgetNoticeDroppable
			notices = append(notices, notice)
			continue
		case measured.seconds <= float64(budget):
			continue
		case !touched[pkg]:
			notice.Kind = gateslot.BudgetNoticeUntouched
			notices = append(notices, notice)
			continue
		}
		finding := gateslot.BudgetFinding{
			Package: pkg, BudgetSec: budget, Exempt: exempt, FirstSeconds: measured.seconds, FirstHost: first.host,
			SlowestTests: slowestTests(measured.tests),
		}
		again, void := rerunTime(rerun, pkg)
		if void != "" {
			if rerun != nil && rerun.farmUnconfirmed {
				notice.Kind, notice.RerunVoid = gateslot.BudgetNoticeRerunVoid, void
				notices = append(notices, notice)
				continue
			}
			finding.RerunVoid = void
			findings = append(findings, finding)
			continue
		}
		if again.seconds <= float64(budget) {
			notice.Kind, notice.RerunSeconds, notice.RerunHost = gateslot.BudgetNoticeRerunUnder, again.seconds, rerun.host
			notices = append(notices, notice)
			continue
		}
		if rerun.hostBusy >= loadedHostBusyShare {
			notice.Kind, notice.RerunSeconds, notice.RerunHost = gateslot.BudgetNoticeRerunLoaded, again.seconds, rerun.host
			notice.HostBusyShare = rerun.hostBusy
			notices = append(notices, notice)
			continue
		}
		finding.RerunSeconds, finding.RerunHost = again.seconds, rerun.host
		if again.seconds < measured.seconds {
			finding.SlowestTests = slowestTests(again.tests)
		}
		findings = append(findings, finding)
	}
	return findings, notices
}

// rerunTime returns the time of pkg in rerun, or why rerun judged none.
func rerunTime(rerun *measurement, pkg string) (packageTime, string) {
	switch {
	case rerun == nil:
		return packageTime{}, "no re-run took place"
	case rerun.void != "":
		return packageTime{}, rerun.void
	}
	again := rerun.times[pkg]
	switch {
	case again.failed:
		return packageTime{}, "it failed in the re-run"
	case !again.measured:
		return packageTime{}, "the re-run measured no time of it"
	}
	return again, ""
}

// slowestTests returns the slowestTestsListed slowest tests of tests, slowest first and by name among equals.
func slowestTests(tests map[string]float64) []gateslot.TestTime {
	slowest := make([]gateslot.TestTime, 0, len(tests))
	for test, seconds := range tests {
		slowest = append(slowest, gateslot.TestTime{Test: test, Seconds: seconds})
	}
	slices.SortFunc(slowest, func(a, b gateslot.TestTime) int {
		return cmp.Or(cmp.Compare(b.Seconds, a.Seconds), strings.Compare(a.Test, b.Test))
	})
	return slowest[:min(len(slowest), slowestTestsListed)]
}

// wholeSlowestTests returns, sorted by package, the slowestTestsListed slowest top-level tests of each package of times.
// A package counts only when a run of it passed outside the test cache and none failed.
// args are the words the caller gave the tests.
// It returns none when they filter the tests or change their cost, since no package then ran as a whole run does.
func wholeSlowestTests(times map[string]packageTime, args []string) []gateslot.PackageTests {
	if slices.ContainsFunc(args, isFilterFlag) || changesCost(args) {
		return nil
	}
	var packages []gateslot.PackageTests
	for _, pkg := range slices.Sorted(maps.Keys(times)) {
		if measured := times[pkg]; measured.measured && !measured.failed && len(measured.tests) > 0 {
			packages = append(packages, gateslot.PackageTests{Package: pkg, Tests: slowestTests(measured.tests)})
		}
	}
	return packages
}

// noticeLine renders the stderr line of notice in the tier or guard run labelled run.
func (p budgetPolicy) noticeLine(run string, notice gateslot.BudgetNotice) string {
	source := "the default"
	if notice.Exempt {
		source = "its exemption"
	}
	took := fmt.Sprintf("gate test: budget notice: %s %s took %.1fs on %s", run, notice.Package, notice.Seconds, notice.Host)
	switch notice.Kind {
	case gateslot.BudgetNoticeDroppable:
		return fmt.Sprintf("%s, within the default budget of %ds, so its exemption of %ds in %s can go",
			took, p.defaultSec, notice.BudgetSec, gateslot.PackageBudgetExemptKeyName())
	case gateslot.BudgetNoticeRerunUnder:
		return fmt.Sprintf("%s, over its budget of %ds, %s, and %.1fs on %s in its re-run, within it, so it passes",
			took, notice.BudgetSec, source, notice.RerunSeconds, notice.RerunHost)
	case gateslot.BudgetNoticeRerunVoid:
		return fmt.Sprintf("%s, over its budget of %ds, %s, and its re-run judged no time, since %s, so that time is unconfirmed and is no finding",
			took, notice.BudgetSec, source, notice.RerunVoid)
	case gateslot.BudgetNoticeRerunLoaded:
		return fmt.Sprintf("%s, over its budget of %ds, %s, and %.1fs on %s in its re-run, around which other work, or a landing the run yielded to, took %.0f%% of the CPUs a run may use there, so that time is unconfirmed and is no finding",
			took, notice.BudgetSec, source, notice.RerunSeconds, notice.RerunHost, notice.HostBusyShare*100)
	}
	return fmt.Sprintf("%s, over its budget of %ds, %s; the change touches no file of it, so it passes", took, notice.BudgetSec, source)
}

// budgetRerunner runs a tier run narrowed to the touched packages once, and returns its result or why it could not run.
// A result with buildFailed set beside a cause says the build the re-run needed failed.
type budgetRerunner func(run tierRun) (tierResult, string)

// checkBudget judges the package times, test counts and costs of result, the run of run whose verdict stands.
// It judges the times against the call's time budget, and the costs against the cost baselines.
// It judges the test counts against the merge base's.
// It runs the touched packages past either once more through rerunner, both kinds in one run.
// A result that judged no code, a vet run and a run that measured no package are left as they are.
// So is a result that kept an edited file, which a re-run could overwrite.
func (e *execution) checkBudget(run tierRun, result tierResult, rerunner budgetRerunner) tierResult {
	if run.vetStep || result.packageTimes == nil || result.refusal != "" || result.buildFailed || result.noVerdict != "" || len(result.record.FarmLacks) > 0 ||
		result.shortage != "" || result.crash != "" || result.pressureStop || result.editedLine != "" || e.ctx.Err() != nil {
		return result
	}
	var first measurement
	var slow map[string]bool
	if !e.budget.off {
		first = measurement{times: result.packageTimes, host: e.hostOf(result.record)}
		slow = e.touchedPackages(run, e.budget.overBudget(first.times))
	}
	judged := e.judgeCosts(run, result)
	again := maps.Clone(judged.touched)
	if again == nil {
		again = map[string]bool{}
	}
	maps.Copy(again, slow)
	var rerun *measurement
	if len(again) > 0 {
		var past []string
		if len(slow) > 0 {
			past = append(past, "over its time budget")
		}
		if len(judged.touched) > 0 {
			past = append(past, "past its cost baseline")
		}
		measured := e.budgetRerun(run, slices.Sorted(maps.Keys(again)), strings.Join(past, " or "), rerunner, &result)
		rerun = &measured
	}
	if !e.budget.off {
		result = e.checkTimes(run, result, first, slow, rerun)
	}
	return e.checkCosts(run, e.checkTestCounts(run, result), judged, rerun)
}

// checkTimes judges first, the package times of result, the run of run whose verdict stands, against the call's budget.
// touched holds the packages over their budget that the change under test touches,
// and rerun is their re-run.
// It writes the findings and notices into the result's record.
// Each notice's line joins the result's log and goes to stderr.
// The result then fails on a finding, as a budget-only result when nothing else failed it.
// Each finding's line joins its causes and log.
// A guard run, which times only the tests it names, gives no notice that an exemption can go.
// Nor does any run for a package it skipped a watched test of that its tier would have run.
func (e *execution) checkTimes(run tierRun, result tierResult, first measurement, touched map[string]bool, rerun *measurement) tierResult {
	policy := e.budget
	policy.droppable = policy.droppable && !run.guardStep
	findings, judged := judgeBudget(policy, first, touched, rerun)
	var notices []gateslot.BudgetNotice
	label := runLabel(run)
	for _, notice := range judged {
		if notice.Kind == gateslot.BudgetNoticeDroppable && run.skipsWatchedIn(notice.Package) {
			continue
		}
		notices = append(notices, notice)
		line := e.budget.noticeLine(label, notice)
		result.log = append(result.log, line+"\n"...)
		printLine(e.request.stderr, line)
	}
	result.record.BudgetFindings, result.record.BudgetNotices = findings, notices
	if len(findings) == 0 {
		return result
	}
	for _, finding := range findings {
		line := gateslot.BudgetFindingLine(label, finding)
		result.log = append(result.log, line+"\n"...)
		result.causes = append(result.causes, line)
	}
	if result.record.ExitCode == 0 {
		result.record.ExitCode, result.record.Outcome = 1, "failed"
		result.budgetOnly = true
	}
	return result
}

// budgetRerun runs packages, the touched packages of run that past names, once more alone with the test cache off.
// It returns their measurement, which names why it judged no time when the re-run could not run or was stopped.
// It also carries the load on the re-run's machine that kept CPUs from the re-run, read just after it.
// The load is read just before the re-run too, unless the re-run came to this machine from a farm run.
// The re-run's log and launches join result's.
// A re-run that failed, or any re-run that left a file or kept an edited one, fails result as a failure of its own.
// So does a failed build the re-run needed, with the build's exit code.
// The result also takes the re-run's line naming the edited files it kept.
func (e *execution) budgetRerun(run tierRun, packages []string, past string, rerunner budgetRerunner, result *tierResult) measurement {
	narrowed, ok := narrowToPackages(run, e.request.root, packages)
	if !ok {
		return measurement{void: "the tier's command takes no package targets, so the package could not run alone"}
	}
	narrowed.measuresLoad = true
	const rerunLine = "gate test: %s ran %s %s, and the change touches it; running it once more alone with the test cache off"
	printLine(e.request.stderr, fmt.Sprintf(rerunLine, runLabel(run), renderTargetList(packages, ", ", "packages"), past))
	result.log = append(result.log, fmt.Sprintf(rerunLine, runLabel(run), strings.Join(packages, ", "), past)+"\n"...)
	// A farm run's re-run is sent to the farm first, where this machine's load says nothing,
	// so no probe window is spent before it.
	var busyBefore float64
	if result.record.Host == "" {
		busyBefore = e.hostBusyShare()
	}
	again, cause := rerunner(narrowed)
	if cause != "" {
		if again.buildFailed {
			built, _ := e.buildOutcome(run)
			result.causes = append(result.causes, fmt.Sprintf("gate test: %s's budget re-run did not run, since the %s failed; see %s", runLabel(run), built.name, built.failureLog))
			if result.record.ExitCode == 0 {
				result.record.ExitCode, result.record.Outcome = built.exit, "failed"
				result.failedHere = result.record.Host != ""
			}
		}
		return measurement{void: cause, farmUnconfirmed: strings.HasPrefix(cause, farmUnconfirmedCause)}
	}
	result.log = append(result.log, again.log...)
	if again.editedLine != "" {
		result.editedLine = again.editedLine
	}
	result.record.BudgetRerun = again.record.Launches
	// A farm run's record names no account of this machine, so a re-run that ran here adds its own.
	if result.record.Host != "" && again.record.Host == "" && again.record.Command != "" && !again.record.Tent {
		result.record.AccountLetter = accountLetter(e.accounts, slices.Concat(e.env, renderTierEnv(run.tier)))
	}
	result.editedLine = again.editedLine
	if void := budgetRerunVoid(e, again); void != "" {
		for _, line := range []string{again.strayLine, again.editedLine} {
			if line == "" {
				continue
			}
			result.causes = append(result.causes, line)
			if result.record.ExitCode == 0 {
				result.record.ExitCode, result.record.Outcome = 1, "failed"
				result.failedHere = result.record.Host != "" && again.record.Host == ""
			}
		}
		return measurement{void: void, farmUnconfirmed: again.record.TimedOut && again.farmBusyShare >= loadedHostBusyShare}
	}
	if again.record.ExitCode != 0 {
		result.cutShort = append(result.cutShort, again.cutShort...)
		result.failures = append(result.failures, again.failures...)
		result.record.Failures = append(result.record.Failures, again.record.Failures...)
		result.record.Failed += again.record.Failed
		result.causes = append(result.causes, fmt.Sprintf("gate test: %s's budget re-run of %s failed with exit %d", runLabel(run), renderTargetList(packages, ", ", "packages"), again.record.ExitCode))
		result.causes = append(result.causes, again.causes...)
		result.unrun = append(result.unrun, again.unrun...)
		if result.record.ExitCode == 0 {
			result.record.ExitCode, result.record.Outcome = again.record.ExitCode, "failed"
			result.prebuiltLost = again.prebuiltLost
			result.failedHere = result.record.Host != "" && again.record.Host == ""
		}
	}
	measured := measurement{
		times: again.packageTimes, host: e.hostOf(again.record), farm: again.record.Host != "", farmCPUs: again.record.FarmCPUs,
		hostBusy: again.farmBusyShare,
	}
	switch {
	case again.busyInOwnSlots != nil:
		measured.hostBusy = max(busyBefore, *again.busyInOwnSlots)
	case again.record.Host == "":
		measured.hostBusy = max(busyBefore, e.hostBusyShare())
	}
	return measured
}

// hostBusyShare returns the busy share the call's load probe reads on this machine, 0 for a call with none.
// Call it while the run holds slots of this machine or the call runs no command here,
// so the share is other work's.
func (e *execution) hostBusyShare() float64 {
	if e.request.hostLoad == nil {
		return 0
	}
	return e.request.hostLoad(e.ctx)
}

// budgetRerunVoid returns why the budget re-run that ended as again judged no package's time, or "" when it judged them.
func budgetRerunVoid(e *execution, again tierResult) string {
	switch {
	case e.ctx.Err() != nil:
		return "the call was cancelled"
	case again.refusal != "":
		return "it could not run: " + again.refusal
	case again.noVerdict != "":
		return "it had no verdict"
	case len(again.record.FarmLacks) > 0:
		return "the farm lacked a dependency of it"
	case again.record.TimedOut:
		return "it outlived the tier's timeout"
	case again.processCapped:
		return "the process cap stopped it"
	case again.memoryStopped:
		return "a memory guard stopped it"
	case failedOnShortage(again) != "":
		return "it failed on a resource shortage"
	case runnerCrash(again) != "":
		return "its test runner crashed"
	case again.packageTimes == nil:
		return "its counter measured no package"
	}
	return ""
}

// narrowToPackages returns run narrowed to packages, as one invocation per module that targets them by directory.
// A package is the import path of a package in a module that run's invocations run in.
// The narrowed run keeps run's args, so its filters and skips, and keeps no test result cache or covered tier.
// It reports false when the tier's command takes no targets or no package lies in those modules.
func narrowToPackages(run tierRun, root string, packages []string) (tierRun, bool) {
	if !gateslot.HoldsTargets(run.tier.Command) {
		return run, false
	}
	modules := runModules(run, root)
	var invocations []invocation
	for _, inv := range run.invocations {
		module := impactset.ModulePath(resolveRunDir(root, inv.dir))
		if module == "" || slices.ContainsFunc(invocations, func(kept invocation) bool { return kept.dir == inv.dir }) {
			continue
		}
		var targets []string
		for _, pkg := range packages {
			if moduleOf(modules, pkg) != module {
				continue
			}
			target := "."
			if rel := strings.TrimPrefix(pkg, module+"/"); rel != pkg {
				target = "./" + rel
			}
			targets = append(targets, target)
		}
		if len(targets) > 0 {
			invocations = append(invocations, invocation{dir: inv.dir, targets: targets})
		}
	}
	if len(invocations) == 0 {
		return run, false
	}
	run.invocations, run.coveredTiers, run.reusedFrom = invocations, nil, nil
	run.tier.TestCache = false
	return run, true
}

// rerunInSlots returns the budget rerunner that runs inside slots the caller holds, with env.
func (e *execution) rerunInSlots(env []string) budgetRerunner {
	return func(run tierRun) (tierResult, string) {
		before, listed, warning := e.untrackedFiles(run)
		return withUncheckedWarning(e.attempter().attempt(e.ctx, e.out, run, env, e.request, before, listed), warning), ""
	}
}

// hostOf returns the machine the run of record ran on: the record's own host, else this machine's name.
func (e *execution) hostOf(record gateslot.RunRecord) string {
	if record.Host != "" {
		return record.Host
	}
	if e.host == "" {
		name, err := machinename.Name()
		if err != nil {
			logger.Warn("gate test: this machine's name did not read; budget lines name it this machine", "cause", err)
			name = "this machine"
		}
		e.host = name
	}
	return e.host
}

// touchedPackages returns the packages of packages whose directory holds a file the change under test touches.
// The change is the diff from the merge base with the parent branch, so a call with no parent branch touches none.
func (e *execution) touchedPackages(run tierRun, packages []string) map[string]bool {
	if len(packages) == 0 {
		return nil
	}
	dirs := e.touchedDirs()
	modules := runModules(run, e.request.root)
	touched := map[string]bool{}
	for _, pkg := range packages {
		if dir := packageDir(modules, pkg); dir != "" && dirs[dir] {
			touched[pkg] = true
		}
	}
	return touched
}

// testsChangedOf returns those of packages whose directory holds a test or fixture file the change touches.
// A fixture file is one under a fixture directory the hub's language table names.
// They keep their order in packages.
func (e *execution) testsChangedOf(run tierRun, packages []string) []string {
	if len(packages) == 0 {
		return nil
	}
	e.touchedDirs()
	modules := runModules(run, e.request.root)
	var changed []string
	for _, pkg := range packages {
		if dir := packageDir(modules, pkg); dir != "" && e.touchedTests[dir] {
			changed = append(changed, pkg)
		}
	}
	return changed
}

// touchedDirs returns the package directories that hold a file the change under test touches, read once per call.
// A file in a directory no package owns, such as testdata, counts for the package directory above it.
// It records the directories that hold a touched test file of any language the hub's table names too,
// and those that hold a touched file under one of the table's fixture directories for Go packages.
func (e *execution) touchedDirs() map[string]bool {
	if e.touched != nil {
		return e.touched
	}
	e.touched, e.touchedTests = map[string]bool{}, map[string]bool{}
	if !e.inHub {
		return e.touched
	}
	base, found, err := parentMergeBase(e.location)
	if err != nil {
		logger.Warn("gate test: could not read the merge base, so the budget counts no package as touched", "cause", err)
	}
	if err != nil || !found {
		return e.touched
	}
	paths, err := impactset.ChangedPaths(e.ctx, e.request.root, base)
	if err != nil {
		logger.Warn("gate test: could not list the changed files, so the budget counts no package as touched", "base", base, "cause", err)
		return e.touched
	}
	extensions := e.cfg.Languages.SourceExtensionsOf(langtable.ScopeGoPackages)
	fixtureDirs := e.cfg.Languages.FixtureDirsOf(langtable.ScopeGoPackages)
	for _, path := range paths {
		dir := owningPackageDir(e.request.root, path, extensions)
		e.touched[dir] = true
		inFixtureDir := slices.ContainsFunc(strings.Split(filepath.ToSlash(filepath.Dir(path)), "/"), func(segment string) bool {
			return slices.Contains(fixtureDirs, segment)
		})
		if inFixtureDir || e.cfg.Languages.IsAnyTestFile(path) {
			e.touchedTests[dir] = true
		}
	}
	return e.touched
}

// owningPackageDir returns the directory of the package that owns the file at the worktree-relative path rel under root.
// A package's source files are those whose extension is one of extensions.
// It is the file's directory, cut at a testdata, underscore or dot directory.
// A source file that no such directory cuts owns its own directory, which is no package's once it is deleted.
// Any other file climbs to the nearest directory holding a source file, and is root when none does.
func owningPackageDir(root, rel string, extensions []string) string {
	parts := strings.Split(filepath.ToSlash(filepath.Dir(rel)), "/")
	cut := false
	for i, part := range parts {
		if part == "testdata" || strings.HasPrefix(part, "_") || (strings.HasPrefix(part, ".") && part != ".") {
			parts, cut = parts[:i], true
			break
		}
	}
	dir := filepath.Join(root, filepath.FromSlash(strings.Join(parts, "/")))
	if slices.Contains(extensions, filepath.Ext(rel)) && !cut {
		return dir
	}
	for dir != root && strings.HasPrefix(dir, root) && !holdsSourceFile(dir, extensions) {
		dir = filepath.Dir(dir)
	}
	return dir
}

// holdsSourceFile reports whether dir holds a file whose extension is one of extensions;
// a directory that cannot be read holds none.
func holdsSourceFile(dir string, extensions []string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(entries, func(entry os.DirEntry) bool {
		return !entry.IsDir() && slices.Contains(extensions, filepath.Ext(entry.Name()))
	})
}

// budgetRuns collects a call's budget findings for the budget line that closes it.
type budgetRuns struct {
	// packages names the packages of every finding, in plan order.
	packages []string
	// testsChanged names those of packages whose test files the change under test touches, in plan order.
	testsChanged []string
	// baselinesBehind names those of packages whose cost finding names a landing the tree lacks, in plan order.
	baselinesBehind []string
	// othersStand is set once a failure other than a budget finding happened.
	othersStand bool
}

// add records the run that ended as end.
func (b *budgetRuns) add(end runEnd) {
	switch {
	case len(end.budget) > 0:
		b.packages = append(b.packages, end.budget...)
		b.testsChanged = append(b.testsChanged, end.testsChanged...)
		b.baselinesBehind = append(b.baselinesBehind, end.baselinesBehind...)
		b.othersStand = b.othersStand || !end.budgetOnly
	case end.blockedBy != "" || end.code != 0:
		b.othersStand = true
	}
}

// printLine writes the budget line to stderr when a run of the call had a finding, and nothing otherwise.
func (b budgetRuns) printLine(stderr io.Writer) {
	if len(b.packages) == 0 {
		return
	}
	printLine(stderr, gateslot.BudgetLine(b.packages, b.testsChanged, b.baselinesBehind, b.othersStand))
}

// budgetUnconfirmed reports whether record's budget re-run confirmed no time, or a CPU time only on a loaded host.
func budgetUnconfirmed(record gateslot.RunRecord) bool {
	return len(record.CostUnconfirmed) > 0 || slices.ContainsFunc(record.BudgetNotices, func(notice gateslot.BudgetNotice) bool {
		return notice.Kind == gateslot.BudgetNoticeRerunVoid || notice.Kind == gateslot.BudgetNoticeRerunLoaded
	})
}

// unconfirmedBudgetLine returns the stderr line of the passing run labelled label whose budget re-run confirmed nothing.
func unconfirmedBudgetLine(label string) string {
	return gateslot.UncarriedPassLine(label+" ran a package over its budget or cost baseline and its re-run confirmed nothing, as its budget notice says",
		"re-run the same command once a machine that can run it is free of other load")
}

// findingPackages returns the packages record's time, test count and cost findings name, in that order,
// and those of its cost findings that name a landing the tree under test lacks.
func findingPackages(record gateslot.RunRecord) (budget, behind []string) {
	for _, finding := range record.BudgetFindings {
		budget = append(budget, finding.Package)
	}
	for _, rise := range record.TestCountFindings {
		budget = append(budget, rise.Package)
	}
	for _, overrun := range record.CostFindings {
		budget = append(budget, overrun.Package)
		if overrun.LackedCommit != "" {
			behind = append(behind, overrun.Package)
		}
	}
	return budget, behind
}
