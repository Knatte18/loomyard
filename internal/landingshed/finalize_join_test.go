// finalize_join_test.go pins which queued run stops a batch leader's young gate.
// It also pins when a run that joins leaves its gate to the leader's batch.
// It lives in the package itself, because both rules are unexported.

package landingshed

import (
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/landingqueue"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestJoiningRun_StopsTheGateForTheFirstNewLiveRunWithNoOutcome verifies which entry stops a young batch gate.
// The batch's own runs, runs a gate was already stopped for, runs with an outcome and dead runs stop none.
// Nothing joins a full batch.
func TestJoiningRun_StopsTheGateForTheFirstNewLiveRunWithNoOutcome(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	entry := func(slug string, outcome landingqueue.Outcome) landingqueue.Entry {
		return landingqueue.Entry{Slug: slug, Outcome: outcome}
	}
	live := func(entry landingqueue.Entry) bool { return entry.Slug != "dead" }
	tests := []struct {
		name     string
		entries  []landingqueue.Entry
		members  []string
		seen     []string
		size     int
		wantSlug string
		wantJoin bool
	}{
		{"FirstNewRunJoins", []landingqueue.Entry{entry("lead", ""), entry("late", ""), entry("later", "")}, []string{"lead"}, nil, 4, "late", true},
		{"BatchMembersJoinNothing", []landingqueue.Entry{entry("lead", ""), entry("two", "")}, []string{"lead", "two"}, nil, 4, "", false},
		{"RunAlreadySeenJoinsNoMore", []landingqueue.Entry{entry("lead", ""), entry("late", "")}, []string{"lead"}, []string{"late"}, 4, "", false},
		{"RunWithAnOutcomeIsPassedOver", []landingqueue.Entry{entry("failed", landingqueue.OutcomeFailed), entry("late", "")}, []string{"lead"}, nil, 4, "late", true},
		{"DeadRunIsPassedOver", []landingqueue.Entry{entry("dead", ""), entry("late", "")}, []string{"lead"}, nil, 4, "late", true},
		{"FullBatchTakesNone", []landingqueue.Entry{entry("late", "")}, []string{"lead", "two"}, nil, 2, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			slug, joins := joiningRun(tt.entries, tt.members, tt.seen, tt.size, live)
			if slug != tt.wantSlug || joins != tt.wantJoin {
				t.Errorf("joiningRun() = %q, %t; want %q, %t", slug, joins, tt.wantSlug, tt.wantJoin)
			}
		})
	}
}

// TestLeaderTakesRun_LeavesTheRunToAHoldersGateThatJudgesOrCanStillTakeIt verifies when a run gates on its own.
// It leaves its gate to the lock holder when the holder's mark judges it or can still take a joining run.
func TestLeaderTakesRun_LeavesTheRunToAHoldersGateThatJudgesOrCanStillTakeIt(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	young := landingqueue.GateMark{Leader: "lead", Members: []string{"lead"}, TakesUntil: now.Add(time.Minute)}
	old := landingqueue.GateMark{Leader: "lead", Members: []string{"lead"}, TakesUntil: now}
	judging := landingqueue.GateMark{Leader: "lead", Members: []string{"lead", "me"}}
	tests := []struct {
		name   string
		mark   landingqueue.GateMark
		found  bool
		holder string
		want   bool
	}{
		{"YoungGateOfTheHolderTakesIt", young, true, "lead", true},
		{"GateOfTheHolderJudgingTheRunTakesIt", judging, true, "lead", true},
		{"GatePastItsTimeLeavesTheRunItsOwn", old, true, "lead", false},
		{"MarkOfAnotherRunLeavesTheRunItsOwn", young, true, "other", false},
		{"NoMarkLeavesTheRunItsOwn", landingqueue.GateMark{}, false, "lead", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := leaderTakesRun(tt.mark, tt.found, tt.holder, "me", now); got != tt.want {
				t.Errorf("leaderTakesRun(%+v, %t, %q, me) = %t; want %t", tt.mark, tt.found, tt.holder, got, tt.want)
			}
		})
	}
}
