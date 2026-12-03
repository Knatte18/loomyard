// timing.go declares the timing report's options and result types.
// ComputeTiming assembles the report from one snapshot of sources.
// It also selects the runs in flight on live pairs, beside the landed ones.

package reportengine

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// The bucket widths of a timing report.
const (
	BucketDay  = "day"
	BucketWeek = "week"
)

// The phases a run's time is counted under.
const (
	PhaseSetup      = "setup"
	PhaseDiscussion = "discussion"
	PhasePlan       = "plan"
	// PhaseWebster is a tapestry or jacquard run's implementer row alone.
	PhaseWebster = "webster"
	// PhaseWrite is a darn run's writer and rewrite of the change description.
	PhaseWrite = "write"
	// PhaseReview reviews a run's committed diff: its Code review or Harden rows, and its Drift rows after the change.
	PhaseReview = "review"
	// PhaseDescribe is a tapestry or jacquard run's Describe row, which writes the change description.
	PhaseDescribe        = "describe"
	PhaseMerge           = "merge"
	PhasePublishFinalize = "publish-finalize"
	PhaseLand            = "land"
	// PhasePaused is the time a child stands paused at a producer boundary, between batten's changes into and out of paused.
	PhasePaused = "paused"
	PhaseOther  = "other"
)

// The states of a timed run.
const (
	// RunStateLanded is a run with an archive tag, selected as a full run.
	RunStateLanded = "landed"
	// RunStateInFlight is a run of a live pair, still on its records branch.
	RunStateInFlight = "in-flight"
	// RunStateFinished is a run whose shed state on its records branch is done, before an archive tag names its tip.
	RunStateFinished = "finished"
)

// timingPhases lists every phase in report order.
var timingPhases = []string{PhaseSetup, PhaseDiscussion, PhasePlan, PhaseWebster, PhaseWrite, PhaseReview, PhaseDescribe, PhaseMerge, PhasePublishFinalize, PhaseLand, PhasePaused, PhaseOther}

// Interval is a span of time from From to To.
type Interval struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

// TimingOptions shapes a timing report.
// Every input is passed in, since the engine runs no process and reads no clock.
type TimingOptions struct {
	// Since is the UTC date the report's window opens at.
	Since time.Time

	// By is the bucket width, BucketDay or BucketWeek.
	By string

	// Live lists the slugs whose pair the caller found live.
	Live []string

	// Sleeps are the intervals the machine slept, and SleepNote says where they came from or why there are none.
	Sleeps    []Interval
	SleepNote string
}

// TimingSelection records what a timing report was computed over.
type TimingSelection struct {
	RecordsBranch string    `json:"records_branch"`
	RecordsTip    string    `json:"records_tip"`
	Since         time.Time `json:"since"`
	By            string    `json:"by"`
	SnapshotAt    time.Time `json:"snapshot_at"`
}

// TimingRun is the time of one run of a recipe:
// its span from first to last stamp, the machine sleep inside it, and the span split over the phases.
// Every duration is whole seconds, and a phase the run holds no row of is nil, never zero.
type TimingRun struct {
	Slug          string            `json:"slug"`
	Tag           string            `json:"tag"`
	Recipe        string            `json:"recipe"`
	State         string            `json:"state"`
	Start         time.Time         `json:"start"`
	End           time.Time         `json:"end"`
	SpanSeconds   int64             `json:"span_seconds"`
	SleepSeconds  int64             `json:"sleep_seconds"`
	ActiveSeconds int64             `json:"active_seconds"`
	Phases        map[string]*int64 `json:"phases"`

	// Waits maps every wait kind to its net seconds; Attempts holds the arbiter and alignment attempts behind the waits.
	// Active is the span less sleep, every net wait and the paused phase's time, a wait inside a pause taken out once.
	Waits    map[string]int64 `json:"waits"`
	Attempts TimingAttempts   `json:"attempts"`

	// Stops lists the run's stops by kind and who settled each.
	Stops []TimingStop `json:"stops"`

	// committed is the archive tag's committer time, the zero time for a run in flight.
	committed time.Time

	// span is the run's span, sleeps the machine sleep clipped to it, parts the row intervals less that sleep by phase.
	span   Interval
	sleeps []Interval
	parts  []phasedInterval

	// waitParts are the net waits per kind; inactive unites them with the paused parts, the time active drops beside sleep.
	waitParts map[string][]Interval
	inactive  []Interval
}

// PhaseMedian is the median seconds of one phase over the landed runs of one recipe holding it.
type PhaseMedian struct {
	Seconds *int64 `json:"seconds"`
	Runs    int    `json:"runs"`
}

// TimingBucket is the time of one day or ISO week of the window, summed over the runs overlapping it.
// Two parallel runs add two hours to an hour, and a phase no run in the bucket holds is absent from Phases.
// Waits holds every wait kind.
// Attempts counts each spawn in the bucket its spawned_at falls in, with its time clipped to that bucket.
// Settlers maps each stop kind, then each settler, to the count of stops of that kind it settled.
// Each stop counts in the bucket its time falls in.
type TimingBucket struct {
	Label         string                    `json:"label"`
	Start         time.Time                 `json:"start"`
	Runs          int                       `json:"runs"`
	Phases        map[string]int64          `json:"phases"`
	Waits         map[string]int64          `json:"waits"`
	Attempts      TimingAttempts            `json:"attempts"`
	Settlers      map[string]map[string]int `json:"settlers"`
	SleepSeconds  int64                     `json:"sleep_seconds"`
	ActiveSeconds int64                     `json:"active_seconds"`
}

// TimingReport holds what a timing report was computed over, its timed runs, buckets and phase medians.
// Phases maps every selected recipe to its phases, each to its median.
type TimingReport struct {
	Selection TimingSelection                    `json:"selection"`
	Runs      []TimingRun                        `json:"runs"`
	Phases    map[string]map[string]*PhaseMedian `json:"phases"`
	Buckets   []TimingBucket                     `json:"buckets"`
	SleepNote string                             `json:"sleep_note"`
	Findings  []Finding                          `json:"findings"`
}

// ComputeTiming times the runs of src between opts.Since and src.SnapshotAt.
// It covers the landed runs convergence selects and the finished and in-flight runs on pairs' records branches.
// A record that does not decode is a Finding and never an error;
// an error is a failed read of the repositories themselves or an unknown bucket width.
func ComputeTiming(src Sources, opts TimingOptions) (TimingReport, error) {
	if opts.By != BucketDay && opts.By != BucketWeek {
		return TimingReport{}, fmt.Errorf("reportengine: unknown bucket width %q; way forward: use %q or %q", opts.By, BucketDay, BucketWeek)
	}

	since := opts.Since.UTC()
	window := Interval{From: since, To: src.SnapshotAt}
	report := TimingReport{
		Selection: TimingSelection{RecordsBranch: src.RecordsBranch, RecordsTip: src.RecordsTip, Since: since, By: opts.By, SnapshotAt: src.SnapshotAt},
		Runs:      []TimingRun{},
		Buckets:   []TimingBucket{},
		SleepNote: opts.SleepNote,
		Findings:  []Finding{},
	}
	if window.From.After(window.To) {
		report.Phases = phaseMedians(nil, window)
		return report, nil
	}

	batten, err := newBattenIndex(src, since)
	if err != nil {
		return TimingReport{}, err
	}
	var scratch Report
	if err := selectRuns(src, Options{Since: since}, &scratch, batten); err != nil {
		return TimingReport{}, err
	}
	report.Findings = append(report.Findings, scratch.Findings...)
	pairRuns, err := selectPairRuns(src, opts, batten, &report.Findings)
	if err != nil {
		return TimingReport{}, err
	}

	landed := len(scratch.Runs)
	rows := append(scratch.Runs, pairRuns...)
	for i := range rows {
		var readFindings []Finding
		if i < landed {
			tag := gitrepo.TagRef{Name: rows[i].Tag, Commit: rows[i].Commit, Committed: rows[i].Committed}
			settleFindings, err := rows[i].readSettles(src.Records, tag)
			if err != nil {
				return TimingReport{}, err
			}
			waitFindings, err := rows[i].readLandingWaits(src.Records, tag)
			if err != nil {
				return TimingReport{}, err
			}
			batchFindings, err := rows[i].readBatchWaits(src.Records, tag)
			if err != nil {
				return TimingReport{}, err
			}
			readFindings = append(append(settleFindings, waitFindings...), batchFindings...)
		}
		run, findings := timeRun(rows[i], opts, src.SnapshotAt)
		findings = append(readFindings, findings...)
		if run.Start.IsZero() {
			report.Findings = append(report.Findings, findings...)
			continue
		}
		if run.End.Before(window.From) || run.Start.After(window.To) {
			continue
		}
		report.Findings = append(report.Findings, findings...)
		report.Runs = append(report.Runs, run)
	}
	sort.SliceStable(report.Runs, func(i, j int) bool {
		if !report.Runs[i].Start.Equal(report.Runs[j].Start) {
			return report.Runs[i].Start.Before(report.Runs[j].Start)
		}
		return report.Runs[i].Tag < report.Runs[j].Tag
	})

	report.Buckets = bucketRuns(report.Runs, bucketWindows(opts.By, window))
	report.Phases = phaseMedians(report.Runs, window)
	return report, nil
}

// selectPairRuns returns the finished and in-flight runs read from the records branches in src.Branches.
// Only a pair records branch counts:
// a branch other than src.RecordsBranch whose name is the one fabriclayout.RecordsBranchName forms from a slug.
// A branch whose tip is the commit of one of its slug's archive tags is landed and skipped.
// A branch of a selected recipe whose shed state is done is finished, whether or not its pair is live,
// so its span closes at its own last stamp.
// Any other branch whose slug opts.Live names is in flight;
// any other is abandoned, left out with a finding.
// A pair not seeded yet, or seeded to a recipe a report does not select, is left out silently,
// and a record that does not decode is a finding.
// Each run's batten source comes from batten.
func selectPairRuns(src Sources, opts TimingOptions, batten *battenIndex, findings *[]Finding) ([]RunRow, error) {
	live := map[string]bool{}
	for _, slug := range opts.Live {
		live[slug] = true
	}
	taggedTips := map[string]map[string]bool{}
	newestTag := map[string]time.Time{}
	for _, tag := range src.Tags {
		slug, named := fabriclayout.ArchiveTagSlug(tag.Name)
		if !named {
			continue
		}
		if taggedTips[slug] == nil {
			taggedTips[slug] = map[string]bool{}
		}
		taggedTips[slug][tag.Commit] = true
		if tag.Committed.After(newestTag[slug]) {
			newestTag[slug] = tag.Committed
		}
	}

	var rows []RunRow
	for _, branch := range src.Branches {
		if branch.Name == src.RecordsBranch {
			continue
		}
		slug, parsed := pairSlug(branch.Name)
		if !parsed || taggedTips[slug][branch.Commit] {
			continue
		}
		pair, finding, err := readPairRecords(src.Records, branch, slug)
		if err != nil {
			return nil, err
		}
		selected := pair.read && slices.Contains(runRecipes, pair.seed.Recipe)
		finished := selected && pair.status.State == shedengine.StateDone
		if !live[slug] && !finished {
			*findings = append(*findings, Finding{Tag: branch.Name, Error: "the branch has no archive tag at its tip and no live pair: left out as abandoned"})
			continue
		}
		if finding != nil {
			*findings = append(*findings, *finding)
			continue
		}
		if !selected {
			continue
		}
		seed, status := pair.seed, pair.status

		row := RunRow{
			Tag:             branch.Name,
			Slug:            slug,
			Recipe:          seed.Recipe,
			Commit:          branch.Commit,
			Committed:       branch.Committed.UTC(),
			Week:            isoWeekLabel(branch.Committed),
			Sources:         map[string]bool{},
			childHistory:    status.History,
			startedAt:       seed.StartedAt,
			inFlight:        !finished,
			finished:        finished,
			currentProducer: status.CurrentProducer,
		}
		var earlier *time.Time
		if newest, tagged := newestTag[slug]; tagged {
			earlier = &newest
		}
		snapshots, recordCommit, battenFindings, err := batten.snapshotsOfRun(slug, branch.Name, earlier, seed.StartedAt, src.SnapshotAt)
		if err != nil {
			return nil, err
		}
		*findings = append(*findings, battenFindings...)
		row.battenSnapshots = snapshots
		row.battenCommit = recordCommit
		row.Sources[SourceBatten] = len(snapshots) > 0

		tip := gitrepo.TagRef{Name: branch.Name, Commit: branch.Commit, Committed: branch.Committed}
		wakeFindings, err := row.readWakes(src.Records, tip)
		if err != nil {
			return nil, err
		}
		settleFindings, err := row.readSettles(src.Records, tip)
		if err != nil {
			return nil, err
		}
		*findings = append(*findings, settleFindings...)
		waitFindings, err := row.readLandingWaits(src.Records, tip)
		if err != nil {
			return nil, err
		}
		*findings = append(*findings, waitFindings...)
		batchFindings, err := row.readBatchWaits(src.Records, tip)
		if err != nil {
			return nil, err
		}
		*findings = append(*findings, batchFindings...)
		stopFindings, err := row.readStops(src.Records, tip)
		if err != nil {
			return nil, err
		}
		roundFindings, err := row.readRounds(src.Records, tip)
		if err != nil {
			return nil, err
		}
		*findings = append(*findings, wakeFindings...)
		*findings = append(*findings, stopFindings...)
		*findings = append(*findings, roundFindings...)
		rows = append(rows, row)
	}
	return rows, nil
}

// pairRecords is the seed and loom status at a pair records branch's tip.
// read is false when the tip lacks either file or either does not decode.
type pairRecords struct {
	seed   shedrun.Seed
	status shedengine.Status
	read   bool
}

// readPairRecords reads the seed and loom status of slug at branch's tip.
// A file the tip lacks reads as unread with no finding, and a file that does not decode reads as unread with one.
// An error is a failed read of the repository itself.
func readPairRecords(records Reader, branch gitrepo.BranchRef, slug string) (pairRecords, *Finding, error) {
	rels, err := shedrun.TreeRunRels(slug)
	if err != nil {
		return pairRecords{}, &Finding{Tag: branch.Name, Error: err.Error()}, nil
	}
	read := func(rel string) ([]byte, bool, error) {
		data, err := records.FileAtRevision(branch.Commit, rel)
		if errors.Is(err, gitrepo.ErrPathNotAtRevision) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, fmt.Errorf("reportengine: read %s at %s: %w", rel, branch.Name, err)
		}
		return data, true, nil
	}

	seedBytes, found, err := read(rels.Seed)
	if err != nil || !found {
		return pairRecords{}, nil, err
	}
	seed, err := shedrun.ParseSeed(seedBytes)
	if err != nil {
		return pairRecords{}, &Finding{Tag: branch.Name, File: rels.Seed, Error: err.Error()}, nil
	}
	statusBytes, found, err := read(rels.Status)
	if err != nil || !found {
		return pairRecords{}, nil, err
	}
	status, err := shedengine.ParseStatusTolerant(statusBytes)
	if err != nil {
		return pairRecords{}, &Finding{Tag: branch.Name, File: rels.Status, Error: err.Error()}, nil
	}
	return pairRecords{seed: seed, status: status, read: true}, nil, nil
}

// pairSlug returns the slug whose pair records branch is named branch, and false when branch is no such name or names an empty slug.
// The suffix is taken from the fabric engine's records branch name, so the two cannot drift apart.
func pairSlug(branch string) (string, bool) {
	slug, ok := strings.CutSuffix(branch, fabriclayout.RecordsBranchName(""))
	return slug, ok && slug != ""
}

// bucketWindow is one day or ISO week of the report's window, clipped to it.
type bucketWindow struct {
	label string
	Interval
}

// bucketWindows cuts window into UTC days labelled YYYY-MM-DD, or into ISO weeks starting Monday.
// The first bucket opens at the window's start and the last closes at its end, so no bucket reaches outside the window.
func bucketWindows(by string, window Interval) []bucketWindow {
	var windows []bucketWindow
	cursor := window.From
	for cursor.Before(window.To) {
		day := time.Date(cursor.Year(), cursor.Month(), cursor.Day(), 0, 0, 0, 0, time.UTC)
		var label string
		var next time.Time
		if by == BucketWeek {
			weekStart := day.AddDate(0, 0, -((int(day.Weekday()) + 6) % 7))
			label, next = isoWeekLabel(day), weekStart.AddDate(0, 0, 7)
		} else {
			label, next = day.Format("2006-01-02"), day.AddDate(0, 0, 1)
		}
		end := next
		if end.After(window.To) {
			end = window.To
		}
		windows = append(windows, bucketWindow{label: label, Interval: Interval{From: cursor, To: end}})
		cursor = next
	}
	return windows
}

// bucketRuns sums the runs over windows: each row interval and sleep is clipped to every bucket it overlaps,
// so an interval across midnight splits over both days.
func bucketRuns(runs []TimingRun, windows []bucketWindow) []TimingBucket {
	buckets := make([]TimingBucket, 0, len(windows))
	for i, w := range windows {
		bucket := TimingBucket{Label: w.label, Start: w.From, Phases: map[string]int64{}, Waits: map[string]int64{}}
		phaseTime := map[string]time.Duration{}
		waitTime := map[string]time.Duration{}
		var attemptParts []attemptPart
		var sleep, active time.Duration
		for _, run := range runs {
			attemptParts = append(attemptParts, run.Attempts.parts...)
			if !overlaps(run.span, w.Interval) {
				continue
			}
			bucket.Runs++
			sleepIn := lengthOf(clipIntervals(run.sleeps, w.Interval))
			sleep += sleepIn
			inactiveIn := lengthOf(clipIntervals(run.inactive, w.Interval))
			active += lengthOf(clipIntervals([]Interval{run.span}, w.Interval)) - sleepIn - inactiveIn
			for kind, parts := range run.waitParts {
				waitTime[kind] += lengthOf(clipIntervals(parts, w.Interval))
			}
			for phase, seconds := range run.Phases {
				// A phase the run holds but spends no time on in this bucket stays present as 0.
				if _, seen := phaseTime[phase]; seconds != nil && !seen {
					phaseTime[phase] = 0
				}
			}
			for _, part := range run.parts {
				phaseTime[part.phase] += lengthOf(clipIntervals([]Interval{part.Interval}, w.Interval))
			}
		}
		for phase, held := range phaseTime {
			bucket.Phases[phase] = int64(held / time.Second)
		}
		for _, kind := range timingWaitKinds {
			bucket.Waits[kind] = int64(waitTime[kind] / time.Second)
		}
		bucket.Attempts = attemptsInWindow(attemptParts, w.Interval)
		bucket.Settlers = settlersInWindow(runs, w.Interval, i == len(windows)-1)
		bucket.SleepSeconds = int64(sleep / time.Second)
		bucket.ActiveSeconds = int64(active / time.Second)
		buckets = append(buckets, bucket)
	}
	return buckets
}

// phaseMedians returns, per selected recipe, each of its phases' median over the landed runs of that recipe.
// A run counts only when it holds the phase and its archive tag is committed in window.
// A run in flight never enters a median, and a phase no landed run holds has nil seconds.
func phaseMedians(runs []TimingRun, window Interval) map[string]map[string]*PhaseMedian {
	medians := map[string]map[string]*PhaseMedian{}
	for _, recipe := range runRecipes {
		medians[recipe] = map[string]*PhaseMedian{}
		for _, phase := range recipePhases(recipe) {
			var values []int64
			for _, run := range runs {
				if run.Recipe != recipe || run.State != RunStateLanded || run.committed.Before(window.From) || run.committed.After(window.To) {
					continue
				}
				if seconds := run.Phases[phase]; seconds != nil {
					values = append(values, *seconds)
				}
			}
			medians[recipe][phase] = &PhaseMedian{Seconds: medianSeconds(values), Runs: len(values)}
		}
	}
	return medians
}

// medianSeconds returns the median of values, nil for none.
// The median of an even count is the mean of the two middle values, rounded down to a whole second.
func medianSeconds(values []int64) *int64 {
	if len(values) == 0 {
		return nil
	}
	sorted := append([]int64(nil), values...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	middle := len(sorted) / 2
	median := sorted[middle]
	if len(sorted)%2 == 0 {
		median = (sorted[middle-1] + sorted[middle]) / 2
	}
	return &median
}
