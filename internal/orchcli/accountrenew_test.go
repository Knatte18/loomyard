// accountrenew_test.go drives the bring-up's check of a live orch's account and the move-account relaunch.
// Both run over the start harness's fakes.

package orchcli

import (
	"bytes"
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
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
		// inPane runs the bring-up below the orch strand's pane process.
		inPane     bool
		wantAction string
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
			name: "ABringUpInTheOrchsOwnPaneHandsTheCheckToADetachedMove", watcher: true, inPane: true, renewal: movedRenewal,
			wantAction: actionAlreadyRunning, wantWarning: "the orch's account is checked once it exits",
		},
		{
			name: "ABringUpInTheOrchsOwnPaneWithADeadWatcherHandsTheCheckToADetachedMove", inPane: true, renewal: movedRenewal,
			wantAction: actionSpawnedWatcher, wantWarning: "the orch's account is checked once it exits",
		},
		{
			name: "ACheckThatCannotBeMadeWarnsAndLeavesTheOrchAlone", renewErr: errors.New("claude.yaml does not load"),
			wantAction: actionSpawnedWatcher, wantWarning: "claude.yaml does not load",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newStartHarness(t, reedengine.StrandStatus{GUID: "g1", Name: "orch", Live: true, PanePID: 4242})
			saveSeedState(t, h, orchengine.State{Phase: orchengine.PhaseIdle, Strand: "g1", SessionID: tt.recorded})
			if tt.watcher {
				holdWatchLock(t, h)
			}
			h.cli.callerInPane = func(panePID int) bool { return tt.inPane && panePID == 4242 }
			detachedChecks := 0
			h.cli.startAccountCheck = func() error { detachedChecks++; return nil }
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
			want := []renewCall{{guid: "g1"}}
			if tt.inPane {
				want = nil
			}
			if !slices.Equal(*calls, want) {
				t.Errorf("renewals = %+v; want %+v", *calls, want)
			}
			if (detachedChecks == 1) != tt.inPane {
				t.Errorf("detached checks = %d; want one started: %v", detachedChecks, tt.inPane)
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

// TestMoveAccountVerb pins the move verb's wait and its relaunch, both run with --on-failed-check.
// A starter that outlives the wait leaves the orch unmoved, since the removal would reap the move with its starter.
// With no starter to wait for, the verb relaunches the orch and renews only an account that fails the check.
func TestMoveAccountVerb(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name     string
		afterPID int
		// wantRelaunch reports that the verb succeeds and relaunches the orch; otherwise it fails and leaves the orch alone.
		wantRelaunch bool
	}{
		{name: "AStartingProcessThatStillRunsLeavesTheOrchAlone", afterPID: os.Getpid()},
		{name: "ANoStartingProcessRelaunchesTheOrchOnAFailedCheck", afterPID: 0, wantRelaunch: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newStartHarness(t, reedengine.StrandStatus{GUID: "g1", Name: "orch", Live: true})
			saveSeedState(t, h, orchengine.State{Phase: orchengine.PhaseIdle, Strand: "g1"})
			calls := fakeRenewal(h, movedRenewal, nil)

			var out bytes.Buffer
			code := clihelp.Execute(h.cli.moveAccountCmd(), &out, []string{"--" + afterPIDFlag, strconv.Itoa(tt.afterPID), "--" + onFailedCheckFlag})

			if tt.wantRelaunch {
				if code != 0 {
					t.Fatalf("move-account exit = %d, output %s; want a relaunch", code, out.String())
				}
				if want := []renewCall{{guid: "g1"}}; !slices.Equal(*calls, want) {
					t.Errorf("renewals = %+v; want %+v", *calls, want)
				}
				checkResumedOntoRenewedRun(t, h, "new-guid", "sess-1")
				return
			}
			if code == 0 || !strings.Contains(out.String(), "still runs") {
				t.Errorf("move-account exit = %d, output %s; want a failure naming the starter that still runs", code, out.String())
			}
			if len(*calls) != 0 || len(h.starter.specs) != 0 || len(h.strands.removed) != 0 || h.spawns != 0 {
				t.Errorf("renewals = %v, starts = %d, removed = %v, spawns = %d; want the orch left alone", *calls, len(h.starter.specs), h.strands.removed, h.spawns)
			}
		})
	}
}

// TestMoveAccount pins the detached move's relaunch of the orch onto the account its setting resolves to now.
func TestMoveAccount(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name   string
		strand reedengine.StrandStatus
		// onFailedCheck relaunches only an orch whose account fails the check.
		onFailedCheck bool
		renewal       shuttleengine.RunAccountRenewal
		wantAction    string
		wantCalls     []renewCall
		wantResume    bool
	}{
		{
			name:   "ALiveOrchIsRenewedWhateverItsCheckAndRelaunchedWithAResume",
			strand: reedengine.StrandStatus{GUID: "g1", Name: "orch", Live: true}, renewal: movedRenewal,
			wantAction: actionRelaunched, wantCalls: []renewCall{{guid: "g1", always: true}}, wantResume: true,
		},
		{
			name:   "AMoveOnAFailedCheckRenewsOnlyAnAccountThatFailsTheCheck",
			strand: reedengine.StrandStatus{GUID: "g1", Name: "orch", Live: true}, onFailedCheck: true, renewal: movedRenewal,
			wantAction: actionRelaunched, wantCalls: []renewCall{{guid: "g1"}}, wantResume: true,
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

			report, err := h.cli.moveAccount(!tt.onFailedCheck)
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
