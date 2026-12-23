// claim_test.go covers the settlement of a removed pair's board claim,
// and the read of whether the pair's run landed.

package pairteardown

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/locationkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestSettleClaim(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	running := boardengine.RunStatus("running", "Run-Shed")
	tests := []struct {
		name         string
		status       string
		landed       bool
		battenSeeded bool
		battenState  string
		battenAlive  bool
		want         claimSettlement
	}{
		{name: "ADraftEntryIsKept", status: "draft", battenSeeded: true, battenState: "done", want: claimKeep},
		{name: "ADoneEntryIsKept", status: "done", want: claimKeep},
		{name: "AnEntryWithAnotherStatusIsKept", status: "wip", landed: true, want: claimKeep},
		{name: "ALandedRunIsDone", status: running, landed: true, battenSeeded: true, battenState: "running", want: claimDone},
		{name: "AnUnseededRunIsCleared", status: running, want: claimClear},
		{name: "APausedRunIsCleared", status: running, battenSeeded: true, battenState: "paused", want: claimClear},
		{name: "ABlockedRunIsCleared", status: running, battenSeeded: true, battenState: "blocked", want: claimClear},
		{name: "AFailedRunIsCleared", status: running, battenSeeded: true, battenState: "failed", want: claimClear},
		{name: "AnAwaitingRunIsCleared", status: running, battenSeeded: true, battenState: "awaiting", want: claimClear},
		{name: "ADoneRunIsDone", status: running, battenSeeded: true, battenState: "done", want: claimDone},
		{name: "ARunningRunIsHeld", status: running, battenSeeded: true, battenState: "running", battenAlive: true, want: claimHeld},
		{name: "ARunningRunWithNoProcessIsHeldAsGone", status: running, battenSeeded: true, battenState: "running", want: claimHeldGone},
		{name: "ASeededRunWithNoStateIsKept", status: running, battenSeeded: true, want: claimKeep},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := settleClaim(&tt.status, tt.landed, tt.battenSeeded, tt.battenState, tt.battenAlive); got != tt.want {
				t.Errorf("settleClaim() = %q; want %q", got, tt.want)
			}
		})
	}
}

func TestClaimReads(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		outcome shedengine.Outcome
		want    bool
	}{
		{"ADoneFinalizeHasLanded", shedengine.Done, true},
		{"AStuckFinalizeHasNotLanded", shedengine.Stuck, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			task := locationkit.Location(t.TempDir(), "slug", ".")
			statusPath, lockPath := shedrun.StatusFile(task, shedrun.SelfRunID), shedrun.StatusLock(task, shedrun.SelfRunID)
			if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
				t.Fatalf("create the status lock directory: %v", err)
			}
			status := shedengine.Status{State: shedengine.StateDone, History: []shedengine.HistoryEntry{{Producer: loomshed.NameFinalize, Outcome: tt.outcome}}}
			if err := state.WriteJSON(statusPath, lockPath, status); err != nil {
				t.Fatalf("write the status: %v", err)
			}
			if got, err := finalizeDone(task); err != nil || got != tt.want {
				t.Errorf("finalizeDone() = %v, %v; want %v, nil", got, err, tt.want)
			}
		})
	}
}
