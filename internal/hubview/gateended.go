// gateended.go reads the tier runs that ended out of a hub's records for the gate-runs panel:
// every one of them, and the failures that still stand.

package hubview

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
)

const (
	// gatePageParam is the page's query parameter that holds which page of the ended runs shows, 1 for the newest.
	gatePageParam = "gate-page"
	// gateEndedPageSize is how many ended runs one page lists.
	gateEndedPageSize = 100
)

// endedGateRows returns a row for every tier run of gate that ended, newest first.
// A carried tier and a build step ran no tier and give no row.
// localHost is this machine's name, which a record that names no host ran on.
func endedGateRows(gate hubGate, localHost string) []gateRow {
	var rows []gateRow
	for _, record := range newestFirst(gate.records) {
		if !record.Carried && !record.Build {
			rows = append(rows, endedGateRow(gate.hub, record, localHost))
		}
	}
	return rows
}

// standingFailures returns a row for each failure of gate that still stands, newest first.
// A failure stands while the latest call of its worktree, tier and gate key failed that tier.
// Only the runs of a gate count.
// A call with no gate key, with hand-picked tests or with copies gives no failure and clears none.
// A failure whose worktree is gone from disk is left out.
func standingFailures(gate hubGate, localHost string) []gateRow {
	type gateOfWorktree struct{ worktree, tier, gateKey string }
	latest := map[gateOfWorktree][]gateslot.RunRecord{}
	var order []gateOfWorktree
	for _, record := range withoutReplacedAttempts(newestFirst(gate.records)) {
		if !judgesGate(record) {
			continue
		}
		key := gateOfWorktree{record.Worktree, record.TierKey(), record.GateKey}
		call, seen := latest[key]
		if !seen {
			order = append(order, key)
		}
		if !seen || call[0].CallID == record.CallID {
			latest[key] = append(call, record)
		}
	}
	var rows []gateRow
	for _, key := range order {
		failure, failed := failureOf(latest[key])
		if !failed {
			continue
		}
		if _, err := os.Stat(key.worktree); os.IsNotExist(err) {
			continue
		}
		rows = append(rows, endedGateRow(gate.hub, failure, localHost))
	}
	return rows
}

// withoutReplacedAttempts returns records, newest first, without each attempt whose rerun gave no judgement.
// Such a rerun was cancelled or reached no verdict, and the attempt it replaced gave no standing result.
func withoutReplacedAttempts(records []gateslot.RunRecord) []gateslot.RunRecord {
	type run struct {
		callID, worktree, tier, gateKey, scopeForm string
		guardStep                                  bool
	}
	replaced := map[run]bool{}
	var kept []gateslot.RunRecord
	for _, record := range records {
		of := run{record.CallID, record.Worktree, record.TierKey(), record.GateKey, record.ScopeForm, record.GuardStep}
		if record.Rerun && (record.Abandoned || record.Outcome == gateslot.OutcomeNoVerdict) {
			replaced[of] = true
		}
		if record.Rerun || !replaced[of] {
			kept = append(kept, record)
		}
	}
	return kept
}

// judgesGate reports whether record says if a gate's tier passes: one of a gate's own runs that reached a verdict.
func judgesGate(record gateslot.RunRecord) bool {
	return record.GateKey != "" && !record.HandPicked && !record.Build && !record.Abandoned &&
		record.Outcome != gateslot.OutcomeNoVerdict
}

// failureOf returns the newest failure of call, the records of one tier in one gate call, newest first.
// It reports false when the tier passed.
// A run that was run once more counts by its rerun alone.
func failureOf(call []gateslot.RunRecord) (gateslot.RunRecord, bool) {
	for index, record := range call {
		rerun := slices.ContainsFunc(call[:index], func(later gateslot.RunRecord) bool {
			return later.Rerun && later.GuardStep == record.GuardStep && later.ScopeForm == record.ScopeForm
		})
		if !rerun && record.Outcome == gateFailed {
			return record, true
		}
	}
	return gateslot.RunRecord{}, false
}

// newestFirst returns records sorted by their start, newest first.
func newestFirst(records []gateslot.RunRecord) []gateslot.RunRecord {
	sorted := slices.Clone(records)
	slices.SortStableFunc(sorted, func(a, b gateslot.RunRecord) int { return b.Start.Compare(a.Start) })
	return sorted
}

// endedGateRow returns the row of record, a run of hub that ended.
func endedGateRow(hub Hub, record gateslot.RunRecord, localHost string) gateRow {
	name := record.Slug
	if name == "" {
		root, _ := worktreeRoot(hub.Path, record.Worktree)
		name = filepath.Base(root)
	}
	outcome := record.Outcome
	if record.BlockedBy != "" {
		outcome = gateBlocked
	}
	return gateRow{
		Name: name, Tier: record.TierKey(), Host: record.HostOr(localHost), State: outcome, Start: record.Start,
		Progress: progress{Text: formatSpan(time.Duration(record.WallSec * float64(time.Second)))},
	}
}

// endedPage returns the rows of the page of ended runs that the request's query names, and the links to its neighbours.
// A page past either end reads as the one at that end.
func endedPage(request PanelRequest, rows []gateRow) ([]gateRow, []hubsFilterLink) {
	last := max(1, (len(rows)+gateEndedPageSize-1)/gateEndedPageSize)
	// A page that is no number reads as 0, which is before the first.
	number, _ := strconv.Atoi(request.Query.Get(gatePageParam))
	number = min(max(number, 1), last)
	var links []hubsFilterLink
	if number > 1 {
		links = append(links, hubsFilterLink{Label: "newer", URL: filterURL(request, map[string]string{gatePageParam: strconv.Itoa(number - 1)})})
	}
	if number < last {
		links = append(links, hubsFilterLink{Label: "older", URL: filterURL(request, map[string]string{gatePageParam: strconv.Itoa(number + 1)})})
	}
	start := (number - 1) * gateEndedPageSize
	return rows[start:min(start+gateEndedPageSize, len(rows))], links
}
