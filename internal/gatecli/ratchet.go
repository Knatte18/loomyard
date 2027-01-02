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
	"github.com/Knatte18/lymnet/farmwire"
)

// costHost is the machine a run measured its costs on.
type costHost struct {
	name string
	// farm is set for a farm, and cpus are the CPUs it named for the run.
	farm bool
	cpus farmwire.CPUs
}

// cpuBasis says what a CPU time measured on a machine can be judged on.
type cpuBasis int

const (
	// cpuUnjudged is a CPU time with no baseline to compare with.
	cpuUnjudged cpuBasis = iota
	// cpuBesideCount is one whose rise counts only beside a count's.
	// The machine may have had another number of CPUs than at its baseline.
	cpuBesideCount
	// cpuAlone is one judged against its baseline by itself.
	cpuAlone
)

// cpuBasis returns what a CPU time measured on h can be judged on against baseline.
func (h costHost) cpuBasis(baseline gateslot.TierBaseline) cpuBasis {
	if _, found := baseline.CPUSeconds[h.name]; !found || h.cpus.Held() {
		return cpuUnjudged
	}
	if !h.farm {
		return cpuAlone
	}
	before, now := baseline.CPUCounts[h.name], h.cpus.Allowed
	switch {
	case before == 0 || now == 0:
		return cpuBesideCount
	case before != now:
		return cpuUnjudged
	case h.cpus.InWSL:
		return cpuBesideCount
	}
	return cpuAlone
}

// costCount is one count of a package's cost that the ratchet judges.
type costCount struct {
	name string
	// timed says the count grows with the time the tests take, so load on the machine raises it.
	// Its rise counts only beside one of a count that is not timed.
	timed bool
	// floor returns the least rise over base that counts, whatever the margin allows,
	// so a count's noise never fails a call.
	floor func(base float64) float64
	of    func(testcost.Counts) float64
	// source picks where a baseline's count was measured, nil when the baseline does not say.
	source func(gateslot.CountsSource) *gateslot.FigureSource
	// lifted picks when a baseline's count was last raised by a landing of fewer tests; it is nil for a timed count.
	lifted func(gateslot.CountLifts) time.Time
}

// fixedFloor returns a floor of least at every baseline.
func fixedFloor(least float64) func(float64) float64 {
	return func(float64) float64 { return least }
}

// costCounts are the counts the ratchet judges, in the order a finding names them.
// The kernel counts are not among them: they are recorded and reported until their spread between runs is known.
var costCounts = []costCount{
	{name: "processes", floor: fixedFloor(gateslot.ProcessNoise), of: func(c testcost.Counts) float64 { return float64(c.Processes) },
		source: func(s gateslot.CountsSource) *gateslot.FigureSource { return s.Processes },
		lifted: func(l gateslot.CountLifts) time.Time { return l.Processes }},
	{name: "git calls", floor: fixedFloor(gateslot.GitCallNoise), of: func(c testcost.Counts) float64 { return float64(c.GitCalls) },
		source: func(s gateslot.CountsSource) *gateslot.FigureSource { return s.GitCalls },
		lifted: func(l gateslot.CountLifts) time.Time { return l.GitCalls }},
	{name: "tmux servers", floor: fixedFloor(gateslot.TmuxServerNoise), of: func(c testcost.Counts) float64 { return float64(c.TmuxServers) },
		source: func(s gateslot.CountsSource) *gateslot.FigureSource { return s.TmuxServers },
		lifted: func(l gateslot.CountLifts) time.Time { return l.TmuxServers }},
	{name: "sleep seconds", timed: true, floor: gateslot.SleepSlack, of: func(c testcost.Counts) float64 { return c.SleepSeconds },
		source: func(s gateslot.CountsSource) *gateslot.FigureSource { return s.SleepSeconds }},
}

// countRose reports whether rises hold one of a count that does not grow with the time the tests take.
func countRose(rises []gateslot.CostRise) bool {
	return slices.ContainsFunc(rises, func(rise gateslot.CostRise) bool {
		return slices.ContainsFunc(costCounts, func(count costCount) bool { return !count.timed && count.name == rise.Measure })
	})
}

// splitLone splits overrun into the rises that stand and those that count only beside a count's rise, when it has none.
// basis is what a CPU time of overrun's machine can be judged on.
// A count's rise here is one of a count that is not timed.
func splitLone(overrun gateslot.CostOverrun, basis cpuBasis) (standing, lone gateslot.CostOverrun) {
	lone = gateslot.CostOverrun{Package: overrun.Package, Host: overrun.Host}
	if countRose(overrun.Rises) {
		return overrun, lone
	}
	standing = overrun
	standing.Rises, standing.Origins = nil, nil
	for i, rise := range overrun.Rises {
		needsCount := basis == cpuBesideCount
		if rise.Measure != gateslot.CPUMeasure {
			needsCount = costCountNamed(rise.Measure).timed
		}
		if needsCount {
			lone.Rises = append(lone.Rises, rise)
			continue
		}
		standing.Rises = append(standing.Rises, rise)
		if len(overrun.Origins) > 0 {
			standing.Origins = append(standing.Origins, overrun.Origins[i])
		}
	}
	return standing, lone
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
	// records is set for a finalize call, which keeps the measurements of the packages that pass in it.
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
	// It is nil until the test counts are read.
	testCounts map[string]testCount
}

// newRatchetPolicy returns the cost ratchet of a call of request under cfg at now.
// hubGateDir is the hub's gate directory;
// an empty one, for a call outside a hub, judges nothing.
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

// baselineOf returns the baseline that pkg's cost in run is judged against.
// It is the package's one in run's tier, else its one in the lowest tier that covers that tier.
// The number it returns is the tier that holds the baseline.
// A covering tier runs at least the covered tier's tests, so its figures bound the covered tier's from above.
// A baseline measured without a test that run does not skip bounds nothing and is passed over.
func (p ratchetPolicy) baselineOf(baselines gateslot.PackageBaselines, pkg string, run tierRun) (gateslot.TierBaseline, int, bool) {
	for _, number := range append([]int{run.number}, p.covering[run.number]...) {
		if baseline, found := baselines.Bounding(pkg, number, run.skip, p.now); found {
			return baseline, number, true
		}
	}
	return gateslot.TierBaseline{}, 0, false
}

// overruns returns the packages of times past what their baseline in baselines allows.
// times were measured in run on host.
// A package that failed, was never measured or printed no cost line is not judged.
// Nor is one with no baseline for run in its tier or in a tier that covers it.
// A count is past its baseline when it exceeds the baseline by more than both the margin's share and its floor.
// The CPU time is judged only against the baseline of the same host, and only while cpuFactor is set;
// it is past it when it exceeds the baseline times the factor plus a fixed slack of CPU seconds.
// A rise that counts only beside a count's rise is no overrun when no count rose, and is returned in lone instead.
// Both lists come sorted by package.
func (p ratchetPolicy) overruns(baselines gateslot.PackageBaselines, run tierRun, host costHost, times map[string]packageTime) (overruns, lone []gateslot.CostOverrun) {
	for _, pkg := range slices.Sorted(maps.Keys(times)) {
		measured := times[pkg]
		if !measured.measured || measured.failed || !measured.costed {
			continue
		}
		baseline, _, found := p.baselineOf(baselines, pkg, run)
		if !found {
			continue
		}
		var rises []gateslot.CostRise
		for _, count := range costCounts {
			base, got := count.of(baseline.Counts), count.of(measured.cost.Counts)
			if allowed := base + p.allowanceOver(count.name, base); got > allowed {
				rises = append(rises, gateslot.CostRise{Measure: count.name, Baseline: base, Measured: got, Allowed: allowed})
			}
		}
		basis := host.cpuBasis(baseline)
		if basis != cpuUnjudged && p.cpuFactor > 0 {
			base, got := baseline.CPUSeconds[host.name], measured.cost.CPUSeconds()
			if allowed := base*p.cpuFactor + gateslot.CPUSlackSeconds; got > allowed {
				rises = append(rises, gateslot.CostRise{Measure: gateslot.CPUMeasure, Baseline: base, Measured: got, Allowed: allowed})
			}
		}
		standing, alone := splitLone(gateslot.CostOverrun{Package: pkg, Host: host.name, Rises: rises}, basis)
		if len(standing.Rises) > 0 {
			overruns = append(overruns, standing)
		}
		if len(alone.Rises) > 0 {
			lone = append(lone, alone)
		}
	}
	return overruns, lone
}

// costJudgment is what the ratchet read of one tier run before any re-run of it.
type costJudgment struct {
	host     costHost
	overruns []gateslot.CostOverrun
	// lone are the rises that count only beside a count's rise and had none:
	// of the sleep time, and of the CPU time on a farm that cannot tell whether it had its baseline's CPUs.
	lone []gateslot.CostOverrun
	// touched holds the packages of overruns that the change under test touches.
	touched map[string]bool
	// loneTouched holds the packages of lone that the change under test touches.
	loneTouched map[string]bool
}

// judgeCosts judges the package costs of result, a run of run, against the hub's cost baselines.
// A call with the ratchet off and a guard run, which runs only the tests it names, judge nothing.
func (e *execution) judgeCosts(run tierRun, result tierResult) costJudgment {
	if !e.ratchet.on || run.guardStep {
		return costJudgment{}
	}
	judged := costJudgment{host: costHost{name: e.hostOf(result.record), farm: result.record.Host != "", cpus: result.record.FarmCPUs}}
	judged.overruns, judged.lone = e.ratchet.overruns(e.costBaselines(), run, judged.host, result.packageTimes)
	judged.touched = e.touchedPackages(run, overrunPackages(judged.overruns))
	judged.loneTouched = e.touchedPackages(run, overrunPackages(judged.lone))
	return judged
}

// confirmed returns overrun cut to the measures that are past their allowance in rerun too.
// Each keeps the lower of the two measured values.
// A CPU time that rerun measured on another machine keeps the first run's value instead.
// A re-run that judged no cost of the package leaves overrun as it is.
// A re-run whose machine cannot judge the CPU time, such as one with no CPU baseline of the package, leaves it standing.
// A CPU time compares only against the baseline of its own machine.
// A CPU time past its allowance in a re-run on the same machine is unconfirmed on a loaded machine.
// The machine is loaded when the CPUs a run may use there were at least half busy around the re-run.
// Other work keeps them busy, and so does a landing the re-run yields to.
// Such a CPU time is cut from overrun and returned apart as loaded.
// remeasured names the measures the re-run measured past their allowance again.
func (e *execution) confirmed(run tierRun, overrun gateslot.CostOverrun, rerun *measurement) (finding gateslot.CostOverrun, loaded []gateslot.CostRise, remeasured []string) {
	if rerun == nil || rerun.void != "" {
		return overrun, nil, nil
	}
	again := rerun.times[overrun.Package]
	if !again.measured || again.failed || !again.costed {
		return overrun, nil, nil
	}
	one := map[string]packageTime{overrun.Package: again}
	rerunHost := costHost{name: rerun.host, farm: rerun.farm, cpus: rerun.farmCPUs}
	second, secondLone := e.ratchet.overruns(e.costBaselines(), run, rerunHost, one)
	isCPU := func(rise gateslot.CostRise) bool { return rise.Measure == gateslot.CPUMeasure }
	baseline, _, _ := e.ratchet.baselineOf(e.costBaselines(), overrun.Package, run)
	cpuStands := rerunHost.cpuBasis(baseline) == cpuUnjudged
	var secondRises []gateslot.CostRise
	if len(second) > 0 {
		secondRises = second[0].Rises
	}
	if len(secondLone) > 0 {
		cpuStands = cpuStands || slices.ContainsFunc(secondLone[0].Rises, isCPU)
		secondRises = slices.Concat(secondRises, secondLone[0].Rises)
	}
	var rises []gateslot.CostRise
	for _, rise := range overrun.Rises {
		if isCPU(rise) && cpuStands {
			rises = append(rises, rise)
			continue
		}
		index := slices.IndexFunc(secondRises, func(other gateslot.CostRise) bool { return other.Measure == rise.Measure })
		if index < 0 {
			continue
		}
		if !isCPU(rise) || rerun.host == overrun.Host {
			rise.Measured = min(rise.Measured, secondRises[index].Measured)
		}
		if isCPU(rise) && rerun.hostBusy >= loadedHostBusyShare {
			loaded = append(loaded, rise)
			continue
		}
		remeasured = append(remeasured, rise.Measure)
		rises = append(rises, rise)
	}
	overrun.Rises = rises
	return overrun, loaded, remeasured
}

// measuredAgain reports whether remeasured names the measure of every rise of rises.
func measuredAgain(rises []gateslot.CostRise, remeasured []string) bool {
	return !slices.ContainsFunc(rises, func(rise gateslot.CostRise) bool { return !slices.Contains(remeasured, rise.Measure) })
}

// sortedRises holds the rises of one touched package by what becomes of them.
type sortedRises struct {
	// finding holds the rises that fail the run, and inherited those the branch had before the change.
	finding, inherited gateslot.CostOverrun
	// lone holds the rises that count only beside a count's rise, when the change made none.
	lone gateslot.CostOverrun
	// loaded are the CPU rises a re-run repeated on a loaded machine, and cleared those it measured within their allowance.
	loaded, cleared []gateslot.CostRise
}

// sortRises sorts the rises of overrun, which run measured on host for a package the change touches.
// rerun is the package's re-run, nil when none ran.
func (e *execution) sortRises(run tierRun, host costHost, overrun gateslot.CostOverrun, rerun *measurement) sortedRises {
	var sorted sortedRises
	finding, loaded, remeasured := e.confirmed(run, overrun, rerun)
	sorted.cleared = risesWithout(overrun.Rises, finding.Rises, loaded)
	finding.Origins = e.riseOrigins(finding, run)
	finding, sorted.inherited = e.splitInherited(finding, run)
	baseline, _, _ := e.ratchet.baselineOf(e.costBaselines(), overrun.Package, run)
	basis := host.cpuBasis(baseline)
	sorted.finding, sorted.lone = splitLone(finding, basis)
	sorted.finding.Repeated = measuredAgain(sorted.finding.Rises, remeasured)
	sorted.inherited.Repeated = measuredAgain(sorted.inherited.Rises, remeasured)
	if basis == cpuBesideCount && !countRose(sorted.finding.Rises) {
		sorted.lone.Rises = append(sorted.lone.Rises, loaded...)
		return sorted
	}
	sorted.loaded = loaded
	return sorted
}

// checkCosts returns result with each costed package's cost recorded in its record,
// and with the findings and notices of run.
// judged is what the ratchet read of result before any re-run.
// A package the change under test touches is a cost finding for its measures past their allowance in the run.
// A measure that rerun could measure again stays only when it is past its allowance there too.
// The finding's line joins the run's causes,
// and it fails the run as a budget-only failure when nothing else failed it.
// An untouched one past its baseline passes with a notice line on stderr.
// So does a CPU time that rerun repeats on a loaded host, which the record keeps apart as unconfirmed.
// So does a rise within an allowance over what the newest landing the branch holds measured.
// That allowance is the larger of the one over the baseline and the one the ratchet allows over that figure.
// So does one that counts only beside a count's rise, when the change made no such rise:
// a rise of the sleep time, or of the CPU time on a farm that may have had other CPUs than its baseline's.
// A finalize call's run adds the costs of the packages that passed in it to the call's measurements.
// It does so also when another package failed the run.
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
	notice := func(overrun gateslot.CostOverrun, line string) {
		result.record.CostNotices = append(result.record.CostNotices, overrun)
		result.log = append(result.log, line+"\n"...)
		printLine(e.request.stderr, line)
	}
	for _, overrun := range judged.lone {
		if !judged.loneTouched[overrun.Package] {
			notice(overrun, costNoticeLine(label, overrun))
			continue
		}
		notice(overrun, loneNoticeLine(label, overrun))
	}
	for _, overrun := range judged.overruns {
		if !judged.touched[overrun.Package] {
			notice(overrun, costNoticeLine(label, overrun))
			continue
		}
		sorted := e.sortRises(run, judged.host, overrun, rerun)
		if len(sorted.lone.Rises) > 0 {
			notice(sorted.lone, loneNoticeLine(label, sorted.lone))
		}
		if len(sorted.loaded) > 0 {
			unconfirmed := gateslot.CostOverrun{Package: overrun.Package, Host: overrun.Host, Rises: sorted.loaded}
			result.record.CostUnconfirmed = append(result.record.CostUnconfirmed, unconfirmed)
			line := fmt.Sprintf("gate test: budget notice: %s %s rose past its cost baseline on %s in its run and its re-run: %s; "+
				"other work, or a landing the run yielded to, took %.0f%% of the CPUs a run may use on the re-run's host around it, so that CPU time is unconfirmed and is no finding",
				label, overrun.Package, overrun.Host, gateslot.RisesText(sorted.loaded), rerun.hostBusy*100)
			result.log = append(result.log, line+"\n"...)
			printLine(e.request.stderr, line)
		}
		if len(sorted.cleared) > 0 {
			line := fmt.Sprintf("gate test: budget notice: %s %s rose past its cost baseline on %s: %s; its re-run came in within it, so it passes",
				label, overrun.Package, overrun.Host, gateslot.RisesText(sorted.cleared))
			result.log = append(result.log, line+"\n"...)
			printLine(e.request.stderr, line)
		}
		if len(sorted.inherited.Rises) > 0 {
			notice(sorted.inherited, inheritedNoticeLine(label, sorted.inherited))
		}
		finding := sorted.finding
		if len(finding.Rises) == 0 {
			continue
		}
		finding.LackedCommit = e.lackedBaselineCommit(finding, run)
		result.record.CostFindings = append(result.record.CostFindings, finding)
		line := gateslot.CostFindingLine(label, finding)
		result.log = append(result.log, line+"\n"...)
		result.causes = append(result.causes, line)
	}
	slices.SortStableFunc(result.record.CostNotices, func(a, b gateslot.CostOverrun) int { return strings.Compare(a.Package, b.Package) })
	if len(result.record.CostFindings) > 0 && result.record.ExitCode == 0 {
		result.record.ExitCode, result.record.Outcome = 1, "failed"
		result.budgetOnly = true
	}
	if e.ratchet.records {
		e.addMeasurement(run, result, judged.host, costs)
	}
	return result
}

// splitInherited splits overrun into the rises the change under test made and those its branch had from its parent.
// overrun, of run, must name the origin of each rise.
// A rise is judged against the figure of the newest landing that HEAD of the worktree under test holds.
// It is inherited when it is within an allowance over that figure:
// the larger of the one the rise has over its baseline and the one the ratchet allows over the figure.
// The origin of each returned rise names that figure.
func (e *execution) splitInherited(overrun gateslot.CostOverrun, run tierRun) (own, inherited gateslot.CostOverrun) {
	baseline, _, _ := e.ratchet.baselineOf(e.costBaselines(), overrun.Package, run)
	own, inherited = overrun, overrun
	own.Rises, own.Origins, inherited.Rises, inherited.Origins = nil, nil, nil, nil
	for i, origin := range overrun.Origins {
		rise := overrun.Rises[i]
		part := &own
		var figures []gateslot.LandedFigure
		if figure, found := unkeptFigure(baseline, overrun.Host, rise.Measure); found {
			figures = append(figures, figure)
		}
		for _, landing := range comparableLandings(baseline, overrun.Host, rise.Measure) {
			figures = append(figures, landedFigure(landing, rise.Measure))
		}
		origin.Held = e.heldFigure(figures)
		if e.ratchet.withinAllowanceOver(rise, origin.Held) {
			part = &inherited
		}
		part.Rises, part.Origins = append(part.Rises, rise), append(part.Origins, origin)
	}
	return own, inherited
}

// comparableLandings returns the landings of baseline whose figure of measure compares with one taken on host.
// A CPU time compares only with host's own, and a count with every machine's.
// It leaves out those older than a landing a machine's full history may have dropped.
// They come newest first, and host's first among those that landed together.
func comparableLandings(baseline gateslot.TierBaseline, host, measure string) []gateslot.LandedCost {
	machines := []string{host}
	if measure != gateslot.CPUMeasure {
		others := slices.DeleteFunc(slices.Sorted(maps.Keys(baseline.Landed)), func(name string) bool { return name == host })
		machines = append(machines, others...)
	}
	var landings []gateslot.LandedCost
	// horizon is the oldest landing still kept of the full history that reaches back the least.
	var horizon time.Time
	for _, machine := range machines {
		newest, found := baseline.Landed[machine]
		if !found {
			continue
		}
		earlier := baseline.LandedBefore[machine]
		if len(earlier) == gateslot.LandedHistory && earlier[len(earlier)-1].LandedAt.After(horizon) {
			horizon = earlier[len(earlier)-1].LandedAt
		}
		landings = append(append(landings, newest), earlier...)
	}
	landings = slices.DeleteFunc(landings, func(landing gateslot.LandedCost) bool { return landing.LandedAt.Before(horizon) })
	slices.SortStableFunc(landings, func(a, b gateslot.LandedCost) int { return b.LandedAt.Compare(a.LandedAt) })
	return landings
}

// heldFigure returns the first figure of figures whose landing HEAD holds.
// It returns nil when HEAD holds none, also when it cannot read whether HEAD holds a landing.
// figures must come newest first.
func (e *execution) heldFigure(figures []gateslot.LandedFigure) *gateslot.LandedFigure {
	for _, figure := range figures {
		if figure.Commit == "" {
			continue
		}
		held, err := fabricengine.HeadContains(e.location.WorktreePath(), figure.Commit)
		if err != nil {
			logger.Warn("gate test: could not read whether the branch holds a landing of a package, so its rise counts as the change's own",
				"commit", figure.Commit, "cause", err)
			return nil
		}
		if held {
			return &figure
		}
	}
	return nil
}

// allowanceOver returns how far a figure of measure, one a rise names, may rise over base without being a rise.
// For a CPU time it holds only while the CPU check is on.
func (p ratchetPolicy) allowanceOver(measure string, base float64) float64 {
	if measure == gateslot.CPUMeasure {
		return base*(p.cpuFactor-1) + gateslot.CPUSlackSeconds
	}
	return max(base*p.countMargin, costCountNamed(measure).floor(base))
}

// withinAllowanceOver reports whether rise is within an allowance over held.
// That allowance is the larger of the one the rise has over its baseline and the one over held's own value.
// A nil held allows nothing.
func (p ratchetPolicy) withinAllowanceOver(rise gateslot.CostRise, held *gateslot.LandedFigure) bool {
	return held != nil && rise.Measured <= held.Value+max(rise.Allowed-rise.Baseline, p.allowanceOver(rise.Measure, held.Value))
}

// landedFigure returns what landing measured of measure, one a rise names.
func landedFigure(landing gateslot.LandedCost, measure string) gateslot.LandedFigure {
	if measure == gateslot.CPUMeasure {
		return gateslot.LandedFigure{FigureSource: landing.FigureSource, Value: landing.CPUSeconds()}
	}
	return gateslot.LandedFigure{FigureSource: landing.FigureSource, Value: costCountNamed(measure).of(landing.Counts)}
}

// costCountNamed returns the judged count called name.
func costCountNamed(name string) costCount {
	return costCounts[slices.IndexFunc(costCounts, func(count costCount) bool { return count.name == name })]
}

// addMeasurement adds costs, what result's run of run measured on host, to the call's measurements.
// A package the run skipped a watched test of, one its tier would have run, costs more when it runs whole.
// Its cost is therefore added with the names of those tests.
// One with a skip for what the host lacks is left out, and so is one whose skipped watched tests the run does not tell.
func (e *execution) addMeasurement(run tierRun, result tierResult, host costHost, costs map[string]testcost.Cost) {
	whole, partial := maps.Clone(costs), map[string]gateslot.PartialCost{}
	for _, skip := range result.toolSkips {
		delete(whole, skip.pkg)
	}
	for pkg, cost := range whole {
		if !run.skipsWatchedIn(pkg) {
			continue
		}
		delete(whole, pkg)
		if skipped := run.watchedSkippedIn(pkg); len(skipped) > 0 {
			partial[pkg] = gateslot.PartialCost{Skipped: skipped, Cost: cost}
		}
	}
	if len(whole)+len(partial) > 0 {
		e.measured = append(e.measured, gateslot.Measurement{Tier: run.number, Host: host.name, CPUs: host.cpus, Costs: whole, Partial: partial})
	}
}

// keepMeasurements adds the call's measurements to its task's pending ones, under the tree the call ran on.
// Earlier measurements of a tree whose passes the call carried to its own then stand for its own too.
// It does so for a failed call as well, since a landing may follow once the failed tests alone have passed again.
// A call on a tree with uncommitted changes keeps none.
// A failed write is only logged.
func (e *execution) keepMeasurements() {
	if !e.ratchet.on || !e.ratchet.records || e.green == nil || len(e.measured)+len(e.green.sameTests) == 0 {
		return
	}
	tree := gateslot.MeasuredTree{ID: e.green.tree, SameTests: e.green.sameTests}
	if err := gateslot.KeepMeasurement(e.ratchet.path, e.slug, tree, e.measured, e.ratchet.now); err != nil {
		logger.Warn("gate test: could not keep the call's package costs for the cost baselines", "path", e.ratchet.path, "cause", err)
	}
}

// costBaselines returns the hub's cost baseline record, read once per call.
// A failure to read it is only logged,
// and no package is then judged against a baseline.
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

// lackedBaselineCommit returns the commit of a landing behind finding, of run.
// That landing lowered a baseline figure the finding rose past.
// With no such landing, it is a newest landing whose figure one of the rises is within the allowance of.
// finding must name the origin of each rise.
// It returns "" when no such landing is one the branch lacks and its parent branch holds.
// A branch that lacks a lowering landing may still run the costlier tests it replaced.
// One that lacks such a newest landing has not merged what that landing measured.
func (e *execution) lackedBaselineCommit(finding gateslot.CostOverrun, run tierRun) string {
	baseline, _, found := e.ratchet.baselineOf(e.costBaselines(), finding.Package, run)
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
	for i, origin := range finding.Origins {
		if origin.Landed != nil && origin.Landed.Commit != "" && e.ratchet.withinAllowanceOver(finding.Rises[i], origin.Landed) && e.lacksCommit(origin.Landed.Commit) {
			return origin.Landed.Commit
		}
	}
	return ""
}

// riseOrigins returns where the baseline of each rise of finding, of run, was measured.
// Each origin also holds the newest landing's figure of the same measure where the record keeps one:
// a CPU time only from the finding's own machine, and a count from the newest landing of any machine.
// A landing measured on several machines gives the count of the finding's own machine where it has one.
// A later landing whose measurement set the baseline's count, and which no kept one holds, gives that count instead.
// For a measurement the baseline does not name, a CPU time gives the landing that last lowered it on that machine,
// and a count gives an empty source.
func (e *execution) riseOrigins(finding gateslot.CostOverrun, run tierRun) []gateslot.RiseOrigin {
	baseline, number, found := e.ratchet.baselineOf(e.costBaselines(), finding.Package, run)
	if !found {
		return nil
	}
	own, ownFound := baseline.Landed[finding.Host]
	newest, newestFound := newestLanding(baseline, finding.Host)
	origins := make([]gateslot.RiseOrigin, 0, len(finding.Rises))
	for _, rise := range finding.Rises {
		origin := gateslot.RiseOrigin{Measure: rise.Measure, Tier: number, RunTier: run.number}
		if rise.Measure == gateslot.CPUMeasure {
			source, recorded := baseline.CPUSource[finding.Host]
			if !recorded {
				source = gateslot.FigureSource{Host: finding.Host, Commit: baseline.CPULoweredBy[finding.Host]}
			}
			origin.Source = source
			if ownFound {
				figure := landedFigure(own, rise.Measure)
				origin.Landed = &figure
			}
			origins = append(origins, origin)
			continue
		}
		count := costCountNamed(rise.Measure)
		if source := count.source(baseline.CountsSource); source != nil {
			origin.Source = *source
		}
		if figure, found := unkeptFigure(baseline, finding.Host, rise.Measure); found {
			origin.Landed = &figure
		} else if newestFound {
			figure := landedFigure(newest, rise.Measure)
			origin.Landed = &figure
		}
		origins = append(origins, origin)
	}
	return origins
}

// newestLanding returns the newest landed measurement baseline keeps of any machine.
// Among those that landed together it takes that of host.
// It reports false when baseline keeps none.
func newestLanding(baseline gateslot.TierBaseline, host string) (gateslot.LandedCost, bool) {
	newest, found := baseline.Landed[host]
	for _, other := range slices.Sorted(maps.Keys(baseline.Landed)) {
		if landed := baseline.Landed[other]; !found || landed.LandedAt.After(newest.LandedAt) {
			newest, found = landed, true
		}
	}
	return newest, found
}

// unkeptFigure returns the count of measure in baseline, one a rise names, as a landing's figure.
// That landing is later than every one baseline keeps a measurement of, and raised the count past the newest of them.
// It reports false when no such landing set the count or baseline keeps no measurement.
// It also reports false for a CPU time and for a count that grows with the tests' time.
// host is the machine whose kept measurement wins among those that landed together.
func unkeptFigure(baseline gateslot.TierBaseline, host, measure string) (gateslot.LandedFigure, bool) {
	if measure == gateslot.CPUMeasure {
		return gateslot.LandedFigure{}, false
	}
	count := costCountNamed(measure)
	if count.timed {
		return gateslot.LandedFigure{}, false
	}
	source := count.source(baseline.CountsSource)
	newest, found := newestLanding(baseline, host)
	value := count.of(baseline.Counts)
	later := baseline.Updated.After(newest.LandedAt) || count.lifted(baseline.Lifted).After(newest.LandedAt)
	if source == nil || source.Commit == "" || !found || !later || value <= count.of(newest.Counts) {
		return gateslot.LandedFigure{}, false
	}
	return gateslot.LandedFigure{FigureSource: *source, Value: value}, true
}

// lacksCommit reports whether the parent branch holds commit and HEAD of the worktree under test lacks it.
// A worktree with no parent branch lacks nothing.
// A failed read is only logged,
// and the commit counts as held, so the finding keeps its own way forward.
func (e *execution) lacksCommit(commit string) bool {
	if lacked, read := e.commitsLacked[commit]; read {
		return lacked
	}
	lacked, err := e.readLackedCommit(commit)
	if err != nil {
		logger.Warn("gate test: could not read whether the branch lacks a landing a cost finding rests on, so it counts as held",
			"commit", commit, "cause", err)
	}
	if e.commitsLacked == nil {
		e.commitsLacked = map[string]bool{}
	}
	e.commitsLacked[commit] = lacked
	return lacked
}

// readLackedCommit reports whether the parent branch holds commit while HEAD lacks it, and is false with any error.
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

// loneNoticeLine renders the stderr line of overrun, rises that count only beside a count's rise and had none.
// Its CPU rise is of a farm that cannot tell whether it had the CPUs of the baseline.
func loneNoticeLine(run string, overrun gateslot.CostOverrun) string {
	var reasons strings.Builder
	advice := ""
	for _, rise := range overrun.Rises {
		if rise.Measure == gateslot.CPUMeasure {
			reasons.WriteString(", and that farm cannot tell whether it had the CPUs it had at the baseline")
			continue
		}
		fmt.Fprintf(&reasons, ", and load on the machine raises %s too", rise.Measure)
		advice = "; when the change makes a test sleep or wait longer, cut that wait"
	}
	return fmt.Sprintf("gate test: budget notice: %s %s rose past its cost baseline on %s: %s; "+
		"no rise of processes, git calls or tmux servers stands against the change beside it%s, so it passes%s",
		run, overrun.Package, overrun.Host, gateslot.RisesText(overrun.Rises), reasons.String(), advice)
}

// inheritedNoticeLine renders the stderr line of overrun, the rises of a touched package that its branch already had.
func inheritedNoticeLine(run string, overrun gateslot.CostOverrun) string {
	return fmt.Sprintf("gate test: budget notice: %s %s rose past its cost baseline on %s: %s%s, within the allowance, so it passes",
		run, overrun.Package, overrun.Host, gateslot.RisesText(overrun.Rises), gateslot.AddedText(overrun))
}

// costNoticeLine renders the stderr line of overrun, a package past its cost baseline that the change does not touch.
func costNoticeLine(run string, overrun gateslot.CostOverrun) string {
	return fmt.Sprintf("gate test: budget notice: %s %s rose past its cost baseline on %s: %s; the change touches no file of it, so it passes",
		run, overrun.Package, overrun.Host, gateslot.RisesText(overrun.Rises))
}
