// beammembers_test.go covers the choice of the pairs and worktrees a beam's decision reaches.

package loomcore_test

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestMemberPairNames covers which pairs work under a beam, in order and each once.
func TestMemberPairNames(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name       string
		members    []loomcore.BeamMember
		childPairs []string
		want       []string
	}{
		{
			name:       "APairThatIsBothAMemberAndForkedIsChosenOnce",
			members:    []loomcore.BeamMember{{Slug: "both", HasPair: true}},
			childPairs: []string{"both", "other"},
			want:       []string{"both", "other"},
		},
		{name: "ABeamWithNothingUnderItChoosesNone"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := loomcore.MemberPairNames(tt.members, tt.childPairs); !slices.Equal(got, tt.want) {
				t.Errorf("MemberPairNames(%v, %v) = %v; want %v", tt.members, tt.childPairs, got, tt.want)
			}
		})
	}
}

// TestReceiverWorktrees covers a project record over a beam with no member pairs, which reaches the beam alone.
func TestReceiverWorktrees(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	got := loomcore.ReceiverWorktrees("the-beam", true, nil)

	if want := []string{"the-beam"}; !slices.Equal(got, want) {
		t.Errorf("ReceiverWorktrees(the-beam, project, no members) = %v; want %v", got, want)
	}
}
