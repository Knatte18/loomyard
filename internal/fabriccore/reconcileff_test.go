// reconcileff_test.go tests when a reconcile fast-forwards a worktree and when it waits on a held push lock.

package fabriccore_test

import (
	"slices"
	"testing"
	"time"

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
		{"NothingDirtyMoves", []string{"notes/up.md"}, nil, nil},
		{"DirtyPathTheMoveLeavesAloneMoves", []string{"notes/up.md"}, []string{"notes/a.md"}, nil},
		{"DirtyPathTheMoveChangesBlocks", []string{"notes/a.md"}, []string{"notes/a.md"}, []string{"notes/a.md"}},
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

func TestWaitOnPushLockAgain(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name         string
		pushLockHeld bool
		waited       time.Duration
		bound        time.Duration
		want         bool
	}{
		{"HeldUnderTheBoundWaits", true, 2 * time.Second, 3 * time.Second, true},
		{"HeldAtTheBoundStops", true, 3 * time.Second, 3 * time.Second, false},
		{"HeldWithNoBoundStops", true, 0, 0, false},
		{"FreeStops", false, 0, 3 * time.Second, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.WaitOnPushLockAgain(tt.pushLockHeld, tt.waited, tt.bound); got != tt.want {
				t.Errorf("WaitOnPushLockAgain(%v, %v, %v) = %v; want %v", tt.pushLockHeld, tt.waited, tt.bound, got, tt.want)
			}
		})
	}
}
