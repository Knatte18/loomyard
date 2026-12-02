// fixers.go declares the fixer report's options and result types.
// It also declares ComputeFixers, which tallies the row gate fixers each archived run kept.
// It declares ComputeSlugFixers too, which tallies those of the runs of named slugs per slug and row.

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
		rows, findings, err := readKeptFixers(src.Records, tag.Name, tag.Commit)
		if err != nil {
			return FixerReport{}, err
		}
		report.Findings = append(report.Findings, findings...)
		for _, row := range sortedKeys(rows) {
			var tally FixerTally
			for _, rec := range rows[row] {
				tally.add(rec)
			}
			report.Runs = append(report.Runs, FixerRun{Tag: tag.Name, Slug: slug, Committed: tag.Committed.UTC(), Row: row, FixerTally: tally})
			report.Total.merge(tally)
		}
	}
	return report, nil
}

// SlugFixers is the tally of the row gate fixers the runs of one slug kept for one row.
type SlugFixers struct {
	Slug string `json:"slug"`
	Row  string `json:"row"`
	FixerTally
}

// ComputeSlugFixers tallies the row gate fixers the runs of slugs kept, per slug and row, sorted in that order.
// It reads them at each archive tag of tags and at each pair records branch of branches whose slug slugs names.
// A pair records branch is one whose name fabriclayout.RecordsBranchName forms from a slug.
// An episode kept at several of those refs counts once, by its strand, as the last ref read holds it:
// the tags in their given order, then the branches.
// An episode whose spawn time reads before since is dropped; a zero since drops none.
// A records file that does not decode, or a visit directory that names no row, is a finding naming its ref,
// and the rest of the ref still counts.
// An error is a failed read of the repository itself.
func ComputeSlugFixers(records Reader, tags []gitrepo.TagRef, branches []gitrepo.BranchRef, slugs []string, since time.Time) ([]SlugFixers, []Finding, error) {
	wanted := map[string]bool{}
	for _, slug := range slugs {
		wanted[slug] = true
	}
	type ref struct{ slug, name, commit string }
	var refs []ref
	for _, tag := range tags {
		if slug, named := fabriclayout.ArchiveTagSlug(tag.Name); named && wanted[slug] {
			refs = append(refs, ref{slug, tag.Name, tag.Commit})
		}
	}
	for _, branch := range branches {
		if slug, parsed := pairSlug(branch.Name); parsed && wanted[slug] {
			refs = append(refs, ref{slug, branch.Name, branch.Commit})
		}
	}

	// episodes maps a slug, then a row, then a strand to the episode's newest record.
	episodes := map[string]map[string]map[string]gatefixer.Record{}
	findings := []Finding{}
	for _, r := range refs {
		rows, refFindings, err := readKeptFixers(records, r.name, r.commit)
		if err != nil {
			return nil, nil, err
		}
		findings = append(findings, refFindings...)
		if episodes[r.slug] == nil {
			episodes[r.slug] = map[string]map[string]gatefixer.Record{}
		}
		for row, recs := range rows {
			if episodes[r.slug][row] == nil {
				episodes[r.slug][row] = map[string]gatefixer.Record{}
			}
			for _, rec := range recs {
				episodes[r.slug][row][rec.StrandGUID] = rec
			}
		}
	}

	tallies := []SlugFixers{}
	for _, slug := range sortedKeys(episodes) {
		for _, row := range sortedKeys(episodes[slug]) {
			tally := SlugFixers{Slug: slug, Row: row}
			for _, rec := range episodes[slug][row] {
				if spawned, err := time.Parse(time.RFC3339, rec.SpawnedAt); err == nil && spawned.Before(since) {
					continue
				}
				tally.add(rec)
			}
			if tally.Episodes > 0 {
				tallies = append(tallies, tally)
			}
		}
	}
	return tallies, findings, nil
}

// sortedKeys returns the keys of m in ascending order.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// readKeptFixers reads the fixer records the commit of the ref named ref holds, per row.
// A visit directory that names no row and a records file that does not decode come back as findings naming ref.
func readKeptFixers(records Reader, ref, commit string) (map[string][]gatefixer.Record, []Finding, error) {
	dir := filepath.ToSlash(shedrun.KeptGateFixerDirRel())
	visits, err := records.SubdirsAtRevision(commit, dir)
	if err != nil {
		return nil, nil, fmt.Errorf("reportengine: list %s at %s: %w", dir, ref, err)
	}
	rows := map[string][]gatefixer.Record{}
	var findings []Finding
	for _, visit := range visits {
		visitDir := path.Join(dir, visit)
		row, ok := gatefixer.VisitRow(visit)
		if !ok {
			findings = append(findings, Finding{Tag: ref, File: visitDir, Error: "the directory names no row visit: expected <row>-<history>-<repeats>"})
			continue
		}
		entries, err := records.SubdirsAtRevision(commit, visitDir)
		if err != nil {
			return nil, nil, fmt.Errorf("reportengine: list %s at %s: %w", visitDir, ref, err)
		}
		for _, entry := range entries {
			file := path.Join(visitDir, entry, gatefixer.RecordsFileName)
			data, err := records.FileAtRevision(commit, file)
			if errors.Is(err, gitrepo.ErrPathNotAtRevision) {
				continue
			}
			if err != nil {
				return nil, nil, fmt.Errorf("reportengine: read %s at %s: %w", file, ref, err)
			}
			parsed, err := gatefixer.ParseRecords(data)
			if err != nil {
				findings = append(findings, Finding{Tag: ref, File: file, Error: err.Error()})
				continue
			}
			rows[row] = append(rows[row], parsed...)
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
