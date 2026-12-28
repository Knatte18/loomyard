// reconcileff_test.go tests when a reconcile fast-forwards a worktree.

package fabriccore_test

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestDirtyPathsOnFastForward(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		touched []string
		dirty   []string
		want    []string
	}{
		{"DirtyPathTheMoveLeavesAloneMoves", []string{"notes/up.md"}, []string{"notes/a.md"}, nil},
		{"OnlyTheTouchedDirtyPathsBlock", []string{"b.md", "a.md"}, []string{"a.md", "c.md", "b.md"}, []string{"a.md", "b.md"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.DirtyPathsOnFastForward(tt.touched, tt.dirty); !slices.Equal(got, tt.want) {
				t.Errorf("DirtyPathsOnFastForward(%v, %v) = %v; want %v", tt.touched, tt.dirty, got, tt.want)
			}
		})
	}
}
