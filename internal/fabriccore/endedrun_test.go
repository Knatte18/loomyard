// endedrun_test.go tests which runs origin has ended and how its history is read to decide it.
// It also tests which status rows show a landing past its Finalize merge.

package fabriccore_test

import (
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestEndedRuns(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	created := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	const stamp, otherStamp = "2026-01-02T03:04:05Z", "2026-06-07T08:09:10Z"
	live := fabriclayout.LedgerRun{Slug: "a", Created: created}
	ended := fabriclayout.LedgerRun{Slug: "a", Created: created, Ended: true}
	stamps := map[string]string{"a": stamp}
	otherStamps := map[string]string{"a": otherStamp}

	tips := []struct {
		name       string
		created    map[string]string
		tip        []fabriclayout.LedgerRun
		wantEnded  map[string]string
		wantAbsent []string
	}{
		{"AnEndedRunAtTheTipIsDone", stamps, []fabriclayout.LedgerRun{ended}, map[string]string{"a": "done"}, nil},
		{"ALiveRunAtTheTipIsNotEnded", stamps, []fabriclayout.LedgerRun{live}, nil, nil},
		{"AMismatchedStampAtTheTipIsNotEnded", otherStamps, []fabriclayout.LedgerRun{ended}, nil, nil},
		{"AnAbsentSlugIsReturnedAbsent", stamps, nil, nil, []string{"a"}},
		{"AnEmptyStampMatchesEveryRun", nil, []fabriclayout.LedgerRun{ended}, map[string]string{"a": "done"}, nil},
	}
	for _, tt := range tips {
		t.Run("Tip_"+tt.name, func(t *testing.T) {
			t.Parallel()
			gotEnded, gotAbsent := fabriccore.JudgeEndedAtTip([]string{"a"}, tt.created, tt.tip)
			if !maps.Equal(gotEnded, tt.wantEnded) || !slices.Equal(gotAbsent, tt.wantAbsent) {
				t.Errorf("JudgeEndedAtTip() = %v, %v; want %v, %v", gotEnded, gotAbsent, tt.wantEnded, tt.wantAbsent)
			}
		})
	}

	history := []struct {
		name       string
		created    map[string]string
		runs       []fabriclayout.LedgerRun
		wantEnded  map[string]string
		wantAbsent []string
	}{
		{"AHistoryRunEndedIsDone", stamps, []fabriclayout.LedgerRun{ended}, map[string]string{"a": "done"}, nil},
		{"AHistoryRunLiveIsRemoved", stamps, []fabriclayout.LedgerRun{live}, map[string]string{"a": "removed"}, nil},
		{"AHistoryRunOfAnotherStampLeavesTheSlugAbsent", otherStamps, []fabriclayout.LedgerRun{ended}, nil, []string{"a"}},
		{"ACommitNotHoldingTheSlugLeavesItAbsent", stamps, nil, nil, []string{"a"}},
	}
	for _, tt := range history {
		t.Run("History_"+tt.name, func(t *testing.T) {
			t.Parallel()
			gotEnded := map[string]string{}
			gotAbsent := fabriccore.JudgeEndedInHistory([]string{"a"}, tt.created, tt.runs, gotEnded)
			if !maps.Equal(gotEnded, tt.wantEnded) || !slices.Equal(gotAbsent, tt.wantAbsent) {
				t.Errorf("JudgeEndedInHistory() = %v, %v; want %v, %v", gotEnded, gotAbsent, tt.wantEnded, tt.wantAbsent)
			}
		})
	}

	facts := fabriccore.EndedSetFacts{Slugs: []string{"a"}, Created: stamps}
	atTip := func(runs ...fabriclayout.LedgerRun) fabriccore.EndedSetFacts {
		read := facts
		read.TipRead, read.TipRuns = true, runs
		return read
	}
	inHistory := func(commits []string, runs ...[]fabriclayout.LedgerRun) fabriccore.EndedSetFacts {
		read := atTip()
		read.HistoryEnded, read.History, read.HistoryRuns = true, commits, runs
		return read
	}
	inPage := func(commits []string, runs ...[]fabriclayout.LedgerRun) fabriccore.EndedSetFacts {
		read := inHistory(commits, runs...)
		read.HistoryEnded = false
		return read
	}
	next := []struct {
		name      string
		facts     fabriccore.EndedSetFacts
		wantRead  fabriccore.Field
		wantEnded map[string]string
		wantDone  bool
	}{
		{"TheTipIsAskedFirst", facts, fabriccore.FieldEndedTip, nil, false},
		{"NoAbsentSlugIsDoneAfterTheTip", atTip(ended), "", map[string]string{"a": "done"}, true},
		{"TheHistoryIsAskedNext", atTip(), fabriccore.FieldEndedHistory, nil, false},
		{"AnotherCommitIsAskedWhileASlugIsAbsent", inHistory([]string{"new", "old"}, nil), fabriccore.FieldEndedHistory, nil, false},
		{"AFoundSlugEndsTheHistoryRead", inHistory([]string{"new", "old"}, []fabriclayout.LedgerRun{live}), "", map[string]string{"a": "removed"}, true},
		{"NoFurtherCommitIsDoneWithTheSlugAbsent", inHistory([]string{"only"}, nil), "", nil, true},
		{"AJudgedPageAsksTheNextWhileTheHistoryRunsOn", inPage([]string{"new"}, nil), fabriccore.FieldEndedHistory, nil, false},
		{"AFoundSlugEndsTheWalkBeforeTheHistoryEnds", inPage([]string{"new", "old"}, []fabriclayout.LedgerRun{ended}), "", map[string]string{"a": "done"}, true},
		{"AnEmptyLastPageIsDoneWithTheSlugAbsent", inHistory(nil), "", nil, true},
	}
	for _, tt := range next {
		t.Run("Next_"+tt.name, func(t *testing.T) {
			t.Parallel()
			read, gotEnded, done := fabriccore.EndedSetNext(tt.facts)
			if read != tt.wantRead || !maps.Equal(gotEnded, tt.wantEnded) || done != tt.wantDone {
				t.Errorf("EndedSetNext() = %q, %v, %v; want %q, %v, %v", read, gotEnded, done, tt.wantRead, tt.wantEnded, tt.wantDone)
			}
		})
	}
}

func TestEndedWalkFloor(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	chain := map[string]string{"l1": "p", "l2": "l1"}
	tests := []struct {
		name         string
		firstParents map[string]string
		start        string
		want         string
	}{
		{"AKnownStartWinsOverAParent", chain, "twin", "twin"},
		{"ALinearChainStopsAtItsOutsideParent", chain, "", "p"},
		{"LinesFromOneParentStopThere", map[string]string{"l1": "p", "l2": "p"}, "", "p"},
		{"TwoOutsideParentsGiveNone", map[string]string{"l1": "p", "l2": "q"}, "", ""},
		{"ARootAndItsChildGiveNone", map[string]string{"l1": "", "l2": "l1"}, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.EndedWalkFloor(tt.firstParents, tt.start); got != tt.want {
				t.Errorf("EndedWalkFloor() = %q; want %q", got, tt.want)
			}
		})
	}

	history := []struct {
		name    string
		created map[string]string
		tip     []fabriclayout.LedgerRun
		want    string
	}{
		{"AStampedSlugKeepsTheFloor", map[string]string{"a": "2026-01-02T03:04:05Z"}, nil, "f"},
		{"AStamplessSlugAbsentAtTheTipLiftsIt", nil, nil, ""},
		{"AStamplessSlugTheTipHoldsKeepsIt", nil, []fabriclayout.LedgerRun{{Slug: "a"}}, "f"},
	}
	for _, tt := range history {
		t.Run("History_"+tt.name, func(t *testing.T) {
			t.Parallel()
			facts := fabriccore.EndedSetFacts{Slugs: []string{"a"}, Created: tt.created, TipRuns: tt.tip, TipRead: true, Floor: "f"}
			if got := fabriccore.EndedHistoryFloor(facts); got != tt.want {
				t.Errorf("EndedHistoryFloor() = %q; want %q", got, tt.want)
			}
		})
	}
}

func TestFinalizeEntered(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	at := func(producer string, history ...string) fabriclayout.RunStatusRows {
		return fabriclayout.RunStatusRows{CurrentProducer: producer, State: "running", HistoryProducers: history}
	}
	pairs := []struct {
		name          string
		how           string
		rows          fabriclayout.RunStatusRows
		wantEntered   bool
		wantAskParent bool
	}{
		{"AFinalizeHistoryRow", fabriccore.EndedRemoved, at("Land", "Finalize"), true, false},
		{"RaddleFileAtDone", fabriccore.EndedDone, at("Raddle-File"), true, false},
		{"RaddleFileAtRemoved", fabriccore.EndedRemoved, at("Raddle-File"), false, false},
		{"FinalizeCurrentAsksTheParent", fabriccore.EndedDone, at("Finalize"), false, true},
		{"NoRow", fabriccore.EndedDone, at("Run-Shed", "Raddle-File"), false, false},
	}
	for _, tt := range pairs {
		t.Run("Pair_"+tt.name, func(t *testing.T) {
			t.Parallel()
			entered, askParent := fabriccore.FinalizeEnteredByPair(tt.how, tt.rows)
			if entered != tt.wantEntered || askParent != tt.wantAskParent {
				t.Errorf("FinalizeEnteredByPair() = %v, %v; want %v, %v", entered, askParent, tt.wantEntered, tt.wantAskParent)
			}
		})
	}

	primes := []struct {
		name string
		rows fabriclayout.RunStatusRows
		want bool
	}{
		{"Done", fabriclayout.RunStatusRows{CurrentProducer: "Run-Shed", State: "done"}, true},
		{"AtLand", at("Land"), true},
		{"WorktreeTeardownInHistory", at("Run-Shed", "Worktree-Teardown"), true},
		{"AtAnEarlierRow", at("Run-Shed", "Worktree-Add"), false},
	}
	for _, tt := range primes {
		t.Run("Prime_"+tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.FinalizeEnteredByPrime(tt.rows); got != tt.want {
				t.Errorf("FinalizeEnteredByPrime(%+v) = %v; want %v", tt.rows, got, tt.want)
			}
		})
	}
}
