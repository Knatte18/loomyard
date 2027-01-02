// runs.go selects the finished runs of a report, one per archive tag.
// A tag names a full run when its records show a finished tapestry, arras, darn or hardener run.
// Any other tag names a partial run.

package reportengine

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/landingwait"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// SourceBatten is the name of the source holding a run's batten status snapshots.
const SourceBatten = "batten"

// runRecipes are the recipes whose seeded runs a report selects.
var runRecipes = []string{shedrun.RecipeTapestry, shedrun.RecipeArras, shedrun.RecipeDarn, shedrun.RecipeHardener}

// RunRow is one full run, the row a report makes for one archive tag.
// Recipe is the recipe its seed names, one of the recipes a report selects.
// Sources maps each source name to whether the run holds it; a source a run lacks is absent, never counted as zero.
type RunRow struct {
	Tag       string          `json:"tag"`
	Slug      string          `json:"slug"`
	Recipe    string          `json:"recipe"`
	Commit    string          `json:"commit"`
	Committed time.Time       `json:"committed"`
	Week      string          `json:"week"`
	Sources   map[string]bool `json:"sources"`

	// Version is the version the run is grouped by, empty when the report groups by none.
	Version string `json:"version,omitempty"`

	// Wakes maps each wake source to its wakes, nil for a source the run lacks.
	Wakes map[string]*WakeSource `json:"wakes"`

	// Automatic counts batten's automatic steps by kind.
	// Paused counts batten's paused changes.
	// Both are nil without the batten source.
	Automatic map[string]int `json:"automatic"`
	Paused    *int           `json:"paused"`

	// ParentReviewPings sums the keep-alives of every parent-review round, counted beside the wakes and never as a wake.
	// It is nil without the parent-review source.
	ParentReviewPings *int `json:"parent_review_pings"`

	// Alignment counts the alignment attempts per point and verdict word.
	// It is nil without the alignment source.
	Alignment []AlignmentOutcome `json:"alignment"`

	// Stops lists the run's halts.
	// Failures counts their failure classes.
	// Both are nil for a run with neither the batten nor the halt-note source.
	Stops    []Stop         `json:"stops"`
	Failures map[string]int `json:"failures"`

	// Arbiter counts the arbiter attempts per verdict word.
	// It is nil without the arbiter directory.
	Arbiter []ArbiterOutcome `json:"arbiter"`

	// LLMSteps counts the steps an LLM took by hand per source.
	// A source the run lacks has no key.
	LLMSteps map[string]int `json:"llm_steps"`

	// DriveReports is the number of driver attempts reported.
	// It is nil without the drive-reports directory.
	DriveReports *int `json:"drive_reports"`

	// Segments maps each review segment, and the parent review, to its rounds.
	// A segment the run lacks but another selected run holds is nil.
	Segments map[string]*SegmentRounds `json:"segments"`

	// Decisions counts the entries added after the discussion per author.
	// It is nil without the decision record.
	Decisions map[string]int `json:"decisions"`

	// battenSnapshots are the batten status files in the run's span, oldest first, the last being the run's batten record.
	battenSnapshots []battenSnapshot

	// battenCommit is the records commit holding the run's batten record, empty without one.
	battenCommit string

	// childSettles and battenSettles are the settle records read from the tapestry run's file and from batten's.
	// Both keep file order.
	childSettles  []shedrun.SettleRecord
	battenSettles []shedrun.SettleRecord

	// landingWaits are the waits of known kinds the run's landing wait record holds.
	landingWaits []landingwait.Wait

	// childHistory is the loom history at the run's archive tag, or at the branch tip for a run in flight.
	childHistory []shedengine.HistoryEntry

	// startedAt is the loom seed's started_at stamp, empty when the seed carries none.
	startedAt string

	// inFlight marks a run read from a live pair's records branch whose shed state is not done.
	// finished marks a run read from a pair records branch whose shed state is done.
	// currentProducer is the loom status's current producer at that tip.
	inFlight        bool
	finished        bool
	currentProducer string

	// batchWaits are the stretches a batch of the run's implementer waited on the run's parent.
	batchWaits []batchWait

	// haltNotes are the halt notes that decoded, in the order they were written.
	haltNotes []haltNote

	// missedResumes holds the changes read from the run's own transition commits, which batten did not record.
	// Each maps to the time the run moved on, zero while it has not.
	missedResumes map[battenshed.StateChange]time.Time

	// haltStarts maps a change batten recorded to the earlier time its halt started by the run's transition commits.
	haltStarts map[battenshed.StateChange]time.Time

	// changes are the child state changes batten recorded, and in a timing report also the halts it recorded none for.
	// accountedChild holds the indexes of childHistory entries that an automatic step accounts for.
	changes        []battenshed.StateChange
	automaticSteps []battenshed.AutomaticStep
	accountedChild []int

	// Landing is the parent-branch commit that landed the run, nil when no commit is mapped to this run alone.
	Landing *Landing `json:"landing"`

	// parentRounds are the parent-review rounds that decoded.
	// arbiterRecords are the arbiter attempts that decoded.
	parentRounds   []parentReviewRound
	arbiterRecords []loomengine.ArbiterRecord

	// alignmentAttempts are the alignment attempts that decoded, each with Dir set to its anchor-relative directory.
	alignmentAttempts []alignmentAttempt
}

// PartialRun is a tag that names a run which did not finish as a full run of a selected recipe, with the reason.
// It enters no per-run figure.
type PartialRun struct {
	Tag    string `json:"tag"`
	Slug   string `json:"slug"`
	Week   string `json:"week"`
	Reason string `json:"reason"`
}

// isoWeekLabel returns the ISO week of at, with Monday as its first day, in the form 2026-W41.
func isoWeekLabel(at time.Time) string {
	year, week := at.UTC().ISOWeek()
	return fmt.Sprintf("%d-W%02d", year, week)
}

// selectRuns adds a run, a partial run or a finding to report for each archive tag of src.
// A tag committed before opts.Since is skipped.
// Each run's batten source comes from batten, which is nil under Options.joinOnly.
func selectRuns(src Sources, opts Options, report *Report, batten *battenIndex) error {
	previousTag := map[string]gitrepo.TagRef{}
	for _, tag := range src.Tags {
		slug, named := fabriclayout.ArchiveTagSlug(tag.Name)
		var previous *gitrepo.TagRef
		if named {
			if earlier, ok := previousTag[slug]; ok {
				previous = &earlier
			}
			previousTag[slug] = tag
		}
		committed := tag.Committed.UTC()
		if committed.Before(opts.Since) {
			continue
		}
		if !named {
			report.Findings = append(report.Findings, Finding{Tag: tag.Name, Error: "the tag names no run: expected a slug and a commit segment after the archive prefix"})
			continue
		}

		week := isoWeekLabel(committed)
		row, rowFindings, err := readIndexRow(src.Records, tag)
		if err != nil {
			return err
		}
		report.Findings = append(report.Findings, rowFindings...)
		seed, status, reason, findings, err := readLoomRecords(src.Records, tag, slug)
		if err != nil {
			return err
		}
		report.Findings = append(report.Findings, findings...)
		var earlierCommitted *time.Time
		if previous != nil {
			at := previous.Committed
			earlierCommitted = &at
		}
		if reason != "" {
			report.Partial = append(report.Partial, PartialRun{Tag: tag.Name, Slug: slug, Week: week, Reason: reason})
			report.inputs.selected = append(report.inputs.selected, selectedTag{tag: tag, slug: slug, previous: earlierCommitted, row: row, run: -1, noFinalize: reason == noFinalizeReason()})
			continue
		}

		run := RunRow{
			Tag:          tag.Name,
			Slug:         slug,
			Recipe:       seed.Recipe,
			Commit:       tag.Commit,
			Committed:    committed,
			Week:         week,
			Sources:      map[string]bool{},
			LLMSteps:     map[string]int{},
			childHistory: status.History,
			startedAt:    seed.StartedAt,
		}
		if !opts.joinOnly {
			found, err := run.readSources(src.Records, tag, batten, earlierCommitted, tag.Committed)
			if err != nil {
				return err
			}
			report.Findings = append(report.Findings, slices.Concat(found.batten, found.wakes, found.stops, found.settles, found.rounds)...)
		}
		finalizeDone := slices.ContainsFunc(status.History, func(entry shedengine.HistoryEntry) bool {
			return entry.Producer == loomshed.NameFinalize && entry.Outcome == shedengine.Done
		})
		report.inputs.selected = append(report.inputs.selected, selectedTag{tag: tag, slug: slug, previous: earlierCommitted, row: row, run: len(report.Runs), finalizeDone: finalizeDone})
		report.Runs = append(report.Runs, run)
	}

	report.inputs.newestTag = map[string]time.Time{}
	for slug, tag := range previousTag {
		report.inputs.newestTag[slug] = tag.Committed
	}
	return nil
}

// sourceFindings holds the findings of a run's records, each list from the source it is named for.
type sourceFindings struct {
	batten, wakes, stops, settles, rounds []Finding
}

// readSources reads the run's batten snapshots up to end from batten.
// The wakes, stops, settles and rounds come from the commit of tag.
// earlier is the commit time of the slug's previous archive tag, nil for its first.
// It returns the findings of the records it reads.
func (row *RunRow) readSources(records Reader, tag gitrepo.TagRef, batten *battenIndex, earlier *time.Time, end time.Time) (sourceFindings, error) {
	var found sourceFindings
	snapshots, recordCommit, battenFindings, err := batten.snapshotsOfRun(row.Slug, tag.Name, earlier, row.startedAt, end)
	if err != nil {
		return sourceFindings{}, err
	}
	found.batten = battenFindings
	row.battenSnapshots = snapshots
	row.battenCommit = recordCommit
	row.Sources[SourceBatten] = len(snapshots) > 0
	for _, source := range []struct {
		read     func(Reader, gitrepo.TagRef) ([]Finding, error)
		findings *[]Finding
	}{
		{row.readWakes, &found.wakes},
		{row.readStops, &found.stops},
		{row.readSettles, &found.settles},
		{row.readRounds, &found.rounds},
	} {
		if *source.findings, err = source.read(records, tag); err != nil {
			return sourceFindings{}, err
		}
	}
	return found, nil
}

// noFinalizeReason returns the reason of a partial run whose loom history holds no Finalize entry.
func noFinalizeReason() string {
	return fmt.Sprintf("the loom history holds no %s entry", loomshed.NameFinalize)
}

// selectedTag is an archive tag a report selected.
// row is what the tag's index row says of the run's landing.
// run is the index of the tag's run in the report's runs, or -1 for a partial tag.
// finalizeDone is meaningful for a full run, noFinalize for a partial one.
type selectedTag struct {
	tag          gitrepo.TagRef
	slug         string
	previous     *time.Time
	row          rowLanding
	run          int
	finalizeDone bool
	noFinalize   bool
}

// rowLanding is what a run's index row says of its landing.
// held marks a tag that holds a row.
// commit and committed name the landing, and are zero when the tag's row names none.
type rowLanding struct {
	held      bool
	commit    string
	committed time.Time
}

// readIndexRow returns what the index row at the tag's commit says of the run's landing.
// A row that does not decode counts as none and is a finding.
func readIndexRow(records Reader, tag gitrepo.TagRef) (rowLanding, []Finding, error) {
	rel := shedrun.IndexRowRel()
	data, err := records.FileAtRevision(tag.Commit, rel)
	if errors.Is(err, gitrepo.ErrPathNotAtRevision) {
		return rowLanding{}, nil, nil
	}
	if err != nil {
		return rowLanding{}, nil, fmt.Errorf("reportengine: read %s at %s: %w", rel, tag.Name, err)
	}
	row, err := shedrun.ParseIndexRow(data)
	if err != nil {
		return rowLanding{}, []Finding{{Tag: tag.Name, File: rel, Error: err.Error()}}, nil
	}
	if row.LandingCommit == "" {
		return rowLanding{held: true}, nil, nil
	}
	committed, err := time.Parse(time.RFC3339, row.LandingTime)
	if err != nil {
		return rowLanding{}, []Finding{{Tag: tag.Name, File: rel, Error: fmt.Sprintf("the landing time does not decode: %v", err)}}, nil
	}
	return rowLanding{held: true, commit: row.LandingCommit, committed: committed}, nil, nil
}

// landingInputs are the archive tags a report read, and each slug's newest archive tag time.
type landingInputs struct {
	selected  []selectedTag
	newestTag map[string]time.Time
}

// readLoomRecords returns the seed and status of the run directory at the tag's commit.
// The reason is empty for a full run: its seed and status decode, its seed names a selected recipe,
// and its history holds a Finalize entry.
// Otherwise it names why the tag is not one, and the seed and status are zero.
func readLoomRecords(records Reader, tag gitrepo.TagRef, slug string) (seed shedrun.Seed, status shedengine.Status, reason string, findings []Finding, err error) {
	rels, relErr := shedrun.TreeRunRels(slug)
	if relErr != nil {
		return shedrun.Seed{}, shedengine.Status{}, "the slug is no legal run id", []Finding{{Tag: tag.Name, Error: relErr.Error()}}, nil
	}

	seedBytes, err := records.FileAtRevision(tag.Commit, rels.Seed)
	if errors.Is(err, gitrepo.ErrPathNotAtRevision) {
		return shedrun.Seed{}, shedengine.Status{}, "the tag holds no seed", nil, nil
	}
	if err != nil {
		return shedrun.Seed{}, shedengine.Status{}, "", nil, fmt.Errorf("reportengine: read %s at %s: %w", rels.Seed, tag.Name, err)
	}
	seed, err = shedrun.ParseSeed(seedBytes)
	if err != nil {
		return shedrun.Seed{}, shedengine.Status{}, "the seed does not decode", []Finding{{Tag: tag.Name, File: rels.Seed, Error: err.Error()}}, nil
	}
	if !slices.Contains(runRecipes, seed.Recipe) {
		return shedrun.Seed{}, shedengine.Status{}, fmt.Sprintf("the seed names the %q recipe, not one of %v", seed.Recipe, runRecipes), nil, nil
	}

	statusBytes, err := records.FileAtRevision(tag.Commit, rels.Status)
	if errors.Is(err, gitrepo.ErrPathNotAtRevision) {
		return shedrun.Seed{}, shedengine.Status{}, "the tag holds no status", nil, nil
	}
	if err != nil {
		return shedrun.Seed{}, shedengine.Status{}, "", nil, fmt.Errorf("reportengine: read %s at %s: %w", rels.Status, tag.Name, err)
	}
	status, err = shedengine.ParseStatusTolerant(statusBytes)
	if err != nil {
		return shedrun.Seed{}, shedengine.Status{}, "the status does not decode", []Finding{{Tag: tag.Name, File: rels.Status, Error: err.Error()}}, nil
	}
	finalized := slices.ContainsFunc(status.History, func(entry shedengine.HistoryEntry) bool {
		return entry.Producer == loomshed.NameFinalize
	})
	if !finalized {
		return shedrun.Seed{}, shedengine.Status{}, noFinalizeReason(), nil, nil
	}
	return seed, status, "", nil, nil
}
