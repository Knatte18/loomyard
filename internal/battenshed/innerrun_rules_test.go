// innerrun_rules_test.go tables the inner run's pure decisions.

package battenshed

import (
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestInnerRunRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("BinaryRestepAction", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name                     string
			changed, recorded, dirty bool
			attempts                 int
			want                     restepAction
		}{
			{name: "an unchanged build", want: restepUnchanged},
			{name: "a recorded stop", changed: true, recorded: true, want: restepAlreadyDone},
			{name: "a dirty tree", changed: true, dirty: true, want: restepDirtyTree},
			{name: "a spent cap", changed: true, attempts: 5, want: restepSpent},
			{name: "a re-step", changed: true, attempts: 4, want: restepSpawn},
		}
		for _, tt := range tests {
			if got := binaryRestepAction(tt.changed, tt.recorded, tt.dirty, tt.attempts); got != tt.want {
				t.Errorf("%s: binaryRestepAction = %v; want %v", tt.name, got, tt.want)
			}
		}
	})

	t.Run("DoneActionOf", func(t *testing.T) {
		t.Parallel()
		now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
		tests := []struct {
			name            string
			ended, seenRead bool
			seen            time.Time
			want            doneAction
		}{
			{name: "an ended driver", ended: true, seenRead: true, seen: now, want: doneFinish},
			{name: "a driver not known to have ended", seenRead: true, seen: now.Add(-30 * time.Second), want: doneWait},
			{name: "past the grace", seenRead: true, seen: now.Add(-time.Minute), want: doneFinishLate},
			{name: "an unparseable marker", want: doneRestartGrace},
		}
		for _, tt := range tests {
			if got := doneActionOf(tt.ended, tt.seenRead, tt.seen, now, time.Minute); got != tt.want {
				t.Errorf("%s: doneActionOf = %v; want %v", tt.name, got, tt.want)
			}
		}
	})

	t.Run("RespawnStep", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name       string
			facts      respawnFacts
			want       int
			wantCapped bool
		}{
			{"below the cap", respawnFacts{running: true, respawns: 2}, 2, false},
			{"at the cap", respawnFacts{running: true, respawns: 3}, 3, true},
			{"a write at the cap", respawnFacts{running: true, progressed: true, respawns: 3}, 0, false},
			{"a state other than running", respawnFacts{respawns: 3}, 0, false},
		}
		for _, tt := range tests {
			if got, capped := respawnStep(tt.facts); got != tt.want || capped != tt.wantCapped {
				t.Errorf("%s: respawnStep = %d, %v; want %d, %v", tt.name, got, capped, tt.want, tt.wantCapped)
			}
		}
	})

	t.Run("StopHoldEligibleOf", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name  string
			facts stopHoldFacts
			want  bool
		}{
			{"a blocked stop", stopHoldFacts{state: shedengine.StateBlocked}, true},
			{"an awaiting stop", stopHoldFacts{state: shedengine.StateAwaiting}, true},
			{"an error stop", stopHoldFacts{state: shedengine.StateFailed}, false},
			{"a seam error", stopHoldFacts{state: shedengine.StateBlocked, unreadable: true}, false},
		}
		for _, tt := range tests {
			if got := stopHoldEligibleOf(tt.facts); got != tt.want {
				t.Errorf("%s: stopHoldEligibleOf = %v; want %v", tt.name, got, tt.want)
			}
		}
	})
}
