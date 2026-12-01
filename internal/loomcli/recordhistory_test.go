// recordhistory_test.go tests the cut of a decision record's history at its newest replace.
// The dropped-entry check reads the history so cut.

package loomcli

import (
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	historyRel = "_lym/discussion/decision-record.md"
	// historyWithE holds the added entry E, and historyX is the replaced record without it.
	// historyY is historyX with a later entry Y.
	historyWithE = "## Decisions\n\n### D1 — One\n\nOne.\n\n### Added after Discussion (parent, 2026-03-01): E\n\nDecision: e.\n"
	historyX     = "## Decisions\n\n### D1 — One\n\nOne, folding E.\n"
	historyY     = historyX + "\n### Added after Discussion (parent, 2026-03-05): Y\n\nDecision: y.\n"
)

// historyVersion is a record version at a first-parent position.
func historyVersion(position int, data string) fabriclayout.AnchoredFileVersion {
	return fabriclayout.AnchoredFileVersion{Position: position, Data: []byte(data)}
}

// replaceTrailerAt is a replace trailer commit at position naming the record at rel with the sha256 of written.
func replaceTrailerAt(position int, rel, written string) fabriclayout.TrailerCommit {
	return fabriclayout.TrailerCommit{Position: position, Value: recordReplacedValue(decisionByParent, rel, []byte(written))}
}

// TestRecordHistoryCut asserts which versions the dropped-entry check reads after a replace.
// It so asserts which dropped entries the check still reports.
func TestRecordHistoryCut(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// record is the record checked, and versions its first-parent history newest first.
		// trailers are the replace trailers, newest first.
		record   string
		versions []fabriclayout.AnchoredFileVersion
		trailers []fabriclayout.TrailerCommit
		// wantHistory is the versions the check reads, and wantDropped the titles it reports dropped from them.
		wantHistory []string
		wantDropped []string
	}{
		{
			name:        "AReplaceThatDropsAnEntry_ReportsNoDrop",
			record:      historyX,
			versions:    []fabriclayout.AnchoredFileVersion{historyVersion(4, historyX), historyVersion(2, historyWithE)},
			trailers:    []fabriclayout.TrailerCommit{replaceTrailerAt(4, historyRel, historyX)},
			wantHistory: []string{historyX},
		},
		{
			name:        "ReplacedBytesLandedBeforeTheTrailerCommit_ReportsNoDrop",
			record:      historyX,
			versions:    []fabriclayout.AnchoredFileVersion{historyVersion(3, historyX), historyVersion(1, historyWithE)},
			trailers:    []fabriclayout.TrailerCommit{replaceTrailerAt(5, historyRel, historyX)},
			wantHistory: []string{historyX},
		},
		{
			name:   "AnEntryAddedAfterTheReplaceThenDropped_IsReported",
			record: historyX,
			versions: []fabriclayout.AnchoredFileVersion{
				historyVersion(8, historyX), historyVersion(6, historyY), historyVersion(4, historyX), historyVersion(2, historyWithE),
			},
			trailers:    []fabriclayout.TrailerCommit{replaceTrailerAt(4, historyRel, historyX)},
			wantHistory: []string{historyX, historyY, historyX},
			wantDropped: []string{"Y"},
		},
		{
			name:   "AnEmptyTrailerCommitOverASweptReplace_StillReportsALaterDrop",
			record: historyX,
			versions: []fabriclayout.AnchoredFileVersion{
				historyVersion(8, historyX), historyVersion(6, historyY), historyVersion(3, historyX), historyVersion(1, historyWithE),
			},
			trailers:    []fabriclayout.TrailerCommit{replaceTrailerAt(4, historyRel, historyX)},
			wantHistory: []string{historyX, historyY, historyX},
			wantDropped: []string{"Y"},
		},
		{
			name:        "ATrailerNamingAnotherRecord_CutsNothing",
			record:      historyX,
			versions:    []fabriclayout.AnchoredFileVersion{historyVersion(4, historyX), historyVersion(2, historyWithE)},
			trailers:    []fabriclayout.TrailerCommit{replaceTrailerAt(4, "_lym/projects/the-beam/decision-record.md", historyX)},
			wantHistory: []string{historyX, historyWithE},
			wantDropped: []string{"E"},
		},
		{
			name:     "TheNewestTrailerOfThisRecordCuts_PastAnotherRecordsNewerOne",
			record:   historyX,
			versions: []fabriclayout.AnchoredFileVersion{historyVersion(4, historyX), historyVersion(2, historyWithE)},
			trailers: []fabriclayout.TrailerCommit{
				replaceTrailerAt(6, "_lym/projects/the-beam/decision-record.md", historyWithE), replaceTrailerAt(4, historyRel, historyX),
			},
			wantHistory: []string{historyX},
		},
		{
			name:        "ATrailerWhoseSumMatchesNoEarlierVersion_CutsNothing",
			record:      historyX,
			versions:    []fabriclayout.AnchoredFileVersion{historyVersion(6, historyX), historyVersion(2, historyWithE)},
			trailers:    []fabriclayout.TrailerCommit{replaceTrailerAt(4, historyRel, historyX)},
			wantHistory: []string{historyX, historyWithE},
			wantDropped: []string{"E"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			history := recordHistoryFrom(historyRel, tt.trailers, tt.versions)
			if !slices.EqualFunc(history, tt.wantHistory, func(got []byte, want string) bool { return string(got) == want }) {
				t.Fatalf("recordHistoryFrom() = %q; want %q", history, tt.wantHistory)
			}
			var dropped []string
			for _, finding := range discussionparser.CheckAddedDecisionsKept([]byte(tt.record), history) {
				dropped = append(dropped, finding.Detail)
			}
			if len(dropped) != len(tt.wantDropped) {
				t.Fatalf("findings = %q; want drops of %q", dropped, tt.wantDropped)
			}
			for i, title := range tt.wantDropped {
				if want := "): " + title + "`"; !strings.Contains(dropped[i], want) {
					t.Errorf("finding %q; want it to name the entry %q", dropped[i], title)
				}
			}
		})
	}
}
