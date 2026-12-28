package shuttleengine

import (
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestAPIErrorStallBeforeDeath(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	stall := SessionState{Name: SessionIdleStalled, Cause: SessionCauseAPIError, Detail: "overloaded"}
	busy := SessionState{Name: SessionBusy, Cause: SessionCauseTurn}
	dead := SessionState{Name: SessionDead, Cause: "other"}
	tests := []struct {
		name      string
		states    []SessionState
		wantStall SessionState
		wantOK    bool
	}{
		{"DeadAfterTheStall", []SessionState{busy, stall, dead}, stall, true},
		{"UnknownBetweenTheStallAndTheDeath", []SessionState{stall, {Name: SessionUnknown, Cause: "session-end"}, dead}, stall, true},
		{"StallStillShownWhenTheLoopSawTheDeathFirst", []SessionState{busy, stall}, stall, true},
		{"NewTurnAfterTheStall", []SessionState{stall, busy, dead}, SessionState{}, false},
		{"NoOutputStall", []SessionState{busy, {Name: SessionIdleStalled, Cause: SessionCauseNoOutput}, dead}, SessionState{}, false},
		{"OnlyDead", []SessionState{dead}, SessionState{}, false},
		{"NoStates", nil, SessionState{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := apiErrorStallBeforeDeath(tt.states)
			if ok != tt.wantOK || !reflect.DeepEqual(got, tt.wantStall) {
				t.Errorf("apiErrorStallBeforeDeath(%v) = %+v, %v; want %+v, %v", tt.states, got, ok, tt.wantStall, tt.wantOK)
			}
		})
	}
}
