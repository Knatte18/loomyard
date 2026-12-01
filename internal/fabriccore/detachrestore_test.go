// detachrestore_test.go tests what to do with a code worktree that may be detached from its task branch.

package fabriccore_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestDecideDetachRestore(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name                    string
		detached, marker, dirty bool
		want                    fabriccore.DetachRestoreAction
	}{
		{"OnItsBranchWithAMarkerLosesTheStaleMarker", false, true, false, fabriccore.DetachRestoreDropMarker},
		{"OnItsBranchWithNoMarkerLosesNothingToRemove", false, false, false, fabriccore.DetachRestoreDropMarker},
		{"DetachedWithoutAMarkerStays", true, false, false, fabriccore.DetachRestoreStay},
		{"DetachedAndDirtyStays", true, true, true, fabriccore.DetachRestoreStay},
		{"DetachedWithoutAMarkerAndDirtyStays", true, false, true, fabriccore.DetachRestoreStay},
		{"DetachedCleanWithAMarkerRestores", true, true, false, fabriccore.DetachRestoreCheckout},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.DecideDetachRestore(tt.detached, tt.marker, tt.dirty); got != tt.want {
				t.Errorf("DecideDetachRestore(%v, %v, %v) = %v; want %v", tt.detached, tt.marker, tt.dirty, got, tt.want)
			}
		})
	}
}
