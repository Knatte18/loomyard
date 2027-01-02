// weeks.go aggregates a report's runs, partial runs and landings per ISO week, over figures any group of runs can have.
// A group sums a figure over the runs holding its source, stop and failure classes also over runs with batten's alone.
// A figure no run holds, and a mean or share nothing carries, is nil and never 0.

package reportengine

import (
	"sort"
)

// sourceNames lists every source a run can hold, in report order.
var sourceNames = []string{SourceBatten, SourceParentReview, SourceAlignment, SourceLandReadyTasks, SourceHaltNotes, SourceArbiter, SourceDriveReports, SourceDecisions}

// ClassCount counts one stop or failure class over a group of runs: its stops, and the number of the runs it occurred in.
type ClassCount struct {
	Class string `json:"class"`
	Stops int    `json:"stops"`
	Runs  int    `json:"runs"`
}

// FreshCounts counts the landings of one kind by their fresh-code verdict.
type FreshCounts struct {
	Fresh      int `json:"fresh"`
	Aged       int `json:"aged"`
	NoPreImage int `json:"no_pre_image"`
}

// share returns the fraction of fresh and aged landings that are fresh, nil when neither is counted.
func (c FreshCounts) share() *float64 {
	return ratio(c.Fresh, c.Fresh+c.Aged)
}

// SegmentFigures is the review rounds of one segment over a group of runs.
// Mean averages the rounds over the runs holding the segment, nil when none does.
// Runs and Lacking count the runs that do and do not hold it, and Outcomes counts the runs per outcome.
type SegmentFigures struct {
	Mean     *float64       `json:"mean"`
	Runs     int            `json:"runs"`
	Lacking  int            `json:"lacking"`
	Outcomes map[string]int `json:"outcomes"`
}

// Week is the figures of one ISO week, with the number of its partial runs.
type Week struct {
	Week    string `json:"week"`
	Partial int    `json:"partial"`
	Figures
}

// Figures is what a report says of one group of runs and landings.
// Recipes counts the runs per recipe.
// Lacking counts the runs lacking each source.
// WakesPerRun averages the wakes of every source a run holds, over the runs holding the batten source.
// WakeRuns counts those runs.
type Figures struct {
	Runs    int            `json:"runs"`
	Recipes map[string]int `json:"recipes"`
	Lacking map[string]int `json:"lacking"`

	WakesPerRun *float64                  `json:"wakes_per_run"`
	WakeRuns    int                       `json:"wake_runs"`
	Wakes       map[string]map[string]int `json:"wakes"`
	Automatic   map[string]int            `json:"automatic"`
	Paused      *int                      `json:"paused"`

	StopClasses    []ClassCount `json:"stop_classes"`
	FailureClasses []ClassCount `json:"failure_classes"`

	Landings      map[string]int `json:"landings"`
	Hand          int            `json:"hand"`
	Fix           FreshCounts    `json:"fix"`
	Unmapped      FreshCounts    `json:"unmapped"`
	FixShare      *float64       `json:"fix_share"`
	UnmappedShare *float64       `json:"unmapped_share"`

	Rounds       map[string]*SegmentFigures `json:"rounds"`
	Arbiter      []ArbiterOutcome           `json:"arbiter"`
	LLMSteps     map[string]int             `json:"llm_steps"`
	DriveReports *int                       `json:"drive_reports"`
	Decisions    map[string]int             `json:"decisions"`
	Alignment    []AlignmentOutcome         `json:"alignment"`
}

// ratio returns numerator over denominator, nil when the denominator is 0.
func ratio(numerator, denominator int) *float64 {
	if denominator == 0 {
		return nil
	}
	value := float64(numerator) / float64(denominator)
	return &value
}

// absentCounts counts, per source, the runs that lack it.
func absentCounts(runs []RunRow) map[string]int {
	absent := map[string]int{}
	for _, name := range sourceNames {
		absent[name] = 0
		for _, run := range runs {
			if !run.Sources[name] {
				absent[name]++
			}
		}
	}
	return absent
}

// computeWeeks returns one Week per week holding any run, partial run or landing, ascending.
// Runs and partial runs belong to their week, and landings to their commit's week.
// A landing elsewhere enters no week.
func computeWeeks(report Report) []Week {
	runs := map[string][]RunRow{}
	labels := map[string]bool{}
	for _, run := range report.Runs {
		runs[run.Week] = append(runs[run.Week], run)
		labels[run.Week] = true
	}
	partial := map[string]int{}
	for _, p := range report.Partial {
		partial[p.Week]++
		labels[p.Week] = true
	}
	landings := map[string][]Landing{}
	for _, landing := range report.Landings {
		if landing.Elsewhere {
			continue
		}
		landings[landing.Week] = append(landings[landing.Week], landing)
		labels[landing.Week] = true
	}

	var ordered []string
	for label := range labels {
		ordered = append(ordered, label)
	}
	sort.Strings(ordered)

	weeks := make([]Week, 0, len(ordered))
	for _, label := range ordered {
		weeks = append(weeks, Week{Week: label, Partial: partial[label], Figures: computeFigures(runs[label], landings[label])})
	}
	return weeks
}

// computeFigures returns the figures of a group of runs and landings.
func computeFigures(runs []RunRow, landings []Landing) Figures {
	figures := Figures{Runs: len(runs), Recipes: map[string]int{}, Lacking: absentCounts(runs)}
	for _, run := range runs {
		figures.Recipes[run.Recipe]++
	}
	figures.fillWakes(runs)
	figures.fillStops(runs)
	figures.fillLandings(landings)
	figures.fillRounds(runs)
	figures.fillRepairs(runs)
	return figures
}

// fillWakes sums the wakes, automatic steps and paused changes of the runs.
// It takes the wake mean over the runs holding the batten source, counting every wake source such a run holds.
func (f *Figures) fillWakes(runs []RunRow) {
	var total, counted int
	for _, run := range runs {
		inMean := run.Wakes[SourceBatten] != nil
		if inMean {
			counted++
		}

		for source, wakes := range run.Wakes {
			if wakes == nil {
				continue
			}
			if inMean {
				total += wakes.Total
			}
			if f.Wakes == nil {
				f.Wakes = map[string]map[string]int{}
			}
			if f.Wakes[source] == nil {
				f.Wakes[source] = map[string]int{}
			}
			for kind, count := range wakes.Kinds {
				f.Wakes[source][kind] += count
			}
		}
		if run.Automatic != nil {
			if f.Automatic == nil {
				f.Automatic = map[string]int{}
			}
			for kind, count := range run.Automatic {
				f.Automatic[kind] += count
			}
		}
		if run.Paused != nil {
			paused := *run.Paused
			if f.Paused != nil {
				paused += *f.Paused
			}
			f.Paused = &paused
		}
	}
	f.WakeRuns = counted
	f.WakesPerRun = ratio(total, counted)
}

// fillStops counts the stop and failure classes over the runs whose stops are known.
func (f *Figures) fillStops(runs []RunRow) {
	stops := map[string]*ClassCount{}
	failures := map[string]*ClassCount{}
	held := false
	count := func(into map[string]*ClassCount, class string, n int) {
		if into[class] == nil {
			into[class] = &ClassCount{Class: class}
		}
		into[class].Stops += n
	}
	for _, run := range runs {
		if run.Stops == nil {
			continue
		}
		held = true
		seenStops := map[string]bool{}
		for _, stop := range run.Stops {
			count(stops, stop.Class, 1)
			seenStops[stop.Class] = true
		}
		for class := range seenStops {
			stops[class].Runs++
		}
		for class, n := range run.Failures {
			count(failures, class, n)
			failures[class].Runs++
		}
	}
	if held {
		f.StopClasses, f.FailureClasses = sortedClasses(stops), sortedClasses(failures)
	}
}

// sortedClasses lists counts by stops descending, then class.
func sortedClasses(counts map[string]*ClassCount) []ClassCount {
	list := make([]ClassCount, 0, len(counts))
	for _, count := range counts {
		list = append(list, *count)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Stops != list[j].Stops {
			return list[i].Stops > list[j].Stops
		}
		return list[i].Class < list[j].Class
	})
	return list
}

// fillLandings counts the landings per kind and the hand landings.
// It rates the fresh-code verdicts of the fix and unmapped landings.
func (f *Figures) fillLandings(landings []Landing) {
	f.Landings = map[string]int{LandingKindFix: 0, LandingKindFeature: 0, LandingKindOther: 0, LandingKindUnmapped: 0}
	for _, landing := range landings {
		f.Landings[landing.Kind]++
		if landing.Hand {
			f.Hand++
		}
		var into *FreshCounts
		switch landing.Kind {
		case LandingKindFix:
			into = &f.Fix
		case LandingKindUnmapped:
			into = &f.Unmapped
		default:
			continue
		}
		switch landing.Fresh {
		case FreshnessFresh:
			into.Fresh++
		case FreshnessAged:
			into.Aged++
		case FreshnessNoPreImage:
			into.NoPreImage++
		}
	}
	f.FixShare, f.UnmappedShare = f.Fix.share(), f.Unmapped.share()
}

// fillRounds takes the mean rounds and outcome counts of every segment some run of runs holds.
func (f *Figures) fillRounds(runs []RunRow) {
	names := map[string]bool{}
	for _, run := range runs {
		for name := range run.Segments {
			names[name] = true
		}
	}
	if len(names) == 0 {
		return
	}
	f.Rounds = map[string]*SegmentFigures{}
	for name := range names {
		segment := &SegmentFigures{Outcomes: map[string]int{}}
		total := 0
		for _, run := range runs {
			held := run.Segments[name]
			if held == nil {
				segment.Lacking++
				continue
			}
			segment.Runs++
			total += held.Rounds
			if held.Outcome != "" {
				segment.Outcomes[held.Outcome]++
			}
		}
		segment.Mean = ratio(total, segment.Runs)
		f.Rounds[name] = segment
	}
}

// fillRepairs sums the arbiter outcomes, LLM steps, drive reports, decisions and alignment outcomes.
// Each is summed over the runs holding it.
func (f *Figures) fillRepairs(runs []RunRow) {
	arbiter := map[string]*ArbiterOutcome{}
	type alignmentKey struct{ point, verdict string }
	alignment := map[alignmentKey]*AlignmentOutcome{}
	var heldArbiter, heldAlignment bool
	for _, run := range runs {
		if run.Arbiter != nil {
			heldArbiter = true
			for _, outcome := range run.Arbiter {
				if arbiter[outcome.Verdict] == nil {
					arbiter[outcome.Verdict] = &ArbiterOutcome{Verdict: outcome.Verdict}
				}
				arbiter[outcome.Verdict].Count += outcome.Count
				arbiter[outcome.Verdict].Applied += outcome.Applied
			}
		}
		if run.Alignment != nil {
			heldAlignment = true
			for _, outcome := range run.Alignment {
				key := alignmentKey{outcome.Point, outcome.Verdict}
				if alignment[key] == nil {
					alignment[key] = &AlignmentOutcome{Point: outcome.Point, Verdict: outcome.Verdict}
				}
				alignment[key].Count += outcome.Count
				alignment[key].Applied += outcome.Applied
			}
		}
		for source, steps := range run.LLMSteps {
			if f.LLMSteps == nil {
				f.LLMSteps = map[string]int{}
			}
			f.LLMSteps[source] += steps
		}
		if run.DriveReports != nil {
			reports := *run.DriveReports
			if f.DriveReports != nil {
				reports += *f.DriveReports
			}
			f.DriveReports = &reports
		}
		if run.Decisions != nil {
			if f.Decisions == nil {
				f.Decisions = map[string]int{}
			}
			for author, count := range run.Decisions {
				f.Decisions[author] += count
			}
		}
	}

	if heldArbiter {
		f.Arbiter = make([]ArbiterOutcome, 0, len(arbiter))
		for _, outcome := range arbiter {
			f.Arbiter = append(f.Arbiter, *outcome)
		}
		sort.Slice(f.Arbiter, func(i, j int) bool { return f.Arbiter[i].Verdict < f.Arbiter[j].Verdict })
	}
	if heldAlignment {
		f.Alignment = make([]AlignmentOutcome, 0, len(alignment))
		for _, outcome := range alignment {
			f.Alignment = append(f.Alignment, *outcome)
		}
		sort.Slice(f.Alignment, func(i, j int) bool {
			a, b := f.Alignment[i], f.Alignment[j]
			if a.Point != b.Point {
				return a.Point < b.Point
			}
			return a.Verdict < b.Verdict
		})
	}
}
