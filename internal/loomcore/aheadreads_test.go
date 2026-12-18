// aheadreads_test.go covers what the plan-ahead wiring makes of its board, status and snapshot reads.

package loomcore_test

import (
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestStuckCount pins the count over a status history: a row's own stucks, each folded repeat, and no other entry.
func TestStuckCount(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		history []loomcore.HistoryEntryFact
		want    int
	}{
		{"NoHistory", nil, 0},
		{
			"TheRowsStucksWithEachFoldedOneAndNoOtherEntry",
			[]loomcore.HistoryEntryFact{
				{Producer: "Dependency-Await", Stuck: true, Repeats: 2},
				{Producer: "Drift-Await", Stuck: true},
				{Producer: "Dependency-Await"},
				{Producer: "Dependency-Await", Stuck: true},
			},
			4,
		},
		{"AnEntryOfAnotherOutcomeCountsNothing", []loomcore.HistoryEntryFact{{Producer: "Dependency-Await", Repeats: 3}}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := loomcore.StuckCount(tt.history, "Dependency-Await"); got != tt.want {
				t.Errorf("StuckCount() = %d; want %d", got, tt.want)
			}
		})
	}
}

func TestLandingsOf(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	landings := map[string][]string{"a": {"c1", "c2"}, "b": {"c3"}, "other": {"c4"}}
	got := loomcore.LandingsOf(landings, []string{"a", "missing"})
	want := map[string][]string{"a": {"c1", "c2"}, "missing": nil}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("LandingsOf() = %v; want %v", got, want)
	}
}

func TestTopLevelPlanFiles(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	files := map[string][]byte{
		"plan/card-1.md":         []byte("one"),
		"plan/archive/card-1.md": []byte("old"),
		"plan":                   []byte("not a file in the plan"),
		"plans/card-2.md":        []byte("sibling directory"),
		"decision/record.md":     []byte("record"),
	}
	got := loomcore.TopLevelPlanFiles(files, "plan")
	want := map[string][]byte{"card-1.md": []byte("one")}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("TopLevelPlanFiles() = %v; want %v", got, want)
	}
	if empty := loomcore.TopLevelPlanFiles(nil, "plan"); empty == nil || len(empty) != 0 {
		t.Errorf("TopLevelPlanFiles(nil) = %v; want an empty map", empty)
	}
}

func TestStandDependencies(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	got := loomcore.StandDependencies([]string{"a", "b", "c"}, []string{"c", "a", "unrelated"})
	want := []loomcore.DependencyStanding{{Slug: "a"}, {Slug: "b", Landed: true}, {Slug: "c"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("StandDependencies() = %v; want %v", got, want)
	}
}

func TestPlannedCandidate(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name                            string
		isTask, hasAheadOf, hasProducer bool
		want                            bool
	}{
		{"ATaskWithAProducerAndNoMark", true, false, true, true},
		{"ANoteIsNotPlanned", false, false, true, false},
		{"AnEntryWithItsOwnPlanAheadMarkIsNotPlanned", true, true, true, false},
		{"AnEntryShowingNoRunProducerIsNotPlanned", true, false, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := loomcore.PlannedCandidate(tt.isTask, tt.hasAheadOf, tt.hasProducer); got != tt.want {
				t.Errorf("PlannedCandidate(%t, %t, %t) = %t; want %t", tt.isTask, tt.hasAheadOf, tt.hasProducer, got, tt.want)
			}
		})
	}
}

func TestVerbRefusalText(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name   string
		output string
		want   string
	}{
		{"TheErrorFieldOfAJSONRefusal", `{"error":"loom: decision add: no record; way forward: run lym loom start"}`, "loom: decision add: no record; way forward: run lym loom start"},
		{"JSONWithNoErrorTextIsReturnedTrimmed", "  {\"ok\":true}\n", `{"ok":true}`},
		{"PlainTextIsReturnedTrimmed", "  the verb refused\n", "the verb refused"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := loomcore.VerbRefusalText(tt.output); got != tt.want {
				t.Errorf("VerbRefusalText(%q) = %q; want %q", tt.output, got, tt.want)
			}
		})
	}
}
