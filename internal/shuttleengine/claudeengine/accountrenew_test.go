// accountrenew_test.go tests when a run's launched account moves onto the account its setting resolves to.

package claudeengine

import (
	"maps"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestClaude_RenewLaunchedAccount pins which launched accounts fail the setting's check.
// It also pins where the run's record moves, and that restoring a move puts the record and the row back.
func TestClaude_RenewLaunchedAccount(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	blockedLater := time.Date(2026, 10, 28, 13, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		// rig is the hub, the worktree's row and setting, and the run's recorded account.
		rig    switchRow
		always bool
		// unrecorded removes the run's account record before the renewal.
		unrecorded bool
		// wantMoved is the account the run's record moves to; zero for none.
		wantMoved shuttleengine.AccountPick
		// wantFailed reports that the launched account fails the check, so the renewal names a reason.
		wantFailed bool
		wantErr    bool
		// wantRecord is the account the run's record names afterwards.
		wantRecord string
	}{
		{
			name:       "ALetterKeepsARunOnItsNumber",
			rig:        switchRow{registered: registeredOneTwo, launched: "2", setting: "B"},
			wantRecord: "2",
		},
		{
			name:       "ALetterMovesARunOnAnotherNumber",
			rig:        switchRow{registered: registeredOneTwo, launched: "1", setting: "B"},
			wantMoved:  shuttleengine.AccountPick{Letter: "B", Number: 2},
			wantFailed: true, wantRecord: "2",
		},
		{
			name:       "ARunLaunchedOnTheLegacyDefaultMoves",
			rig:        switchRow{registered: registeredOneTwo, launched: beamsetting.AccountLegacyDefault, setting: "A"},
			wantMoved:  shuttleengine.AccountPick{Letter: "A", Number: 1},
			wantFailed: true, wantRecord: "1",
		},
		{
			name:       "ARunWithNoRecordMoves",
			rig:        switchRow{registered: registeredOneTwo, setting: "A"},
			unrecorded: true,
			wantMoved:  shuttleengine.AccountPick{Letter: "A", Number: 1},
			wantFailed: true, wantRecord: "1",
		},
		{
			name:       "AutoLeavesARunOnAUsableAccountTheOrderDoesNotTakeFirst",
			rig:        switchRow{registered: registeredOneTwo, launched: "2"},
			wantRecord: "2",
		},
		{
			name:       "AutoMovesARunOnABlockedAccount",
			rig:        switchRow{registered: registeredOneTwo, launched: "1", blocked: map[string]time.Time{"1": blockedLater}},
			wantMoved:  shuttleengine.AccountPick{Letter: "B", Number: 2},
			wantFailed: true, wantRecord: "2",
		},
		{
			name:       "AutoMovesARunOnANumberTheRegistryNoLongerHolds",
			rig:        switchRow{registered: registeredOne, launched: "2"},
			wantMoved:  shuttleengine.AccountPick{Letter: "A", Number: 1},
			wantFailed: true, wantRecord: "1",
		},
		{
			name:       "AlwaysMovesAUsableAutoRunToTheAccountTheOrderTakesFirst",
			rig:        switchRow{registered: registeredOneTwo, launched: "2"},
			always:     true,
			wantMoved:  shuttleengine.AccountPick{Letter: "A", Number: 1},
			wantRecord: "1",
		},
		{
			name:       "AlwaysLeavesARunOnTheAccountItsLetterResolvesTo",
			rig:        switchRow{registered: registeredOneTwo, launched: "2", setting: "B"},
			always:     true,
			wantRecord: "2",
		},
		{
			name:       "ALetterWhoseNumberTheMachineDoesNotRegisterIsAnErrorThatMovesNothing",
			rig:        switchRow{registered: registeredOneTwo, launched: "1", setting: "C"},
			wantFailed: true, wantErr: true,
			wantRecord: "1",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rig := newSwitchRig(t, tt.rig)
			if tt.unrecorded {
				if err := os.Remove(filepath.Join(rig.runDir, launchedAccountFileName)); err != nil {
					t.Fatal(err)
				}
			}
			rowsBefore := rig.state(t).rows
			got, err := rig.engine.RenewLaunchedAccount(rig.runDir, tt.always)
			if (err != nil) != tt.wantErr {
				t.Fatalf("RenewLaunchedAccount() error = %v; want an error: %v", err, tt.wantErr)
			}
			wantRenewal := shuttleengine.AccountRenewal{Moved: tt.wantMoved != (shuttleengine.AccountPick{}), Account: tt.wantMoved}
			if got.Moved != wantRenewal.Moved || got.Account != wantRenewal.Account || (got.Reason != "") != tt.wantFailed {
				t.Errorf("RenewLaunchedAccount() = %+v; want moved to %+v, a reason: %v", got, tt.wantMoved, tt.wantFailed)
			}
			if record := rig.state(t).launched; record.Account != tt.wantRecord {
				t.Errorf("run record = %+v; want account %s", record, tt.wantRecord)
			}
			if !got.Moved {
				return
			}
			if err := got.Restore(); err != nil {
				t.Fatalf("Restore() = %v", err)
			}
			if rows := rig.state(t).rows; !maps.Equal(rows, rowsBefore) {
				t.Errorf("restored rows = %+v; want %+v", rows, rowsBefore)
			}
			restored, recorded, err := readLaunchedAccount(rig.runDir)
			if err != nil || recorded == tt.unrecorded || restored.Account != tt.rig.launched {
				t.Errorf("restored record = %+v, recorded %v, %v; want account %q, recorded %v", restored, recorded, err, tt.rig.launched, !tt.unrecorded)
			}
		})
	}
}
