// peerrecipe_test.go covers the choice of a peer's recipe and the position of its status among the recipe's rows.

package loomcore_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestPeerRecipe covers every source a peer's recipe comes from and the order they win in.
func TestPeerRecipe(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name  string
		facts loomcore.PeerRecipeFacts
		want  string
	}{
		{"ASeedRecordingDarn", loomcore.PeerRecipeFacts{SeedFound: true, SeedRecipe: "darn"}, "darn"},
		{"ASeedWinsOverTheBoardEntry", loomcore.PeerRecipeFacts{TaskRecipe: "darn", SeedFound: true, SeedRecipe: "arras"}, "arras"},
		{"ASeedRecordingNoRecipeReadsAsTheDefault", loomcore.PeerRecipeFacts{TaskRecipe: "darn", SeedFound: true}, "tapestry"},
		{"ASeedWinsOverAProjectEntry", loomcore.PeerRecipeFacts{ProjectEntry: true, SeedFound: true, SeedRecipe: "tapestry"}, "tapestry"},
		{"AProjectEntryWithNoSeedFollowsTheProjectRecipe", loomcore.PeerRecipeFacts{TaskRecipe: "darn", ProjectEntry: true}, "pawl"},
		{"ABoardEntryWithNoSeedFollowsItsRecipe", loomcore.PeerRecipeFacts{TaskRecipe: "darn"}, "darn"},
		{"AnEntryNamingNoRecipeFollowsTheDefault", loomcore.PeerRecipeFacts{}, "tapestry"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			facts := tt.facts
			facts.DefaultRecipe, facts.ProjectRecipe = "tapestry", "pawl"
			if got := loomcore.PeerRecipe(facts); got != tt.want {
				t.Errorf("PeerRecipe(%+v) = %q; want %q", tt.facts, got, tt.want)
			}
		})
	}
}

// TestProducerRow covers the two readings of 0 that no peers verb over a board reaches:
// a status that is no run status, and a recipe with no rows.
func TestProducerRow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	rows := []string{"Preflight", "Plan-Write", "Finalize"}
	tests := []struct {
		name        string
		producer    string
		isRunStatus bool
		rows        []string
		want        int
	}{
		{"AStatusThatIsNoRunStatusIsZero", "Plan-Write", false, rows, 0},
		{"ARecipeWithNoRowsIsZero", "Plan-Write", true, nil, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := loomcore.ProducerRow(tt.producer, tt.isRunStatus, tt.rows); got != tt.want {
				t.Errorf("ProducerRow(%q, %v, %v) = %d; want %d", tt.producer, tt.isRunStatus, tt.rows, got, tt.want)
			}
		})
	}
}
