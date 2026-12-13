// raddle.go declares the raddle report's result types and ComputeRaddle.
// ComputeRaddle sets each filed Sketch's predicted cost against what its filed parts cost.

package reportengine

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/raddleparser"
)

// RaddleSelection records what a raddle report was computed over.
type RaddleSelection struct {
	BoardBranch   string    `json:"board_branch"`
	BoardTip      string    `json:"board_tip"`
	RecordsBranch string    `json:"records_branch"`
	RecordsTip    string    `json:"records_tip"`
	SnapshotAt    time.Time `json:"snapshot_at"`
}

// RaddleRow is one Sketch a raddle run filed.
// PredictedUSD is the approved proposal's expected cost and is nil when the proposal states none.
// ActualUSD is the summed session cost of the filed parts' runs and is nil when no session cost is known.
// ActualPartial reports whether a run of a filed part holds a session of unknown cost or no session at all.
// An unreadable usage directory also sets it.
// Sessions of unknown cost are left out of ActualUSD.
// Unlanded lists the filed parts with no archive tag among the store's own runs.
// ProposalChanged reports whether the approved proposal's hash differs from the cold proposal's.
type RaddleRow struct {
	Sketch          string   `json:"sketch"`
	PredictedUSD    *float64 `json:"predicted_usd"`
	ActualUSD       *float64 `json:"actual_usd"`
	ActualPartial   bool     `json:"actual_partial"`
	Unlanded        []string `json:"unlanded"`
	ProposalChanged bool     `json:"proposal_changed"`
}

// RaddleReport holds one raddle run: the selection it was computed over and one row per filed Sketch.
// It also holds the findings raised while computing it.
type RaddleReport struct {
	Selection RaddleSelection `json:"selection"`
	Rows      []RaddleRow     `json:"rows"`
	Findings  []Finding       `json:"findings"`
}

// storedSketch is one store directory the report reads: the Sketch and the board commit it is read at.
// filed is the committer time of the first-parent board commit that added the store's store.json.
// It is zero for a store added in the board's root commit.
type storedSketch struct {
	sketch   string
	revision string
	filed    time.Time
}

// storeRecord is a stored Sketch with its decoded store.json.
type storeRecord struct {
	store storedSketch
	entry boardengine.RaddleStoreEntry
}

// ComputeRaddle lists every Sketch the raddle store holds at the board branch's tip or held before a prune removed it.
// It sets each Sketch's predicted cost against the cost of its filed parts.
// A removed store is read at the first parent of each first-parent board commit that deleted its store.json,
// so a Sketch whose slug a later store reused shows once per store.
// Once fabric.bolt_squash has folded the days, the history read misses some removed stores.
// It misses a store added and removed within one folded group, or removed before the baseline.
// It also misses an earlier group's store whose slug a later group removes and files again,
// and the new store then takes the missed store's filing time.
// Any other store takes the commit time of the group that added it as its filing time.
// A store added in the baseline has no filing time, so it counts every tag before the next store of the part was filed.
// Rows are in Sketch slug order, a Sketch's store at the tip first and then its removed stores newest first.
// A filed part's runs are the archive tags of its slug, each read through its usage files.
// A store is filed by the first-parent board commit that added its store.json.
// It counts only the tags committed from the time of that commit on.
// Once a later store files the same part, the tags from that store's filing commit on are the later store's,
// so each store of a reused part slug counts only its own runs.
// A store added in the board's root commit counts every tag before the next store of the part was filed.
// The filed project, which never runs, is no part.
// A store directory without a store.json holds nothing.
// A Sketch whose store files are missing or do not decode is skipped and listed as a finding that names it.
// An error is a failed read of the repositories themselves.
func ComputeRaddle(src Sources) (RaddleReport, error) {
	report := RaddleReport{
		Selection: RaddleSelection{BoardBranch: src.BoardBranch, BoardTip: src.BoardTip, RecordsBranch: src.RecordsBranch, RecordsTip: src.RecordsTip, SnapshotAt: src.SnapshotAt},
		Rows:      []RaddleRow{},
		Findings:  []Finding{},
	}

	stores, err := listStoredSketches(src)
	if err != nil {
		return RaddleReport{}, err
	}
	tagsBySlug := map[string][]gitrepo.TagRef{}
	for _, tag := range src.Tags {
		if slug, named := fabriclayout.ArchiveTagSlug(tag.Name); named {
			tagsBySlug[slug] = append(tagsBySlug[slug], tag)
		}
	}

	records := make([]storeRecord, 0, len(stores))
	filedByPart := map[string][]time.Time{}
	for _, store := range stores {
		entry, finding, found, err := readStoreEntry(src, store)
		if err != nil {
			return RaddleReport{}, err
		}
		if finding != nil {
			report.Findings = append(report.Findings, *finding)
		}
		if !found {
			continue
		}
		records = append(records, storeRecord{store: store, entry: entry})
		for _, part := range entry.Filed {
			filedByPart[part] = append(filedByPart[part], store.filed)
		}
	}

	for _, record := range records {
		row, findings, kept, err := raddleRow(src, record, tagsBySlug, filedByPart)
		if err != nil {
			return RaddleReport{}, err
		}
		report.Findings = append(report.Findings, findings...)
		if kept {
			report.Rows = append(report.Rows, row)
		}
	}
	return report, nil
}

// listStoredSketches returns the store directories at the board tip and those a board commit's prune removed.
// They are in Sketch slug order, a Sketch's store at the tip first and then its removed stores newest first.
// A removed store is one whose store.json a first-parent commit deleted, read at that commit's first parent.
// Each store carries the time of the first-parent commit that added its store.json;
// a commit that rewrites the file adds none.
func listStoredSketches(src Sources) ([]storedSketch, error) {
	root := boardengine.RaddleStoreRootRel()
	atTip, err := src.Board.SubdirsAtRevision(src.BoardTip, root)
	if err != nil {
		return nil, fmt.Errorf("reportengine: list the raddle store at %s: %w", src.BoardTip, err)
	}
	stores := make([]storedSketch, 0, len(atTip))
	// unfiled maps a Sketch to the index of its store whose adding commit the walk, newest first, has yet to meet.
	unfiled := make(map[string]int, len(atTip))
	for _, sketch := range atTip {
		unfiled[sketch] = len(stores)
		stores = append(stores, storedSketch{sketch: sketch, revision: src.BoardTip})
	}

	commits, err := src.Board.Log(src.BoardTip, gitrepo.LogQuery{FirstParent: true, PathPrefix: root})
	if err != nil {
		return nil, fmt.Errorf("reportengine: walk the raddle store's history: %w", err)
	}
	for _, commit := range commits {
		if len(commit.Parents) == 0 {
			continue
		}
		for _, changed := range commit.Paths {
			sketch := path.Base(path.Dir(changed))
			if changed != boardengine.RaddleStoreRecordRel(sketch) {
				continue
			}
			_, kept, err := raddleFileAt(src, commit.SHA, changed)
			if err != nil {
				return nil, err
			}
			if !kept {
				unfiled[sketch] = len(stores)
				stores = append(stores, storedSketch{sketch: sketch, revision: commit.Parents[0]})
				continue
			}
			_, rewritten, err := raddleFileAt(src, commit.Parents[0], changed)
			if err != nil {
				return nil, err
			}
			if index, waiting := unfiled[sketch]; waiting && !rewritten {
				stores[index].filed = commit.Committed
				delete(unfiled, sketch)
			}
		}
	}
	slices.SortStableFunc(stores, func(a, b storedSketch) int { return strings.Compare(a.sketch, b.sketch) })
	return stores, nil
}

// readStoreEntry decodes the store.json of the stored Sketch at the store's board commit.
// found is false for a store directory that holds nothing.
// It is also false for a store.json that does not decode, which yields a finding.
func readStoreEntry(src Sources, store storedSketch) (entry boardengine.RaddleStoreEntry, finding *Finding, found bool, err error) {
	recordRel := boardengine.RaddleStoreRecordRel(store.sketch)
	stored, found, err := raddleFileAt(src, store.revision, recordRel)
	if err != nil || !found {
		return boardengine.RaddleStoreEntry{}, nil, false, err
	}
	entry, err = boardengine.ParseRaddleStoreEntry(stored)
	if err != nil {
		undecoded := raddleFinding(store.sketch, recordRel, err.Error())
		return boardengine.RaddleStoreEntry{}, &undecoded, false, nil
	}
	return entry, nil, true, nil
}

// raddleRow builds the row of the stored Sketch from its store files at the store's board commit.
// filedByPart holds, per part slug, the filing time of every store that filed the part.
// kept is false for a Sketch whose proposal files are missing or do not decode, which also yields a finding.
func raddleRow(src Sources, record storeRecord, tagsBySlug map[string][]gitrepo.TagRef, filedByPart map[string][]time.Time) (row RaddleRow, findings []Finding, kept bool, err error) {
	store, entry := record.store, record.entry
	sketch := store.sketch

	approvedRel, coldRel := boardengine.RaddleProposalRel(sketch), boardengine.RaddleColdProposalRel(sketch)
	approved, found, err := raddleFileAt(src, store.revision, approvedRel)
	if err != nil {
		return RaddleRow{}, nil, false, err
	}
	if !found {
		return RaddleRow{}, []Finding{raddleFinding(sketch, approvedRel, "the store directory holds no approved proposal")}, false, nil
	}
	cold, found, err := raddleFileAt(src, store.revision, coldRel)
	if err != nil {
		return RaddleRow{}, nil, false, err
	}
	if !found {
		return RaddleRow{}, []Finding{raddleFinding(sketch, coldRel, "the store directory holds no cold proposal")}, false, nil
	}
	proposal, err := raddleparser.Parse(approved)
	if err != nil {
		return RaddleRow{}, []Finding{raddleFinding(sketch, approvedRel, err.Error())}, false, nil
	}

	row = RaddleRow{
		Sketch:          sketch,
		PredictedUSD:    proposal.Cost.ExpectedUSD,
		Unlanded:        []string{},
		ProposalChanged: raddleparser.Hash(approved) != raddleparser.Hash(cold),
	}
	total, priced := 0.0, 0
	for _, part := range entry.Filed {
		if part == entry.Project {
			continue
		}
		tags := runsOfStore(tagsBySlug[part], store.filed, filedByPart[part])
		if len(tags) == 0 {
			row.Unlanded = append(row.Unlanded, part)
			continue
		}
		for _, tag := range tags {
			usage, finding, err := readRunUsage(src.Records, tag)
			if err != nil {
				return RaddleRow{}, nil, false, err
			}
			if finding != nil {
				findings = append(findings, *finding)
				row.ActualPartial = true
				continue
			}
			if len(usage.Sessions) == 0 {
				row.ActualPartial = true
			}
			for _, session := range usage.Sessions {
				if session.CostUSD == nil {
					row.ActualPartial = true
					continue
				}
				total += *session.CostUSD
				priced++
			}
		}
	}
	if priced > 0 {
		row.ActualUSD = &total
	}
	return row, findings, true, nil
}

// runsOfStore returns the tags of a part that belong to the store filed at filed.
// filed is the time of the board commit that added the store's store.json.
// stamps are the filing times of every store that filed the part.
// The next store's filing time is the first stamp after filed.
// A tag belongs to the store when it is committed no earlier than filed and before the next store's filing time.
// A zero filing time is earlier than every other.
func runsOfStore(tags []gitrepo.TagRef, filed time.Time, stamps []time.Time) []gitrepo.TagRef {
	var nextFiled time.Time
	for _, stamp := range stamps {
		if stamp.After(filed) && (nextFiled.IsZero() || stamp.Before(nextFiled)) {
			nextFiled = stamp
		}
	}
	var runs []gitrepo.TagRef
	for _, tag := range tags {
		if tag.Committed.Before(filed) {
			continue
		}
		if !nextFiled.IsZero() && !tag.Committed.Before(nextFiled) {
			continue
		}
		runs = append(runs, tag)
	}
	return runs
}

// raddleFileAt reads the raddle store file rel at the board commit revision.
// found is false for a path the commit's tree lacks.
func raddleFileAt(src Sources, revision, rel string) (data []byte, found bool, err error) {
	data, err = src.Board.FileAtRevision(revision, rel)
	if errors.Is(err, gitrepo.ErrPathNotAtRevision) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("reportengine: read %s at %s: %w", rel, revision, err)
	}
	return data, true, nil
}

// raddleFinding is the finding of a store file of the Sketch sketch that is missing or does not decode.
func raddleFinding(sketch, file, message string) Finding {
	return Finding{File: file, Error: fmt.Sprintf("Sketch %q: %s", sketch, message)}
}
