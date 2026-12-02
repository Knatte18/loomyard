// progress_test.go pins Progress, the read of how far a run has come through its batches.
// It also pins CarriedBegunAt, the batch start a replacing record keeps.
// Tier 0: states built in memory.

package runplan

import (
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestProgress(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	at := func(hour, minute int) time.Time { return time.Date(2026, 6, 1, hour, minute, 0, 0, time.UTC) }
	tests := []struct {
		name string
		st   *State
		want []BatchProgress
	}{
		{"NilState", nil, nil},
		{
			"PartitionOrderWithEachPhase",
			&State{
				Partition: []PartitionBatch{
					{Cards: []string{"01-a", "02-b"}},
					{Cards: []string{"03-c", "04-d"}},
					{Cards: []string{"05-e"}},
					{Cards: []string{"06-f"}},
				},
				Batches: map[int]*BatchState{
					1: {Cards: []string{"01-a", "02-b"}, Terminal: true, Status: "done", BegunAt: "2026-06-01T10:00:00Z", SpawnedAt: "2026-06-01T10:20:00Z", EndedAt: "2026-06-01T10:40:00Z"},
					3: {Cards: []string{"03-c"}, SpawnedAt: "2026-06-01T11:00:00Z", EndedAt: "2026-06-01T11:05:00Z"},
					5: {Cards: []string{"05-e"}, Status: "waiting", BegunAt: "not a time"},
				},
			},
			[]BatchProgress{
				{Number: 1, Cards: []string{"01-a", "02-b"}, Begun: true, Terminal: true, Status: "done", BegunAt: at(10, 0), EndedAt: at(10, 40)},
				{Number: 3, Cards: []string{"03-c"}, Begun: true, BegunAt: at(11, 0)},
				{Number: 5, Cards: []string{"05-e"}, Begun: true, Status: "waiting"},
				{Number: 6, Cards: []string{"06-f"}},
			},
		},
		{
			"RecordsOutsideThePartitionFollowByNumber",
			&State{
				Partition: []PartitionBatch{{Cards: []string{"02-b"}}},
				Batches: map[int]*BatchState{
					9: {Slug: "old", Terminal: true, Status: "failed"},
					7: {Cards: []string{"07-g"}},
				},
			},
			[]BatchProgress{
				{Number: 2, Cards: []string{"02-b"}},
				{Number: 7, Cards: []string{"07-g"}, Begun: true},
				{Number: 9, Cards: []string{"09-old"}, Begun: true, Terminal: true, Status: "failed"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(tt.want, Progress(tt.st)); diff != "" {
				t.Errorf("Progress() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestCarriedBegunAt(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.FixedZone("CET", 3600))
	tests := []struct {
		name  string
		prior *BatchState
		want  string
	}{
		{"NoPriorTakesNowInUTC", nil, "2026-06-01T11:00:00Z"},
		{"PriorBegunAtIsKept", &BatchState{BegunAt: "2026-06-01T08:00:00Z", SpawnedAt: "2026-06-01T09:00:00Z"}, "2026-06-01T08:00:00Z"},
		{"PriorWithoutBegunAtKeepsItsSpawn", &BatchState{SpawnedAt: "2026-06-01T09:00:00Z"}, "2026-06-01T09:00:00Z"},
		{"PriorWithNeitherTakesNow", &BatchState{}, "2026-06-01T11:00:00Z"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := CarriedBegunAt(tt.prior, now); got != tt.want {
				t.Errorf("CarriedBegunAt() = %q; want %q", got, tt.want)
			}
		})
	}
}
