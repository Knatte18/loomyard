// startrules_test.go pins the rules behind the start step:
// the start condition, first-pass outcome, admission, holds, backoff and fast lane.

package dobbyengine

import (
	"slices"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestStartRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("readyToStart", func(t *testing.T) {
		t.Parallel()
		draft := "draft"
		empty := ""
		ready := TaskView{Slug: "task", Kind: "task", Status: &empty, Parent: "prime"}

		tests := []struct {
			name    string
			mutate  func(*TaskView)
			covered bool
			want    bool
		}{
			{"EmptyStatusWithDoneDependenciesStarts", nil, false, true},
			{"AbsentStatusStarts", func(task *TaskView) { task.Status = nil }, false, true},
			{"DraftDoesNotStart", func(task *TaskView) { task.Status = &draft }, false, false},
			{"OpenDependencyDoesNotStart", func(task *TaskView) { task.PendingDependencies = []string{"dep"} }, false, false},
			{"CoveringPauseDoesNotStart", nil, true, false},
			{"OwnedElsewhereDoesNotStart", func(task *TaskView) { task.OwnedElsewhere = true }, false, false},
			{"AStartRefusalDoesNotStart", func(task *TaskView) { task.StartRefusal = "already completed" }, false, false},
			{"AnAdoptHoldDoesNotStart", func(task *TaskView) { task.HeldBy = "oslo" }, false, false},
			{"AParkDoesNotStart", func(task *TaskView) { task.Parked = "waits for a kernel" }, false, false},
			{"AReachedBudgetDoesNotStart", func(task *TaskView) {
				task.BudgetReached = []boardengine.ReachedLimit{{Name: "runs", Used: 3, Limit: 3}}
			}, false, false},
			{"AGoalThatWaitsForTheOperatorDoesNotStart", func(task *TaskView) {
				task.OperatorSteps = []boardengine.OperatorStep{{Slug: "login"}}
			}, false, false},
			{"AnotherBeamsTaskDoesNotStart", func(task *TaskView) { task.Parent = "other-beam" }, false, false},
			{"AProjectDoesNotStart", func(task *TaskView) { task.Kind = "project" }, false, false},
		}
		for _, tt := range tests {
			task := ready
			if tt.mutate != nil {
				tt.mutate(&task)
			}
			if got := readyToStart(task, "prime", tt.covered); got != tt.want {
				t.Errorf("%s: readyToStart() = %v; want %v", tt.name, got, tt.want)
			}
		}
	})

	t.Run("nextStartTry", func(t *testing.T) {
		t.Parallel()
		now := time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)
		probe := 10 * time.Second

		first := nextStartTry(StartState{}, now, probe)
		second := nextStartTry(first, now, probe)
		capped := nextStartTry(StartState{Interval: 40 * time.Minute}, now, probe)
		if first.Interval != probe || !first.NextTry.Equal(now.Add(probe)) {
			t.Errorf("first retry = %+v; want one probe interval", first)
		}
		if second.Interval != 2*probe {
			t.Errorf("second retry interval = %v; want twice the probe interval", second.Interval)
		}
		if capped.Interval != time.Hour {
			t.Errorf("capped retry interval = %v; want an hour", capped.Interval)
		}
	})

	t.Run("firstPassOutcome", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name  string
			facts firstPassFacts
			want  passOutcome
		}{
			{"Claimed", firstPassFacts{claimed: true, exitCode: 1}, passClaimed},
			{"Covered", firstPassFacts{exitCode: PassExitCovered}, passCovered},
			{"DriverLive", firstPassFacts{exitCode: PassExitDriverLive}, passDriverLive},
			{"OriginWait", firstPassFacts{exitCode: PassExitOriginWait}, passOriginWait},
			{"BoardPushDeferred", firstPassFacts{exitCode: PassExitBoardPushDeferred}, passBoardPushDeferred},
			{"Success", firstPassFacts{}, passSucceeded},
			{"OwnedElsewhereIsRefused", firstPassFacts{exitCode: PassExitOwnedElsewhere}, passRefused},
		}
		for _, tt := range tests {
			if got := firstPassOutcome(tt.facts); got != tt.want {
				t.Errorf("%s: firstPassOutcome(%+v) = %d; want %d", tt.name, tt.facts, got, tt.want)
			}
		}
	})

	t.Run("admissionOf", func(t *testing.T) {
		t.Parallel()
		refusal := StartAdmission{Account: "A [1]", Forecast: "5h 82%", Reason: "no room"}
		recorded := AccountWait{Account: "A [1]", Forecast: "5h 82%", Reason: "no room"}
		older := AccountWait{Account: "A [1]", Forecast: "5h 70%", Reason: "no room"}

		tests := []struct {
			name    string
			answer  StartAdmission
			failed  bool
			attempt StartState
			want    admission
		}{
			{"Admitted", StartAdmission{Admitted: true}, false, StartState{}, admission{admit: true}},
			{"AdmittedAfterAWait", StartAdmission{Admitted: true}, false, StartState{AccountWait: &recorded}, admission{admit: true, clearWait: true}},
			{"RefusedNew", refusal, false, StartState{}, admission{wait: &recorded, logWait: true}},
			{"RefusedUnchanged", refusal, false, StartState{AccountWait: &recorded}, admission{}},
			{"RefusedChanged", refusal, false, StartState{AccountWait: &older}, admission{wait: &recorded}},
			{"Error", StartAdmission{}, true, StartState{}, admission{backoff: true}},
		}
		for _, tt := range tests {
			got := admissionOf(tt.answer, tt.failed, tt.attempt)
			if diff := cmp.Diff(tt.want, got, cmp.AllowUnexported(admission{})); diff != "" {
				t.Errorf("%s: admissionOf() mismatch (-want +got):\n%s", tt.name, diff)
			}
		}
	})

	t.Run("holdTransition", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name                string
			held, wasHeld       bool
			wantOpens, wantEnds bool
		}{
			{"Opens", true, false, true, false},
			{"Holds", true, true, false, false},
			{"Ends", false, true, false, true},
			{"StaysClear", false, false, false, false},
		}
		for _, tt := range tests {
			opens, ends := holdTransition(tt.held, tt.wasHeld)
			if opens != tt.wantOpens || ends != tt.wantEnds {
				t.Errorf("%s: holdTransition() = %v, %v; want %v, %v", tt.name, opens, ends, tt.wantOpens, tt.wantEnds)
			}
		}
	})

	t.Run("backoffWaits", func(t *testing.T) {
		t.Parallel()
		now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
		later := now.Add(time.Minute)

		tests := []struct {
			name                string
			attempt             StartState
			wantReset, wantWait bool
		}{
			{"NoRecord", StartState{}, false, false},
			{"BackoffRunning", StartState{EntryFingerprint: "v1", NextTry: later}, false, true},
			{"BackoffRunOut", StartState{EntryFingerprint: "v1", NextTry: now}, false, false},
			{"EntryChanged", StartState{EntryFingerprint: "v0", NextTry: later}, true, false},
			{"NoFingerprintIsNotReset", StartState{NextTry: later}, false, true},
		}
		for _, tt := range tests {
			reset, wait := backoffWaits(tt.attempt, "v1", now)
			if reset != tt.wantReset || wait != tt.wantWait {
				t.Errorf("%s: backoffWaits() = %v, %v; want %v, %v", tt.name, reset, wait, tt.wantReset, tt.wantWait)
			}
		}
	})

	t.Run("fastLaneOrder", func(t *testing.T) {
		t.Parallel()
		blocked := memberTask("blocked", "p1")
		blocked.PendingDependencies = []string{"dep"}
		elsewhere := memberTask("elsewhere", "p1")
		elsewhere.Parent = "other-beam"

		tests := []struct {
			name      string
			tasks     []TaskView
			lanes     []string
			want      []string
			wantFirst int
		}{
			{"NoLaneKeepsQueueOrder", []TaskView{readyTask("a"), memberTask("l1", "p1")}, nil, []string{"a", "l1"}, 0},
			{
				"ReadyLaneTasksLeadInQueueOrder",
				[]TaskView{readyTask("a"), memberTask("l2", "p2"), memberTask("l1", "p1")},
				[]string{"p1", "p2"},
				[]string{"l2", "l1", "a", "l2", "l1"},
				2,
			},
			{
				"ATaskNotReadyHereKeepsItsPlaceOnly",
				[]TaskView{readyTask("a"), blocked, elsewhere},
				[]string{"p1"},
				[]string{"a", "blocked", "elsewhere"},
				0,
			},
		}
		for _, tt := range tests {
			ordered, first := fastLaneOrder(tt.tasks, tt.lanes, "prime")
			var got []string
			for _, task := range ordered {
				got = append(got, task.Slug)
			}
			if !slices.Equal(got, tt.want) || first != tt.wantFirst {
				t.Errorf("%s: fastLaneOrder() = %v, %d; want %v, %d", tt.name, got, first, tt.want, tt.wantFirst)
			}
		}
	})
}
