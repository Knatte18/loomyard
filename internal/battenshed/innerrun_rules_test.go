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

	t.Run("AwaitingActionOf", func(t *testing.T) {
		t.Parallel()
		const approve, reject = "approve t1 sha\n", "reject t2 sha\n"
		tests := []struct {
			name  string
			facts awaitingFacts
			want  awaitingAction
		}{
			{"no decision", awaitingFacts{historyLen: 3}, awaitingHandsOff},
			{"a first approval", awaitingFacts{decided: true, identity: approve, historyLen: 3}, awaitingResume},
			{"a delivered approval", awaitingFacts{decided: true, identity: approve, actedIdentity: approve, actedLen: 3, hasActedLen: true, historyLen: 3}, awaitingDelivered},
			{"awaiting again after a resume", awaitingFacts{decided: true, identity: approve, actedIdentity: approve, actedLen: 3, hasActedLen: true, historyLen: 4}, awaitingDecideAgain},
			{"a marker with no length", awaitingFacts{decided: true, identity: approve, actedIdentity: approve, historyLen: 0}, awaitingDecideAgain},
			{"a rejection after an approval", awaitingFacts{decided: true, identity: reject, actedIdentity: approve, actedLen: 3, hasActedLen: true, historyLen: 3}, awaitingResume},
		}
		for _, tt := range tests {
			if got := awaitingActionOf(tt.facts); got != tt.want {
				t.Errorf("%s: awaitingActionOf = %v; want %v", tt.name, got, tt.want)
			}
		}
	})

	t.Run("ResumeFailureEnd", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name                string
			kind                resumeFailure
			wantRetry, wantHold bool
		}{
			{name: "a child not parked", kind: resumeNotParked, wantRetry: true},
			{name: "a busy driver", kind: resumeDriverBusy, wantRetry: true},
			{name: "a child owned elsewhere", kind: resumeOwnedElsewhere, wantHold: true},
			{name: "any other error", kind: resumeOtherError},
		}
		for _, tt := range tests {
			if retry, hold := resumeFailureEnd(tt.kind); retry != tt.wantRetry || hold != tt.wantHold {
				t.Errorf("%s: resumeFailureEnd = %v, %v; want %v, %v", tt.name, retry, hold, tt.wantRetry, tt.wantHold)
			}
		}
	})

	t.Run("DoneActionOf", func(t *testing.T) {
		t.Parallel()
		now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
		tests := []struct {
			name                   string
			known, alive, seenRead bool
			seen                   time.Time
			want                   doneAction
		}{
			{name: "a dead driver", known: true, seenRead: true, seen: now, want: doneFinish},
			{name: "a live driver", known: true, alive: true, seenRead: true, seen: now.Add(-30 * time.Second), want: doneWait},
			{name: "a liveness error", seenRead: true, seen: now, want: doneWait},
			{name: "past the grace", known: true, alive: true, seenRead: true, seen: now.Add(-time.Minute), want: doneFinishLate},
			{name: "an unparseable marker", known: true, alive: true, want: doneRestartGrace},
		}
		for _, tt := range tests {
			if got := doneActionOf(tt.known, tt.alive, tt.seenRead, tt.seen, now, time.Minute); got != tt.want {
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
