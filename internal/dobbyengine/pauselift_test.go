// pauselift_test.go pins the pass the dobby gives a run handed back for a pause once that pause lifts,
// and the runs the lift leaves alone, over the fake runs of passes_test.go.

package dobbyengine

import (
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// coverRun makes a pause cover the harness's one run from the clock's current time.
func coverRun(h *passHarness) {
	h.fake.runs[0].Covered, h.fake.runs[0].PausedSince = true, h.clock.now()
}

// liftRun lifts every pause covering the harness's one run.
// It leaves HoldLiftedAt as it is, so a step that lifts a hold sets it itself.
func liftRun(h *passHarness) {
	h.fake.runs[0].Covered, h.fake.runs[0].PausedSince, h.fake.runs[0].PauseHold = false, time.Time{}, false
}

// failRun leaves the harness's one run failed at Land on a pause refusal, with a history entry recorded now.
func failRun(h *passHarness) {
	haltRun(h, runStateFailed)
	h.fake.runs[0].PauseRefusal = true
}

// haltRun leaves the harness's one run stopped in state at Land with no pause refusal, a history entry recorded now.
// Its verdict acts, so only the hand-back rule can leave it stopped.
func haltRun(h *passHarness, state string) {
	run := &h.fake.runs[0]
	run.State, run.Run, run.Producer, run.HistoryLen, run.StoppedAt = state, runfsm.Halted, "Land", 4, h.clock.now()
	run.Verdict, run.PauseRefusal = actVerdict, false
}

// shedPauseRun leaves the harness's one run paused by its shed at Land, with a history entry recorded now.
func shedPauseRun(h *passHarness) {
	run := &h.fake.runs[0]
	run.State, run.Run, run.Producer, run.HistoryLen, run.StoppedAt = runStatePaused, runfsm.Paused, "Land", 4, h.clock.now()
	run.Verdict = waitVerdict(runfsm.ReasonPaused)
}

// restartDobby drops the harness daemon's in-process memory and owes the start's passes.
// A restarted dobby starts with none of that memory.
func restartDobby(h *passHarness) {
	h.d.wasCovered, h.d.liftPending, h.d.childSeen = map[string]bool{}, map[string]bool{}, map[string]time.Time{}
	h.d.owesAll = true
}

func TestDrivePasses_PauseLiftResumesTheHandBack(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// handBack leaves the run covered and stopped at its hand-back, the run's one earlier pass exited.
		handBack func(h *passHarness)
	}{
		{"FailedWhileCovered", func(h *passHarness) {
			h.tick(true)
			coverRun(h)
			h.tick(false)
			failRun(h)
			h.tick(false)
		}},
		{"BlockedOnAPauseRefusalWhileCovered", func(h *passHarness) {
			h.tick(true)
			coverRun(h)
			h.tick(false)
			haltRun(h, runStateBlocked)
			h.fake.runs[0].PauseRefusal = true
			h.tick(false)
		}},
		{"ShedPausedWhileCovered", func(h *passHarness) {
			h.tick(true)
			coverRun(h)
			h.tick(false)
			shedPauseRun(h)
			h.tick(false)
		}},
		{"StoppedAfterThePauseBeganBeforeTheDobbySawIt", func(h *passHarness) {
			h.tick(true)
			coverRun(h)
			failRun(h)
			h.tick(false)
		}},
		{"RestartedDobbyAfterTheHandBack", func(h *passHarness) {
			h.tick(true)
			coverRun(h)
			h.tick(false)
			failRun(h)
			h.tick(false)
			restartDobby(h)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPassHarness(t, runningRun("task"))
			tt.handBack(h)
			if got := len(h.fake.spawnsOf("task")); got != 1 {
				t.Fatalf("passes before the lift = %d; want only the first probe tick's", got)
			}

			// The child's driver has not parked, so the lift's pass stays in flight and the run stays at its hand-back.
			h.fake.hold = true
			liftRun(h)
			h.tick(false)
			spawned := h.fake.spawnsOf("task")
			if len(spawned) != 2 || spawned[1].continuePass {
				t.Fatalf("passes after the lift = %+v; want a full pass at the lift", spawned)
			}
			if episode := h.state().Pause; episode == nil || !episode.Lifted || episode.HandBack == nil {
				t.Fatalf("pause episode after the lift = %+v; want a lifted one holding the hand-back", episode)
			}

			h.fake.open["task"] <- PassExit{}
			h.fake.hold = false
			h.tick(false)
			if got := len(h.fake.spawnsOf("task")); got != 2 {
				t.Fatalf("passes on a tick with no trigger after the lift's pass exited = %d; want still 2", got)
			}
			h.tick(true)
			spawned = h.fake.spawnsOf("task")
			if len(spawned) != 3 || spawned[2].continuePass {
				t.Fatalf("passes after the next probe tick = %+v; want the lift's resume again as a full pass", spawned)
			}

			h.fake.runs[0] = runningRun("task")
			h.tick(true)
			if episode := h.state().Pause; episode != nil {
				t.Errorf("pause episode once the run runs again = %+v; want none", episode)
			}
		})
	}

	// Batten's child start passes `--no-wait`, which TestChildStartArgs_DoNotWaitForThePark pins.
	// Where batten retries a driver that has not parked, the lift's pass exits 0 with the run still running at Run-Shed.
	// This pins the dobby's side of such a pass.
	t.Run("ALiftPassThatLeavesTheRunRunningHandsItToNormalDriving", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t, runningRun("task"))
		h.tick(true)
		coverRun(h)
		h.tick(false)
		failRun(h)
		h.tick(false)
		liftRun(h)
		h.tick(false)
		h.fake.runs[0] = runningRun("task")
		h.tick(false)
		if episode := h.state().Pause; episode != nil {
			t.Fatalf("pause episode once the lift's pass left the run running = %+v; want none", episode)
		}
		spawned := h.fake.spawnsOf("task")
		if len(spawned) != 3 || !spawned[2].continuePass {
			t.Fatalf("passes = %+v; want a continue pass on the tick that read the exit of the lift's full pass", spawned)
		}

		h.tick(true)

		spawned = h.fake.spawnsOf("task")
		if len(spawned) != 4 || !spawned[3].continuePass {
			t.Fatalf("passes = %+v; want the next probe tick's continue pass", spawned)
		}
	})
}

func TestDrivePasses_PauseLiftLeavesAlone(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// steps take the run through a pause and its lift, a probe tick after each step.
		steps []func(h *passHarness)
	}{
		{"ARunHaltedBeforeThePauseCoveredIt", []func(h *passHarness){
			func(h *passHarness) { failRun(h) },
			coverRun,
			liftRun,
		}},
		{"AFailureThePauseDidNotCause", []func(h *passHarness){
			coverRun,
			func(h *passHarness) { haltRun(h, runStateFailed) },
			liftRun,
		}},
		{"ABlockThePauseDidNotCause", []func(h *passHarness){
			coverRun,
			func(h *passHarness) { haltRun(h, runStateBlocked) },
			liftRun,
		}},
		{"AFailureThePauseDidNotCauseBeforeTheDobbySawThePause", []func(h *passHarness){
			func(h *passHarness) { coverRun(h); haltRun(h, runStateFailed) },
			liftRun,
		}},
		{"AnAwaitingHandOffWhileCovered", []func(h *passHarness){
			coverRun,
			func(h *passHarness) { haltRun(h, runStateAwaiting) },
			liftRun,
		}},
		{"ACancelledRunWhileCovered", []func(h *passHarness){
			coverRun,
			func(h *passHarness) { haltRun(h, "cancelled") },
			liftRun,
		}},
		// A state record can hold a hand-back the rule refuses, written before the rule held.
		{"AStoredHandBackThePauseDoesNotHandBack", []func(h *passHarness){
			coverRun,
			func(h *passHarness) { haltRun(h, runStateAwaiting) },
			func(h *passHarness) {
				err := UpdateState(h.d.geom.StatePath, func(s *State) error {
					rs := s.Runs["task"]
					rs.Pause.HandBack = stopOf(h.fake.runs[0])
					s.Runs["task"] = rs
					return nil
				})
				if err != nil {
					h.t.Fatalf("UpdateState() = %v; want nil", err)
				}
				liftRun(h)
			},
		}},
		{"ARunAnotherPauseStillCovers", []func(h *passHarness){
			coverRun,
			failRun,
			func(h *passHarness) { h.fake.runs[0].PausedSince = h.clock.now() },
		}},
		{"ARunThatMovedOnAtTheLift", []func(h *passHarness){
			coverRun,
			failRun,
			func(h *passHarness) {
				liftRun(h)
				h.fake.runs[0].Producer, h.fake.runs[0].HistoryLen = "Worktree-Teardown", 5
			},
		}},
		{"ARunUnderAHold", []func(h *passHarness){
			func(h *passHarness) { coverRun(h); h.fake.runs[0].PauseHold = true },
			failRun,
			liftRun,
		}},
		{"ARunWhosePauseBecameAHoldAfterTheHandBack", []func(h *passHarness){
			coverRun,
			failRun,
			func(h *passHarness) { h.fake.runs[0].PauseHold = true },
			liftRun,
		}},
		{"ARunAPauseIntentStillHolds", []func(h *passHarness){
			coverRun,
			shedPauseRun,
			func(h *passHarness) {
				liftRun(h)
				h.fake.runs[0].Verdict.PausedByIntent = true
			},
		}},
		{"ARunWhoseHoldWasSetAndLiftedBetweenTwoTicks", []func(h *passHarness){
			coverRun,
			failRun,
			func(h *passHarness) {
				liftRun(h)
				h.fake.runs[0].HoldLiftedAt = h.clock.now()
			},
		}},
		{"ARunWhoseWorkReachedItsParent", []func(h *passHarness){
			coverRun,
			shedPauseRun,
			func(h *passHarness) {
				liftRun(h)
				h.fake.runs[0].ReachedParent = true
			},
		}},
		{"ARunACancelIsUnderWayFor", []func(h *passHarness){
			coverRun,
			failRun,
			func(h *passHarness) {
				liftRun(h)
				h.fake.runs[0].CancelMarker = true
			},
		}},
		{"ARunWhoseDriverLockIsHeld", []func(h *passHarness){
			coverRun,
			failRun,
			func(h *passHarness) {
				liftRun(h)
				h.fake.runs[0].DriverLockHeld = true
			},
		}},
		{"ARunWhoseVerdictWaitsOnSomethingElse", []func(h *passHarness){
			coverRun,
			failRun,
			func(h *passHarness) {
				liftRun(h)
				h.fake.runs[0].Verdict = waitVerdict(runfsm.ReasonHeld)
			},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPassHarness(t, runningRun("task"))
			h.tick(true)
			before := len(h.fake.spawnsOf("task"))
			for _, step := range tt.steps {
				step(h)
				h.tick(true)
			}
			h.tick(true)
			if got := h.fake.spawnsOf("task"); len(got) != before {
				t.Errorf("passes = %+v; want none after the first probe tick's %d", got, before)
			}
		})
	}
}

// A done run leaves the listing's state record on its own unless a pass of it is in flight,
// so the drop is pinned on the episode itself.
func TestNextPauseEpisode_DropsTheEpisodeOfADoneRun(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	previous := &PauseEpisode{HandBack: &RunStop{State: "failed", Producer: "Land", HistoryLen: 4}}

	got := nextPauseEpisode(previous, RunView{Slug: "task", State: runStateDone, Covered: true})

	if got != nil {
		t.Errorf("nextPauseEpisode() of a done run = %+v; want none", got)
	}
}

func TestNextPauseEpisode_KeepsAnUnresumedHandBackAcrossANewPause(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	pausedAt := time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)
	handBack := &RunStop{State: "failed", Producer: "Land", HistoryLen: 4}
	lifted := &PauseEpisode{HandBack: handBack, Lifted: true}
	run := RunView{
		Slug: "task", State: "failed", Producer: "Land", HistoryLen: 4, PauseRefusal: true, Covered: true,
		PausedSince: pausedAt.Add(time.Hour), StoppedAt: pausedAt,
	}

	got := nextPauseEpisode(lifted, run)

	if got == nil || got.Lifted || !sameStop(got.HandBack, handBack) || !sameStop(got.Before, handBack) {
		t.Errorf("nextPauseEpisode() = %+v; want a covered episode keeping the hand-back %+v", got, handBack)
	}
	if after := nextPauseEpisode(got, RunView{Slug: "task", State: "failed", Producer: "Land", HistoryLen: 4, PauseRefusal: true}); after == nil || !after.Lifted {
		t.Errorf("nextPauseEpisode() after the second lift = %+v; want a lifted episode owing the resume", after)
	}
}
