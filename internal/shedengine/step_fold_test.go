// step_fold_test.go covers the fold of consecutive identical budget-exempt Stucks through a real Shed.Step.
// The fold lands inside the step's single persist.

package shedengine

import (
	"fmt"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestStep_ExemptStuckFoldsIntoOneEntry(t *testing.T) {
	tiergate.Require(t, 0)
	shed, statusPath, statusLockPath := scriptedStuckShed(t, 10, []bool{true})

	first := mustStep(t, shed)
	firstAt := readStatus(t, statusPath, statusLockPath).History[0].At
	var res StepResult
	const further = 3
	for i := 0; i < further; i++ {
		res = mustStep(t, shed)
	}

	got := readStatus(t, statusPath, statusLockPath)
	if len(got.History) != 1 {
		t.Fatalf("persisted history has %d entries; want 1: %+v", len(got.History), got.History)
	}
	entry := got.History[0]
	if entry.Repeats != further {
		t.Errorf("Repeats = %d; want %d", entry.Repeats, further)
	}
	if entry.At != firstAt {
		t.Errorf("At = %q; want the first step's %q", entry.At, firstAt)
	}
	assertRFC3339UTC(t, entry.LastAt)
	at, _ := time.Parse(time.RFC3339, entry.At)
	lastAt, _ := time.Parse(time.RFC3339, entry.LastAt)
	if lastAt.Before(at) {
		t.Errorf("LastAt %q is earlier than At %q", entry.LastAt, entry.At)
	}
	if first.History[0].Repeats != 0 {
		t.Errorf("first step's entry Repeats = %d; want 0", first.History[0].Repeats)
	}
	if fmt.Sprint(res.History) != fmt.Sprint(got.History) {
		t.Errorf("StepResult.History = %+v; want persisted %+v", res.History, got.History)
	}
}
