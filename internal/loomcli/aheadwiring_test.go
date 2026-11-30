// aheadwiring_test.go covers the plan-ahead rows' deps that read plain files.

package loomcli

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestDependencyAwaitDeps_StuckCount covers the count over a run's status history:
// a row's own Stucks, with each folded one, and no other entry.
func TestDependencyAwaitDeps_StuckCount(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	location := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "pair", AnchorRel: "."}
	status := shedengine.Status{History: []shedengine.HistoryEntry{
		{Producer: "Dependency-Await", Outcome: shedengine.Stuck, Repeats: 2},
		{Producer: "Drift-Await", Outcome: shedengine.Stuck},
		{Producer: "Dependency-Await", Outcome: shedengine.Done},
		{Producer: "Dependency-Await", Outcome: shedengine.Stuck},
	}}
	if err := state.WriteJSON(shedrun.StatusFile(location, shedrun.SelfRunID), shedrun.StatusLock(location, shedrun.SelfRunID), status); err != nil {
		t.Fatalf("write the status: %v", err)
	}

	got, err := dependencyAwaitDeps(location, shedrun.SelfRunID).StuckCount("Dependency-Await")

	if err != nil || got != 4 {
		t.Errorf("StuckCount() = %d, %v; want 4", got, err)
	}
}
