// budgetrecord.go holds what a tier run record keeps of the package budget, the cost ratchet and the test count check:
// time budget findings and notices, and packages' measured costs, slowest tests, test count rises and cost rises.
// It renders and finds the budget line, and renders the line of one package's finding.

package gateslot

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/testcost"
)

// BudgetFinding is one Go test package that ran over its time budget in a tier run and in that run's budget re-run.
// A re-run that judged no time leaves the first run's time standing.
// A farm run's re-run that neither the farm nor this machine could run is the exception: it makes no finding.
type BudgetFinding struct {
	Package string `json:"package"`
	// BudgetSec is the budget the package was judged against.
	BudgetSec int `json:"budget_sec"`
	// Exempt says the budget is the package's own gate.package_budget_exempt entry rather than the default.
	Exempt bool `json:"exempt,omitempty"`
	// FirstSeconds is the package's time in the tier run, and FirstHost the machine it ran on.
	FirstSeconds float64 `json:"first_seconds"`
	FirstHost    string  `json:"first_host"`
	// RerunSeconds is the package's time in the re-run, and RerunHost the machine it ran on; unset when RerunVoid is set.
	RerunSeconds float64 `json:"rerun_seconds,omitempty"`
	RerunHost    string  `json:"rerun_host,omitempty"`
	// RerunVoid says why the re-run judged no time of the package, such as a kill or a failed test; empty when it did.
	RerunVoid string `json:"rerun_void,omitempty"`
	// SlowestTests are the slowest top-level tests of the measurement whose time counted, slowest first.
	SlowestTests []TestTime `json:"slowest_tests,omitempty"`
}

// TestTime is one top-level test's elapsed time in a tier run.
type TestTime struct {
	Test    string  `json:"test"`
	Seconds float64 `json:"seconds"`
}

// PackageTests is one Go test package's slowest top-level tests in a tier run, slowest first.
type PackageTests struct {
	Package string     `json:"package"`
	Tests   []TestTime `json:"tests"`
}

// The kinds of a BudgetNotice.
const (
	// BudgetNoticeUntouched is a package over its budget that the change under test touches no file of, so it passes.
	BudgetNoticeUntouched = "untouched"
	// BudgetNoticeRerunUnder is a touched package over its budget whose re-run came in within it, so it passes.
	BudgetNoticeRerunUnder = "rerun-under"
	// BudgetNoticeRerunVoid is a touched package over its budget on the farm whose re-run judged no time.
	// Neither machine could run the re-run, or it outlived the tier's timeout on a loaded farm.
	// The package's time is unconfirmed and makes no finding.
	BudgetNoticeRerunVoid = "rerun-void"
	// BudgetNoticeRerunLoaded is a touched package over budget twice whose re-run had at least half its usable CPUs busy.
	// Other work keeps them busy, and so does a landing the re-run yields to.
	// Its time is unconfirmed and makes no finding.
	BudgetNoticeRerunLoaded = "rerun-loaded"
	// BudgetNoticeDroppable is an exempt package a whole Finalize call measured within the default budget,
	// so its exemption can go.
	BudgetNoticeDroppable = "droppable"
)

// BudgetNotice is one Go test package whose time a tier run reports without failing on it.
type BudgetNotice struct {
	Package string `json:"package"`
	// Kind is one of the BudgetNotice kinds, such as BudgetNoticeUntouched.
	Kind string `json:"kind"`
	// Seconds is the package's time in the tier run, and Host the machine it ran on.
	Seconds float64 `json:"seconds"`
	Host    string  `json:"host"`
	// RerunSeconds and RerunHost are its re-run time and machine, set for BudgetNoticeRerunUnder and BudgetNoticeRerunLoaded.
	RerunSeconds float64 `json:"rerun_seconds,omitempty"`
	RerunHost    string  `json:"rerun_host,omitempty"`
	// HostBusyShare is the share of the time of the CPUs a run may use on the re-run's host that other work kept busy,
	// or that the re-run yielded to a landing.
	// It is set for BudgetNoticeRerunLoaded alone.
	HostBusyShare float64 `json:"host_busy_share,omitempty"`
	// RerunVoid says why the budget re-run judged no time of it, set for BudgetNoticeRerunVoid alone.
	RerunVoid string `json:"rerun_void,omitempty"`
	// BudgetSec is the budget the package was judged against, its exemption's for BudgetNoticeDroppable.
	BudgetSec int `json:"budget_sec"`
	// Exempt says BudgetSec is the package's own gate.package_budget_exempt entry.
	Exempt bool `json:"exempt,omitempty"`
}

// PackageCost is what one Go test package's test binary runs cost in a tier run, summed over the run's commands.
type PackageCost struct {
	Package string `json:"package"`
	testcost.Cost
}

// CostOverrun is one Go test package whose cost in a tier run rose past what its cost baseline allows.
type CostOverrun struct {
	Package string `json:"package"`
	// Host is the machine the run measured the package on, whose CPU baseline it was judged against.
	Host string `json:"host"`
	// Rises are the measures past their allowance.
	Rises []CostRise `json:"rises"`
	// Repeated says the package's re-run measured each of Rises past its allowance again.
	// It is unset when the run alone measured one of them, such as when the re-run judged no cost of the package.
	Repeated bool `json:"repeated,omitempty"`
	// LackedCommit is the commit of a landing that lowered a count or CPU time baseline of the package,
	// or over whose figure one of its rises is within the allowance, taken over the baseline or that figure.
	// It is set when the parent branch holds that commit and the tree under test lacks it.
	// Such a rise may be the parent branch's rather than the change's own, so merging that branch comes first.
	LackedCommit string `json:"lacked_commit,omitempty"`
	// Origins says, per rise and in the order of Rises, where the baseline it rose past was measured.
	// A notice holds none unless it is of a rise that the tree under test had, bar what a change may add, before the change.
	Origins []RiseOrigin `json:"origins,omitempty"`
}

// RiseOrigin is where the baseline of one CostRise was measured, and what a landing measured of the same figure.
// The figure of the newest landing the tree under test holds tells the change's share of the rise.
type RiseOrigin struct {
	// Measure is the rise's own Measure.
	Measure string `json:"measure"`
	// Tier is the tier whose runs the baseline holds: the run's own, or one that covers it.
	Tier int `json:"tier"`
	// RunTier is the tier of the run that rose past the baseline.
	RunTier int `json:"run_tier"`
	// Source is the measurement that set the baseline.
	Source FigureSource `json:"source"`
	// Landed is the newest landing's measurement, nil when the record keeps none that compares with the rise.
	Landed *LandedFigure `json:"landed,omitempty"`
	// Held is the measurement of the newest landing the tree under test holds, nil when none is known.
	// What the rise measured beyond it is the change's own share.
	Held *LandedFigure `json:"held,omitempty"`
}

// LandedFigure is one measure of a package as a landing measured it.
type LandedFigure struct {
	FigureSource
	Value float64 `json:"value"`
}

// TestCountRise is one Go test package whose test files declare more tests than they did at the merge base.
// A count is the package's top-level test functions and subtest calls, so a row added to a table counts nothing.
type TestCountRise struct {
	Package string `json:"package"`
	// Baseline is the package's count at the merge base with the parent branch, and Counted its count in the tree under test.
	Baseline int `json:"baseline"`
	Counted  int `json:"counted"`
}

const (
	// CPUMeasure is the Measure of a CostRise in CPU time.
	CPUMeasure = "CPU seconds"
	// CPUSlackSeconds is the CPU time a package may spend past what the factor allows over its baseline.
	// CPU time sampled on a shared host varies by a fraction of a second between runs of the same tests,
	// so a rise within it is noise and never a finding.
	CPUSlackSeconds = 1.0
)

// CostRise is one measure of a package past what its baseline allows.
type CostRise struct {
	// Measure names the measure, such as `git calls` or `CPU seconds`.
	Measure  string  `json:"measure"`
	Baseline float64 `json:"baseline"`
	Measured float64 `json:"measured"`
	// Allowed is the most the measure could reach without counting as a rise.
	Allowed float64 `json:"allowed"`
}

const (
	// budgetFindingsPrefix opens the budget line.
	budgetFindingsPrefix = "budget findings: "
	// budgetOthersClause opens the budget line's second clause, which states whether another failure stands.
	budgetOthersClause = " other failures: "
	// budgetOthersNone is the second clause's word when no other failure stands beside the findings.
	budgetOthersNone = "none"
	// budgetOthersStand is the second clause's word when another failure stands beside the findings.
	budgetOthersStand = "stand"
	// budgetTestsClause opens the budget line's third clause, which names the packages with test or fixture edits.
	budgetTestsClause = " tests changed: "
	// budgetTestsNone is the third clause's word when the change edits no test or fixture file of the named packages.
	budgetTestsNone = "none"
	// budgetBehindClause opens the budget line's optional fourth clause.
	// It names the packages whose cost finding names a landing that the tree under test lacks.
	budgetBehindClause = " baselines behind: "
	// budgetFindingPrefix opens the line of one package's budget finding, of its time, its cost or its test count.
	budgetFindingPrefix = "gate test: budget finding: "
	// budgetWayForward is the way forward of a time budget finding.
	// It names no exemption, since a run's agent cannot write one.
	budgetWayForward = "cut each over-budget package's tests to fewer, broader ones until it runs within its time budget"
	// costWayForward is the way forward of a cost finding.
	costWayForward = "cut its tests to fewer, broader ones " +
		"until it costs no more than its baseline allows or this change adds no more than the allowance to what the newest landing it holds measured; " +
		"when the change must make it costlier, state why with lym gate baseline raise <package> --reason <why>, then re-run the same command"
	// costMergeWayForward is the way forward of a cost finding that names a landing the tree lacks.
	// That landing lowered a baseline, or the rise is within the allowance over what it measured.
	costMergeWayForward = "merge the parent branch, which holds that landing, into this branch and commit the merge, " +
		"then re-run the same command; " +
		"cut its tests or state a rise only when the finding still stands after the merge"
	// testCountWayForward is the way forward of a test count finding.
	testCountWayForward = "make each new test a row or an assertion of an existing table-driven test or flow of the package, " +
		"as the test-economy rule asks; when no test of the package covers the new test's area, " +
		"state why with lym gate baseline raise <package> --reason <why>, name the new test in the change description, " +
		"then re-run the same command"
	// budgetLineWayForward is the way forward of the budget line, which may name packages of every kind of finding.
	budgetLineWayForward = "act on each named package's budget finding line: " +
		"merge the parent branch first where the line says this branch lacks a landing that lowered a cost baseline " +
		"or whose figure a rise is within the allowance of, " +
		"else cut its tests to fewer, broader ones, " +
		"or, for a cost or a test count the change must raise, state why with lym gate baseline raise <package> --reason <why>"
)

// TestCountFindingLine renders the line of rise, a test count finding in the tier run labelled run.
// It opens as a time budget finding's line does, so it is dropped and found as those lines are.
func TestCountFindingLine(run string, rise TestCountRise) string {
	return budgetFindingPrefix + run + " " + TestCountRiseText(rise)
}

// TestCountRiseText renders rise with both counts and its way forward, naming no run.
func TestCountRiseText(rise TestCountRise) string {
	return fmt.Sprintf("%s declares %d tests, past the %d it declares at the merge base with the parent branch, "+
		"counting top-level test functions and subtest calls; way forward: %s",
		rise.Package, rise.Counted, rise.Baseline, testCountWayForward)
}

// TestCountNoticeLine renders the line of rise in the tier run labelled run when a later call judges the count.
// It is no finding's line, so it does not read as a failure.
func TestCountNoticeLine(run string, rise TestCountRise) string {
	return fmt.Sprintf("gate test: budget notice: %s %s declares %d tests, past the %d it declares at the merge base with the parent branch; "+
		"later cards of the plan may delete tests, so this call passes it, and the card gate call over the batch's committed cards judges the count",
		run, rise.Package, rise.Counted, rise.Baseline)
}

// BudgetLine renders the budget line of a result holding a finding of time, cost or test count.
// packages are the import paths of the packages the findings name, which the line names sorted and once each.
// testsChanged are those of packages whose test or fixture files the change edits, which the line names likewise.
// behind are those of packages whose cost finding names a landing the tree lacks.
// The line names them likewise in a clause of their own, which it leaves out when there are none.
// othersStand says another failure stands beside the findings, such as a failed test, build or lint step.
func BudgetLine(packages, testsChanged, behind []string, othersStand bool) string {
	others := budgetOthersNone
	if othersStand {
		others = budgetOthersStand
	}
	named := slices.Compact(slices.Sorted(slices.Values(packages)))
	tests := budgetTestsNone
	if len(testsChanged) > 0 {
		tests = strings.Join(slices.Compact(slices.Sorted(slices.Values(testsChanged))), ", ")
	}
	behindClause := ""
	if len(behind) > 0 {
		behindClause = ";" + budgetBehindClause + strings.Join(slices.Compact(slices.Sorted(slices.Values(behind))), ", ")
	}
	return fmt.Sprintf("%s%s;%s%s;%s%s%s; way forward: %s",
		budgetFindingsPrefix, strings.Join(named, ", "), budgetOthersClause, others, budgetTestsClause, tests, behindClause, budgetLineWayForward)
}

// BudgetLineFacts is what a budget line states.
type BudgetLineFacts struct {
	// Packages names the packages of the findings, joined by ", ".
	Packages string
	// OthersStand says another failure stands beside the findings.
	OthersStand bool
	// TestsChanged names, joined by ", ", the named packages whose test or fixture files the change under test edits.
	// It is empty when the change edits none of them, or when the line states nothing of their tests.
	TestsChanged string
	// TestsStated says the line states which named packages' test or fixture files the change edits.
	TestsStated bool
	// BaselinesBehind names, joined by ", ", the packages whose cost finding names a landing the tree lacks.
	// It is empty when the line names none.
	BaselinesBehind string
}

// BudgetFindingLine renders the line of finding in the tier or guard run labelled run.
// It names the package, each measured time with its host, the budget and the slowest tests of the time that counted.
// It never ends with a colon, so it does not read as a failed test in a failure report.
func BudgetFindingLine(run string, finding BudgetFinding) string {
	took := fmt.Sprintf("%s took %.1fs on %s", finding.Package, finding.FirstSeconds, finding.FirstHost)
	if finding.RerunVoid != "" {
		took += fmt.Sprintf(" and its re-run judged no time, since %s, so that time stands", finding.RerunVoid)
	} else {
		took += fmt.Sprintf(" and %.1fs on %s in its re-run", finding.RerunSeconds, finding.RerunHost)
	}
	slowest := "no top-level test of it passed"
	if len(finding.SlowestTests) > 0 {
		tests := make([]string, len(finding.SlowestTests))
		for i, test := range finding.SlowestTests {
			tests[i] = fmt.Sprintf("%s %.1fs", test.Test, test.Seconds)
		}
		slowest = "slowest tests: " + strings.Join(tests, ", ")
	}
	return fmt.Sprintf("%s%s %s, over its budget of %ds, %s; %s; way forward: %s",
		budgetFindingPrefix, run, took, finding.BudgetSec, budgetSource(finding.Exempt), slowest, budgetWayForward)
}

// CostFindingLine renders the line of overrun, a cost finding in the tier run labelled run.
// It opens as a time budget finding's line does, so it is dropped and found as those lines are.
// It names the package, the machine and each rise with its baseline and allowance.
// It says whether the re-run measured each rise again, so a reader tells a repeated rise from a single sample.
// For a CPU rise it says how much slack for noise the allowance holds.
// It names where each baseline was measured and what the newest landing measured, or how to get the parent branch's cost.
// It names the change's own share of each rise where a landing the branch holds tells it.
func CostFindingLine(run string, overrun CostOverrun) string {
	samples := "in its run, and its re-run could not measure every rise again"
	if overrun.Repeated {
		samples = "in its run, and its re-run measured every rise past its allowance again"
	}
	rises := RisesText(overrun.Rises)
	if slices.ContainsFunc(overrun.Rises, func(rise CostRise) bool { return rise.Measure == CPUMeasure }) {
		rises += fmt.Sprintf(", the CPU allowance holding %gs of slack for noise", CPUSlackSeconds)
	}
	wayForward := costWayForward
	if overrun.LackedCommit != "" {
		rises += fmt.Sprintf("; this branch lacks %s, a landing that lowered a cost baseline of this package "+
			"or measured a figure a rise of it is within the allowance of", overrun.LackedCommit)
		wayForward = costMergeWayForward
	}
	return fmt.Sprintf("%s%s %s rose past its cost baseline on %s %s: %s%s; way forward: %s",
		budgetFindingPrefix, run, overrun.Package, overrun.Host, samples, rises, AddedText(overrun)+originsText(overrun), wayForward)
}

// AddedText renders what the change added to each rise of overrun, as clauses that each open with "; ".
// It leaves out a rise whose origin names no landing the tree under test holds.
// It names the tier a landing's figure was measured in when that is not the run's own.
func AddedText(overrun CostOverrun) string {
	var text strings.Builder
	for i, origin := range overrun.Origins {
		if origin.Held == nil {
			continue
		}
		added := max(overrun.Rises[i].Measured-origin.Held.Value, 0)
		source := sourceText(origin.Held.FigureSource)
		if origin.Tier != origin.RunTier {
			source += fmt.Sprintf(", measured in %s, whose runs hold at least this run's tests", tierKey(origin.Tier))
		}
		fmt.Fprintf(&text, "; this change added %s %s to the %s the newest landing this branch holds measured%s",
			measureText(added, 1), origin.Measure, measureText(origin.Held.Value, 1), source)
	}
	return text.String()
}

// originsText renders overrun's origins as clauses that each open with "; ", empty when it has none.
// It closes with how to measure the parent branch's cost when the record keeps no landing's figure of a rise.
func originsText(overrun CostOverrun) string {
	var text strings.Builder
	var unmeasured []string
	runTier := 0
	for _, origin := range overrun.Origins {
		fmt.Fprintf(&text, "; the %s baseline was measured in %s%s", origin.Measure, tierKey(origin.Tier), sourceText(origin.Source))
		if origin.Landed == nil {
			unmeasured = append(unmeasured, origin.Measure)
			runTier = origin.RunTier
			continue
		}
		newest := "the newest landing's run"
		if origin.Measure == CPUMeasure {
			newest += " on that machine"
		}
		fmt.Fprintf(&text, ", and %s measured %s%s", newest, measureText(origin.Landed.Value, 1), sourceText(origin.Landed.FigureSource))
	}
	if len(unmeasured) == 0 {
		return text.String()
	}
	machine := ""
	if slices.Contains(unmeasured, CPUMeasure) {
		machine = fmt.Sprintf(" on %s, since a CPU time compares only on one machine, "+
			"with --host local or --host farm as it takes to run there", overrun.Host)
	}
	fmt.Fprintf(&text, "; no landing's %s to compare with are recorded, so to tell this change's share from the parent branch's, "+
		"ask the session of the parent branch to run lym gate test --no-carry --tier %d %s in its worktree%s, "+
		"and right after that run to read the package's entry in lym gate report, "+
		"adding --slug <the parent worktree's slug> when it has one, and to check that the entry's cost names that run's host and start",
		strings.Join(unmeasured, " or "), runTier, overrun.Package, machine)
	return text.String()
}

// sourceText renders where source was measured, such as ` on host-a at landing 1a2b3c on 2026-12-01`.
func sourceText(source FigureSource) string {
	text := ""
	if source.Host != "" {
		text = " on " + source.Host
	}
	if source.Commit == "" {
		text += " at a landing the record does not name"
	} else {
		text += " at landing " + source.Commit
	}
	if !source.At.IsZero() {
		text += " on " + source.At.Format(time.DateOnly)
	}
	return text
}

// RisesText renders rises as one clause per rise, joined by commas.
// A clause reads such as `git calls 40, 4 past the 36 a baseline of 30 allows`, naming the margin past the allowance.
// A clause's figures share the fewest decimals at which the measured value, the allowance and the margin read apart,
// so a rise never prints as equal to its allowance.
func RisesText(rises []CostRise) string {
	clauses := make([]string, len(rises))
	for i, rise := range rises {
		digits := riseDecimals(rise)
		clauses[i] = fmt.Sprintf("%s %s, %s past the %s a baseline of %s allows", rise.Measure,
			measureText(rise.Measured, digits), measureText(rise.Measured-rise.Allowed, digits),
			measureText(rise.Allowed, digits), measureText(rise.Baseline, digits))
	}
	return strings.Join(clauses, ", ")
}

// riseDecimalsMost caps the decimals a rise's figures are rounded to,
// past which each figure renders in its shortest exact form.
const riseDecimalsMost = 6

// riseDecimals returns the decimals the figures of rise render with, -1 for each figure's shortest exact form.
// Whole figures render with none.
// Any other rise takes the fewest decimals, from one, at which its measured value and allowance differ.
// Its margin past the allowance must not read as zero there either, nor a baseline that is not whole.
func riseDecimals(rise CostRise) int {
	margin := rise.Measured - rise.Allowed
	if isWhole(rise.Measured) && isWhole(rise.Allowed) && isWhole(rise.Baseline) {
		return 0
	}
	for digits := 1; digits <= riseDecimalsMost; digits++ {
		rounded := func(value float64) string { return strconv.FormatFloat(value, 'f', digits, 64) }
		if rounded(rise.Measured) != rounded(rise.Allowed) && strings.Trim(rounded(margin), "0.") != "" &&
			(isWhole(rise.Baseline) || strings.Trim(rounded(rise.Baseline), "0.") != "") {
			return digits
		}
	}
	return -1
}

// measureText renders a measure's value: a whole number without a fraction, any other with digits decimals.
func measureText(value float64, digits int) string {
	if isWhole(value) {
		return strconv.FormatFloat(value, 'f', 0, 64)
	}
	return strconv.FormatFloat(value, 'f', digits, 64)
}

// isWhole reports whether value has no fraction.
func isWhole(value float64) bool {
	return value == math.Trunc(value)
}

// budgetSource names where a budget comes from: the package's own exemption or the default.
func budgetSource(exempt bool) string {
	if exempt {
		return "its exemption"
	}
	return "the default"
}

// FindBudgetFindings reads the first budget line in log.
// The budget line is that of a result holding a test package over its time budget, cost baseline or test count,
// with or without other failures.
// The line opens with `budget findings: ` and names the packages' import paths joined by ", ".
// It goes on with `; other failures: none` or `; other failures: stand`.
// Then comes `; tests changed: ` with `none` or the packages whose test or fixture files the change edits.
// Then may come `; baselines behind: ` with the packages whose cost finding names a landing the tree lacks.
// Last comes `; way forward: ` with the way forward.
// The package lists hold no semicolon.
// A second clause naming neither word reads as another failure standing, so a malformed line never hides a failure.
// A line with no tests clause states nothing of the packages' tests.
// ok is false when log holds no budget line.
func FindBudgetFindings(log string) (facts BudgetLineFacts, ok bool) {
	for _, line := range strings.Split(log, "\n") {
		rest, found := strings.CutPrefix(strings.TrimRight(line, "\r"), budgetFindingsPrefix)
		if !found {
			continue
		}
		packages, rest, _ := strings.Cut(rest, ";")
		others, rest, _ := strings.Cut(strings.TrimPrefix(rest, budgetOthersClause), ";")
		facts = BudgetLineFacts{Packages: packages, OthersStand: others != budgetOthersNone}
		if tests, stated := strings.CutPrefix(rest, budgetTestsClause); stated {
			tests, rest, _ = strings.Cut(tests, ";")
			facts.TestsStated = true
			if tests != budgetTestsNone {
				facts.TestsChanged = tests
			}
		}
		if behind, stated := strings.CutPrefix(rest, budgetBehindClause); stated {
			facts.BaselinesBehind, _, _ = strings.Cut(behind, ";")
		}
		return facts, true
	}
	return BudgetLineFacts{}, false
}

// BudgetFindingLines returns each budget finding line in log once, in order, without its prefix and its way forward.
// A line a failure report repeats indented counts once.
// A cost finding's line names the package, the machine and each rise with its baseline and allowance.
// A time finding's line names the package's measured times and its budget.
// It returns nil when log holds no such line.
func BudgetFindingLines(log string) []string {
	var findings []string
	for _, line := range strings.Split(log, "\n") {
		rest, found := strings.CutPrefix(strings.TrimLeft(strings.TrimRight(line, "\r"), " "), budgetFindingPrefix)
		if !found {
			continue
		}
		finding, _, _ := strings.Cut(rest, "; way forward: ")
		if !slices.Contains(findings, finding) {
			findings = append(findings, finding)
		}
	}
	return findings
}

// IsBudgetFindingLine reports whether line is one package's budget finding line, indented or not.
func IsBudgetFindingLine(line string) bool {
	return strings.HasPrefix(strings.TrimLeft(line, " "), budgetFindingPrefix)
}

// WithoutBudgetLines returns log with every budget line and every budget finding's line left out.
// That includes the indented ones of a failure report.
// It serves a reader that must never act on one, such as a cold fixer handed the test failures beside it.
func WithoutBudgetLines(log string) string {
	lines := strings.SplitAfter(log, "\n")
	lines = slices.DeleteFunc(lines, func(line string) bool {
		return strings.HasPrefix(line, budgetFindingsPrefix) || IsBudgetFindingLine(line)
	})
	return strings.Join(lines, "")
}
