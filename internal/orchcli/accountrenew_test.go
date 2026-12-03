// accountrenew_test.go drives the bring-up's check of a live orch's account and the move-account relaunch.
// Both run over the start harness's fakes.

package orchcli

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// renewCall is one call of the fake renewal.
type renewCall struct {
	guid   string
	always bool
}

// fakeRenewal wires h's renewal to answer renewal and err, and returns the calls it records.
func fakeRenewal(h *startHarness, renewal shuttleengine.RunAccountRenewal, err error) *[]renewCall {
	calls := &[]renewCall{}
	h.cli.renewAccount = func(guid string, always bool) (shuttleengine.RunAccountRenewal, error) {
		*calls = append(*calls, renewCall{guid: guid, always: always})
		return renewal, err
	}
	return calls
}

// holdWatchLock holds watch.lock for the rest of the test, so the bring-up reads the watcher live.
func holdWatchLock(t *testing.T, h *startHarness) {
	t.Helper()
	if err := os.MkdirAll(h.cli.paths.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	held, err := lock.AcquireWriteLock(h.cli.paths.WatchLockPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = held.Release() })
}

// movedRenewal is a renewal that moved the run of the strand g1 onto account B.
var movedRenewal = shuttleengine.RunAccountRenewal{
	AccountRenewal: shuttleengine.AccountRenewal{Moved: true, Reason: "the run recorded no numbered account it launched under", Account: shuttleengine.AccountPick{Letter: "B", Number: 2}},
	RunDir:         "/runs/g1",
	SessionID:      "sess-1",
}

// checkResumedOntoRenewedRun fails unless the orch strand g1 was replaced by a resume of session from the renewed run.
func checkResumedOntoRenewedRun(t *testing.T, h *startHarness, strand any, session string) {
	t.Helper()
	if len(h.starter.specs) != 1 || h.starter.specs[0].ResumeSessionID != session || h.starter.specs[0].ResumeRunDir != "/runs/g1" {
		t.Errorf("started specs = %+v; want one resume of %s from /runs/g1", h.starter.specs, session)
	}
	if !slices.Equal(h.strands.removed, []string{"g1"}) || strand != "new-guid" || h.spawns != 1 {
		t.Errorf("removed = %v, strand = %v, spawns = %d; want g1 removed, new-guid reported and one watcher spawned", h.strands.removed, strand, h.spawns)
	}
	if st := h.state(t); st.Strand != "new-guid" || st.SessionID != session {
		t.Errorf("state = %+v; want strand new-guid on session %s", st, session)
	}
}

// TestStart_LiveOrchAccountCheck pins what a bring-up does with a live orch strand by the check of its run's account.
func TestStart_LiveOrchAccountCheck(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// watcher holds watch.lock, so the watcher reads live.
		watcher bool
		// recorded is the session the orch state holds for the strand, empty for none.
		recorded    string
		renewal     shuttleengine.RunAccountRenewal
		renewErr    error
		withdrawErr error
		wantAction  string
		// wantResumed is the session the strand was relaunched on from the renewed run, empty for no relaunch.
		wantResumed string
		wantWarning string
		// wantFailed reports that the bring-up failed and put the run's account back.
		wantFailed bool
	}{
		{name: "AFailedCheckWithADeadWatcherRelaunchesWithAResume", renewal: movedRenewal, wantAction: actionRelaunched, wantResumed: "sess-1"},
		{name: "AFailedCheckUnderALiveWatcherRelaunchesWithAResume", watcher: true, renewal: movedRenewal, wantAction: actionRelaunched, wantResumed: "sess-1"},
		{name: "TheRelaunchResumesTheSessionTheStateRecordsOverTheRunsOwn", recorded: "sess-cleared", renewal: movedRenewal, wantAction: actionRelaunched, wantResumed: "sess-cleared"},
		{name: "ARelaunchThatFailsBeforeTheStrandGoesRestoresTheRunsAccount", renewal: movedRenewal, withdrawErr: errors.New("creel is down"), wantFailed: true},
		{name: "APassingCheckLeavesTheOrchAlone", watcher: true, wantAction: actionAlreadyRunning},
		{
			name: "ACheckThatCannotBeMadeWarnsAndLeavesTheOrchAlone", renewErr: errors.New("claude.yaml does not load"),
			wantAction: actionSpawnedWatcher, wantWarning: "claude.yaml does not load",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newStartHarness(t, reedengine.StrandStatus{GUID: "g1", Name: "orch", Live: true})
			saveSeedState(t, h, orchengine.State{Phase: orchengine.PhaseIdle, Strand: "g1", SessionID: tt.recorded})
			if tt.watcher {
				holdWatchLock(t, h)
			}
			if tt.withdrawErr != nil {
				h.creel.withdrawErrs = []error{tt.withdrawErr}
			}
			restored := 0
			renewal := tt.renewal
			renewal.Restore = func() error { restored++; return nil }
			calls := fakeRenewal(h, renewal, tt.renewErr)

			code, env := h.run(t)
			if failed := code != 0; failed != tt.wantFailed || (!failed && env["action"] != tt.wantAction) {
				t.Fatalf("exit = %d; env = %v; want action %q, a failure: %v", code, env, tt.wantAction, tt.wantFailed)
			}
			if want := []renewCall{{guid: "g1"}}; !slices.Equal(*calls, want) {
				t.Errorf("renewals = %+v; want %+v", *calls, want)
			}
			if (restored == 1) != tt.wantFailed {
				t.Errorf("restores = %d; want the run's account put back: %v", restored, tt.wantFailed)
			}
			if tt.wantResumed != "" {
				checkResumedOntoRenewedRun(t, h, env["strand"], tt.wantResumed)
			} else if len(h.starter.specs) != 0 || len(h.strands.removed) != 0 {
				t.Errorf("starts = %d, removed = %v; want the orch left alone", len(h.starter.specs), h.strands.removed)
			}
			if warnings := warningText(env); !strings.Contains(warnings, tt.wantWarning) {
				t.Errorf("warnings = %q; want them to hold %q", warnings, tt.wantWarning)
			}
		})
	}
}

// TestMoveAccount pins the detached move's relaunch of the orch onto the account its setting resolves to now.
func TestMoveAccount(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name       string
		strand     reedengine.StrandStatus
		renewal    shuttleengine.RunAccountRenewal
		wantAction string
		wantCalls  []renewCall
		wantResume bool
	}{
		{
			name:   "ALiveOrchIsRenewedWhateverItsCheckAndRelaunchedWithAResume",
			strand: reedengine.StrandStatus{GUID: "g1", Name: "orch", Live: true}, renewal: movedRenewal,
			wantAction: actionRelaunched, wantCalls: []renewCall{{guid: "g1", always: true}}, wantResume: true,
		},
		{
			name:       "ALiveOrchOnTheAccountItsSettingResolvesToIsLeftAlone",
			strand:     reedengine.StrandStatus{GUID: "g1", Name: "orch", Live: true},
			wantAction: actionAlreadyRunning, wantCalls: []renewCall{{guid: "g1", always: true}},
		},
		{
			name:       "AnOrchWithNoLiveStrandIsLeftToItsNextBringUp",
			strand:     reedengine.StrandStatus{GUID: "g1", Name: "orch"},
			wantAction: actionNotRunning,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newStartHarness(t, tt.strand)
			saveSeedState(t, h, orchengine.State{Phase: orchengine.PhaseIdle, Strand: "g1"})
			calls := fakeRenewal(h, tt.renewal, nil)

			report, err := h.cli.moveAccount()
			if err != nil || report.Action != tt.wantAction {
				t.Fatalf("moveAccount() = %+v, %v; want action %q", report, err, tt.wantAction)
			}
			if !slices.Equal(*calls, tt.wantCalls) {
				t.Errorf("renewals = %+v; want %+v", *calls, tt.wantCalls)
			}
			if tt.wantResume {
				checkResumedOntoRenewedRun(t, h, report.Strand, "sess-1")
			} else if len(h.starter.specs) != 0 || len(h.strands.removed) != 0 || h.spawns != 0 {
				t.Errorf("starts = %d, removed = %v, spawns = %d; want the orch left alone", len(h.starter.specs), h.strands.removed, h.spawns)
			}
		})
	}
}
