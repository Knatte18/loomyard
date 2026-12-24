// hubslots_test.go pins the precheck of whether a run holds a hub slot, from its board entry and state.

package battencli

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestSlotPrecheckOf_JudgesFromTheEntryAndTheState(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	taskWithStatus := func(kind, status string) boardengine.Task {
		return boardengine.Task{Slug: "subject", Kind: kind, Beam: kind == boardengine.KindProject, Status: &status}
	}
	draft := taskWithStatus(boardengine.KindTask, "draft")
	done := taskWithStatus(boardengine.KindTask, "done")
	entries := []boardengine.Task{{Slug: "deploy", Kind: boardengine.KindAction, Holds: []string{"subject"}}}
	tests := []struct {
		name    string
		entry   boardengine.Task
		onBoard bool
		state   shedengine.State
		want    slotPrecheck
	}{
		{"ARunningRunOnAnOpenEntryIsOpen", draft, true, shedengine.StateRunning, slotPrecheckOpen},
		{"ARunWhoseEntryIsDoneLeavesOut", done, true, shedengine.StateRunning, slotPrecheckLeavesOut},
		{"ARunWhoseEntryIsGoneLeavesOut", boardengine.Task{}, false, shedengine.StateRunning, slotPrecheckLeavesOut},
		{"APawlRunWithoutItsLandingHoldLeavesOut", taskWithStatus(boardengine.KindProject, "running · Beam-Await"),
			true, shedengine.StateRunning, slotPrecheckLeavesOut},
		{"ARunHeldAtFinalizeLeavesOut", taskWithStatus(boardengine.KindTask, "landing · Finalize · A1"),
			true, shedengine.StateRunning, slotPrecheckLeavesOut},
		{"ACancelledRunLeavesOut", draft, true, shedengine.StateCancelled, slotPrecheckLeavesOut},
		{"ADoneRunNeedsItsDriverLock", draft, true, shedengine.StateDone, slotPrecheckNeedsDriverLock},
		{"ADoneRunWhoseEntryIsDoneLeavesOut", done, true, shedengine.StateDone, slotPrecheckLeavesOut},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := slotPrecheckOf(entries, tt.entry, tt.onBoard, tt.state); got != tt.want {
				t.Errorf("slotPrecheckOf(%+v, %v, %v) = %v; want %v", tt.entry, tt.onBoard, tt.state, got, tt.want)
			}
		})
	}
}
