// sessiondown_test.go covers which local readings let a bare session end go through, and what it ends first.

package pairteardown

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestEndBeforeSessionDown(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const reads = "readClaim,landed"
	survivors := &runproc.SurvivorsError{Survivors: []runproc.Ended{{PID: 4242, Role: runproc.RoleLoop}}}
	tests := []struct {
		name      string
		fakes     fakeSubstrates
		wantErr   error
		wantCalls string
		wantAwait awaitCall
	}{
		{
			name:      "APausedRunIsEnded",
			fakes:     fakeSubstrates{paused: true},
			wantCalls: "awaitOrPass,endOwned", wantAwait: awaitCall{paused: true},
		},
		{
			name:      "ARunThatIsNotRunningIsEnded",
			fakes:     fakeSubstrates{quiets: []quietState{{quiet: true}}},
			wantCalls: reads + ",quiet,awaitOrPass,endOwned",
		},
		{
			name:    "AParkedRunWithAnUnparkedDriverStrandIsRefused",
			fakes:   fakeSubstrates{parked: true, quiets: []quietState{busy}},
			wantErr: ErrRunRunning, wantCalls: reads + ",quiet",
		},
		{
			name:    "AParkedRunWithARegisteredBattenIsRefused",
			fakes:   fakeSubstrates{parked: true, owned: []runproc.Record{{PID: 7, Role: runproc.RoleBatten}}},
			wantErr: ErrRunRunning, wantCalls: reads,
		},
		{
			name:    "ADoneFinalizeWithALiveBattenIsRefused",
			fakes:   fakeSubstrates{childLanded: true, battenAlive: true},
			wantErr: ErrRunRunning, wantCalls: reads,
		},
		{
			name:    "ALiveDriverStrandIsRefused",
			fakes:   fakeSubstrates{quiets: []quietState{busy}},
			wantErr: ErrRunRunning, wantCalls: reads + ",quiet",
		},
		{
			name:    "ALiveLoopIsRefused",
			fakes:   fakeSubstrates{quiets: []quietState{{loop: true}}},
			wantErr: ErrRunRunning, wantCalls: reads + ",quiet",
		},
		{
			name:    "AHeldDriverLockIsRefused",
			fakes:   fakeSubstrates{quiets: []quietState{{goDriver: true}}},
			wantErr: ErrRunRunning, wantCalls: reads + ",quiet",
		},
		{
			name:    "AHeldRunLockEndsNothing",
			fakes:   fakeSubstrates{paused: true, awaitOrPassErr: errScripted},
			wantErr: errScripted, wantCalls: "awaitOrPass", wantAwait: awaitCall{paused: true},
		},
		{
			name:    "ASurvivingProcessIsReturned",
			fakes:   fakeSubstrates{paused: true, endOwnedErr: survivors},
			wantErr: survivors, wantCalls: "awaitOrPass,endOwned", wantAwait: awaitCall{paused: true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := tt.fakes

			_, err := f.teardown().EndBeforeSessionDown(context.Background(), "slug")

			if !errors.Is(err, tt.wantErr) {
				t.Errorf("EndBeforeSessionDown error = %v; want %v", err, tt.wantErr)
			}
			if got := strings.Join(f.calls, ","); got != tt.wantCalls {
				t.Errorf("calls = %q; want %q", got, tt.wantCalls)
			}
			if f.awaitSeen != tt.wantAwait {
				t.Errorf("run-lock wait called with %+v; want %+v", f.awaitSeen, tt.wantAwait)
			}
			// A beam's dobby serves its member runs, so a bare session end leaves it live.
			if slices.Contains(f.calls, "endOwned") && !slices.Equal(f.spared, []string{runproc.RoleDobby}) {
				t.Errorf("owned-process end spared %v; want the dobby", f.spared)
			}
		})
	}
}
