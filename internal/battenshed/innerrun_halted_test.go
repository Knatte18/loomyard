// innerrun_halted_test.go covers the inner-run watch's halted arm:
// the binary and resume re-steps, and the record a quiet halt is read from.

package battenshed

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestInnerRun_BinaryChangeRestepsADriverlessGoChild(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("OnceAndSurvivesARestart", func(t *testing.T) {
		t.Parallel()
		h := newRestepHarness(t)

		h.call(6)
		if h.spawns != 1 {
			t.Fatalf("spawns = %d; want 1 across the due checks of one episode", h.spawns)
		}
		if got, want := h.marker(), restepStopKey(h.status)+"\nbuild-1\n"; got != want {
			t.Errorf("marker = %q; want %q", got, want)
		}

		h.call(6)
		if h.spawns != 1 {
			t.Errorf("spawns = %d after a fresh producer over the same scratch directory; want still 1", h.spawns)
		}

		h.build = "build-2"
		h.call(6)
		if h.spawns != 2 {
			t.Errorf("spawns = %d after a newer build; want 2", h.spawns)
		}
	})

	t.Run("ARefusedSpawnWritesNoMarkerAndIsRetried", func(t *testing.T) {
		t.Parallel()
		h := newRestepHarness(t)
		h.spawnErrs = []error{fmt.Errorf("%w: not parked", ErrChildNotParked)}

		h.call(2)
		if h.spawns != 1 || h.marker() != "" {
			t.Fatalf("after a refused spawn: spawns = %d, marker = %q; want 1 and none", h.spawns, h.marker())
		}
		h.call(6)
		if h.spawns != 2 || h.marker() == "" {
			t.Errorf("after the retry: spawns = %d, marker = %q; want 2 and a marker", h.spawns, h.marker())
		}
	})

	tests := []struct {
		name       string
		configure  func(h *restepHarness)
		wantSpawns int
	}{
		{name: "FailedChildQualifies", configure: func(h *restepHarness) { h.status.State = shedengine.StateFailed }, wantSpawns: 1},
		{name: "PausedChildDoesNot", configure: func(h *restepHarness) { h.status.State = shedengine.StatePaused }},
		{name: "HeldRunLockDoesNot", configure: func(h *restepHarness) { h.runLock = true }},
		{name: "HeldDriverLockDoesNot", configure: func(h *restepHarness) { h.driverLock = true }},
		{name: "DirtyTreeDoesNot", configure: func(h *restepHarness) { h.dirty = []string{"src/a.go"} }},
		{name: "NewUntrackedFileDoesNot", configure: func(h *restepHarness) { h.dirty = []string{"notes.txt"} }},
		{name: "UnchangedBuildDoesNot", configure: func(h *restepHarness) { h.changed = false }},
		{name: "HandBackHaltDoesNot", configure: func(h *restepHarness) { h.handBack = func(shedengine.Status) bool { return true } }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newRestepHarness(t)
			tt.configure(h)

			h.call(6)

			if h.spawns != tt.wantSpawns {
				t.Errorf("spawns = %d; want %d", h.spawns, tt.wantSpawns)
			}
		})
	}

	t.Run("TheCheckBacksOffFromTheProbeUpToTheCeiling", func(t *testing.T) {
		t.Parallel()
		h := newRestepHarness(t)
		h.changed = false
		h.probe, h.poll = time.Minute, time.Minute

		h.call(62)

		want := []time.Duration{0, 1, 3, 7, 15, 31, 61}
		for i := range want {
			want[i] *= time.Minute
		}
		if !slices.Equal(h.buildReads, want) {
			t.Errorf("build reads at %v; want %v: the probe, then twice it, up to the ceiling", h.buildReads, want)
		}
	})
}

// resumeStopError is the error a dead loop's stop writes when lym ended the loop for the run's next driver.
const resumeStopError = "shedverbs: step B interrupted (loop-ended-by-lym-for-resume); way forward: lym ended the loop for the run's next driver, which re-steps it; re-run lym loom step run-1 --until-stop only when no driver does"

// configureResumeStop makes the harness's child a failed resume stop on an unchanged build.
// Only the resume re-step then spawns.
func configureResumeStop(h *restepHarness) {
	h.status.State, h.status.Error, h.changed = shedengine.StateFailed, resumeStopError, false
	h.resumeStop = func(status shedengine.Status) bool { return status.Error == resumeStopError }
}

func TestInnerRun_ResumeStopRestepsAFailedChild(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("OncePerStopAndAcrossARestart", func(t *testing.T) {
		t.Parallel()
		h := newRestepHarness(t)
		configureResumeStop(h)
		// Unlike call, passes never show the child running.
		passes := func() {
			for range 6 {
				if outcome, ptr, err := h.producer().Call(context.Background()); err != nil || outcome != shedengine.Yield {
					t.Fatalf("pass = %v %+v %v; want a Yield", outcome, ptr, err)
				}
				h.clock.Sleep(context.Background(), h.poll)
			}
		}

		passes()
		if h.spawns != 1 {
			t.Fatalf("spawns = %d; want 1 across the passes over one stop", h.spawns)
		}
		// The next stop writes the status file again at the same state, row and history length.
		h.clock.bumpStatus()
		passes()
		if h.spawns != 2 {
			t.Errorf("spawns = %d after a second stop at the same halt; want 2", h.spawns)
		}
	})

	refusals := []struct {
		name    string
		refusal error
		// wantAt is when the spawns happen, in seconds, at a probe of one second.
		wantAt []time.Duration
	}{
		{name: "AFailedSpawnIsRetriedUpToTheCap", refusal: errors.New("bootstrap failed"), wantAt: []time.Duration{0, 1, 3, 7, 15}},
		{name: "ADriverNotYetParkedIsRetriedPastTheCap", refusal: ErrChildNotParked, wantAt: []time.Duration{0, 1, 3, 7, 15, 31}},
	}
	for _, tt := range refusals {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newRestepHarness(t)
			configureResumeStop(h)
			h.probe = time.Second
			for range resumeRestepAttemptCap + 1 {
				h.spawnErrs = append(h.spawnErrs, tt.refusal)
			}

			h.call(40)

			want := slices.Clone(tt.wantAt)
			for i := range want {
				want[i] *= time.Second
			}
			if !slices.Equal(h.spawnAt, want) {
				t.Errorf("spawns at %v; want %v", h.spawnAt, want)
			}
		})
	}

	tests := []struct {
		name      string
		configure func(h *restepHarness)
	}{
		{name: "UnwiredCheckDoesNot", configure: func(h *restepHarness) { h.resumeStop = nil }},
		{name: "AnotherFailureDoesNot", configure: func(h *restepHarness) {
			h.status.Error = "shedverbs: step B interrupted (loop-ended-by-lym); way forward: x"
		}},
		{name: "BlockedChildDoesNot", configure: func(h *restepHarness) { h.status.State = shedengine.StateBlocked }},
		{name: "HeldRunLockDoesNot", configure: func(h *restepHarness) { h.runLock = true }},
		{name: "HeldDriverLockDoesNot", configure: func(h *restepHarness) { h.driverLock = true }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newRestepHarness(t)
			configureResumeStop(h)
			tt.configure(h)

			h.call(6)

			if h.spawns != 0 {
				t.Errorf("spawns = %d; want none", h.spawns)
			}
		})
	}
}

// TestHaltQuiet_ReadsWhetherAHaltsPassHasWorkBeforeItsReStep runs passes over a blocked child with a new producer each.
// It then reads the record they leave as a reader outside the row does.
// A halt is quiet once a pass saw it and sent its notice.
// It stays quiet until its binary or resume re-step is due or a failed resume stop is written again.
func TestHaltQuiet_ReadsWhetherAHaltsPassHasWorkBeforeItsReStep(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		handBack bool
		unsent   bool
		// refusedResume makes the child a failed resume stop whose re-step spawn is refused.
		refusedResume bool
		passes        int
		// after is how long after the last pass the record is read.
		after time.Duration
		// rewritten reads the record against a status file written again since the last pass.
		rewritten bool
		// read changes the child status the record is read against.
		read func(status *shedengine.Status)
		want bool
	}{
		{name: "ASpentHaltBeforeItsReStepIsQuiet", passes: 1, want: true},
		{name: "AHaltWhoseReStepIsDueIsNot", passes: 1, after: 2 * time.Second},
		{name: "AHandBackHaltHasNoReStepToWaitFor", handBack: true, passes: 1, after: time.Hour, want: true},
		{name: "AnUnsentNoticeIsNot", unsent: true, passes: 1},
		{name: "ALongerHistoryIsANewHalt", passes: 1, read: func(s *shedengine.Status) { s.History = append(s.History, shedengine.HistoryEntry{}) }},
		{name: "AChildBackRunningIsNot", passes: 1, read: func(s *shedengine.Status) { s.State = shedengine.StateRunning }},
		{name: "ARefusedResumeReStepNotYetDueIsQuiet", handBack: true, refusedResume: true, passes: 1, want: true},
		{name: "ARefusedResumeReStepDueIsNot", handBack: true, refusedResume: true, passes: 1, after: 2 * time.Second},
		{name: "AResumeStopWrittenAgainIsNot", handBack: true, refusedResume: true, passes: 1, rewritten: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newRestepHarness(t)
			if tt.refusedResume {
				configureResumeStop(h)
				h.spawnErrs = []error{fmt.Errorf("%w: not parked", ErrChildNotParked)}
			}
			h.changed = false
			if tt.handBack {
				h.handBack = func(shedengine.Status) bool { return true }
			}
			h.producer()
			h.deps.PairDir = func() (string, error) { return "/wt/task", nil }
			h.deps.Notify = func(context.Context, string) (bool, error) { return !tt.unsent, nil }
			for pass := range tt.passes {
				if pass > 0 {
					h.clock.Sleep(context.Background(), h.poll)
				}
				if outcome, ptr, err := h.producer().Call(context.Background()); err != nil || outcome != shedengine.Yield {
					t.Fatalf("pass %d = %v %+v %v; want a Yield", pass, outcome, ptr, err)
				}
			}
			child := h.status
			child.History = slices.Clone(h.status.History)
			if tt.read != nil {
				tt.read(&child)
			}

			if tt.rewritten {
				h.clock.bumpStatus()
			}
			info, err := os.Stat(h.clock.statusPath)
			if err != nil {
				t.Fatal(err)
			}

			got, err := HaltQuiet(h.scratchDir, "innerrun", child, info.ModTime(), h.clock.Now().Add(tt.after))

			if err != nil || got != tt.want {
				t.Errorf("HaltQuiet() = %v, %v; want %v, nil", got, err, tt.want)
			}
		})
	}
}
