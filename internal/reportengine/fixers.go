// fixers.go declares the fixer report's options and result types.
// It also declares ComputeFixers, which tallies the row gate fixers each archived run kept.

package reportengine

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"sort"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gatefixer"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// FixerOptions shapes a fixer report.
// The engine runs no process and reads no clock, so the caller supplies every input.
type FixerOptions struct {
	// Since is the UTC date the window opens at: a run enters when its archive tag is committed on or after it.
	Since time.Time
}

// FixerSelection records what a fixer report was computed over.
// Runs counts the archive tags in the window that name a run, whether or not they kept a fixer record.
type FixerSelection struct {
	RecordsBranch string    `json:"records_branch"`
	RecordsTip    string    `json:"records_tip"`
	Since         time.Time `json:"since"`
	SnapshotAt    time.Time `json:"snapshot_at"`
	Runs          int       `json:"runs"`
}

// FixerTally counts fixer episodes, how they ended and what the gate judged over them.
type FixerTally struct {
	Episodes int `json:"episodes"`
	// Running counts the episodes the archive caught with no end.
	Running int `json:"running"`
	// Done counts the fixers that replied, and Dead those that ended without a reply.
	Done int `json:"done"`
	Dead int `json:"dead"`
	// Timeouts and Interrupted count the dead fixers whose timeout passed and those a machine stop or killed pane ended.
	Timeouts    int `json:"timeouts"`
	Interrupted int `json:"interrupted"`
	// Passed counts the episodes the gate passed over afterwards.
	// HandedBack counts those it still failed over, so its findings and the fixer's reply went back to the writer.
	// Pending and Terminal count those the gate judged pending, or ended the run over, without a pass or a hand-back.
	Passed     int `json:"passed"`
	HandedBack int `json:"handed_back"`
	Pending    int `json:"pending"`
	Terminal   int `json:"terminal"`
	// Seconds sums the spawn-to-end time of the Timed episodes, those whose record holds both stamps.
	Seconds int64 `json:"seconds"`
	Timed   int   `json:"timed"`
}

// FixerRun is the tally of the fixers one archived run kept for one row.
type FixerRun struct {
	Tag       string    `json:"tag"`
	Slug      string    `json:"slug"`
	Committed time.Time `json:"committed"`
	Row       string    `json:"row"`
	FixerTally
}

// FixerReport is the result of ComputeFixers.
// Total sums the tallies of every run.
type FixerReport struct {
	Selection FixerSelection `json:"selection"`
	Runs      []FixerRun     `json:"runs"`
	Total     FixerTally     `json:"total"`
	Findings  []Finding      `json:"findings"`
}

// ComputeFixers tallies the row gate fixers of every archive tag committed on or after opts.Since, whatever its recipe.
// A run's fixers are the records files its tag holds in the kept row gate fixer directory.
// There is one per gate entry under each row visit's directory, read through gatefixer.ParseRecords.
// Runs lists one tally per tag and row that holds a record, in tag order and then row order.
// A tag whose slug does not parse is a finding, and so is a visit directory gatefixer.VisitRow does not read.
// A records file that does not decode is a finding too.
// The rest of the tag still counts.
// An error is a failed read of the repositories themselves.
func ComputeFixers(src Sources, opts FixerOptions) (FixerReport, error) {
	since := opts.Since.UTC()
	report := FixerReport{
		Selection: FixerSelection{RecordsBranch: src.RecordsBranch, RecordsTip: src.RecordsTip, Since: since, SnapshotAt: src.SnapshotAt},
		Runs:      []FixerRun{},
		Findings:  []Finding{},
	}
	for _, tag := range src.Tags {
		if tag.Committed.UTC().Before(since) {
			continue
		}
		slug, named := fabriclayout.ArchiveTagSlug(tag.Name)
		if !named {
			report.Findings = append(report.Findings, Finding{Tag: tag.Name, Error: "the tag names no run: expected a slug and a commit segment after the archive prefix"})
			continue
		}
		report.Selection.Runs++
		rows, findings, err := readRunFixers(src.Records, tag)
		if err != nil {
			return FixerReport{}, err
		}
		report.Findings = append(report.Findings, findings...)
		names := make([]string, 0, len(rows))
		for row := range rows {
			names = append(names, row)
		}
		sort.Strings(names)
		for _, row := range names {
			tally := rows[row]
			report.Runs = append(report.Runs, FixerRun{Tag: tag.Name, Slug: slug, Committed: tag.Committed.UTC(), Row: row, FixerTally: tally})
			report.Total.merge(tally)
		}
	}
	return report, nil
}

// readRunFixers reads the fixer records tag holds and tallies them per row.
// A visit directory that names no row and a records file that does not decode come back as findings.
func readRunFixers(records Reader, tag gitrepo.TagRef) (map[string]FixerTally, []Finding, error) {
	dir := filepath.ToSlash(shedrun.KeptGateFixerDirRel())
	visits, err := records.SubdirsAtRevision(tag.Commit, dir)
	if err != nil {
		return nil, nil, fmt.Errorf("reportengine: list %s at %s: %w", dir, tag.Name, err)
	}
	rows := map[string]FixerTally{}
	var findings []Finding
	for _, visit := range visits {
		visitDir := path.Join(dir, visit)
		row, ok := gatefixer.VisitRow(visit)
		if !ok {
			findings = append(findings, Finding{Tag: tag.Name, File: visitDir, Error: "the directory names no row visit: expected <row>-<history>-<repeats>"})
			continue
		}
		entries, err := records.SubdirsAtRevision(tag.Commit, visitDir)
		if err != nil {
			return nil, nil, fmt.Errorf("reportengine: list %s at %s: %w", visitDir, tag.Name, err)
		}
		for _, entry := range entries {
			file := path.Join(visitDir, entry, gatefixer.RecordsFileName)
			data, err := records.FileAtRevision(tag.Commit, file)
			if errors.Is(err, gitrepo.ErrPathNotAtRevision) {
				continue
			}
			if err != nil {
				return nil, nil, fmt.Errorf("reportengine: read %s at %s: %w", file, tag.Name, err)
			}
			parsed, err := gatefixer.ParseRecords(data)
			if err != nil {
				findings = append(findings, Finding{Tag: tag.Name, File: file, Error: err.Error()})
				continue
			}
			tally := rows[row]
			for _, rec := range parsed {
				tally.add(rec)
			}
			rows[row] = tally
		}
	}
	return rows, findings, nil
}

// add counts rec into the tally.
// A record whose spawn or end stamp is absent, not RFC 3339, or ends before its spawn adds no time.
func (t *FixerTally) add(rec gatefixer.Record) {
	t.Episodes++
	switch rec.Status {
	case gatefixer.StatusDone:
		t.Done++
	case gatefixer.StatusDead:
		t.Dead++
		switch rec.DeadReason {
		case gatefixer.DeadReasonTimeout:
			t.Timeouts++
		case gatefixer.DeadReasonInterrupted:
			t.Interrupted++
		}
	default:
		t.Running++
	}
	switch rec.Verdict {
	case gatefixer.VerdictPassed:
		t.Passed++
	case gatefixer.VerdictHandedBack:
		t.HandedBack++
	case gatefixer.VerdictPending:
		t.Pending++
	case gatefixer.VerdictTerminal:
		t.Terminal++
	}
	spawned, spawnErr := time.Parse(time.RFC3339, rec.SpawnedAt)
	ended, endErr := time.Parse(time.RFC3339, rec.EndedAt)
	if spawnErr == nil && endErr == nil && !ended.Before(spawned) {
		t.Seconds += int64(ended.Sub(spawned).Seconds())
		t.Timed++
	}
}

// merge adds every count of other into the tally.
func (t *FixerTally) merge(other FixerTally) {
	t.Episodes += other.Episodes
	t.Running += other.Running
	t.Done += other.Done
	t.Dead += other.Dead
	t.Timeouts += other.Timeouts
	t.Interrupted += other.Interrupted
	t.Passed += other.Passed
	t.HandedBack += other.HandedBack
	t.Pending += other.Pending
	t.Terminal += other.Terminal
	t.Seconds += other.Seconds
	t.Timed += other.Timed
}
