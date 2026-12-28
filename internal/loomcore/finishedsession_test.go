// finishedsession_test.go covers when a stopped run gives up its terminal session.

package loomcore_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestGivesUpSession(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	done, paused := loomcore.StoppedRun{Done: true}, loomcore.StoppedRun{ConditionPaused: true}
	status := loomcore.SessionStrand{Status: true, Live: true}
	tests := []struct {
		name    string
		run     loomcore.StoppedRun
		strands []loomcore.SessionStrand
		want    bool
	}{
		{"ADoneRunWithItsStatusStrandAlone", done, []loomcore.SessionStrand{status}, true},
		{"AConditionPausedRunWithItsStatusStrandAlone", paused, []loomcore.SessionStrand{status}, true},
		{"ADeadAgentStrandKeepsNothing", paused, []loomcore.SessionStrand{status, {}}, true},
		{"AnyOtherStopKeepsIt", loomcore.StoppedRun{}, []loomcore.SessionStrand{status}, false},
		{"AHeldRunKeepsIt", loomcore.StoppedRun{ConditionPaused: true, Held: true}, []loomcore.SessionStrand{status}, false},
		{"ALiveAgentKeepsIt", done, []loomcore.SessionStrand{status, {Live: true}}, false},
		{"AnAgentToLaunchAgainKeepsIt", paused, []loomcore.SessionStrand{status, {Held: true}}, false},
		{"AnAgentThatMayRunElsewhereKeepsIt", paused, []loomcore.SessionStrand{status, {Unplaced: true}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := loomcore.GivesUpSession(tt.run, tt.strands); got != tt.want {
				t.Errorf("GivesUpSession(%+v, %+v) = %t; want %t", tt.run, tt.strands, got, tt.want)
			}
		})
	}
}
