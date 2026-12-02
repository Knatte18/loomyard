// anchormove_test.go tests the rules of a move of records content between anchors.

package fabriccore_test

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestAnchorMoveRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("Names", func(t *testing.T) {
		t.Parallel()
		got := fabriccore.AnchorMoveNames([]string{"_dir", ".dot", "extra"}, ".dot")
		if want := []string{"_dir", "extra"}; !slices.Equal(got, want) {
			t.Errorf("AnchorMoveNames() = %q; want %q", got, want)
		}
	})

	t.Run("Step", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name   string
			source fabriccore.AnchorMoveSource
			want   fabriccore.AnchorMoveStep
		}{
			{"TrackedContentMoves", fabriccore.AnchorMoveSource{Tracked: true}, fabriccore.AnchorMoveRename},
			{"AnUntrackedNameReadsTheStagedPaths", fabriccore.AnchorMoveSource{}, fabriccore.AnchorMoveReadStaged},
			{"StagedPathsStayInTheCommit", fabriccore.AnchorMoveSource{StagedRead: true, Staged: []string{"_dir/gone"}}, fabriccore.AnchorMoveCommitOnly},
			{"NothingStagedIsLeftAlone", fabriccore.AnchorMoveSource{StagedRead: true, Staged: []string{}}, fabriccore.AnchorMoveSkip},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				if got := fabriccore.NextAnchorMoveStep(tt.source); got != tt.want {
					t.Errorf("NextAnchorMoveStep() = %q; want %q", got, tt.want)
				}
			})
		}
	})

	t.Run("DestinationRefusal", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name     string
			occupied bool
			want     string
		}{
			{"Occupied", true, "fabricengine: sub/_dir already exists in the weft, so the content cannot move there; move it out of the way and run the verb again"},
			{"Free", false, ""},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				if got := fabriccore.AnchorMoveDestinationRefusal("sub/_dir", tt.occupied); got != tt.want {
					t.Errorf("AnchorMoveDestinationRefusal() = %q; want %q", got, tt.want)
				}
			})
		}
	})

	t.Run("Commit", func(t *testing.T) {
		t.Parallel()
		got := fabriccore.AnchorMoveCommitPaths(".marker", []string{"staged"},
			[]fabriccore.AnchorMoveRenaming{{Source: "_dir", Destination: "sub/_dir"}})
		if want := []string{".marker", "staged", "_dir", "sub/_dir"}; !slices.Equal(got, want) {
			t.Errorf("AnchorMoveCommitPaths() = %q; want %q", got, want)
		}
		if got, want := fabriccore.AnchorMoveCommitMessage(".", "sub"), "fabric anchor: move the weft from . to sub"; got != want {
			t.Errorf("AnchorMoveCommitMessage() = %q; want %q", got, want)
		}
	})
}
