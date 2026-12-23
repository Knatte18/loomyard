// ratchet.go holds the cost ratchet of a tier run.
// It judges each Go test package's measured cost against its baseline in the hub's cost baseline record.
// It collects the measurements of a finalize call, which wait in that record until the task's work lands.

package gatecli

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/testcost"
)

// costCount is one count of a package's cost that the ratchet judges.
type costCount struct {
	name string
	// floor returns the least rise over base that counts, whatever the margin allows,
	// so a count's noise never fails a call.
	floor func(base float64) float64
	of    func(testcost.Counts) float64
	// source picks where a baseline's count was measured, nil when the baseline does not say.
	source func(gateslot.CountsSource) *gateslot.FigureSource
}

// fixedFloor returns a floor of least at every baseline.
func fixedFloor(least float64) func(float64) float64 {
	return func(float64) float64 { return least }
}

// costCounts are the counts the ratchet judges, in the order a finding names them.
// The kernel counts are not among them: they are recorded and reported until their spread between runs is known.
var costCounts = []costCount{
	{name: "processes", floor: fixedFloor(2), of: func(c testcost.Counts) float64 { return float64(c.Processes) },
		source: func(s gateslot.CountsSource) *gateslot.FigureSource { return s.Processes }},
	{name: "git calls", floor: fixedFloor(2), of: func(c testcost.Counts) float64 { return float64(c.GitCalls) },
		source: func(s gateslot.CountsSource) *gateslot.FigureSource { return s.GitCalls }},
	{name: "tmux servers", floor: fixedFloor(1), of: func(c testcost.Counts) float64 { return float64(c.TmuxServers) },
		source: func(s gateslot.CountsSource) *gateslot.FigureSource { return s.TmuxServers }},
	{name: "sleep seconds", floor: gateslot.SleepSlack, of: func(c testcost.Counts) float64 { return c.SleepSeconds },
		source: func(s gateslot.CountsSource) *gateslot.FigureSource { return s.SleepSeconds }},
}

// ratchetPolicy is a call's cost ratchet.
// Its zero value judges nothing.
type ratchetPolicy struct {
	// on is set for a call inside a hub with no copies, temp checkout, test filter or flag that changes a run's cost.
	// A run with any of them costs what no whole package's run usually does.
	on bool
	// countMargin is `gate.package_count_margin` and cpuFactor `gate.package_cpu_factor`.
	countMargin float64
	cpuFactor   float64
	// records is set for a finalize call, whose passing runs' measurements the call keeps.
	records bool
	// covering maps a tier number to the numbers of the tiers whose runs cover it, lowest first.
	covering map[int][]int
	// path is the hub's cost baseline record.
	path string
	// now is the moment the call judges a stated rise's hold at.
	now time.Time
	// baselines is the record as the call read it, nil until a judgment reads it.
	baselines *gateslot.PackageBaselines
	// testCounts maps the import path of each package whose test files the change touches to its test counts.
	// It is nil until the test count check reads them.
	testCounts map[string]testCount
}

// newRatchetPolicy returns the cost ratchet of a call of request under cfg at now.
// hubGateDir is the hub's gate directory; an empty one, for a call outside a hub, judges nothing.
func newRatchetPolicy(cfg gateslot.Config, request testRequest, hubGateDir string, now time.Time) ratchetPolicy {
	covering := map[int][]int{}
	for key, tier := range cfg.Tiers {
		number, err := strconv.Atoi(strings.TrimPrefix(key, "tier"))
		if err != nil {
			continue
		}
		for _, covered := range tier.Covers {
			covering[covered] = append(covering[covered], number)
		}
	}
	for _, numbers := range covering {
		slices.Sort(numbers)
	}
	return ratchetPolicy{
		on: hubGateDir != "" && request.copies == 0 && request.checkoutRoot == "" &&
			!slices.ContainsFunc(request.args, isFilterFlag) && !changesCost(request.args),
		countMargin: cfg.PackageCountMargin,
		cpuFactor:   cfg.PackageCPUFactor,
		records:     request.gate == gateslot.FinalizeGateKey,
		covering:    covering,
		path:        gateslot.BaselinesPath(hubGateDir),
		now:         now,
	}
}

// baselineOf returns pkg's baseline in tier, else its baseline in the lowest tier that covers tier.
// The number it returns is the tier that holds the baseline.
// A covering tier runs at least the covered tier's tests, so its figures bound the covered tier's from above.
func (p ratchetPolicy) baselineOf(baselines gateslot.PackageBaselines, pkg string, tier int) (gateslot.TierBaseline, int, bool) {
	for _, number := range append([]int{tier}, p.covering[tier]...) {
		if baseline, found := baselines.Of(pkg, number, p.now); found {
			return baseline, number, true
		}
	}
	return gateslot.TierBaseline{}, 0, false
}

// overruns returns the packages of times past what their baseline in baselines allows.
// times were measured in a run of tier on host.
// A package that failed, was never measured or printed no cost line is not judged.
// Nor is one with no baseline in tier or in a tier that covers it.
// A count is past its baseline when it exceeds the baseline by more than both the margin's share and its floor.
// The CPU time is judged only against the baseline of the same host, and only while cpuFactor is set;
// it is past it when it exceeds the baseline times the factor plus gateslot.CPUSlackSeconds.
// The list comes sorted by package.
func (p ratchetPolicy) overruns(baselines gateslot.PackageBaselines, tier int, host string, times map[string]packageTime) []gateslot.CostOverrun {
	var overruns []gateslot.CostOverrun
	for _, pkg := range slices.Sorted(maps.Keys(times)) {
		measured := times[pkg]
		if !measured.measured || measured.failed || !measured.costed {
			continue
		}
		baseline, _, found := p.baselineOf(baselines, pkg, tier)
		if !found {
			continue
		}
		var rises []gateslot.CostRise
		for _, count := range costCounts {
			base, got := count.of(baseline.Counts), count.of(measured.cost.Counts)
			if allowed := base + max(base*p.countMargin, count.floor(base)); got > allowed {
				rises = append(rises, gateslot.CostRise{Measure: count.name, Baseline: base, Measured: got, Allowed: allowed})
			}
		}
		if base, found := baseline.CPUSeconds[host]; found && p.cpuFactor > 0 {
			got := measured.cost.CPUSeconds()
			if allowed := base*p.cpuFactor + gateslot.CPUSlackSeconds; got > allowed {
				rises = append(rises, gateslot.CostRise{Measure: gateslot.CPUMeasure, Baseline: base, Measured: got, Allowed: allowed})
			}
		}
		if len(rises) > 0 {
			overruns = append(overruns, gateslot.CostOverrun{Package: pkg, Host: host, Rises: rises})
		}
	}
	return overruns
}

// costJudgment is what the ratchet read of one tier run before any re-run of it.
type costJudgment struct {
	host     string
	overruns []gateslot.CostOverrun
	// touched holds the packages of overruns that the change under test touches.
	touched map[string]bool
}

// judgeCosts judges the package costs of result, a run of run, against the hub's cost baselines.
// A call with the ratchet off and a guard run, which runs only the tests it names, judge nothing.
func (e *execution) judgeCosts(run tierRun, result tierResult) costJudgment {
	if !e.ratchet.on || run.guardStep {
		return costJudgment{}
	}
	judged := costJudgment{host: e.hostOf(result.record)}
	judged.overruns = e.ratchet.overruns(e.costBaselines(), run.number, judged.host, result.packageTimes)
	judged.touched = e.touchedPackages(run, overrunPackages(judged.overruns))
	return judged
}

// confirmed returns overrun cut to the measures that are past their allowance in rerun too.
// Each keeps the lower of the two measured values.
// A re-run that judged no cost of the package leaves overrun as it is.
// A re-run on another machine leaves the CPU time standing unless that machine holds a CPU baseline of the package.
// A CPU time compares only against the baseline of its own machine.
// A CPU time past its allowance in a re-run on the same machine is unconfirmed on a loaded machine.
// The machine is loaded when other work kept at least half its CPU time busy around the re-run.
// Such a CPU time is cut from overrun and returned apart as loaded.
// The returned overrun is marked repeated when the re-run measured each of its rises again.
func (e *execution) confirmed(run tierRun, overrun gateslot.CostOverrun, rerun *measurement) (gateslot.CostOverrun, []gateslot.CostRise) {
	if rerun == nil || rerun.void != "" {
		return overrun, nil
	}
	again := rerun.times[overrun.Package]
	if !again.measured || again.failed || !again.costed {
		return overrun, nil
	}
	one := map[string]packageTime{overrun.Package: again}
	second := e.ratchet.overruns(e.costBaselines(), run.number, rerun.host, one)
	var secondRises []gateslot.CostRise
	if len(second) > 0 {
		secondRises = second[0].Rises
	}
	baseline, _, _ := e.ratchet.baselineOf(e.costBaselines(), overrun.Package, run.number)
	_, onRerunHost := baseline.CPUSeconds[rerun.host]
	var rises, loaded []gateslot.CostRise
	repeated := true
	for _, rise := range overrun.Rises {
		if rise.Measure == gateslot.CPUMeasure && rerun.host != overrun.Host && !onRerunHost {
			rises = append(rises, rise)
			repeated = false
			continue
		}
		index := slices.IndexFunc(secondRises, func(other gateslot.CostRise) bool { return other.Measure == rise.Measure })
		if index < 0 {
			continue
		}
		rise.Measured = min(rise.Measured, secondRises[index].Measured)
		if rise.Measure == gateslot.CPUMeasure && rerun.hostBusy >= loadedHostBusyShare {
			loaded = append(loaded, rise)
			continue
		}
		rises = append(rises, rise)
	}
	overrun.Rises = rises
	overrun.Repeated = repeated
	return overrun, loaded
}

// checkCosts reports judged, what judgeCosts read of result, the run of run.
// It writes each costed package's cost into the result's record, with the findings and notices.
// A package the change under test touches is a cost finding for its measures past their allowance in the run.
// A measure that rerun could measure again stays only when it is past its allowance there too.
// The finding's line joins the run's causes, and it fails the run as a budget-only failure when nothing else failed it.
// An untouched one past its baseline passes with a notice line on stderr.
// So does a CPU time that rerun repeats on a loaded host, which the record keeps apart as unconfirmed.
// A finalize call's run that then passes adds its packages' costs to the call's measurements.
func (e *execution) checkCosts(run tierRun, result tierResult, judged costJudgment, rerun *measurement) tierResult {
	if !e.ratchet.on || run.guardStep {
		return result
	}
	costs := map[string]testcost.Cost{}
	for pkg, measured := range result.packageTimes {
		if measured.measured && !measured.failed && measured.costed {
			costs[pkg] = measured.cost
		}
	}
	if len(costs) == 0 {
		return result
	}
	for _, pkg := range slices.Sorted(maps.Keys(costs)) {
		result.record.PackageCosts = append(result.record.PackageCosts, gateslot.PackageCost{Package: pkg, Cost: costs[pkg]})
	}
	label := runLabel(run)
	for _, overrun := range judged.overruns {
		if !judged.touched[overrun.Package] {
			result.record.CostNotices = append(result.record.CostNotices, overrun)
			line := costNoticeLine(label, overrun)
			result.log = append(result.log, line+"\n"...)
			printLine(e.request.stderr, line)
			continue
		}
		finding, loaded := e.confirmed(run, overrun, rerun)
		if len(loaded) > 0 {
			unconfirmed := gateslot.CostOverrun{Package: overrun.Package, Host: overrun.Host, Rises: loaded}
			result.record.CostUnconfirmed = append(result.record.CostUnconfirmed, unconfirmed)
			line := fmt.Sprintf("gate test: budget notice: %s %s rose past its cost baseline on %s in its run and its re-run: %s; "+
				"other work kept %.0f%% of that host's CPU time busy around the re-run, so that CPU time is unconfirmed and is no finding",
				label, overrun.Package, overrun.Host, gateslot.RisesText(loaded), rerun.hostBusy*100)
			result.log = append(result.log, line+"\n"...)
			printLine(e.request.stderr, line)
		}
		if cleared := risesWithout(overrun.Rises, finding.Rises, loaded); len(cleared) > 0 {
			line := fmt.Sprintf("gate test: budget notice: %s %s rose past its cost baseline on %s: %s; its re-run came in within it, so it passes",
				label, overrun.Package, overrun.Host, gateslot.RisesText(cleared))
			result.log = append(result.log, line+"\n"...)
			printLine(e.request.stderr, line)
		}
		if len(finding.Rises) == 0 {
			continue
		}
		finding.LackedCommit = e.lackedBaselineCommit(finding, run.number)
		finding.Origins = e.riseOrigins(finding, run.number)
		result.record.CostFindings = append(result.record.CostFindings, finding)
		line := gateslot.CostFindingLine(label, finding)
		result.log = append(result.log, line+"\n"...)
		result.causes = append(result.causes, line)
	}
	if len(result.record.CostFindings) > 0 && result.record.ExitCode == 0 {
		result.record.ExitCode, result.record.Outcome = 1, "failed"
		result.budgetOnly = true
	}
	if e.ratchet.records && result.record.ExitCode == 0 {
		e.addMeasurement(run, result, judged.host, costs)
	}
	return result
}

// addMeasurement adds costs, what result's run of run measured on host, to the call's measurements.
// Only a run of the whole package counts, since a partial one costs less than the package does.
// So a package with a skip for what the host lacks is left out.
// A run that skipped watched tests beside the held ones adds nothing.
func (e *execution) addMeasurement(run tierRun, result tierResult, host string, costs map[string]testcost.Cost) {
	if len(run.skip) > len(run.held) {
		return
	}
	whole := maps.Clone(costs)
	for _, skip := range result.toolSkips {
		delete(whole, skip.pkg)
	}
	if len(whole) > 0 {
		e.measured = append(e.measured, gateslot.Measurement{Tier: run.number, Host: host, Costs: whole})
	}
}

// keepMeasurements keeps the call's measurements as its task's pending ones, for a call whose exit code is code.
// A failed call keeps none, and a failed write is logged.
func (e *execution) keepMeasurements(code int) {
	if code != 0 || len(e.measured) == 0 {
		return
	}
	if err := gateslot.KeepMeasurement(e.ratchet.path, e.slug, e.measured, e.ratchet.now); err != nil {
		logger.Warn("gate test: could not keep the call's package costs for the cost baselines", "path", e.ratchet.path, "cause", err)
	}
}

// costBaselines returns the hub's cost baseline record, read once per call.
// A record that cannot be read is logged and judges no package.
func (e *execution) costBaselines() gateslot.PackageBaselines {
	if e.ratchet.baselines == nil {
		read, err := gateslot.ReadBaselines(e.ratchet.path)
		if err != nil {
			logger.Warn("gate test: could not read the cost baselines, so no package is judged against one", "path", e.ratchet.path, "cause", err)
		}
		e.ratchet.baselines = &read
	}
	return *e.ratchet.baselines
}

// lackedBaselineCommit returns a landing commit that lowered a baseline figure finding, of a run of tier, rose past.
// It returns "" when no such landing is one the branch lacks and its parent branch holds, or the baseline names none.
// A branch that lacks that landing may still run the costlier tests it replaced,
// so its finding is judged against a baseline its own tests never ran under.
func (e *execution) lackedBaselineCommit(finding gateslot.CostOverrun, tier int) string {
	baseline, _, found := e.ratchet.baselineOf(e.costBaselines(), finding.Package, tier)
	if !found {
		return ""
	}
	for _, rise := range finding.Rises {
		commit := baseline.CountsLoweredBy
		if rise.Measure == gateslot.CPUMeasure {
			commit = baseline.CPULoweredBy[finding.Host]
		}
		if commit != "" && e.lacksCommit(commit) {
			return commit
		}
	}
	return ""
}

// riseOrigins returns where the baseline of each rise of finding, of a run of tier, was measured.
// Each origin also holds the newest landing's figure of the same measure where the record keeps one:
// a CPU time only from the finding's own machine, and a count from the newest landing of any machine.
// For a measurement the baseline does not name, a CPU time gives the landing that last lowered it on that machine,
// and a count gives an empty source.
func (e *execution) riseOrigins(finding gateslot.CostOverrun, tier int) []gateslot.RiseOrigin {
	baseline, number, found := e.ratchet.baselineOf(e.costBaselines(), finding.Package, tier)
	if !found {
		return nil
	}
	own, ownFound := baseline.Landed[finding.Host]
	var newest gateslot.LandedCost
	newestFound := false
	for _, host := range slices.Sorted(maps.Keys(baseline.Landed)) {
		if landed := baseline.Landed[host]; !newestFound || landed.LandedAt.After(newest.LandedAt) {
			newest, newestFound = landed, true
		}
	}
	origins := make([]gateslot.RiseOrigin, 0, len(finding.Rises))
	for _, rise := range finding.Rises {
		origin := gateslot.RiseOrigin{Measure: rise.Measure, Tier: number, RunTier: tier}
		if rise.Measure == gateslot.CPUMeasure {
			source, recorded := baseline.CPUSource[finding.Host]
			if !recorded {
				source = gateslot.FigureSource{Host: finding.Host, Commit: baseline.CPULoweredBy[finding.Host]}
			}
			origin.Source = source
			if ownFound {
				origin.Landed = &gateslot.LandedFigure{FigureSource: own.FigureSource, Value: own.CPUSeconds()}
			}
			origins = append(origins, origin)
			continue
		}
		count := costCounts[slices.IndexFunc(costCounts, func(count costCount) bool { return count.name == rise.Measure })]
		if source := count.source(baseline.CountsSource); source != nil {
			origin.Source = *source
		}
		if newestFound {
			origin.Landed = &gateslot.LandedFigure{FigureSource: newest.FigureSource, Value: count.of(newest.Counts)}
		}
		origins = append(origins, origin)
	}
	return origins
}

// lacksCommit reports whether the parent branch holds commit and HEAD of the worktree under test lacks it.
// A merge that is not yet committed leaves HEAD lacking the commit.
// A worktree with no parent branch lacks nothing.
// A failed read is logged and counts as held, so the finding keeps its own way forward.
// Each commit is read once per call.
func (e *execution) lacksCommit(commit string) bool {
	if lacked, read := e.commitsLacked[commit]; read {
		return lacked
	}
	lacked, err := e.readLackedCommit(commit)
	if err != nil {
		logger.Warn("gate test: could not read whether the branch lacks the landing that set a cost baseline, so it counts as held",
			"commit", commit, "cause", err)
	}
	if e.commitsLacked == nil {
		e.commitsLacked = map[string]bool{}
	}
	e.commitsLacked[commit] = lacked
	return lacked
}

// readLackedCommit reads what lacksCommit reports of commit, false beside any error.
func (e *execution) readLackedCommit(commit string) (bool, error) {
	worktree := e.location.WorktreePath()
	held, err := fabricengine.HeadContains(worktree, commit)
	if err != nil || held {
		return false, err
	}
	origin, found, err := fabricengine.ReadOrigin(e.location)
	if err != nil || !found || origin.ParentBranch == "" {
		return false, err
	}
	return fabricengine.BranchContainsAt(worktree, origin.ParentBranch, commit)
}

// risesWithout returns the rises of all whose measure none of the rises in kept names, in their order.
func risesWithout(all []gateslot.CostRise, kept ...[]gateslot.CostRise) []gateslot.CostRise {
	return slices.DeleteFunc(slices.Clone(all), func(rise gateslot.CostRise) bool {
		return slices.ContainsFunc(kept, func(group []gateslot.CostRise) bool {
			return slices.ContainsFunc(group, func(other gateslot.CostRise) bool { return other.Measure == rise.Measure })
		})
	})
}

// overrunPackages returns the packages overruns name, in their order.
func overrunPackages(overruns []gateslot.CostOverrun) []string {
	packages := make([]string, len(overruns))
	for i, overrun := range overruns {
		packages[i] = overrun.Package
	}
	return packages
}

// costNoticeLine renders the stderr line of overrun, a package past its cost baseline that the change does not touch.
func costNoticeLine(run string, overrun gateslot.CostOverrun) string {
	return fmt.Sprintf("gate test: budget notice: %s %s rose past its cost baseline on %s: %s; the change touches no file of it, so it passes",
		run, overrun.Package, overrun.Host, gateslot.RisesText(overrun.Rises))
}
