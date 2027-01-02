// skippingbaseline.go holds the baselines of a package that runs skipping some of its tests measured.
// Each stands beside the package's baseline over all its tests, and bounds only the runs that skip the same tests too.

package gateslot

import (
	"maps"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/testcost"
)

// skippingKept is how many baselines over skipped tests a package keeps per tier, each for another set of tests.
const skippingKept = 10

// SkippingBaseline is the cost of one package in one tier, measured by runs that skipped some of its tests.
type SkippingBaseline struct {
	// Skipped names the top-level tests the runs skipped, sorted and never empty.
	Skipped []string `json:"skipped"`
	TierBaseline
}

// PartialCost is what a package cost in a run that skipped some of its tests.
type PartialCost struct {
	// Skipped names the top-level tests the run skipped, sorted and never empty.
	Skipped []string `json:"skipped"`
	testcost.Cost
}

// Bounding returns the baseline of pkg in tier that bounds the cost of a run skipping the tests named in skip.
// Such a baseline was measured with every test the run runs, and maybe more.
// It is the newest of those.
// Its processes, git calls and tmux servers take the higher ones that a later landing raised another of them to.
// It returns false when there is none or a stated rise keeps pkg open at now.
func (b PackageBaselines) Bounding(pkg string, tier int, skip []string, now time.Time) (TierBaseline, bool) {
	if b.Holds(pkg, now) {
		return TierBaseline{}, false
	}
	return b.Packages[pkg].bounding(tier, skip)
}

// bounding returns the baseline in tier that bounds the cost of a run skipping the tests named in skip.
// It is the newest one measured with every test the run runs.
// Its counts take the higher ones that a later landing raised another such baseline to.
// It returns false when there is none.
func (p PackageBaseline) bounding(tier int, skip []string) (TierBaseline, bool) {
	var bounds []TierBaseline
	if whole, found := p.Tiers[tier]; found {
		bounds = append(bounds, whole)
	}
	for _, skipping := range p.Skipping[tier] {
		if namesAll(skip, skipping.Skipped) {
			bounds = append(bounds, skipping.TierBaseline)
		}
	}
	if len(bounds) == 0 {
		return TierBaseline{}, false
	}
	newest := bounds[0]
	for _, bound := range bounds[1:] {
		if !bound.Updated.Before(newest.Updated) {
			newest = bound
		}
	}
	for _, bound := range bounds {
		newest.raiseTo(bound)
	}
	return newest, true
}

// raiseTo raises each of b's processes, git calls and tmux servers to a higher one of other raised after b was measured.
// A count so raised takes over its source and the time of that raise.
func (b *TierBaseline) raiseTo(other TierBaseline) {
	if other.Lifted.Processes.After(b.Updated) && other.Counts.Processes > b.Counts.Processes {
		b.Counts.Processes, b.CountsSource.Processes, b.Lifted.Processes = other.Counts.Processes, other.CountsSource.Processes, other.Lifted.Processes
	}
	if other.Lifted.GitCalls.After(b.Updated) && other.Counts.GitCalls > b.Counts.GitCalls {
		b.Counts.GitCalls, b.CountsSource.GitCalls, b.Lifted.GitCalls = other.Counts.GitCalls, other.CountsSource.GitCalls, other.Lifted.GitCalls
	}
	if other.Lifted.TmuxServers.After(b.Updated) && other.Counts.TmuxServers > b.Counts.TmuxServers {
		b.Counts.TmuxServers, b.CountsSource.TmuxServers, b.Lifted.TmuxServers = other.Counts.TmuxServers, other.CountsSource.TmuxServers, other.Lifted.TmuxServers
	}
}

// startOf returns the baseline that a measurement of tier skipping the tests skipped starts from:
// the one over exactly those tests, else a copy of the one that bounds a run skipping them.
// The copy shares no map with its origin and has had no raise of its own.
// It returns false when there is neither.
func (p PackageBaseline) startOf(tier int, skipped []string) (TierBaseline, bool) {
	if own, found := p.baselineOver(tier, skipped); found {
		return own, true
	}
	start, found := p.bounding(tier, skipped)
	start.Lifted = CountLifts{}
	start.CPUSeconds = maps.Clone(start.CPUSeconds)
	start.CPUCounts = maps.Clone(start.CPUCounts)
	start.CPULoweredBy = maps.Clone(start.CPULoweredBy)
	start.CPUSource = maps.Clone(start.CPUSource)
	start.Landed = maps.Clone(start.Landed)
	start.LandedBefore = maps.Clone(start.LandedBefore)
	return start, found
}

// namesAll reports whether names holds every one of wanted.
func namesAll(names, wanted []string) bool {
	return !slices.ContainsFunc(wanted, func(name string) bool { return !slices.Contains(names, name) })
}

// costOf returns what the measurement holds of pkg and the tests its run skipped, which are nil for a run of them all.
// It reports false when the measurement holds nothing of pkg.
func (m Measurement) costOf(pkg string) (cost testcost.Cost, skipped []string, measured bool) {
	if cost, measured := m.Costs[pkg]; measured {
		return cost, nil, true
	}
	partial, measured := m.Partial[pkg]
	return partial.Cost, partial.Skipped, measured
}

// baselineOver returns the package's baseline in tier that runs skipping exactly the tests skipped measured.
// A nil skipped gives the one over all its tests.
func (p PackageBaseline) baselineOver(tier int, skipped []string) (TierBaseline, bool) {
	if len(skipped) == 0 {
		baseline, found := p.Tiers[tier]
		return baseline, found
	}
	for _, skipping := range p.Skipping[tier] {
		if slices.Equal(skipping.Skipped, skipped) {
			return skipping.TierBaseline, true
		}
	}
	return TierBaseline{}, false
}

// setBaselineOver makes baseline the package's baseline in tier that runs skipping exactly the tests skipped measured.
// A nil skipped sets the one over all its tests.
// The baselines over skipped tests stay in the order they were last set, and the one set longest ago goes past the limit.
func (p *PackageBaseline) setBaselineOver(tier int, skipped []string, baseline TierBaseline) {
	if len(skipped) == 0 {
		if p.Tiers == nil {
			p.Tiers = map[int]TierBaseline{}
		}
		p.Tiers[tier] = baseline
		return
	}
	kept := slices.DeleteFunc(p.Skipping[tier], func(skipping SkippingBaseline) bool { return slices.Equal(skipping.Skipped, skipped) })
	kept = append(kept, SkippingBaseline{Skipped: skipped, TierBaseline: baseline})
	if p.Skipping == nil {
		p.Skipping = map[int][]SkippingBaseline{}
	}
	p.Skipping[tier] = kept[max(0, len(kept)-skippingKept):]
}

// liftOver raises the counts of the package's baselines in tier that were measured with more tests than measured was.
// A run of more tests costs at least what source measured without the tests skipped.
func (p *PackageBaseline) liftOver(tier int, skipped []string, measured testcost.Counts, source FigureSource, now time.Time) {
	if whole, found := p.Tiers[tier]; found {
		whole.lift(measured, source, now)
		p.Tiers[tier] = whole
	}
	for i, skipping := range p.Skipping[tier] {
		if len(skipping.Skipped) < len(skipped) && namesAll(skipped, skipping.Skipped) {
			p.Skipping[tier][i].lift(measured, source, now)
		}
	}
}

// lift raises b's processes, git calls and tmux servers to at least those of least, which source measured.
// It leaves the sleep and CPU time, since load on a machine raises both.
func (b *TierBaseline) lift(least testcost.Counts, source FigureSource, now time.Time) {
	before := b.Counts
	if least.Processes > before.Processes {
		b.Counts.Processes, b.CountsSource.Processes, b.Lifted.Processes = least.Processes, &source, now
	}
	if least.GitCalls > before.GitCalls {
		b.Counts.GitCalls, b.CountsSource.GitCalls, b.Lifted.GitCalls = least.GitCalls, &source, now
	}
	if least.TmuxServers > before.TmuxServers {
		b.Counts.TmuxServers, b.CountsSource.TmuxServers, b.Lifted.TmuxServers = least.TmuxServers, &source, now
	}
	b.nameCountsLanding(before, source.Commit)
}
