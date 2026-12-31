// parked_test.go pins the dobby's handling of a parked run:
// its slot, its close while a dependency is pending, its resume ahead of new starts and the resume cap.
// It also pins which paused runs a started dobby gives their session back.

package dobbyengine

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// parkRow is the row the parked runs of these tests wait at.
const parkRow = "Dependency-Await"

// parkedRun returns a run judged parked at parkRow, whose verdict waits on the park alone.
// pending says whether a dependency of its entry is pending.
func parkedRun(slug string, pending bool) RunView {
	return RunView{
		Slug: slug, State: runStateRunning, Run: runfsm.Parked, Producer: producerRunShed,
		Verdict:           runfsm.Verdict{Answer: runfsm.AnswerWait, Reason: runfsm.ReasonParked, State: runfsm.Parked, ParkedAt: parkRow},
		DependencyPending: pending,
	}
}

func TestParkedRuns(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("a parked run with a dependency pending takes no slot, gets no pass or notice, is closed once and drops its park memory once unparked", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t, parkedRun("p", true))
		park := withParkSeams(h)
		h.fake.maxRuns = 1
		h.fake.tasks = []TaskView{readyTask("a")}
		// The released task's first pass stays in flight, so the second tick does not start it again.
		h.fake.hold = true
		h.d.owesAll = true

		h.tick(true)
		h.tick(true)

		if got := h.fake.spawnsOf("p"); len(got) != 0 {
			t.Errorf("passes of the parked run = %+v; want none", got)
		}
		if got := h.fake.spawnsOf("a"); len(got) != 1 {
			t.Errorf("first passes of the released task = %d; want 1, since the parked run takes no slot", len(got))
		}
		if !slices.Equal(park.closed, []string{"p"}) || len(park.resumed) != 0 {
			t.Errorf("closes %q, resumes %q; want the one close and no resume", park.closed, park.resumed)
		}
		if slices.Contains(park.childReads, "p") || len(park.posted) != 0 {
			t.Errorf("run notice reads %q, posts %q; want the parked run read for no notice", park.childReads, park.posted)
		}
		if got := h.stateOf("p").Park; got != (ParkState{Closed: true}) {
			t.Errorf("park memory = %+v; want the close recorded", got)
		}

		h.fake.runs[0] = runningRun("p")
		h.tick(true)

		if got := h.stateOf("p").Park; got != (ParkState{}) {
			t.Errorf("park memory after the run is read unparked = %+v; want none", got)
		}
	})

	t.Run("a parked run read unparked before its mark's commit is driven and never closed", func(t *testing.T) {
		t.Parallel()
		run := runningRun("p")
		run.DependencyPending = true
		h := newPassHarness(t, run)
		park := withParkSeams(h)

		h.tick(true)

		if len(h.fake.spawnsOf("p")) != 1 || len(park.closed) != 0 || len(park.resumed) != 0 {
			t.Errorf("passes %+v, closes %q, resumes %q; want the run driven and no close or resume", h.fake.spawned, park.closed, park.resumed)
		}
	})

	t.Run("no close goes while a driver lock of the run is held, and a failed close is tried again", func(t *testing.T) {
		t.Parallel()
		locked := parkedRun("p", true)
		locked.DriverLockHeld = true
		h := newPassHarness(t, locked)
		park := withParkSeams(h)
		park.closeErrs = []error{errors.New("tmux refused")}

		h.tick(true)
		if len(park.closed) != 0 {
			t.Fatalf("closes with the driver lock held = %q; want none", park.closed)
		}
		h.fake.runs[0].DriverLockHeld, h.fake.runs[0].ChildDriverLockHeld = false, true
		h.tick(true)
		if len(park.closed) != 0 {
			t.Fatalf("closes with the child driver lock held = %q; want none", park.closed)
		}
		h.fake.runs[0].ChildDriverLockHeld = false
		h.tick(true)
		h.tick(true)
		h.tick(true)
		if !slices.Equal(park.closed, []string{"p", "p"}) || !h.stateOf("p").Park.Closed {
			t.Errorf("closes = %q, park memory %+v; want the failed close and its retry, then none", park.closed, h.stateOf("p").Park)
		}
	})

	t.Run("no close goes while a resume pass of the run is in flight or a cancel is under way", func(t *testing.T) {
		t.Parallel()
		cancelling := parkedRun("c", true)
		cancelling.CancelMarker = true
		h := newPassHarness(t, parkedRun("p", false), cancelling)
		park := withParkSeams(h)
		park.hold = true

		h.tick(true)
		h.fake.runs[0] = parkedRun("p", true)
		h.tick(true)

		if !slices.Equal(park.resumed, []string{"p"}) || len(park.closed) != 0 {
			t.Errorf("resumes %q, closes %q; want the one resume and no close", park.resumed, park.closed)
		}
	})

	t.Run("a resume pass that fails to spawn is a failing pass and does not count toward the cap", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t, parkedRun("p", false))
		withParkSeams(h)
		h.d.deps.ResumePass = func(string) (<-chan PassExit, error) { return nil, errors.New("spawn refused") }

		h.tick(true)

		if got := h.stateOf("p"); got.FailingPassCount != 1 || got.Park != (ParkState{}) {
			t.Errorf("failing passes %d, park memory %+v; want one failing pass and no resume counted", got.FailingPassCount, got.Park)
		}
	})

	t.Run("a parked run with nothing pending resumes before a released task starts", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t, parkedRun("p", false))
		park := withParkSeams(h)
		park.hold = true
		h.fake.maxRuns = 1
		h.fake.tasks = []TaskView{readyTask("a")}

		h.tick(true)

		if !slices.Equal(park.resumed, []string{"p"}) || len(h.fake.spawnsOf("a")) != 0 || len(park.closed) != 0 {
			t.Errorf("resumes %q, first passes of the task %d, closes %q; want the resume alone", park.resumed, len(h.fake.spawnsOf("a")), park.closed)
		}
	})

	t.Run("a parked run is not resumed while anything but the park holds it or the catch-up is owed", func(t *testing.T) {
		t.Parallel()
		heldElsewhere := parkedRun("held", false)
		heldElsewhere.Verdict.Reason = runfsm.ReasonHeld
		cancelling := parkedRun("cancelling", false)
		cancelling.CancelMarker = true
		h := newPassHarness(t, parkedRun("pending", true), parkedRun("paused", false), heldElsewhere, cancelling, parkedRun("away", false))
		park := withParkSeams(h)
		h.fake.covers["paused"] = true
		if err := UpdateState(h.d.geom.StatePath, func(s *State) error {
			s.Runs = map[string]RunState{"away": {OwnedElsewhere: true}}
			return nil
		}); err != nil {
			t.Fatalf("UpdateState() = %v; want nil", err)
		}

		h.tick(true)
		// A pass exit earlier in a tick can leave the catch-up owed by the time the resume step runs.
		h.d.catchUpOwed = true
		h.d.runs = []RunView{parkedRun("free", false)}
		if err := h.d.resumeParkedRuns(context.Background(), h.clock.now()); err != nil {
			t.Fatalf("resumeParkedRuns() = %v; want nil", err)
		}

		if len(park.resumed) != 0 {
			t.Errorf("resumes = %q; want none", park.resumed)
		}
	})

	t.Run("a tick between a resume and the clear of the mark ends nothing, counts the run and resumes it once", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t, parkedRun("p", false))
		park := withParkSeams(h)
		park.hold = true
		h.fake.maxRuns = 1
		h.fake.tasks = []TaskView{readyTask("a")}

		h.tick(true)
		h.tick(true)
		park.open["p"] <- PassExit{}
		h.fake.runs[0].ChildDriverLockHeld = true
		h.tick(true)

		if !slices.Equal(park.resumed, []string{"p"}) || len(park.closed) != 0 || len(h.fake.spawnsOf("a")) != 0 {
			t.Errorf("resumes %q, closes %q, first passes of the task %d; want the one resume, no close and the slot kept",
				park.resumed, park.closed, len(h.fake.spawnsOf("a")))
		}
	})

	t.Run("with more parked runs ready than free slots under either cap only as many as are free resume", func(t *testing.T) {
		t.Parallel()
		for _, tt := range []struct {
			name    string
			runs    []string
			arrange func(h *passHarness)
			want    []string
		}{
			{"beam.max_runs", []string{"a", "b", "c"}, func(h *passHarness) { h.fake.maxRuns = 2 }, []string{"a", "b"}},
			{"beam.hub_max_runs", []string{"a", "b"}, func(h *passHarness) {
				h.d.deps.HubSlots = func() (HubSlots, error) { return HubSlots{MaxRuns: 2, OtherRuns: 1}, nil }
			}, []string{"a"}},
		} {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				runs := make([]RunView, 0, len(tt.runs))
				for _, slug := range tt.runs {
					runs = append(runs, parkedRun(slug, false))
				}
				h := newPassHarness(t, runs...)
				park := withParkSeams(h)
				park.hold = true
				tt.arrange(h)

				h.tick(true)

				if !slices.Equal(park.resumed, tt.want) {
					t.Errorf("resumes = %q; want %q, as many as the cap leaves free", park.resumed, tt.want)
				}
			})
		}
	})

	t.Run("after the cap's resumes with the mark committed it resumes no more and notices until one post goes out", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t, parkedRun("p", false))
		park := withParkSeams(h)
		park.postErrs = []error{errors.New("creel down")}

		for range 4 {
			h.tick(true)
		}
		if h.stateOf("p").Park.CapNoticed {
			t.Fatalf("park memory after the failed post = %+v; want the notice still owed", h.stateOf("p").Park)
		}
		for range 3 {
			h.tick(true)
		}

		const notice = "[dobby notice] p: parked at Dependency-Await; driver dead: resumed 3 times, the cap of 3, with the park mark still committed; " +
			"way forward: run `lym loom goto --to Dependency-Await` in the task worktree, which clears the park mark and leaves the run paused, then `lym loom resume`"
		if len(park.resumed) != 3 || !slices.Equal(park.posted, []string{notice, notice}) || !h.stateOf("p").Park.CapNoticed {
			t.Errorf("resumes %q, posts %q, park memory %+v; want three resumes, the failed post and its retry of %q, then none",
				park.resumed, park.posted, h.stateOf("p").Park, notice)
		}
	})

	t.Run("a resume pass's exit gives the run a pass without a probe tick only when the resume moved it on", func(t *testing.T) {
		t.Parallel()
		for _, tt := range []struct {
			name       string
			grown      int
			wantPasses int
		}{
			{"MovedOn", 1, 1},
			{"StayedWhereItStood", 0, 0},
		} {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				run := parkedRun("p", false)
				run.HistoryLen = 4
				h := newPassHarness(t, run)
				withParkSeams(h)
				h.tick(false)

				resumed := runningRun("p")
				resumed.HistoryLen = run.HistoryLen + tt.grown
				h.fake.runs[0] = resumed
				h.tick(false)

				if got := h.fake.spawnsOf("p"); len(got) != tt.wantPasses {
					t.Errorf("passes after the resume exited = %+v; want %d", got, tt.wantPasses)
				}
			})
		}
	})

	t.Run("a pending dependency resets the resume count, and a wait on a removed project is noticed until one post goes out", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t, parkedRun("p", false))
		park := withParkSeams(h)
		h.tick(true)
		h.tick(true)

		h.fake.runs[0] = parkedRun("p", true)
		h.tick(true)

		if got := h.stateOf("p").Park; got.Resumes != 0 || len(park.resumed) != 2 {
			t.Errorf("park memory %+v after %d resumes; want the count reset", got, len(park.resumed))
		}
		if len(park.posted) != 0 {
			t.Errorf("posts = %q; want none for a dependency that can still land", park.posted)
		}

		park.postErrs = []error{errors.New("creel down")}
		h.fake.runs[0].Verdict.RemovedWait = "waits on gone"
		for range 3 {
			h.tick(true)
		}

		if len(park.posted) != 2 || !strings.HasPrefix(park.posted[1], "[dobby notice] p: parked at Dependency-Await: waits on gone; ") {
			t.Errorf("posts = %q; want the failed notice of the removed project and its retry, then none", park.posted)
		}

		h.fake.runs[0].Verdict.RemovedWait = ""
		h.tick(true)

		if got := h.stateOf("p").Park.RemovedNoticed; got != "" {
			t.Errorf("remembered notice once the wait is gone = %q; want none", got)
		}
	})

	t.Run("a dobby restores each run paused before it started once, retries a failed restore and leaves every other run out", func(t *testing.T) {
		t.Parallel()
		started := newLoopClock().now()
		paused := func(slug string, change func(*RunView)) RunView {
			run := RunView{
				Slug: slug, State: runStatePaused, Run: runfsm.Paused, Producer: producerRunShed, Covered: true, PairPresent: true,
				PausedSince: started.Add(-time.Minute),
				Verdict:     runfsm.Verdict{Answer: runfsm.AnswerWait, State: runfsm.Paused},
			}
			if change != nil {
				change(&run)
			}
			return run
		}
		parkedAndCovered := parkedRun("parked", true)
		parkedAndCovered.Covered, parkedAndCovered.PairPresent = true, true
		h := newPassHarness(t,
			paused("held", nil), paused("failing", nil), parkedAndCovered,
			paused("uncovered", func(run *RunView) { run.Covered = false }),
			paused("no-pair", func(run *RunView) { run.PairPresent = false }),
			paused("adopted", func(run *RunView) { run.BoltHeld = true }),
			paused("driven", func(run *RunView) { run.DriverLockHeld = true }),
			paused("cancelling", func(run *RunView) { run.CancelMarker = true }),
			paused("paused-since-start", func(run *RunView) { run.PausedSince = started.Add(time.Second) }),
		)
		h.d.started = started
		withParkSeams(h)
		for _, slug := range []string{"held", "failing", "parked", "no-pair", "adopted", "driven", "cancelling", "paused-since-start", "later"} {
			h.fake.covers[slug] = true
		}
		var restored []string
		failures := []error{nil, errors.New("tmux down")}
		h.d.deps.RestorePaused = func(_ context.Context, slug string) (bool, error) {
			restored = append(restored, slug)
			return true, failNext(&failures)
		}

		h.tick(true)
		h.fake.runs = append(h.fake.runs, paused("later", nil))
		h.tick(true)
		h.tick(true)

		if want := []string{"held", "failing", "failing", "later"}; !slices.Equal(restored, want) {
			t.Errorf("restores = %q; want %q", restored, want)
		}
		if len(h.fake.spawned) != 0 {
			t.Errorf("passes spawned = %+v; want none while the pauses stand", h.fake.spawned)
		}
	})
}
