// runs_test.go covers which circling actions a halt takes and which verbs a run's state refuses.
// It also covers which sessions count as asking.

package viewcli

import (
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/hubview"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestAskingSessions(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	at := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	session := func(strand string, name shuttleengine.SessionStateName, cause string) shuttleengine.RunSessionState {
		return shuttleengine.RunSessionState{StrandName: strand, State: shuttleengine.SessionState{Name: name, Cause: cause, Since: at}}
	}
	tests := []struct {
		name       string
		states     []shuttleengine.RunSessionState
		wantAsking []hubview.AskingSession
		wantLive   bool
	}{
		{
			"AQuestionAsksAndAnIdlePromptDoesNot",
			[]shuttleengine.RunSessionState{
				session("ly:orch", shuttleengine.SessionAsking, shuttleengine.SessionCauseAwaitingInput),
				session("ly:task:weaver", shuttleengine.SessionAsking, shuttleengine.SessionCauseAsk),
			},
			[]hubview.AskingSession{{Strand: "ly:task:weaver", Since: at}},
			true,
		},
		{
			"DeadSessionsAskNothingAndNoneLives",
			[]shuttleengine.RunSessionState{session("ly:orch", shuttleengine.SessionDead, "")},
			nil,
			false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			asking, live := askingSessions(tt.states)
			if !slices.Equal(asking, tt.wantAsking) || live != tt.wantLive {
				t.Errorf("askingSessions() = %+v, %v; want %+v, %v", asking, live, tt.wantAsking, tt.wantLive)
			}
		})
	}
}

func TestVerbRefusals(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const running = "goto moves only a halted run, and this run is running; pause it at a row first"
	tests := []struct {
		name                            string
		parked, childFound              bool
		child                           shedengine.State
		row                             string
		wantPause, wantGoto, wantDecide string
	}{
		{"Halted", false, true, shedengine.StateBlocked, "Code-Review", "", "", ""},
		{"Running", false, true, shedengine.StateRunning, "Code-Review", "", running, ""},
		{"ParkedReadsRunning", true, true, shedengine.StateRunning, "Code-Review", "", "", ""},
		{
			"DiscussionWriteRunning", false, true, shedengine.StateRunning, loomshed.NameDiscussionWrite,
			"", running, "Discussion-Write is running and owns the decision record",
		},
		{
			"GoalApprovalRunning", false, true, shedengine.StateRunning, loomshed.NameGoalApproval,
			"", running, "Goal-Approval is running and owns the decision record",
		},
		{"LoomRunDone", false, true, shedengine.StateDone, "Finalize", "", "goto never re-opens a finished run", ""},
		{
			"NoLoomRun", false, false, "", "",
			"the run has no loom run yet, so there is nothing to pause", "the run has no loom run yet, so goto has no row to move", "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pause, goTo, decide := verbRefusals(tt.parked, tt.childFound, shedengine.Status{State: tt.child, CurrentProducer: tt.row})
			if pause != tt.wantPause || goTo != tt.wantGoto || decide != tt.wantDecide {
				t.Errorf("verbRefusals(%s) = %q, %q, %q; want %q, %q, %q",
					tt.name, pause, goTo, decide, tt.wantPause, tt.wantGoto, tt.wantDecide)
			}
		})
	}
}

func TestCirclingActions(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	both := []string{"circling-continue", "circling-accept"}
	tests := []struct {
		name  string
		class stopclass.Class
		state shedengine.State
		row   string
		want  []string
	}{
		{"ReviewEscalation", stopclass.ClassReviewEscalation, shedengine.StateBlocked, "Code-Review", both},
		{"BudgetEscalation", stopclass.ClassBudgetEscalation, shedengine.StateBlocked, "Code-Review", both},
		{"BlockedAtFinalize", stopclass.ClassUnnamed, shedengine.StateBlocked, loomshed.NameFinalize, []string{"circling-accept"}},
		{"OperatorStepBlockedAtAReview", stopclass.ClassOperatorStep, shedengine.StateBlocked, "Code-Review", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := circlingActions(tt.class, shedengine.Status{State: tt.state, CurrentProducer: tt.row})
			if !slices.Equal(got, tt.want) {
				t.Errorf("circlingActions(%s, %s at %s) = %v; want %v", tt.class, tt.state, tt.row, got, tt.want)
			}
		})
	}
}
