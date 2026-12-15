// begun_test.go pins LastBegunCard and FrozenPlanFiles, which the card verbs read from a run's batch records.
// Tier 0: states built in memory.

package runplan

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestLastBegunCard(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		st   *State
		want int
	}{
		{"nil state", nil, 0},
		{"no records", &State{Batches: map[int]*BatchState{}}, 0},
		{"record with cards", &State{Batches: map[int]*BatchState{
			1: {Cards: []string{"01-a", "02-b", "03-c"}},
		}}, 3},
		{"record without cards falls back to its key", &State{Batches: map[int]*BatchState{
			4: {Slug: "old"},
		}}, 4},
		{"done record beside a later non-terminal one", &State{Batches: map[int]*BatchState{
			1: {Cards: []string{"01-a"}, Terminal: true, Status: "done"},
			2: {Cards: []string{"02-b"}},
		}}, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := LastBegunCard(tt.st); got != tt.want {
				t.Errorf("LastBegunCard() = %d; want %d", got, tt.want)
			}
		})
	}
}

func TestFrozenPlanFiles(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		st   *State
		want []string
	}{
		{"nil state", nil, nil},
		{"no records", &State{Batches: map[int]*BatchState{}}, nil},
		{"batch in flight freezes the overview alone", &State{Batches: map[int]*BatchState{
			1: {Cards: []string{"01-a"}},
		}}, []string{"00-overview.md"}},
		{"failed batch freezes the overview alone", &State{Batches: map[int]*BatchState{
			1: {Cards: []string{"01-a"}, Terminal: true, Status: "failed"},
		}}, []string{"00-overview.md"}},
		{"done batches freeze their cards", &State{Batches: map[int]*BatchState{
			1: {Cards: []string{"01-a", "02-b"}, Terminal: true, Status: "done"},
			3: {Slug: "old", Terminal: true, Status: "done"},
			4: {Cards: []string{"04-d"}},
		}}, []string{"00-overview.md", "01-a.md", "02-b.md", "03-old.md"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := FrozenPlanFiles(tt.st); !slices.Equal(got, tt.want) {
				t.Errorf("FrozenPlanFiles() = %q; want %q", got, tt.want)
			}
		})
	}
}
