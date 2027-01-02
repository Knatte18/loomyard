// starts_test.go pins the start step: its caps, task-limit hold, refusal notices and backoff,
// and a start ahead of pending dependencies.

package dobbyengine

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// readyTask returns a board entry that is ready to start under the prime's dobby.
func readyTask(slug string) TaskView {
	empty := ""
	return TaskView{Slug: slug, Kind: "task", Status: &empty, Parent: "prime", Fingerprint: slug + "-v1"}
}

func TestStartReady_HubMaxRuns(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	front := readyTask("fix")
	front.Front = true
	review := readyTask("review")
	review.Review = true

	tests := []struct {
		name  string
		hub   HubSlots
		runs  []RunView
		tasks []TaskView
		// hubErr fails the hub read.
		hubErr error
		// wantStarted are the tasks whose first pass the tick spawns.
		wantStarted []string
		// wantReads is the number of hub reads the tick makes.
		wantReads int
		// wantLog, when set, is a line the tick must log.
		wantLog string
	}{
		{
			name: "TheHubsOtherRunsLeaveRoomForFewerStartsThanMaxRuns", hub: HubSlots{MaxRuns: 4, OtherRuns: 2},
			tasks: []TaskView{readyTask("a"), readyTask("b"), readyTask("c")}, wantStarted: []string{"a", "b"},
			wantReads: 1, wantLog: "hold starts: 4 runs in flight across the hub, at beam.hub_max_runs 4",
		},
		{
			name: "TheDobbysOwnRunsCountTowardTheHubCap", hub: HubSlots{MaxRuns: 3, OtherRuns: 1}, runs: []RunView{runningRun("r")},
			tasks: []TaskView{readyTask("a"), readyTask("b")}, wantStarted: []string{"a"}, wantReads: 1,
		},
		{
			name: "AHubFullOfOtherRunsStartsNothing", hub: HubSlots{MaxRuns: 2, OtherRuns: 2},
			tasks: []TaskView{readyTask("a")}, wantReads: 1,
		},
		{
			name: "AHubMaxRunsOfZeroStartsNothing", hub: HubSlots{MaxRuns: 0},
			tasks: []TaskView{readyTask("a")}, wantReads: 1,
		},
		{
			name: "AnOpenFrontTaskStartsPastAFullHub", hub: HubSlots{MaxRuns: 1, OtherRuns: 1},
			tasks: []TaskView{front, readyTask("a")}, wantStarted: []string{"fix"},
		},
		{
			name: "AReviewStartsPastAFullHubAndAheadOfTheQueue", hub: HubSlots{MaxRuns: 1, OtherRuns: 1},
			tasks: []TaskView{readyTask("a"), review}, wantStarted: []string{"review"}, wantReads: 1,
		},
		{
			name: "AReviewsStartLeavesTheLastSlotToTheQueue", hub: HubSlots{MaxRuns: 1},
			tasks: []TaskView{readyTask("a"), review}, wantStarted: []string{"a", "review"}, wantReads: 1,
		},
		{name: "ATickWithNoReadyTaskNeverReadsTheHub", hub: HubSlots{MaxRuns: 4}},
		{
			name: "AFailedHubReadStartsNothingAndFailsNoTick", hubErr: errors.New("beam.yaml unreadable"),
			tasks: []TaskView{readyTask("a"), readyTask("b")}, wantReads: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPassHarness(t, tt.runs...)
			lines := h.recordLog()
			h.fake.tasks = tt.tasks
			reads := 0
			h.d.deps.HubSlots = func() (HubSlots, error) {
				reads++
				return tt.hub, tt.hubErr
			}

			h.tick(true)

			if reads != tt.wantReads {
				t.Errorf("hub reads = %d; want %d", reads, tt.wantReads)
			}
			var started []string
			for _, task := range tt.tasks {
				if len(h.fake.spawnsOf(task.Slug)) > 0 {
					started = append(started, task.Slug)
				}
			}
			if !slices.Equal(started, tt.wantStarted) {
				t.Errorf("tasks started = %q; want %q", started, tt.wantStarted)
			}
			if tt.wantLog != "" && !slices.Contains(*lines, tt.wantLog) {
				t.Errorf("log lines = %q; want them to hold %q", *lines, tt.wantLog)
			}
		})
	}

	t.Run("AHubThatFreesUpLogsTheResume", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t)
		lines := h.recordLog()
		h.fake.tasks = []TaskView{readyTask("a")}
		hub := HubSlots{MaxRuns: 4, OtherRuns: 4}
		h.d.deps.HubSlots = func() (HubSlots, error) { return hub, nil }
		h.tick(true)

		hub.OtherRuns = 2
		h.tick(true)

		const resume = "starts resume: 2 runs in flight across the hub, under beam.hub_max_runs 4"
		if !slices.Contains(*lines, resume) {
			t.Errorf("log lines = %q; want them to hold %q", *lines, resume)
		}
	})
}

func TestStartReady_RefusalsAndBackoff(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	refused := func(text string) PassExit { return PassExit{Code: 1, Error: text} }

	t.Run("a fourth ready task past max_runs waits", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t)
		h.fake.tasks = []TaskView{readyTask("a"), readyTask("b"), readyTask("c"), readyTask("d")}
		h.tick(true)
		if got := len(h.fake.spawned); got != 3 || len(h.fake.spawnsOf("d")) != 0 {
			t.Errorf("first passes = %+v; want the first three tasks only", h.fake.spawned)
		}
	})

	t.Run("max_runs 0 starts nothing", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t)
		h.fake.maxRuns = 0
		h.fake.tasks = []TaskView{readyTask("a")}
		h.tick(true)
		if len(h.fake.spawned) != 0 {
			t.Errorf("first passes = %+v; want none", h.fake.spawned)
		}
	})

	t.Run("a refused first pass notices once and retries after the probe interval, then after twice it, and at once after an entry change", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t)
		h.fake.tasks = []TaskView{readyTask("a")}
		h.fake.exits = []PassExit{refused("pre-run refused"), refused("pre-run refused"), refused("pre-run refused")}
		lines := h.recordLog()

		h.tick(true)
		h.tick(true)
		if want := []string{"start a", "refused start a: pre-run refused"}; !slices.Equal(*lines, want) {
			t.Errorf("log lines after the first refusal = %q; want %q", *lines, want)
		}
		if len(h.fake.spawned) != 1 || len(h.fake.notices) != 1 || h.fake.notices[0] != "a: dobby could not start the task: pre-run refused" {
			t.Fatalf("passes, notices after the first refusal = %d, %q; want 1 pass and the one notice", len(h.fake.spawned), h.fake.notices)
		}
		if got := h.stateRecord().Starts["a"].Refusal; got != "pre-run refused" {
			t.Errorf("start record refusal = %q; want the refusal text", got)
		}
		h.tick(true)
		if len(h.fake.spawned) != 2 {
			t.Fatalf("passes one probe interval after the refusal = %d; want the retry, 2", len(h.fake.spawned))
		}
		h.tick(true)
		h.tick(true)
		if len(h.fake.spawned) != 2 {
			t.Fatalf("passes inside the doubled wait = %d; want still 2", len(h.fake.spawned))
		}
		h.tick(true)
		if len(h.fake.spawned) != 3 {
			t.Fatalf("passes after the doubled wait = %d; want the third", len(h.fake.spawned))
		}
		if len(h.fake.notices) != 1 {
			t.Errorf("notices = %d; want the one text noticed once", len(h.fake.notices))
		}

		h.tick(true)
		h.fake.tasks[0].Fingerprint = "a-v2"
		h.tick(true)
		if len(h.fake.spawned) != 4 {
			t.Errorf("passes after the entry changed = %d; want one at once, 4", len(h.fake.spawned))
		}
	})

	t.Run("a start refusal spawns no pass, notices once per entry, and starts on the first tick after it is gone", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t)
		held := readyTask("a")
		held.StartRefusal = "already completed"
		h.fake.tasks = []TaskView{held}
		lines := h.recordLog()
		post := h.d.deps.Notice
		h.d.deps.Notice = func(context.Context, string) error { return errors.New("creel is down") }

		h.tick(true)
		h.tick(true)
		if want := []string{"refused start a: already completed"}; !slices.Equal(*lines, want) {
			t.Errorf("log lines while the notice fails = %q; want %q", *lines, want)
		}
		h.d.deps.Notice = post
		h.tick(true)
		h.tick(true)
		if len(h.fake.spawned) != 0 || len(h.fake.notices) != 1 || h.fake.notices[0] != "a: dobby could not start the task: already completed" {
			t.Fatalf("passes, notices while held = %d, %q; want no pass and the one notice", len(h.fake.spawned), h.fake.notices)
		}
		if got := h.stateRecord().Starts["a"]; got.Refusal != "already completed" || !got.NextTry.IsZero() {
			t.Errorf("start record while held = %+v; want the refusal text and no backoff", got)
		}

		h.fake.tasks[0].Fingerprint = "a-v2"
		h.tick(true)
		if len(h.fake.notices) != 2 {
			t.Fatalf("notices after the entry changed = %d; want it noticed again, 2", len(h.fake.notices))
		}

		h.fake.tasks[0].StartRefusal = ""
		h.tick(true)
		if len(h.fake.spawnsOf("a")) != 1 {
			t.Errorf("passes on the tick after the refusal is gone = %d; want the start, 1", len(h.fake.spawnsOf("a")))
		}
	})

	t.Run("a retry whose pass leaves a status file clears the refusal text", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t)
		h.fake.tasks = []TaskView{readyTask("a")}
		h.fake.exits = []PassExit{refused("pre-run refused"), {}}
		h.tick(true)
		h.tick(true)
		if got := h.stateRecord().Starts["a"].Refusal; got != "pre-run refused" {
			t.Fatalf("start record refusal = %q; want the refusal text before the retry", got)
		}
		h.fake.statuses = map[string]bool{"a": true}
		h.tick(true)
		// A claimed task is no longer ready; one still offered would be started again, and recorded as starting.
		h.fake.tasks = nil
		h.tick(true)
		if got, found := h.stateRecord().Starts["a"]; found {
			t.Errorf("start record after the claiming pass = %+v; want none", got)
		}
	})

	t.Run("a first pass that left no status file and is no refusal notices nothing", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name        string
			code        int
			wantPasses  int
			wantBackoff bool
		}{
			{"CoveredStartsAgainAtOnce", PassExitCovered, 2, false},
			{"DriverLiveBacksOff", PassExitDriverLive, 1, true},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h := newPassHarness(t)
				h.fake.tasks = []TaskView{readyTask("a")}
				h.fake.exits = []PassExit{{Code: tt.code, Error: "refused"}}
				h.tick(true)
				h.tick(true)
				if len(h.fake.notices) != 0 || len(h.fake.spawned) != tt.wantPasses {
					t.Errorf("notices, passes = %d, %d; want no notice and %d passes", len(h.fake.notices), len(h.fake.spawned), tt.wantPasses)
				}
				got := h.stateRecord().Starts["a"]
				if got.Refusal != "" || got.NextTry.After(h.clock.now()) != tt.wantBackoff {
					t.Errorf("start record = %+v; want no refusal and a pending backoff %v", got, tt.wantBackoff)
				}
			})
		}
	})

	t.Run("an origin-wait first pass is no refused start: it owes the catch-up and starts again once that succeeds", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t)
		h.fake.tasks = []TaskView{readyTask("a")}
		h.fake.exits = []PassExit{{Code: PassExitOriginWait, Error: "batten run: origin is unreachable, so the catch-up acted on no run"}}
		originDown := true
		h.d.deps.CatchUp = fakeCatchUpDeps(func() error {
			if originDown {
				return ErrOriginUnreachable
			}
			return nil
		})

		for range 4 {
			h.tick(true)
		}
		if len(h.fake.spawned) != 1 || len(h.fake.notices) != 0 {
			t.Fatalf("passes, notices while origin is down = %d, %q; want 1 pass and no notice", len(h.fake.spawned), h.fake.notices)
		}
		if got, found := h.stateRecord().Starts["a"]; found {
			t.Errorf("start record while origin is down = %+v; want none", got)
		}
		if got := h.stateRecord().CatchUp; got == nil || got.Reason != CatchUpWaitOrigin {
			t.Errorf("catch-up wait while origin is down = %+v; want reason %q", got, CatchUpWaitOrigin)
		}

		originDown = false
		h.tick(true)
		if len(h.fake.spawned) != 2 || len(h.fake.notices) != 0 {
			t.Errorf("passes, notices once origin answers = %d, %q; want the second start and no notice", len(h.fake.spawned), h.fake.notices)
		}
	})

	t.Run("a first pass stopped by origin again after a catch-up succeeded is a refused start with one notice and a backoff", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t)
		h.fake.tasks = []TaskView{readyTask("a")}
		stopped := PassExit{Code: PassExitOriginWait, Error: "origin is unreachable"}
		h.fake.exits = []PassExit{stopped, stopped, stopped}
		h.d.deps.CatchUp = fakeCatchUpDeps(func() error { return nil })

		for range 4 {
			h.tick(true)
		}
		if len(h.fake.spawned) != 2 || len(h.fake.notices) != 1 {
			t.Fatalf("passes, notices after the second stop = %d, %q; want 2 passes and one notice", len(h.fake.spawned), h.fake.notices)
		}
		if got := h.stateRecord().Starts["a"]; !got.NextTry.After(h.clock.now()) {
			t.Errorf("start record = %+v; want a backoff that has not run out", got)
		}

		for range 3 {
			h.tick(true)
		}
		if got := h.stateRecord().Starts["a"]; len(h.fake.spawned) != 3 || len(h.fake.notices) != 1 || got.Interval != 20*time.Second {
			t.Errorf("passes, notices, start record after the retry = %d, %q, %+v; want 3 passes, the one notice and a doubled backoff", len(h.fake.spawned), h.fake.notices, got)
		}
	})

	t.Run("another exit between two origin stops forgets the first", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t)
		h.fake.tasks = []TaskView{readyTask("a")}
		stopped := PassExit{Code: PassExitOriginWait}
		h.fake.exits = []PassExit{stopped, {Code: PassExitCovered}, stopped}
		h.d.deps.CatchUp = fakeCatchUpDeps(func() error { return nil })

		for range 5 {
			h.tick(true)
		}

		if len(h.fake.spawned) != 3 || len(h.fake.notices) != 0 {
			t.Errorf("passes, notices = %d, %q; want 3 passes and no notice", len(h.fake.spawned), h.fake.notices)
		}
	})

	t.Run("a first pass its catch-up stopped that no catch-up of the dobby answers is a refused start", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name    string
			code    int
			catchUp CatchUpDeps
		}{
			{"OriginWaitWithNoCatchUp", PassExitOriginWait, CatchUpDeps{}},
			{"CatchUpRefused", PassExitCatchUpRefused, fakeCatchUpDeps(func() error { return nil })},
			{"BoardPushDeferredWithNoBoardSync", PassExitBoardPushDeferred, CatchUpDeps{}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h := newPassHarness(t)
				h.fake.tasks = []TaskView{readyTask("a")}
				h.fake.exits = []PassExit{{Code: tt.code, Error: "the catch-up failed"}}
				h.d.deps.CatchUp = tt.catchUp

				h.tick(true)
				h.tick(true)

				if len(h.fake.spawned) != 1 || len(h.fake.notices) != 1 {
					t.Errorf("passes, notices = %d, %q; want 1 pass and one notice", len(h.fake.spawned), h.fake.notices)
				}
				if got := h.stateRecord().Starts["a"]; got.NextTry.IsZero() || got.Refusal != "the catch-up failed" {
					t.Errorf("start record = %+v; want the refusal with a backoff", got)
				}
			})
		}
	})

	t.Run("a first pass whose board push a held lock deferred syncs the board and starts again unnoticed, and a second such exit in a row backs off unnoticed", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t)
		h.fake.tasks = []TaskView{readyTask("a")}
		deferred := PassExit{Code: PassExitBoardPushDeferred, Error: "a held board lock deferred the push of the commit"}
		h.fake.exits = []PassExit{deferred, {Code: PassExitCovered}, deferred, deferred}
		syncs := 0
		h.d.deps.SyncBoard = func() error { syncs++; return nil }

		h.tick(true)
		h.tick(true)
		if syncs != 1 || len(h.fake.spawned) != 2 || len(h.fake.notices) != 0 {
			t.Fatalf("syncs, passes, notices after the first deferred push = %d, %d, %q; want 1 sync, the retry, 2, and no notice", syncs, len(h.fake.spawned), h.fake.notices)
		}

		// The covered exit between them makes the next deferred push a first one again.
		h.tick(true)
		h.tick(true)
		if syncs != 2 || len(h.fake.spawned) != 4 || len(h.fake.notices) != 0 {
			t.Fatalf("syncs, passes, notices after a deferred push that follows another exit = %d, %d, %q; want 2 syncs, 4 passes and no notice", syncs, len(h.fake.spawned), h.fake.notices)
		}

		h.tick(true)
		if syncs != 3 || len(h.fake.spawned) != 4 || len(h.fake.notices) != 0 {
			t.Errorf("syncs, passes, notices after the retry's deferred push = %d, %d, %q; want 3 syncs, 4 passes and no notice", syncs, len(h.fake.spawned), h.fake.notices)
		}
		if got := h.stateRecord().Starts["a"]; !got.NextTry.After(h.clock.now()) || got.NextTry.After(h.clock.now().Add(idleCeiling)) || got.Refusal != "" {
			t.Errorf("start record = %+v; want no refusal and a backoff of at most %v that has not run out", got, idleCeiling)
		}
	})

	t.Run("an owned-elsewhere first pass with no status file is a refused start with one notice", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t)
		h.fake.tasks = []TaskView{readyTask("a")}
		h.fake.exits = []PassExit{{Code: PassExitOwnedElsewhere, Error: "owned by m2"}}
		h.tick(true)
		h.tick(true)
		if len(h.fake.notices) != 1 {
			t.Errorf("notices = %d; want 1", len(h.fake.notices))
		}
	})

	t.Run("a run marked owned elsewhere leaves a slot under max_runs free", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t, runningRun("held"))
		h.fake.maxRuns = 1
		h.fake.tasks = []TaskView{readyTask("a")}
		h.tick(false)
		if len(h.fake.spawnsOf("a")) != 0 {
			t.Fatalf("a task started past max_runs with one run in flight")
		}

		err := UpdateState(h.d.geom.StatePath, func(s *State) error {
			s.Runs = map[string]RunState{"held": {OwnedElsewhere: true}}
			return nil
		})
		if err != nil {
			t.Fatalf("UpdateState() = %v; want nil", err)
		}
		h.tick(false)
		if len(h.fake.spawnsOf("a")) != 1 {
			t.Errorf("passes of the ready task = %d; want it started in the freed slot", len(h.fake.spawnsOf("a")))
		}
	})

	t.Run("a pawl run takes no slot until its landing hold stands", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name          string
			waitsOnOthers bool
			wantStart     int
		}{
			{"WithoutItsHoldItLeavesTheSlotFree", true, 1},
			{"WithItsHoldItFillsTheSlot", false, 0},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				pawl := runningRun("pawl")
				pawl.WaitsOnOthers = tt.waitsOnOthers
				h := newPassHarness(t, pawl)
				h.fake.maxRuns = 1
				h.fake.tasks = []TaskView{readyTask("a")}
				h.tick(false)
				if got := len(h.fake.spawnsOf("a")); got != tt.wantStart {
					t.Errorf("passes of the ready task = %d; want %d", got, tt.wantStart)
				}
			})
		}
	})

	t.Run("a run whose board entry ended takes no slot whatever batten's state", func(t *testing.T) {
		t.Parallel()
		for _, state := range []string{"failed", runStateRunning} {
			t.Run(state, func(t *testing.T) {
				t.Parallel()
				ended := runningRun("ended")
				ended.State, ended.EntryEnded = state, true
				h := newPassHarness(t, ended)
				h.fake.maxRuns = 1
				h.fake.tasks = []TaskView{readyTask("a")}
				h.tick(false)
				if got := len(h.fake.spawnsOf("a")); got != 1 {
					t.Errorf("passes of the ready task = %d; want it started in the slot the ended run leaves free", got)
				}
			})
		}
	})

	t.Run("done and cancelled runs take no slot, get no pass and leave the state record", func(t *testing.T) {
		t.Parallel()
		done := func(slug string) RunView {
			run := runningRun(slug)
			run.State = runStateDone
			return run
		}
		kept := runningRun("kept")
		kept.State, kept.Producer, kept.Run = runStateCancelled, "PR-Review", runfsm.Cancelled
		kept.PairKept, kept.PairPresent = true, true
		h := newPassHarness(t, done("x"), done("y"), kept)
		h.fake.maxRuns = 1
		h.fake.tasks = []TaskView{readyTask("a")}
		h.d.owesAll = true
		err := UpdateState(h.d.geom.StatePath, func(s *State) error {
			s.Runs = map[string]RunState{"x": {FullPassOwed: true}, "kept": {FullPassOwed: true}}
			return nil
		})
		if err != nil {
			t.Fatalf("UpdateState() = %v; want nil", err)
		}
		h.tick(true)
		if got := h.fake.spawned; len(got) != 1 || got[0].slug != "a" {
			t.Errorf("passes = %+v; want only the first pass of the ready task", got)
		}
		if runs := h.stateRecord().Runs; len(runs) != 0 {
			t.Errorf("state runs = %+v; want no entry for a done or cancelled run", runs)
		}
	})

	t.Run("a done run keeps its slot until its pass in flight exits", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t, runningRun("r"))
		h.fake.maxRuns = 1
		h.fake.hold = true
		h.tick(true)
		h.fake.runs[0].State = runStateDone
		h.fake.tasks = []TaskView{readyTask("a")}
		h.tick(true)
		if len(h.fake.spawnsOf("a")) != 0 {
			t.Fatalf("a task started in the slot of a done run whose pass is in flight")
		}
		h.fake.open["r"] <- PassExit{}
		h.tick(true)
		if len(h.fake.spawnsOf("a")) != 1 {
			t.Errorf("passes of the ready task = %d; want it started once the done run's pass exited", len(h.fake.spawnsOf("a")))
		}
		if _, kept := h.stateRecord().Runs["r"]; kept {
			t.Errorf("the done run's state entry is kept after its pass exited; want it dropped")
		}
	})

	// readiness is what the BeamReady seam of a ready-beam harness answers.
	type readiness struct {
		ready bool
		err   error
	}
	// readyBeam returns a harness over the beam b and the readiness its BeamReady answers from, flagged ready at first.
	readyBeam := func(t *testing.T) (*passHarness, *readiness) {
		t.Helper()
		h := newPassHarness(t)
		h.d.geom.Slug, h.d.geom.WorktreeName = "b", "b"
		reading := &readiness{ready: true}
		h.d.deps.BeamReady = func() (bool, error) { return reading.ready, reading.err }
		return h, reading
	}
	member := func(slug string) TaskView {
		task := readyTask(slug)
		task.Parent = "b"
		return task
	}

	t.Run("a beam flagged ready starts no task and notices each open member once", func(t *testing.T) {
		t.Parallel()
		h, _ := readyBeam(t)
		draft, done, running := "draft", "done", "running · Run-Shed"
		drafted := TaskView{Slug: "drafted", Kind: "task", Status: &draft, Project: "b", Fingerprint: "drafted-v1"}
		dependent := member("dependent")
		dependent.PendingDependencies = []string{"x"}
		finished := member("finished")
		finished.Status = &done
		working := TaskView{Slug: "working", Kind: "task", Status: &running, Project: "b", Fingerprint: "working-v1"}
		elsewhere := TaskView{Slug: "elsewhere", Kind: "task", Status: &draft, Project: "other", Fingerprint: "elsewhere-v1"}
		h.fake.runs = []RunView{runningRun("working")}
		h.fake.tasks = []TaskView{member("released"), drafted, dependent, finished, working, elsewhere}

		h.tick(true)
		h.tick(true)

		for _, slug := range []string{"released", "drafted", "dependent", "finished", "elsewhere"} {
			if got := h.fake.spawnsOf(slug); len(got) != 0 {
				t.Errorf("passes of %s = %+v; want none under a ready beam", slug, got)
			}
		}
		wantNoticed := []string{"released", "drafted", "dependent"}
		if len(h.fake.notices) != len(wantNoticed) {
			t.Fatalf("notices = %q; want one for each of %v", h.fake.notices, wantNoticed)
		}
		for i, slug := range wantNoticed {
			for _, want := range []string{slug, "filed after the beam was flagged ready", "blocks the landing", "lym batten cancel " + slug + " --remove"} {
				if !strings.Contains(h.fake.notices[i], want) {
					t.Errorf("notice %d = %q; want it to carry %q", i, h.fake.notices[i], want)
				}
			}
		}
		if got := h.stateRecord().ReadyHold; got == nil || !slices.Equal(got.Notified, wantNoticed) {
			t.Errorf("state ReadyHold = %+v; want the noticed members %v", got, wantNoticed)
		}
	})

	t.Run("a failed member notice is retried on the next tick", func(t *testing.T) {
		t.Parallel()
		h, _ := readyBeam(t)
		h.fake.tasks = []TaskView{member("a")}
		posts := 0
		h.d.deps.Notice = func(_ context.Context, line string) error {
			posts++
			if posts == 1 {
				return errors.New("no orch strand is recorded")
			}
			h.fake.notices = append(h.fake.notices, line)
			return nil
		}

		h.tick(true)
		if got := h.stateRecord().ReadyHold; len(h.fake.notices) != 0 || got == nil || len(got.Notified) != 0 {
			t.Fatalf("after a failed post notices, ReadyHold = %q, %+v; want none noticed", h.fake.notices, got)
		}
		h.tick(true)
		h.tick(true)
		if len(h.fake.notices) != 1 {
			t.Errorf("notices after the retry = %q; want one", h.fake.notices)
		}
	})

	t.Run("a beam no longer flagged ready starts its released member and clears the hold, and a later flag notices again", func(t *testing.T) {
		t.Parallel()
		h, reading := readyBeam(t)
		h.fake.tasks = []TaskView{member("a")}
		h.tick(true)
		if len(h.fake.spawned) != 0 || h.stateRecord().ReadyHold == nil {
			t.Fatalf("passes, ReadyHold under the flag = %+v, %+v; want none and the hold recorded", h.fake.spawned, h.stateRecord().ReadyHold)
		}

		reading.ready = false
		h.tick(true)
		if len(h.fake.spawnsOf("a")) != 1 || h.stateRecord().ReadyHold != nil {
			t.Fatalf("passes of a, ReadyHold after the flag went = %d, %+v; want the start and no hold", len(h.fake.spawnsOf("a")), h.stateRecord().ReadyHold)
		}

		reading.ready = true
		h.fake.tasks = []TaskView{member("e")}
		h.tick(true)
		if len(h.fake.notices) != 2 || !strings.Contains(h.fake.notices[1], "lym batten cancel e --remove") {
			t.Errorf("notices after a second episode = %q; want e noticed again", h.fake.notices)
		}
	})

	t.Run("a failing ready read starts nothing and changes no record", func(t *testing.T) {
		t.Parallel()
		h, reading := readyBeam(t)
		reading.err = errors.New("ready record unreadable")
		h.fake.tasks = []TaskView{member("a")}

		h.tick(true)
		h.tick(true)

		if len(h.fake.spawned) != 0 || len(h.fake.notices) != 0 || h.stateRecord().ReadyHold != nil {
			t.Errorf("passes, notices, ReadyHold = %+v, %q, %+v; want nothing started, noticed or recorded", h.fake.spawned, h.fake.notices, h.stateRecord().ReadyHold)
		}
	})

	t.Run("two refusals with different texts send two notices, and a claim clears the noticed texts", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t)
		h.fake.tasks = []TaskView{readyTask("a")}
		h.fake.exits = []PassExit{refused("first text"), refused("second text"), {}, refused("first text")}
		later := func() { h.clock.sleep(context.Background(), time.Hour) }

		h.tick(true)
		h.tick(true)
		later()
		h.tick(true)
		h.tick(true)
		if len(h.fake.notices) != 2 {
			t.Fatalf("notices after two different texts = %d; want 2", len(h.fake.notices))
		}

		later()
		h.fake.statuses["a"] = true
		h.tick(true)
		h.tick(true)
		h.fake.statuses["a"] = false
		h.tick(true)
		if len(h.fake.notices) != 3 {
			t.Errorf("notices after the claim and the same text again = %d; want it noticed again, 3", len(h.fake.notices))
		}
	})
}

func TestStartReady_AccountAdmission(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	refusal := StartAdmission{Account: "A [1]", Forecast: "5h 82%, 7d 60%", Reason: "every account is over its limit"}
	wantWait := &AccountWait{Account: "A [1]", Forecast: "5h 82%, 7d 60%", Reason: "every account is over its limit"}

	t.Run("a refusal holds the start without backoff, shows in the view, and the next admission starts the pass", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t)
		lines := h.recordLog()
		h.fake.tasks = []TaskView{readyTask("a")}
		admission := refusal
		asks := 0
		h.d.deps.AdmitStart = func(slug string) (StartAdmission, error) {
			asks++
			return admission, nil
		}

		h.tick(true)
		h.tick(true)

		if len(h.fake.spawned) != 0 || asks != 2 {
			t.Fatalf("passes, asks while refused = %d, %d; want no pass and one ask per tick, 2", len(h.fake.spawned), asks)
		}
		record := h.stateRecord().Starts["a"]
		if diff := cmp.Diff(wantWait, record.AccountWait); diff != "" {
			t.Errorf("start record account wait mismatch (-want +got):\n%s", diff)
		}
		if record.EntryFingerprint != "a-v1" || !record.NextTry.IsZero() || record.Refusal != "" {
			t.Errorf("start record = %+v; want the entry's fingerprint and no backoff or refusal", record)
		}
		wantLog := []string{"hold start a: waiting for account room on A [1] (5h 82%, 7d 60%)"}
		if !slices.Equal(*lines, wantLog) {
			t.Errorf("log lines = %q; want %q", *lines, wantLog)
		}
		if len(h.fake.notices) != 0 {
			t.Errorf("notices = %q; want none for a wait for account room", h.fake.notices)
		}

		admission = StartAdmission{Admitted: true}
		h.tick(true)
		if len(h.fake.spawnsOf("a")) != 1 {
			t.Fatalf("passes of the task once admitted = %d; want the start, 1", len(h.fake.spawnsOf("a")))
		}
		if got := h.stateRecord().Starts["a"].AccountWait; got != nil {
			t.Errorf("start record account wait after the start = %+v; want none", got)
		}
	})

	t.Run("a refusal does not stop a later task another account admits", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t)
		h.fake.tasks = []TaskView{readyTask("a"), readyTask("b")}
		h.d.deps.AdmitStart = func(slug string) (StartAdmission, error) {
			if slug == "a" {
				return refusal, nil
			}
			return StartAdmission{Admitted: true}, nil
		}

		h.tick(true)

		if len(h.fake.spawnsOf("a")) != 0 || len(h.fake.spawnsOf("b")) != 1 {
			t.Errorf("first passes = %+v; want only b", h.fake.spawned)
		}
	})

	holds := []struct {
		name string
		hold func(h *passHarness)
	}{
		{"runs in flight filling beam.max_runs", func(h *passHarness) {
			h.fake.maxRuns = 1
			h.fake.runs = []RunView{runningRun("r")}
		}},
		{"beam.max_runs 0", func(h *passHarness) { h.fake.maxRuns = 0 }},
		{"a beam flagged ready", func(h *passHarness) {
			h.d.deps.BeamReady = func() (bool, error) { return true, nil }
		}},
		{"a catch-up the tick comes to owe", func(h *passHarness) {
			h.d.deps.CatchUp = fakeCatchUpDeps(func() error { return nil })
			h.fake.runs = []RunView{handOverRun("r", true)}
		}},
		{"a catch-up that stands owed", func(h *passHarness) {
			h.d.deps.CatchUp = fakeCatchUpDeps(func() error { return ErrOriginUnreachable })
			h.d.catchUpOwed = true
		}},
	}
	for _, tt := range holds {
		t.Run("a task then held by "+tt.name+" loses its recorded wait for account room", func(t *testing.T) {
			t.Parallel()
			h := newPassHarness(t)
			h.fake.tasks = []TaskView{readyTask("a")}
			h.d.deps.AdmitStart = func(string) (StartAdmission, error) { return refusal, nil }

			h.tick(true)
			if h.stateRecord().Starts["a"].AccountWait == nil {
				t.Fatalf("start record account wait after the refusal = nil; want the wait recorded")
			}

			tt.hold(h)
			h.tick(true)

			if got := h.stateRecord().Starts["a"].AccountWait; got != nil {
				t.Errorf("start record account wait under the hold = %+v; want none", got)
			}
		})
	}

	t.Run("an error of the seam is a refused start with a backoff", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t)
		h.fake.tasks = []TaskView{readyTask("a")}
		h.d.deps.AdmitStart = func(string) (StartAdmission, error) { return StartAdmission{}, errors.New("account store unreadable") }

		h.tick(true)

		record := h.stateRecord().Starts["a"]
		if len(h.fake.spawned) != 0 || record.Refusal != "account store unreadable" || record.NextTry.IsZero() || record.AccountWait != nil {
			t.Errorf("passes, start record = %d, %+v; want no pass and a refusal with a backoff", len(h.fake.spawned), record)
		}
	})
}

func TestStartReady_TaskLimitHold(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	near := proc.TaskLimit{Current: 2997, Max: 3000, Cgroup: "/user.slice/user-1000.slice"}
	free := proc.TaskLimit{Current: 1200, Max: 3000, Cgroup: "/user.slice/user-1000.slice"}

	t.Run("a start waits while the headroom is below task_headroom, logged once, and goes once it returns", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t)
		lines := h.recordLog()
		h.fake.taskHeadroom = 500
		h.fake.limit, h.fake.limitFound = near, true
		h.fake.tasks = []TaskView{readyTask("a"), readyTask("b")}

		h.tick(true)
		h.tick(true)
		if len(h.fake.spawned) != 0 {
			t.Fatalf("first passes under the hold = %+v; want none", h.fake.spawned)
		}
		if starts := h.stateRecord().Starts; len(starts) != 0 {
			t.Errorf("start records under the hold = %+v; want none", starts)
		}
		want := []string{"hold starts: 2997 of 3000 tasks in /user.slice/user-1000.slice, below beam.task_headroom 500"}
		if !slices.Equal(*lines, want) {
			t.Fatalf("log lines under the hold = %q; want %q", *lines, want)
		}

		h.fake.limit = free
		h.tick(true)
		if got := h.fake.spawned; len(got) != 2 {
			t.Errorf("first passes once the headroom returned = %+v; want both tasks", got)
		}
		want = append(want, "starts resume: 1200 of 3000 tasks in /user.slice/user-1000.slice", "start a", "start b")
		if !slices.Equal(*lines, want) {
			t.Errorf("log lines = %q; want %q", *lines, want)
		}
	})

	t.Run("a hold ended by task_headroom 0 logs the resume without a reading", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t)
		lines := h.recordLog()
		h.fake.taskHeadroom = 500
		h.fake.limit, h.fake.limitFound = near, true
		h.fake.tasks = []TaskView{readyTask("a")}
		h.tick(true)
		h.fake.taskHeadroom = 0
		h.tick(true)
		want := []string{"hold starts: 2997 of 3000 tasks in /user.slice/user-1000.slice, below beam.task_headroom 500", "starts resume: no task limit applies", "start a"}
		if !slices.Equal(*lines, want) {
			t.Errorf("log lines = %q; want %q", *lines, want)
		}
	})

	t.Run("the limit is read right before each start, so a reading that turns near holds the next task", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t)
		lines := h.recordLog()
		h.fake.taskHeadroom = 500
		h.fake.tasks = []TaskView{readyTask("a"), readyTask("b")}
		reads := 0
		h.d.deps.TaskLimit = func() (proc.TaskLimit, bool) {
			reads++
			if reads == 1 {
				return free, true
			}
			return near, true
		}

		h.tick(true)
		if got := h.fake.spawned; len(got) != 1 || got[0].slug != "a" {
			t.Errorf("first passes = %+v; want only the first task", got)
		}
		want := []string{"start a", "hold starts: 2997 of 3000 tasks in /user.slice/user-1000.slice, below beam.task_headroom 500"}
		if !slices.Equal(*lines, want) {
			t.Errorf("log lines = %q; want %q", *lines, want)
		}
	})

	tests := []struct {
		name         string
		taskHeadroom int
		limitFound   bool
		nilSeam      bool
	}{
		{"TaskHeadroomZeroHoldsNothing", 0, true, false},
		{"AnUnreadLimitHoldsNothing", 500, false, false},
		{"ANilSeamHoldsNothing", 500, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPassHarness(t)
			h.fake.taskHeadroom = tt.taskHeadroom
			h.fake.limit, h.fake.limitFound = near, tt.limitFound
			if tt.nilSeam {
				h.d.deps.TaskLimit = nil
			}
			h.fake.tasks = []TaskView{readyTask("a")}
			h.tick(true)
			if len(h.fake.spawnsOf("a")) != 1 {
				t.Errorf("first passes = %+v; want the task started", h.fake.spawned)
			}
		})
	}
}

// aheadTask returns a released task of the prime's dobby with the dependency dep pending.
// The plan-ahead check admits it ahead of that dependency.
func aheadTask(slug, dep string) TaskView {
	task := readyTask(slug)
	task.PendingDependencies, task.PlanAhead = []string{dep}, true
	return task
}

// heldTask returns a released task of the prime's dobby with the dependency dep pending, which holds it.
func heldTask(slug, dep string) TaskView {
	task := readyTask(slug)
	task.PendingDependencies = []string{dep}
	return task
}

// parkedAheadRun returns a run parked ahead of a pending dependency:
// its entry carries a plan-ahead mark, it takes no slot and its verdict waits on the park.
func parkedAheadRun(slug string) RunView {
	run := runningRun(slug)
	run.Run, run.Verdict = runfsm.Parked, waitVerdict(runfsm.ReasonParked)
	run.DependencyPending, run.AheadMarked = true, true
	return run
}

func TestStartReady_PlanAhead(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	marked := runningRun("marked")
	marked.AheadMarked = true
	ended := parkedAheadRun("ended")
	ended.EntryEnded = true
	aheadFront := aheadTask("fix", "dep")
	aheadFront.Front = true

	tests := []struct {
		name  string
		runs  []RunView
		tasks []TaskView
		// elsewhere are the runs the state record marks as owned elsewhere.
		elsewhere []string
		// want are the tasks whose first pass the tick spawns, in order.
		want []string
	}{
		{name: "ATaskThePlanAheadCheckAdmitsStartsAheadOfItsPendingDependency", tasks: []TaskView{aheadTask("ahead", "dep")}, want: []string{"ahead"}},
		{name: "ATaskTheCheckDoesNotAdmitStaysHeldByItsDependency", tasks: []TaskView{heldTask("held", "dep")}},
		{
			name:  "RunsWhoseEntriesCarryAPlanAheadMarkAtMaxRunsHoldAPlanAheadStartButNotAPlainOne",
			runs:  []RunView{parkedAheadRun("p1"), parkedAheadRun("p2")},
			tasks: []TaskView{aheadTask("ahead", "dep"), readyTask("plain")},
			want:  []string{"plain"},
		},
		{
			name:  "AMarkedRunThatTakesASlotCountsTowardTheBoundToo",
			runs:  []RunView{marked, parkedAheadRun("p1")},
			tasks: []TaskView{aheadTask("ahead", "dep")},
		},
		{
			name:  "ARunWhoseEntryEndedDoesNotCount",
			runs:  []RunView{ended, parkedAheadRun("p1")},
			tasks: []TaskView{aheadTask("ahead", "dep")},
			want:  []string{"ahead"},
		},
		{
			name:  "APlanAheadStartOfTheSamePassCountsBeforeTheNextIsWeighed",
			runs:  []RunView{parkedAheadRun("p1")},
			tasks: []TaskView{aheadTask("first", "dep"), aheadTask("second", "dep"), readyTask("plain")},
			want:  []string{"first", "plain"},
		},
		{
			name:  "AnOpenFrontTaskStartingAheadIsHeldAtTheBound",
			runs:  []RunView{parkedAheadRun("p1"), parkedAheadRun("p2")},
			tasks: []TaskView{aheadFront},
		},
		{
			name:      "ARunRecordedOwnedElsewhereDoesNotCount",
			runs:      []RunView{parkedAheadRun("p1"), parkedAheadRun("p2")},
			elsewhere: []string{"p1"},
			tasks:     []TaskView{aheadTask("ahead", "dep")},
			want:      []string{"ahead"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPassHarness(t, tt.runs...)
			h.fake.maxRuns = 2
			h.fake.tasks = tt.tasks
			err := UpdateState(h.d.geom.StatePath, func(s *State) error {
				s.Runs = map[string]RunState{}
				for _, slug := range tt.elsewhere {
					s.Runs[slug] = RunState{OwnedElsewhere: true}
				}
				return nil
			})
			if err != nil {
				t.Fatalf("UpdateState() = %v; want nil", err)
			}
			h.tick(true)
			// A listed running run gets a continue pass of its own, which starts no task.
			var got []string
			for _, spawned := range h.fake.spawned {
				if !spawned.continuePass {
					got = append(got, spawned.slug)
				}
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("first passes = %v; want %v", got, tt.want)
			}
		})
	}

	t.Run("an earlier plan-ahead start still in flight with no run yet counts on a later tick", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t, parkedAheadRun("p1"))
		h.fake.maxRuns, h.fake.hold = 2, true
		h.fake.tasks = []TaskView{aheadTask("first", "dep")}
		h.tick(true)
		h.fake.tasks = []TaskView{aheadTask("second", "dep"), readyTask("plain")}
		h.tick(true)
		var got []string
		for _, spawned := range h.fake.spawned {
			got = append(got, spawned.slug)
		}
		if want := []string{"first", "plain"}; !slices.Equal(got, want) {
			t.Errorf("first passes = %v; want %v", got, want)
		}
	})

	t.Run("a start refusal of a task the check admits is posted, and one its dependency holds is not", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t)
		ahead, held := aheadTask("ahead", "dep"), heldTask("held", "dep")
		ahead.StartRefusal, held.StartRefusal = "already completed", "already completed"
		h.fake.tasks = []TaskView{ahead, held}
		h.tick(true)
		want := []string{"ahead: dobby could not start the task: already completed"}
		if len(h.fake.spawned) != 0 || !slices.Equal(h.fake.notices, want) {
			t.Errorf("passes, notices = %+v, %q; want no pass and %q", h.fake.spawned, h.fake.notices, want)
		}
	})
}

// laneProject returns an open fast-lane project whose member tasks the prime's dobby starts.
func laneProject(slug string) TaskView {
	return TaskView{Slug: slug, Kind: "project", Lane: "fast", Fingerprint: slug + "-v1"}
}

// memberTask returns a ready task of project under the prime's dobby.
func memberTask(slug, project string) TaskView {
	task := readyTask(slug)
	task.Project = project
	return task
}

func TestStartReady_FastLane(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	running := "running · Run-Shed"
	busy := memberTask("busy", "p1")
	busy.Status = &running
	plain := laneProject("plain")
	plain.Lane = ""
	elsewhere := laneProject("p1")
	elsewhere.LaneBeam = "beam"

	tests := []struct {
		name    string
		runs    []RunView
		maxRuns int
		tasks   []TaskView
		want    []string
	}{
		{
			name: "AFastLaneTaskTakesTheFirstFreeSlot", maxRuns: 1,
			tasks: []TaskView{readyTask("a"), memberTask("l1", "p1"), laneProject("p1")}, want: []string{"l1"},
		},
		{
			name: "FastLaneProjectsTakeSlotsInQueueOrderOneTaskEach", maxRuns: 3,
			tasks: []TaskView{readyTask("a"), memberTask("l2", "p2"), memberTask("l1", "p1"), memberTask("l1b", "p1"), laneProject("p1"), laneProject("p2")},
			want:  []string{"l2", "l1", "a"},
		},
		{
			name: "AFastLaneProjectWithARunGoingKeepsQueueOrder", runs: []RunView{haltedRun("busy", producerRunShed)}, maxRuns: 2,
			tasks: []TaskView{readyTask("a"), memberTask("l1", "p1"), busy, laneProject("p1")}, want: []string{"a"},
		},
		{
			name: "AFastLaneTaskNeverStartsPastMaxRuns", runs: []RunView{haltedRun("r", producerRunShed)}, maxRuns: 1,
			tasks: []TaskView{memberTask("l1", "p1"), laneProject("p1")},
		},
		{
			name: "AProjectInNoLaneKeepsQueueOrder", maxRuns: 1,
			tasks: []TaskView{readyTask("a"), memberTask("t", "plain"), plain}, want: []string{"a"},
		},
		{
			name: "AnotherBeamsFastLaneProjectKeepsQueueOrder", maxRuns: 1,
			tasks: []TaskView{readyTask("a"), memberTask("l1", "p1"), elsewhere}, want: []string{"a"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPassHarness(t, tt.runs...)
			h.fake.maxRuns = tt.maxRuns
			h.fake.tasks = tt.tasks
			h.tick(true)
			var got []string
			for _, spawned := range h.fake.spawned {
				got = append(got, spawned.slug)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("first passes = %v; want %v", got, tt.want)
			}
		})
	}
}

func TestStartReady_FastLaneSpawnRefused(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	h := newPassHarness(t)
	h.fake.maxRuns = 3
	h.fake.failSpawn = map[string]bool{"l1": true}
	h.fake.tasks = []TaskView{readyTask("a"), memberTask("l1", "p1"), laneProject("p1")}
	h.tick(true)
	var got []string
	for _, spawned := range h.fake.spawned {
		got = append(got, spawned.slug)
	}
	if want := []string{"l1", "a"}; !slices.Equal(got, want) {
		t.Errorf("first passes = %v; want %v", got, want)
	}
}

func TestStartReady_DryFastLane(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const want = "p1: held waits on dep; no other released task can start; way forward: release the next task where `lym beam autonomy` gives you that release, else propose it to the operator"
	const wantRunning = "p1: held runs; waiter waits on held, dep; no other released task can start; way forward: release the next task where `lym beam autonomy` gives you that release, else propose it to the operator"
	held := memberTask("held", "p1")
	held.PendingDependencies = []string{"dep"}
	// The released task of p2 waits on no dependency, so p2 gets no dry notice.
	owned := memberTask("owned", "p2")
	owned.OwnedElsewhere = true
	running := "running · Run-Shed"
	started := held
	started.Status = &running
	waiter := memberTask("waiter", "p1")
	waiter.PendingDependencies = []string{"held", "dep"}

	h := newPassHarness(t)
	h.fake.tasks = []TaskView{held, owned, laneProject("p1"), laneProject("p2")}
	h.tick(true)
	h.restartDobby()
	h.tick(true)
	if !slices.Equal(h.fake.notices, []string{want}) {
		t.Fatalf("notices after two ticks across a restart = %q; want the one %q", h.fake.notices, want)
	}

	// A paused startable task of p1 is no start and ends the dry episode.
	paused := memberTask("paused", "p1")
	h.fake.covers = map[string]bool{"paused": true}
	h.fake.tasks = []TaskView{held, paused, owned, laneProject("p1"), laneProject("p2")}
	h.tick(true)
	h.fake.tasks = []TaskView{held, owned, laneProject("p1"), laneProject("p2")}
	h.tick(true)
	if !slices.Equal(h.fake.notices, []string{want, want}) {
		t.Fatalf("notices after a startable task came and went = %q; want a second %q", h.fake.notices, want)
	}

	h.fake.tasks = []TaskView{held, paused, owned, laneProject("p1"), laneProject("p2")}
	h.tick(true)
	// A project whose last task runs is dry too.
	h.fake.runs = []RunView{haltedRun("held", producerRunShed)}
	h.fake.tasks = []TaskView{started, waiter, owned, laneProject("p1"), laneProject("p2")}
	h.tick(true)
	if !slices.Equal(h.fake.notices, []string{want, want, wantRunning}) {
		t.Errorf("notices with a task running and the other waiting on it = %q; want a third %q", h.fake.notices, wantRunning)
	}
}

func TestStartReady_ReachedBudget(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	runs := boardengine.ReachedLimit{Name: "runs", Used: 3, Limit: 3}
	board := func(reached ...boardengine.ReachedLimit) []TaskView {
		goal := TaskView{Slug: "game", Kind: "project", BudgetReached: reached, Fingerprint: "game-v1"}
		// The budget of elsewhere is told by the dobby of the beam that starts its tasks.
		elsewhere := goal
		elsewhere.Slug, elsewhere.GoalBeam, elsewhere.BudgetReached = "elsewhere", "beam", []boardengine.ReachedLimit{runs}
		member := memberTask("level", "game")
		member.BudgetReached = reached
		return []TaskView{goal, elsewhere, member}
	}
	h := newPassHarness(t)
	var filed, closed []string
	var fileErr error
	h.d.deps.WaitReminders.FileNote = func(_ context.Context, note UserNote) error {
		if fileErr == nil {
			filed = append(filed, note.Title)
		}
		return fileErr
	}
	h.d.deps.WaitReminders.CloseNote = func(_ context.Context, slug string) error {
		closed = append(closed, slug)
		return nil
	}

	// The orch is told once though the operator's note fails at first, and max runs 0 silences neither.
	fileErr = errors.New("the board is locked")
	h.fake.maxRuns = 0
	h.fake.tasks = board(runs)
	h.tick(true)
	fileErr = nil
	h.tick(true)
	h.tick(true)
	if len(h.fake.notices) != 1 || !strings.Contains(h.fake.notices[0], "project game has reached its limit: runs 3 of 3") {
		t.Errorf("notices at the runs limit = %q; want one naming game and runs 3 of 3", h.fake.notices)
	}
	if want := []string{"Budget reached for game: runs 3"}; !slices.Equal(filed, want) || len(closed) != 0 {
		t.Errorf("user notes filed %q, closed %q; want %q and none closed", filed, closed, want)
	}

	// The used hours grow by themselves, so only a further limit is news.
	h.fake.maxRuns = 3
	h.fake.tasks = board(boardengine.ReachedLimit{Name: "hours", Used: 24, Limit: 24}, runs)
	h.tick(true)
	h.fake.tasks = board(boardengine.ReachedLimit{Name: "hours", Used: 25, Limit: 24}, runs)
	h.tick(true)
	if len(h.fake.notices) != 2 || len(filed) != 2 || len(closed) != 1 || len(h.fake.spawned) != 0 {
		t.Errorf("at a second limit: %d notices, %d notes filed, %d closed, %d starts; want 2, 2, 1, 0",
			len(h.fake.notices), len(filed), len(closed), len(h.fake.spawned))
	}

	h.fake.tasks = board()
	h.tick(true)
	if len(closed) != 2 || len(h.fake.spawned) != 1 || h.fake.spawned[0].slug != "level" {
		t.Errorf("once the limits are raised: %d notes closed, starts %+v; want 2 closed and level started", len(closed), h.fake.spawned)
	}

	// The dobby of the project's own beam turns auto and away off once at each end of the work.
	own := newPassHarness(t)
	own.d.geom.Slug, own.d.geom.WorktreeName = "game", "game"
	var turnedOff int
	var offErr error
	own.d.deps.TurnAutoAndAwayOff = func(string) error {
		if offErr == nil {
			turnedOff++
		}
		return offErr
	}
	for _, step := range []struct {
		name        string
		stands      bool
		goalReached bool
		reached     []boardengine.ReachedLimit
		offErr      error
		want        int
		// wantOnlyRead is whether the record says that the dobby only read the goal.
		wantOnlyRead bool
	}{
		{name: "the goal is approved", stands: true, want: 0, wantOnlyRead: true},
		{name: "a limit is reached and the write fails", stands: true, reached: []boardengine.ReachedLimit{runs}, offErr: errors.New("the records are locked"), want: 0, wantOnlyRead: true},
		{name: "the write goes through", stands: true, reached: []boardengine.ReachedLimit{runs}, want: 1},
		{name: "the limit still stands", stands: true, reached: []boardengine.ReachedLimit{runs}, want: 1},
		{name: "the limit is raised", stands: true, want: 1},
		{name: "the goal is reached", stands: true, goalReached: true, want: 2},
		// A reached goal ends the work, and its used-up limit is told to no one.
		{name: "the goal is reached at a limit", stands: true, goalReached: true, reached: []boardengine.ReachedLimit{runs}, want: 2},
		{name: "a check of the goal is changed", stands: true, want: 2},
		{name: "the approval is withdrawn", want: 3},
		{name: "no goal stands", want: 3},
	} {
		offErr = step.offErr
		own.fake.tasks = []TaskView{{Slug: "game", Kind: "project", GoalStands: step.stands, GoalBeam: "game", BudgetReached: step.reached,
			Round: boardengine.GoalRound{Reached: step.goalReached}}}
		own.tick(true)
		if turnedOff != step.want {
			t.Errorf("once %s: auto and away turned off %d times; want %d", step.name, turnedOff, step.want)
		}
		if record, _, err := ReadState(own.d.geom.StatePath); err != nil || record.GoalOnlyRead != step.wantOnlyRead {
			t.Errorf("once %s: the record reads GoalOnlyRead %v, %v; want %v", step.name, record.GoalOnlyRead, err, step.wantOnlyRead)
		}
	}
	if len(own.fake.notices) != 1 || !strings.Contains(own.fake.notices[0], "lym beam start-goal game") {
		t.Errorf("notices of the beam's own project = %q; want one naming `lym beam start-goal game`", own.fake.notices)
	}

	// A sleep the board has not recorded yet reaches no limit: it is recorded first,
	// and no limit is judged while it cannot be.
	slept := newPassHarness(t)
	slept.d.geom.Slug, slept.d.geom.WorktreeName = "game", "game"
	offs := 0
	slept.d.deps.TurnAutoAndAwayOff = func(string) error {
		offs++
		return nil
	}
	since := slept.clock.now().Add(-28 * time.Hour)
	slept.fake.tasks = []TaskView{{Slug: "game", Kind: "project", GoalStands: true, GoalBeam: "game", GoalApproved: since,
		BudgetReached: []boardengine.ReachedLimit{{Name: "hours", Used: 28, Limit: 24}}}}
	recordErr := errors.New("the board is locked")
	slept.d.deps.Goals.RecordIdle = func(_ string, now time.Time, idle bool, sleeps []pauserecord.Interval) error {
		if recordErr == nil {
			slept.fake.tasks[0].GoalIdle, _ = boardengine.NextGoalIdle(slept.fake.tasks[0].GoalIdle, since, now, idle, sleeps)
			slept.fake.tasks[0].BudgetReached = nil
		}
		return recordErr
	}
	if err := UpdateState(slept.d.geom.StatePath, func(s *State) error {
		s.Sleeps = []pauserecord.Interval{{Start: since.Add(time.Hour), End: since.Add(9 * time.Hour)}}
		return nil
	}); err != nil {
		t.Fatalf("UpdateState() = %v; want nil", err)
	}
	slept.tick(true)
	recordErr = nil
	slept.tick(true)
	if offs != 0 || len(slept.fake.notices) != 0 {
		t.Errorf("over a sleep not yet recorded: auto and away turned off %d times, notices %q; want neither", offs, slept.fake.notices)
	}

	// The dobby that starts a project's tasks has its goal's due evaluation filed, and tells each result once.
	judged := newPassHarness(t)
	var evaluated []string
	judged.d.deps.Goals.FileEvaluation = func(slug string, _ time.Time) (string, error) {
		evaluated = append(evaluated, slug)
		return slug + "-eval", nil
	}
	goal := TaskView{Slug: "game", Kind: "project", GoalStands: true, Round: boardengine.GoalRound{Due: true}}
	other := goal
	other.Slug, other.GoalBeam = "elsewhere", "beam"
	away := goal
	away.Slug, away.OwnedElsewhere = "away", true
	judged.fake.tasks = []TaskView{goal, other, away}
	judged.tick(true)
	goal.Round = boardengine.GoalRound{Latest: "game-eval", Result: "the goal is reached"}
	other.Round, away.Round = goal.Round, goal.Round
	judged.fake.tasks = []TaskView{goal, other, away}
	judged.tick(true)
	judged.tick(true)
	if !slices.Equal(evaluated, []string{"game"}) {
		t.Errorf("evaluations filed = %q; want one of game", evaluated)
	}
	if len(judged.fake.notices) != 1 || !strings.Contains(judged.fake.notices[0], "game-eval of project game is in: the goal is reached") {
		t.Errorf("notices after an evaluation = %q; want one with the result of game", judged.fake.notices)
	}
	// The same evaluation answering again is told once more.
	goal.Round.AnsweredAt = time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	judged.fake.tasks = []TaskView{goal}
	judged.tick(true)
	judged.tick(true)
	if len(judged.fake.notices) != 2 {
		t.Errorf("notices after replaced answers = %q; want a second", judged.fake.notices)
	}

	// A met goal is told as reached where the parent has not moved, and else as one that waits for the parent, read once.
	for _, moved := range []bool{false, true} {
		met := newPassHarness(t)
		var recorded []string
		reads := 0
		met.d.deps.Goals.ParentMoved = func(string) (bool, error) {
			reads++
			return moved, nil
		}
		met.d.deps.Goals.RecordParentIn = func(slug, evaluation string) error {
			recorded = append(recorded, slug+" "+evaluation)
			return nil
		}
		waits := TaskView{Slug: "game", Kind: "project", GoalStands: true, Round: boardengine.GoalRound{Latest: "game-eval", Result: "bring it in", ParentDue: true}}
		want, wantRecorded := "is in: bring it in;", []string(nil)
		if !moved {
			want, wantRecorded = "is in: the goal is reached;", []string{"game game-eval"}
		}
		met.fake.tasks = []TaskView{waits}
		met.tick(true)
		if moved {
			met.fake.tasks = []TaskView{waits}
			met.tick(true)
		}
		if reads != 1 || !slices.Equal(recorded, wantRecorded) || len(met.fake.notices) != 1 || !strings.Contains(met.fake.notices[0], want) {
			t.Errorf("met goal, parent moved %v: %d reads, recorded %q, notices %q; want one read, %q and one notice with %q",
				moved, reads, recorded, met.fake.notices, wantRecorded, want)
		}
	}

	// A goal that waits for the operator starts nothing, tells them and the orch once, and goes on by itself.
	// The hold, a sleep and a wait for a usage limit are recorded as time nothing could work.
	hold, agents, told := newKnockOffHarness(t)
	approved, runState := hold.clock.now().Add(-time.Hour), "running · Run-Shed"
	runningMember := memberTask("task", "game")
	runningMember.Status = &runState
	waiting := TaskView{Slug: "game", Kind: "project", GoalStands: true, GoalApproved: approved, OperatorSteps: []boardengine.OperatorStep{{Slug: "login", Title: "Log in"}}}
	level := memberTask("level", "game")
	level.OperatorSteps = waiting.OperatorSteps
	hold.fake.maxRuns = 3
	hold.fake.tasks = []TaskView{waiting, runningMember, level}
	hold.d.deps.Goals.RecordIdle = func(_ string, now time.Time, idle bool, sleeps []pauserecord.Interval) error {
		hold.fake.tasks[0].GoalIdle, _ = boardengine.NextGoalIdle(hold.fake.tasks[0].GoalIdle, approved, now, idle, sleeps)
		return nil
	}
	if err := UpdateState(hold.d.geom.StatePath, func(s *State) error {
		s.Sleeps = []pauserecord.Interval{{Start: approved.Add(10 * time.Minute), End: approved.Add(20 * time.Minute)}}
		return nil
	}); err != nil {
		t.Fatalf("UpdateState() = %v; want nil", err)
	}
	levelStarted := func() bool {
		return slices.ContainsFunc(hold.fake.spawned, func(pass spawnedPass) bool { return pass.slug == "level" })
	}
	aboutGame := func() (lines []string) {
		for _, line := range hold.fake.notices {
			if strings.HasPrefix(line, "project game ") {
				lines = append(lines, line)
			}
		}
		return lines
	}
	hold.tick(true)
	hold.tick(true)
	if len(told.slack) != 1 || !strings.HasPrefix(told.slack[0], "[operator] knock-off game login: ") || len(aboutGame()) != 1 || levelStarted() {
		t.Errorf("on hold for login: Slack posts %q, notices %q, level started %v; want one of each and no start", told.slack, aboutGame(), levelStarted())
	}
	hold.fake.tasks[0].OperatorSteps, hold.fake.tasks = nil, hold.fake.tasks[:2]
	agents.runs = []AgentRun{{Producer: "writer", LastActivity: hold.clock.now(), APIError: true, UsageLimited: true}}
	hold.tick(true)
	if lines := aboutGame(); len(lines) != 2 || !strings.HasPrefix(lines[1], "project game goes on") {
		t.Errorf("notices once login is closed = %q; want a second one saying that game goes on", lines)
	}
	idle := hold.fake.tasks[0].GoalIdle
	if len(idle) != 2 || idle[0].To.Sub(idle[0].From) != 10*time.Minute || !idle[1].To.IsZero() {
		t.Errorf("idle stretches during the usage limit = %+v; want the sleep, and the hold going on as the wait for the limit", idle)
	}
	level.OperatorSteps, agents.runs = nil, nil
	hold.fake.tasks = append(hold.fake.tasks, level)
	hold.tick(true)
	if idle := hold.fake.tasks[0].GoalIdle; !levelStarted() || len(idle) != 2 || idle[1].To.IsZero() || len(told.slack) != 1 {
		t.Errorf("once work goes again: level started %v, idle stretches %+v, Slack posts %q; want a start, the last stretch ended and no new post",
			levelStarted(), idle, told.slack)
	}

	// A start the last run of another task left no room for is no refused start.
	late := newPassHarness(t)
	late.fake.hold = true
	late.fake.tasks = []TaskView{readyTask("a")}
	late.tick(true)
	if !late.stateRecord().Starts["a"].Starting {
		t.Error("the start record of a first pass in flight does not say starting")
	}
	late.fake.tasks[0].BudgetReached = []boardengine.ReachedLimit{runs}
	late.fake.open["a"] <- PassExit{Code: 1, Error: "the budget is reached"}
	late.tick(true)
	if start, found := late.stateRecord().Starts["a"]; found || len(late.fake.notices) != 0 {
		t.Errorf("after a pass the budget refused: start record %+v, notices %q; want neither", start, late.fake.notices)
	}
}

// frontTask is a released front task of the prime's dobby.
func frontTask(slug string) TaskView {
	task := readyTask(slug)
	task.Front = true
	return task
}

func TestStartReady_FrontTask(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	halted := func(slug string) RunView { return RunView{Slug: slug, State: "blocked", Producer: producerRunShed} }
	running := "running · Run-Shed"
	draft := "draft"
	otherProject := frontTask("fix")
	otherProject.Project, otherProject.Parent = "other", "other"
	runningFront := frontTask("fix")
	runningFront.Status = &running
	draftFront := frontTask("fix")
	draftFront.Status = &draft
	// A start claims the entry before it writes the run's status; these starts died between the two.
	claim := "starting · Worktree-Create"
	diedFront, died := frontTask("fix"), readyTask("died")
	diedFront.Status, died.Status = &claim, &claim

	tests := []struct {
		name    string
		runs    []RunView
		maxRuns int
		tasks   []TaskView
		covers  map[string]bool
		want    []string
	}{
		{
			name:    "AReleasedFrontTaskStartsPastMaxRunsAndTheOthersWait",
			runs:    []RunView{halted("r1"), halted("r2")},
			maxRuns: 2,
			tasks:   []TaskView{readyTask("a"), frontTask("fix"), readyTask("b")},
			want:    []string{"fix"},
		},
		{
			name:    "ARunningFrontTaskHoldsEveryOtherStart",
			maxRuns: 3,
			tasks:   []TaskView{runningFront, readyTask("a")},
		},
		{
			name:    "AFrontTaskWhoseStartDiedAfterItsClaimStartsAgain",
			maxRuns: 3,
			tasks:   []TaskView{diedFront, readyTask("a")},
			want:    []string{"fix"},
		},
		{
			name:    "ATaskWhoseStartDiedAfterItsClaimStartsAgain",
			maxRuns: 3,
			tasks:   []TaskView{died, readyTask("a")},
			want:    []string{"died", "a"},
		},
		{
			name:    "ADraftFrontTaskHoldsNothing",
			maxRuns: 3,
			tasks:   []TaskView{draftFront, readyTask("a")},
			want:    []string{"a"},
		},
		{
			name:    "AFrontTaskOfAnotherProjectHoldsNothingAndDoesNotStart",
			maxRuns: 3,
			tasks:   []TaskView{otherProject, readyTask("a")},
			want:    []string{"a"},
		},
		{
			name:    "MaxRunsZeroStartsNoFrontTask",
			maxRuns: 0,
			tasks:   []TaskView{frontTask("fix"), readyTask("a")},
		},
		{
			name:    "APauseCoveringTheFrontTaskHoldsItAndTheOthersBehindIt",
			maxRuns: 3,
			tasks:   []TaskView{frontTask("fix"), readyTask("a")},
			covers:  map[string]bool{"fix": true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPassHarness(t, tt.runs...)
			h.fake.maxRuns = tt.maxRuns
			h.fake.tasks = tt.tasks
			for slug, covered := range tt.covers {
				h.fake.covers[slug] = covered
			}
			h.tick(true)
			var got []string
			for _, spawned := range h.fake.spawned {
				got = append(got, spawned.slug)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("first passes = %v; want %v", got, tt.want)
			}
		})
	}

	t.Run("the settle seam runs before the start in the same tick", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t)
		h.fake.tasks = []TaskView{frontTask("fix")}
		h.tick(true)
		if h.fake.settles != 1 || !slices.Equal(h.fake.spawnedAtSettle, []int{0}) || len(h.fake.spawnsOf("fix")) != 1 {
			t.Errorf("settles = %d, passes spawned at each settle = %v, passes of fix = %d; want one settle before the one start", h.fake.settles, h.fake.spawnedAtSettle, len(h.fake.spawnsOf("fix")))
		}
	})

	t.Run("a front task whose start backoff has not run out waits, and the others stay behind it", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t)
		h.fake.tasks = []TaskView{frontTask("fix"), readyTask("a")}
		h.fake.exits = []PassExit{{Code: 1, Error: "pre-run refused"}}
		h.tick(true)
		h.tick(true)
		if len(h.fake.spawnsOf("fix")) != 1 || len(h.fake.spawnsOf("a")) != 0 {
			t.Errorf("first passes = %+v; want the refused front task once and nothing else", h.fake.spawned)
		}
	})

	t.Run("a failing settle seam posts one notice naming its hand step per episode and still starts the front task", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t)
		h.fake.tasks = []TaskView{frontTask("fix")}
		first := errors.New("front task fix: the action adopt-check failed: boom; way forward: run `lym adopt root`")
		h.fake.settleErr = first
		h.tick(true)
		if len(h.fake.spawnsOf("fix")) != 1 {
			t.Errorf("first passes of fix = %d; want the failing settle to stop nothing", len(h.fake.spawnsOf("fix")))
		}
		h.tick(true)
		wantFirst := "[dobby notice] front task: " + first.Error()
		if !slices.Equal(h.fake.notices, []string{wantFirst}) {
			t.Fatalf("notices after two failing ticks = %q; want the one notice %q", h.fake.notices, wantFirst)
		}

		h.fake.settleErr = nil
		h.tick(true)
		second := errors.New("front task fix: the action adopt-check failed: bust; way forward: run `lym adopt root`")
		h.fake.settleErr = second
		h.tick(true)
		wantBoth := []string{wantFirst, "[dobby notice] front task: " + second.Error()}
		if !slices.Equal(h.fake.notices, wantBoth) {
			t.Errorf("notices after a clean tick and a new failure = %q; want %q", h.fake.notices, wantBoth)
		}

		// A fault the dobby retries by itself is posted only once it has lasted, and a restart posts it no second time.
		h.fake.settleErr = nil
		h.tick(true)
		h.fake.settleErr = &RetriedFaultError{Err: errors.New("read the board: locked")}
		h.tick(true)
		h.tickAfter(14 * time.Minute)
		if len(h.fake.notices) != 2 {
			t.Fatalf("notices after 14 minutes of a retried fault = %q; want the two from before", h.fake.notices)
		}
		h.tickAfter(time.Minute)
		h.restartDobby()
		h.tickAfter(time.Minute)
		if len(h.fake.notices) != 3 || !strings.Contains(h.fake.notices[2], "read the board: locked") {
			t.Fatalf("notices after 16 minutes and a restart = %q; want one more, naming the fault", h.fake.notices)
		}
		h.fake.settleErr = nil
		h.tickAfter(time.Minute)
		if fault := h.stateRecord().FrontFault; fault != nil {
			t.Errorf("recorded fault after a clean settle = %+v; want none", fault)
		}
	})
}
