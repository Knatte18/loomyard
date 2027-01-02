// baseline.go keeps the cost baselines of a hub's Go test packages in the hub's gate directory.
// A baseline holds a package's counts per tier and its CPU time per tier and machine.
// Its processes, git calls and tmux servers are what the newest landing with its tests measured.
// A later landing with fewer tests may have raised them, and its times are the least a landing measured.
// A task's measurement waits in the record beside the baselines until the task's work lands.

package gateslot

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testcost"
	"github.com/Knatte18/lymnet/farmwire"
)

// baselineFileName is the cost baseline record's file name in the hub's gate directory.
const baselineFileName = "package-baselines.json"

// BaselineRaiseHold is how long a stated rise keeps a package's baselines open for the task that stated it.
// A rise whose task never lands lapses after it, so the package's next measurement sets its baselines again.
// A pending measurement older than it is dropped.
const BaselineRaiseHold = 14 * 24 * time.Hour

// LandedHistory is how many landings before the newest a tier baseline keeps per machine.
const LandedHistory = 10

// PackageBaselines is the cost baseline record of a hub's Go test packages.
type PackageBaselines struct {
	// Packages maps a package's import path, as `go test -json` names it, to its baselines.
	Packages map[string]PackageBaseline `json:"packages,omitempty"`
	// Pending maps a task's slug to what its gate calls measured, which no baseline holds yet.
	Pending map[string]PendingMeasurement `json:"pending,omitempty"`
}

// PackageBaseline is one package's baseline in each tier, and the stated rises that keep them open.
type PackageBaseline struct {
	// Tiers maps a tier number to the package's baseline in that tier's runs, measured with all its tests.
	Tiers map[int]TierBaseline `json:"tiers,omitempty"`
	// Skipping maps a tier number to the baselines that runs skipping some of the package's tests measured.
	// Each is for another set of tests, and they come in the order they were last set.
	Skipping map[int][]SkippingBaseline `json:"skipping,omitempty"`
	// Raise holds the stated rises that keep the package's baselines open, at most one per task.
	Raise []BaselineRaise `json:"raise,omitempty"`
}

// TierBaseline is the cost of one package in one tier that a change is judged against.
type TierBaseline struct {
	// Counts holds the processes, git calls and tmux servers of the newest landing's run with the baseline's own tests.
	// A later landing with fewer tests may have raised them.
	// Its sleep time is the least a landing's run took, lowered only by one below it by more than SleepSlack.
	// Its kernel counts are the least too; they are kept and reported, and no call is judged against them.
	Counts testcost.Counts `json:"counts"`
	// CPUSeconds maps a machine name to the least CPU time a measured run on that machine took.
	CPUSeconds map[string]float64 `json:"cpu_seconds,omitempty"`
	// CPUCounts maps a machine name to how many CPUs it had when its CPU time was measured.
	// A machine that named none, as the gate's own does, has no entry.
	CPUCounts map[string]int `json:"cpu_counts,omitempty"`
	// Updated is when a landing's measurement was last folded into the baseline.
	Updated time.Time `json:"updated"`
	// Lifted says when landings measured with fewer tests last raised the counts of the baseline.
	Lifted CountLifts `json:"lifted,omitzero"`
	// RaisedBy is the stated rise the baseline was set under, nil for one no rise set.
	RaisedBy *BaselineRaise `json:"raised_by,omitempty"`
	// CountsLoweredBy is the landing commit whose measurement last lowered a judged count.
	// It is empty while no landing has lowered one, or when the one that last did named no commit.
	// A later landing that lowered no judged count empties it too when a count rose past its noise.
	// A branch that lacks it may still run the costlier tests that landing replaced.
	CountsLoweredBy string `json:"counts_lowered_by,omitempty"`
	// CPULoweredBy maps a machine name to the landing commit that last lowered its CPU time, as CountsLoweredBy does.
	CPULoweredBy map[string]string `json:"cpu_lowered_by,omitempty"`
	// CountsSource holds, per judged count, the measurement its figure is from.
	CountsSource CountsSource `json:"counts_source,omitzero"`
	// CPUSource maps a machine name to the measurement that last set or lowered its CPU time.
	CPUSource map[string]FigureSource `json:"cpu_source,omitempty"`
	// Landed maps a machine name to the newest landing's measurement of the package there.
	// It holds one that lowered no figure too, and none of a farm held to fewer CPUs than it has.
	Landed map[string]LandedCost `json:"landed,omitempty"`
	// LandedBefore maps a machine name to the measurements of the landings before the one in Landed, newest first.
	// It keeps a bounded number of them, and none of a landing with an unknown commit.
	LandedBefore map[string][]LandedCost `json:"landed_before,omitempty"`
}

// FigureSource says where a figure was measured.
type FigureSource struct {
	// Host is the machine the measuring run ran on, and Commit the landing commit of the work it measured.
	// Either is empty when it is unknown.
	Host   string `json:"host,omitempty"`
	Commit string `json:"commit,omitempty"`
	// At is when the measuring call was made; it is zero when it is unknown.
	At time.Time `json:"at,omitzero"`
}

// CountsSource says where each judged count of a baseline was measured.
// A field is nil for a count no landing has measured since the record began to keep it.
type CountsSource struct {
	Processes    *FigureSource `json:"processes,omitempty"`
	GitCalls     *FigureSource `json:"git_calls,omitempty"`
	TmuxServers  *FigureSource `json:"tmux_servers,omitempty"`
	SleepSeconds *FigureSource `json:"sleep_seconds,omitempty"`
}

// CountLifts says when a landing measured with fewer tests last raised each judged count of a baseline.
// A field is zero for a count none has raised.
type CountLifts struct {
	Processes   time.Time `json:"processes,omitzero"`
	GitCalls    time.Time `json:"git_calls,omitzero"`
	TmuxServers time.Time `json:"tmux_servers,omitzero"`
}

// LandedCost is what one landing's measurement of a package cost, without its kernel counts.
type LandedCost struct {
	FigureSource
	// LandedAt is when the measured work landed, never before At.
	LandedAt time.Time `json:"landed_at,omitzero"`
	testcost.Cost
}

// BaselineRaise is a stated rise of one package's cost.
// While it holds, the package has no baseline, so a call judges it by its time budget alone.
// Only a landing of the task that stated it sets its baselines again before the rise lapses.
type BaselineRaise struct {
	// Slug is the task that stated the rise, empty for a worktree with no task.
	Slug string `json:"slug"`
	// Reason is the rise's stated cause, such as the broad test the change adds.
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
}

// MeasuredTree names the git tree a gate call ran on.
type MeasuredTree struct {
	ID string
	// SameTests are earlier trees whose passes stand for ID too, since no test can tell them from it.
	SameTests []string
}

// Landing is a landing on a parent branch, whose tree a gate judged.
// Either field is empty when it is unknown.
type Landing struct {
	Commit string
	// Tree is the git tree of Commit.
	Tree string
}

// Measurement is what one tier run measured on one machine, per package that passed in it.
type Measurement struct {
	// Trees are the git trees the measurement stands for, and At is when it was kept.
	Trees []string  `json:"trees,omitempty"`
	At    time.Time `json:"at,omitzero"`
	Tier  int       `json:"tier"`
	Host  string    `json:"host"`
	// CPUs are the CPUs a farm named for the run; the zero CPUs is a run on the gate's own machine or a farm that names none.
	CPUs farmwire.CPUs `json:"cpus,omitzero"`
	// Costs holds the packages the run ran whole, and Partial those it skipped some tests of.
	Costs   map[string]testcost.Cost `json:"costs"`
	Partial map[string]PartialCost   `json:"partial,omitempty"`
}

// PendingMeasurement is what a task's gate calls measured, on every tree they ran on, kept until the task's work lands.
type PendingMeasurement struct {
	// At is when a call last added to it.
	At           time.Time     `json:"at"`
	Measurements []Measurement `json:"measurements"`
}

// How far two runs of the same tests may differ in each of these counts, so that a rise within it is noise.
const (
	ProcessNoise    = 2
	GitCallNoise    = 2
	TmuxServerNoise = 1
)

// SleepSlack returns how far a sampled sleep time may differ from base, in seconds, by sampling error alone.
// base is itself a sampled value, so a small base says little of the package's usual sleep.
// The slack is 6 seconds at a base of 0, and grows with the square root of a large base.
func SleepSlack(base float64) float64 {
	return 3 * math.Sqrt(base+4)
}

// BaselinesPath returns the path of the cost baseline record in the hub's gate directory gateDir.
func BaselinesPath(gateDir string) string {
	return filepath.Join(gateDir, baselineFileName)
}

// ReadBaselines reads the cost baseline record at path; an absent file reads as a record with no baseline.
func ReadBaselines(path string) (PackageBaselines, error) {
	baselines, _, err := state.ReadJSON[PackageBaselines](path, path+".lock")
	return baselines, err
}

// holds reports whether the rise still keeps its package open at now.
func (r BaselineRaise) holds(now time.Time) bool {
	return now.Before(r.At.Add(BaselineRaiseHold))
}

// Holds reports whether a stated rise keeps pkg's baselines open at now.
func (b PackageBaselines) Holds(pkg string, now time.Time) bool {
	return slices.ContainsFunc(b.Packages[pkg].Raise, func(raise BaselineRaise) bool { return raise.holds(now) })
}

// RaisedBy reports whether a rise the task slug stated keeps pkg's baselines open at now.
func (b PackageBaselines) RaisedBy(pkg, slug string, now time.Time) bool {
	return slices.ContainsFunc(b.Packages[pkg].Raise, func(raise BaselineRaise) bool { return raise.Slug == slug && raise.holds(now) })
}

// Of returns pkg's baseline in tier over all its tests.
// It returns false when pkg has none there or a stated rise keeps it open at now.
func (b PackageBaselines) Of(pkg string, tier int, now time.Time) (TierBaseline, bool) {
	if b.Holds(pkg, now) {
		return TierBaseline{}, false
	}
	baseline, ok := b.Packages[pkg].Tiers[tier]
	return baseline, ok
}

// KeepMeasurement adds measured, taken on tree, to the pending measurement of the task slug in the record at path.
// The task's earlier measurements stay, each for its own trees.
// One of a tree in tree.SameTests stands for tree as well from then on.
// It changes no baseline.
// A malformed record is replaced.
func KeepMeasurement(path, slug string, tree MeasuredTree, measured []Measurement, now time.Time) error {
	return updateBaselines(path, func(b PackageBaselines) PackageBaselines {
		dropStalePending(b, now)
		kept := b.Pending[slug].Measurements
		for i, earlier := range kept {
			if !slices.Contains(earlier.Trees, tree.ID) && slices.ContainsFunc(earlier.Trees, func(id string) bool { return slices.Contains(tree.SameTests, id) }) {
				kept[i].Trees = append(earlier.Trees, tree.ID)
			}
		}
		for _, measurement := range measured {
			measurement.Trees, measurement.At = []string{tree.ID}, now
			kept = append(kept, measurement)
		}
		if len(kept) == 0 {
			return b
		}
		if b.Pending == nil {
			b.Pending = map[string]PendingMeasurement{}
		}
		b.Pending[slug] = PendingMeasurement{At: now, Measurements: kept}
		return b
	})
}

// SettleMeasurement folds what the task slug measured on landing's tree into the baselines of the record at path.
// It is for a landing of the work of slug and of every task of landed, which slug's gate covered.
// A measurement of any other tree is dropped, and so is every one when the tree is unknown.
// A measured cost that no baseline in its tier bounds sets one as it is.
// One with a baseline takes the measured processes, git calls and tmux servers, higher or lower,
// so the next change is never charged with a rise that has landed.
// It keeps the lower of the two sleep times and the lower CPU time on the host, since load on a machine raises both.
// A sleep or CPU time whose measurement the record does not name is replaced, higher or lower, so that it names one.
// A measurement on a farm held to fewer CPUs than it has sets counts alone, since it costs more CPU time.
// A CPU time measured with another number of CPUs than the baseline's replaces it, higher or lower.
// A lowered judged count or CPU time names landing's commit as what lowered it.
// A judged count is lowered or raised by how it ended against the baseline from before landing, per tier.
// The counts lose their name when landing lowered none of them and raised one past its noise.
// A figure set where no baseline bounded the run names no such commit.
// It replaced no costlier one and may follow a rise.
// Every figure taken from a measurement names it as its source.
// A cost measured with some tests skipped goes by the same rules into the baseline over those skipped tests alone.
// Where there is none over exactly those tests, it starts from a copy of the one that bounds a run skipping them.
// It also raises the processes, git calls and tmux servers of each baseline over more tests to at least its own.
// Each measured cost is also kept as the package's newest landed one on its host, a costlier one included.
// The one it replaces is kept among the landings before it, when it names another commit.
// A rise of slug or of a task of landed ends, and the measured costs become the package's baselines afresh.
// A raised package the measurement lacks is left with no baseline, for a later landing to set.
// A package another task's rise still holds stays open, and is left as it is unless a settled task raised it too.
// The pending measurements of slug and landed are dropped.
func SettleMeasurement(path, slug string, landing Landing, landed []string, now time.Time) error {
	return updateBaselines(path, func(b PackageBaselines) PackageBaselines {
		dropStalePending(b, now)
		measured := slices.DeleteFunc(slices.Clone(b.Pending[slug].Measurements), func(measurement Measurement) bool {
			return landing.Tree == "" || !slices.Contains(measurement.Trees, landing.Tree)
		})
		for _, done := range landed {
			delete(b.Pending, done)
		}
		delete(b.Pending, slug)
		packages := map[string]bool{}
		for pkg, entry := range b.Packages {
			if slices.ContainsFunc(entry.Raise, func(raise BaselineRaise) bool { return raise.Slug == slug || slices.Contains(landed, raise.Slug) }) {
				packages[pkg] = true
			}
		}
		for _, measurement := range measured {
			for pkg := range measurement.Costs {
				packages[pkg] = true
			}
			for pkg := range measurement.Partial {
				packages[pkg] = true
			}
		}
		for _, pkg := range slices.Sorted(maps.Keys(packages)) {
			foldPackage(&b, pkg, measured, slug, landing.Commit, landed, now)
		}
		return b
	})
}

// foldPackage folds what measurements hold of pkg into its baselines in b, by the rules for settling a measurement.
func foldPackage(b *PackageBaselines, pkg string, measurements []Measurement, slug, commit string, landed []string, now time.Time) {
	entry := b.Packages[pkg]
	ended, live := splitRaises(entry.Raise, slug, landed, now)
	entry.Raise = live
	if ended == nil && len(live) > 0 {
		b.Packages[pkg] = entry
		return
	}
	if ended != nil {
		entry.Tiers, entry.Skipping = nil, nil
	}
	folded := entry.measuredBaselines(pkg, measurements)
	for _, measurement := range measurements {
		cost, skipped, measured := measurement.costOf(pkg)
		if !measured {
			continue
		}
		source := FigureSource{Host: measurement.Host, Commit: commit, At: measurement.At}
		current, found := entry.startOf(measurement.Tier, skipped)
		if !found {
			current = TierBaseline{Counts: cost.Counts, RaisedBy: ended}
		}
		current.foldCounts(cost.Counts, source)
		if !measurement.CPUs.Held() {
			whole := cost
			whole.Counts = judgedCounts(cost.Counts)
			current.keepLanded(LandedCost{FigureSource: source, LandedAt: now, Cost: whole})
			current.foldCPU(cost.CPUSeconds(), measurement.CPUs.Allowed, source)
		}
		current.Updated = now
		entry.setBaselineOver(measurement.Tier, skipped, current)
		if len(skipped) > 0 {
			entry.liftOver(measurement.Tier, skipped, cost.Counts, source, now)
		}
	}
	for _, baseline := range folded {
		current, found := entry.baselineOver(baseline.tier, baseline.skipped)
		if !found || baseline.before == nil {
			continue
		}
		current.nameCountsLanding(*baseline.before, commit)
		entry.setBaselineOver(baseline.tier, baseline.skipped, current)
	}
	if b.Packages == nil {
		b.Packages = map[string]PackageBaseline{}
	}
	b.Packages[pkg] = entry
}

// measuredBaseline is a baseline that a landing's measurements measured.
type measuredBaseline struct {
	tier    int
	skipped []string
	// before holds the counts the baseline starts from, nil when it starts from none.
	before *testcost.Counts
}

// measuredBaselines returns, once each, the baselines of pkg that measurements measured.
// Each holds the counts it starts from as p holds them.
func (p PackageBaseline) measuredBaselines(pkg string, measurements []Measurement) []measuredBaseline {
	var baselines []measuredBaseline
	for _, measurement := range measurements {
		_, skipped, measured := measurement.costOf(pkg)
		seen := slices.ContainsFunc(baselines, func(earlier measuredBaseline) bool {
			return earlier.tier == measurement.Tier && slices.Equal(earlier.skipped, skipped)
		})
		if !measured || seen {
			continue
		}
		baseline := measuredBaseline{tier: measurement.Tier, skipped: skipped}
		if start, found := p.startOf(measurement.Tier, skipped); found {
			baseline.before = &start.Counts
		}
		baselines = append(baselines, baseline)
	}
	return baselines
}

// splitRaises returns the rise of raises that a landing of slug and of every task of landed ends, and those still open.
// Of several ended rises it returns slug's own where there is one, and nil when the landing ends none.
// A rise that has lapsed at now is in neither.
func splitRaises(raises []BaselineRaise, slug string, landed []string, now time.Time) (ended *BaselineRaise, live []BaselineRaise) {
	for _, raise := range raises {
		switch {
		case !raise.holds(now):
		case raise.Slug == slug || slices.Contains(landed, raise.Slug):
			if ended == nil || raise.Slug == slug {
				ended = &raise
			}
		default:
			live = append(live, raise)
		}
	}
	return ended, live
}

// keepLanded makes landing b's newest landed measurement on its machine.
// The one it replaces joins the earlier landings there when it names a commit other than landing's.
func (b *TierBaseline) keepLanded(landing LandedCost) {
	host := landing.Host
	if previous, found := b.Landed[host]; found && previous.Commit != "" && previous.Commit != landing.Commit {
		earlier := append([]LandedCost{previous}, b.LandedBefore[host]...)
		b.LandedBefore = withEntry(b.LandedBefore, host, earlier[:min(len(earlier), LandedHistory)])
	}
	b.Landed = withEntry(b.Landed, host, landing)
}

// foldCounts folds measured, the counts source measured, into b's counts.
// b takes the processes, git calls and tmux servers whatever they were.
// It takes the sleep time when it is lower by more than SleepSlack, or when b names no measurement of its own.
// Each kernel count follows down on its own.
func (b *TierBaseline) foldCounts(measured testcost.Counts, source FigureSource) {
	before := b.Counts
	sleptLess := measured.SleepSeconds < before.SleepSeconds-SleepSlack(before.SleepSeconds)
	b.Counts.Processes, b.Counts.GitCalls, b.Counts.TmuxServers = measured.Processes, measured.GitCalls, measured.TmuxServers
	b.CountsSource.Processes, b.CountsSource.GitCalls, b.CountsSource.TmuxServers = &source, &source, &source
	if sleptLess || b.CountsSource.SleepSeconds == nil {
		b.Counts.SleepSeconds, b.CountsSource.SleepSeconds = measured.SleepSeconds, &source
	}
	b.Counts.Kernel = before.Kernel.Lower(measured.Kernel)
}

// nameCountsLanding updates which landing last lowered b's judged counts after the landing commit.
// before are the counts from before that landing's measurements.
// It names commit when a count ended lower, and names none when one rose past its noise and none ended lower.
func (b *TierBaseline) nameCountsLanding(before testcost.Counts, commit string) {
	now := b.Counts
	switch {
	case now.Processes < before.Processes || now.GitCalls < before.GitCalls || now.TmuxServers < before.TmuxServers ||
		now.SleepSeconds < before.SleepSeconds-SleepSlack(before.SleepSeconds):
		b.CountsLoweredBy = commit
	case now.Processes > before.Processes+ProcessNoise || now.GitCalls > before.GitCalls+GitCallNoise ||
		now.TmuxServers > before.TmuxServers+TmuxServerNoise:
		b.CountsLoweredBy = ""
	}
}

// foldCPU folds seconds, the CPU time source measured on its machine with count CPUs, into b's CPU time there.
// A count of 0 is unknown.
// b takes seconds when it has no CPU time there, a higher one or one measured with another known count.
// It also takes seconds in place of a CPU time that names no measurement.
// A CPU time it keeps also keeps its own count, or none.
func (b *TierBaseline) foldCPU(seconds float64, count int, source FigureSource) {
	host := source.Host
	least, found := b.CPUSeconds[host]
	_, sourced := b.CPUSource[host]
	counted := b.CPUCounts[host]
	recounted := count > 0 && counted > 0 && count != counted
	lowered := found && !recounted && seconds < least
	if !found || !sourced || recounted || lowered {
		b.CPUSeconds = withEntry(b.CPUSeconds, host, seconds)
		b.CPUSource = withEntry(b.CPUSource, host, source)
		delete(b.CPULoweredBy, host)
		if lowered && source.Commit != "" {
			b.CPULoweredBy = withEntry(b.CPULoweredBy, host, source.Commit)
		}
		delete(b.CPUCounts, host)
		if count > 0 {
			b.CPUCounts = withEntry(b.CPUCounts, host, count)
		}
	}
}

// withEntry returns entries with value at host; a nil entries gives a new map.
func withEntry[V any](entries map[string]V, host string, value V) map[string]V {
	if entries == nil {
		entries = map[string]V{}
	}
	entries[host] = value
	return entries
}

// dropStalePending drops b's pending measurements older than BaselineRaiseHold.
func dropStalePending(b PackageBaselines, now time.Time) {
	maps.DeleteFunc(b.Pending, func(_ string, pending PendingMeasurement) bool {
		return !now.Before(pending.At.Add(BaselineRaiseHold))
	})
}

// RaiseBaselines states a rise of each of packages' cost in the record at path, for the task slug, with reason.
// It drops the packages' baselines in every tier and keeps them open for slug until BaselineRaiseHold has passed.
// It replaces slug's earlier rise of a package and leaves another task's standing.
// It drops the packages from slug's pending measurement, which was measured before the rise.
// A malformed record is replaced.
func RaiseBaselines(path string, packages []string, slug, reason string, now time.Time) error {
	return updateBaselines(path, func(b PackageBaselines) PackageBaselines {
		if b.Packages == nil {
			b.Packages = map[string]PackageBaseline{}
		}
		for _, pkg := range packages {
			raises := slices.DeleteFunc(b.Packages[pkg].Raise, func(raise BaselineRaise) bool { return raise.Slug == slug })
			b.Packages[pkg] = PackageBaseline{Raise: append(raises, BaselineRaise{Slug: slug, Reason: reason, At: now})}
			for _, measurement := range b.Pending[slug].Measurements {
				delete(measurement.Costs, pkg)
				delete(measurement.Partial, pkg)
			}
		}
		return b
	})
}

// updateBaselines rewrites the record at path to what change makes of it, under the record's lock.
// A malformed file is changed as an empty record and replaced.
// A lost baseline only waits for the package's next measurement.
func updateBaselines(path string, change func(PackageBaselines) PackageBaselines) error {
	update := func(current PackageBaselines, _ bool) (PackageBaselines, error) {
		return change(current), nil
	}
	err := state.UpdateJSON(path, path+".lock", update)
	if errors.Is(err, state.ErrDecode) {
		if removeErr := os.Remove(path); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
			return fmt.Errorf("replace a malformed cost baseline record: %w", removeErr)
		}
		err = state.UpdateJSON(path, path+".lock", update)
	}
	return err
}

// judgedCounts returns counts without the kernel counts, which no call is judged against.
func judgedCounts(counts testcost.Counts) testcost.Counts {
	counts.Kernel = nil
	return counts
}
