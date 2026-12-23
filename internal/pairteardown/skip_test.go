// skip_test.go covers which run lock holders pass the pre-end wait.
// It also covers which agent session states read as idle at a question.

package pairteardown

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestAllAtQuestion(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	reading := func(name shuttleengine.SessionStateName, cause string) shuttleengine.RunSessionState {
		return shuttleengine.RunSessionState{State: shuttleengine.SessionState{Name: name, Cause: cause}}
	}
	driver := func(cause string) shuttleengine.RunSessionState {
		state := reading(shuttleengine.SessionBusy, cause)
		state.StrandName = "hub:slug:driver"
		return state
	}
	asking := reading(shuttleengine.SessionAsking, shuttleengine.SessionCauseAsk)
	noOutput := reading(shuttleengine.SessionIdleStalled, shuttleengine.SessionCauseNoOutput)
	dead := reading(shuttleengine.SessionDead, shuttleengine.SessionCauseProcessGone)
	tests := []struct {
		name     string
		readings []shuttleengine.RunSessionState
		want     bool
	}{
		{name: "NoSession"},
		{name: "TurnEndedWithNoOutput", readings: []shuttleengine.RunSessionState{noOutput, dead}, want: true},
		{name: "OneStillWorking", readings: []shuttleengine.RunSessionState{asking, reading(shuttleengine.SessionBusy, shuttleengine.SessionCauseTurn)}},
		{name: "BackgroundWork", readings: []shuttleengine.RunSessionState{asking, reading(shuttleengine.SessionBusy, shuttleengine.SessionCauseBackground)}},
		{name: "Unknown", readings: []shuttleengine.RunSessionState{asking, reading(shuttleengine.SessionUnknown, shuttleengine.SessionCauseNoSignal)}},
		{name: "DriverWaitingOnItsLoop", readings: []shuttleengine.RunSessionState{asking, driver(shuttleengine.SessionCauseBackground)}, want: true},
		{name: "DriverInATurn", readings: []shuttleengine.RunSessionState{asking, driver(shuttleengine.SessionCauseTurn)}},
		{name: "DriverWaitingWithNoAgentAsking", readings: []shuttleengine.RunSessionState{driver(shuttleengine.SessionCauseBackground)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := allAtQuestion(tt.readings); got != tt.want {
				t.Errorf("allAtQuestion() = %v; want %v", got, tt.want)
			}
		})
	}
}

func TestRunLockHolderPasses(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const holder = 4242
	tests := []struct {
		name         string
		waiting      pauserecord.WaitingMarker
		stopped      bool
		parentLocked bool
		want         bool
	}{
		{name: "TheHoldersOwnMarkerPassesUnderAParentLock", waiting: pauserecord.WaitingMarker{PID: holder, Slug: "slug"}, parentLocked: true, want: true},
		{name: "AMarkerOfAnotherSlugDoesNotPass", waiting: pauserecord.WaitingMarker{PID: holder, Slug: "other"}},
		{name: "AMarkerOfAnotherPidDoesNotPass", waiting: pauserecord.WaitingMarker{PID: 7, Slug: "slug"}},
		{name: "AStoppedHolderPasses", stopped: true, want: true},
		{name: "AStoppedHolderUnderAParentLockDoesNotPass", stopped: true, parentLocked: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := runLockHolderPasses(holder, true, []pauserecord.WaitingMarker{tt.waiting}, "slug", tt.stopped, tt.parentLocked); got != tt.want {
				t.Errorf("runLockHolderPasses() = %v; want %v", got, tt.want)
			}
		})
	}
}
