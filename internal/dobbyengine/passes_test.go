// passes_test.go pins the pass planner and the scheduling of passes over fake runs.
// A fake pass spawner and a temp state record back the tests.

package dobbyengine

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// actVerdict is the act rule's answer for a run that may be driven.
var actVerdict = runfsm.Verdict{Answer: runfsm.AnswerAct}

// waitVerdict is the act rule's wait for reason.
func waitVerdict(reason runfsm.Reason) runfsm.Verdict {
	return runfsm.Verdict{Answer: runfsm.AnswerWait, Reason: reason}
}

func TestPlanPass(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	exited := time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)
	running := RunView{Slug: "task", State: runStateRunning, Run: runfsm.Running, Verdict: actVerdict, Producer: producerRunShed, StatusModified: exited}
	probe := passTrigger{ProbeTick: true}

	tests := []struct {
		name    string
		mutate  func(run *RunView, rs *RunState)
		trigger passTrigger
		want    passKind
	}{
		{"RunningAtRunShedGivesContinue", nil, probe, passContinue},
		{"OwedGivesFull", func(_ *RunView, rs *RunState) { rs.FullPassOwed = true }, probe, passFull},
		{"AnotherProducerGivesFull", func(run *RunView, _ *RunState) { run.Producer = "Land" }, probe, passFull},
		{"HaltedGivesNone", func(run *RunView, _ *RunState) { run.State = "blocked" }, probe, passNone},
		{"FailedGivesNone", func(run *RunView, _ *RunState) { run.State = "failed" }, probe, passNone},
		{"PausedGivesNone", func(run *RunView, _ *RunState) { run.State = runStatePaused }, probe, passNone},
		{"HaltedReachedParentGivesNone", func(run *RunView, _ *RunState) { run.State = "blocked"; run.ReachedParent = true }, probe, passNone},
		{"PausedReachedParentGivesNone", func(run *RunView, _ *RunState) { run.State = runStatePaused; run.ReachedParent = true }, probe, passNone},
		{"PausedReachedParentLiftGivesNone", func(run *RunView, _ *RunState) { run.State = runStatePaused; run.ReachedParent = true }, passTrigger{Lift: true}, passNone},
		{"InFlightGivesNone", nil, passTrigger{ProbeTick: true, InFlight: true}, passNone},
		{"HeldDriverLockReadsAsInFlight", func(run *RunView, _ *RunState) { run.DriverLockHeld = true }, probe, passNone},
		{"OwnedElsewhereProbeGivesFull", func(_ *RunView, rs *RunState) { rs.OwnedElsewhere = true }, probe, passFull},
		{"OwnedElsewhereStartGivesNone", func(_ *RunView, rs *RunState) { rs.OwnedElsewhere = true }, passTrigger{Start: true}, passNone},
		{"OwnedElsewhereLiftGivesFull", func(_ *RunView, rs *RunState) { rs.OwnedElsewhere = true }, passTrigger{Lift: true}, passFull},
		{"NoTriggerGivesNone", nil, passTrigger{}, passNone},
		{"BattenWriteNoLaterThanTheLastExitGivesNone", func(_ *RunView, rs *RunState) { rs.LastPassExit = exited }, passTrigger{}, passNone},
		{"BattenWriteLaterThanTheLastExitGivesContinue", func(_ *RunView, rs *RunState) { rs.LastPassExit = exited.Add(-time.Second) }, passTrigger{}, passContinue},
		{"LiftGivesFull", nil, passTrigger{Lift: true}, passFull},
		{"AdvancedGivesContinue", nil, passTrigger{Advanced: true}, passContinue},
		{"AdvancedToAnotherProducerGivesFull", func(run *RunView, _ *RunState) { run.Producer = "Seed-Child" }, passTrigger{Advanced: true}, passFull},
		{"ChildDrivingProbeGivesNone", func(run *RunView, _ *RunState) { run.ChildDriving = true }, probe, passNone},
		{"ChildDrivingChildWriteGivesContinue", func(run *RunView, _ *RunState) { run.ChildDriving = true }, passTrigger{ProbeTick: true, ChildWrite: true}, passContinue},
		{"ChildDrivingBattenWriteGivesContinue", func(run *RunView, rs *RunState) {
			run.ChildDriving = true
			rs.LastPassExit = exited.Add(-time.Second)
		}, probe, passContinue},
		{"ChildDrivingOwedGivesFull", func(run *RunView, rs *RunState) { run.ChildDriving = true; rs.FullPassOwed = true }, probe, passFull},
		{"ChildHaltQuietProbeGivesNone", func(run *RunView, _ *RunState) { run.ChildHaltQuiet = true }, probe, passNone},
		{"ChildHaltQuietChildWriteGivesContinue", func(run *RunView, _ *RunState) { run.ChildHaltQuiet = true }, passTrigger{ProbeTick: true, ChildWrite: true}, passContinue},
	}

	// A run whose verdict does not act, and a run with a cancel under way beside an act verdict, get none on every trigger.
	triggers := map[string]passTrigger{
		"Probe": probe, "ChildWrite": {ChildWrite: true}, "Start": {Start: true}, "Lift": {Lift: true}, "BattenWrite": {},
		"Advanced": {Advanced: true},
	}
	verdicts := map[string]runfsm.Verdict{
		"PauseCovers": waitVerdict(runfsm.ReasonPauseCovers),
		"Held":        waitVerdict(runfsm.ReasonHeld),
		"Cancelling":  waitVerdict(runfsm.ReasonCancelling),
		"HandOver":    {Answer: runfsm.AnswerHandOver, Reason: runfsm.ReasonOwnedElsewhere},
	}
	for triggerName, trigger := range triggers {
		for verdictName, verdict := range verdicts {
			tests = append(tests, struct {
				name    string
				mutate  func(run *RunView, rs *RunState)
				trigger passTrigger
				want    passKind
			}{
				"Verdict" + verdictName + triggerName + "GivesNone",
				func(run *RunView, rs *RunState) {
					run.Verdict = verdict
					rs.LastPassExit = exited.Add(-time.Second)
				},
				trigger, passNone,
			})
		}
		tests = append(tests, struct {
			name    string
			mutate  func(run *RunView, rs *RunState)
			trigger passTrigger
			want    passKind
		}{
			"CancelMarkedWithActVerdict" + triggerName + "GivesNone",
			func(run *RunView, rs *RunState) {
				run.CancelMarker = true
				rs.LastPassExit = exited.Add(-time.Second)
			},
			trigger, passNone,
		})
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			run, rs := running, RunState{LastPassExit: exited}
			if tt.mutate != nil {
				tt.mutate(&run, &rs)
			}
			if got := planPass(run, rs, tt.trigger); got != tt.want {
				t.Errorf("planPass() = %v; want %v", got, tt.want)
			}
		})
	}
}

// passFake is the runs listing, the pass spawner and the notice seam of one scheduling test.
type passFake struct {
	runs    []RunView
	spawned []spawnedPass
	exits   []PassExit
	// open holds the exit channel of a pass held in flight, by slug, when hold is set.
	open    map[string]chan PassExit
	hold    bool
	notices []string

	// releases counts the parent lock releases.
	releases int
	// owner is what the local Bolt reads as the run's owner.
	owner string
	// subject is what the local Bolt reads as the run's adopt subject, and subjectErr fails that read.
	subject    string
	subjectErr error

	// tasks is the local board, maxRuns the beam.yaml cap, statuses the slugs with a status file, covers the paused slugs.
	tasks    []TaskView
	maxRuns  int
	statuses map[string]bool
	covers   map[string]bool
	// failSpawn holds the slugs whose pass spawn fails.
	failSpawn map[string]bool

	// settleErr is the front settle seam's error; settles counts calls, and spawnedAtSettle holds the spawn count at each.
	settleErr       error
	settles         int
	spawnedAtSettle []int

	// taskHeadroom is beam.task_headroom, and limit and limitFound what the task-limit seam reads.
	taskHeadroom int
	limit        proc.TaskLimit
	limitFound   bool
}

// listed returns the runs as the listing reads them: a covered run's verdict waits on the pause, as the act rule has it.
func (f *passFake) listed() []RunView {
	runs := append([]RunView(nil), f.runs...)
	for i := range runs {
		if runs[i].Covered {
			runs[i].Verdict = waitVerdict(runfsm.ReasonPauseCovers)
		}
	}
	return runs
}

type spawnedPass struct {
	slug         string
	continuePass bool
	noReopen     bool
}

func (f *passFake) spawn(slug string, continuePass, noReopen bool) (<-chan PassExit, error) {
	f.spawned = append(f.spawned, spawnedPass{slug, continuePass, noReopen})
	if f.failSpawn[slug] {
		return nil, errors.New("spawn failed")
	}
	exit := make(chan PassExit, 1)
	if f.hold {
		f.open[slug] = exit
		return exit, nil
	}
	next := PassExit{}
	if len(f.exits) > 0 {
		next, f.exits = f.exits[0], f.exits[1:]
	}
	exit <- next
	return exit, nil
}

// spawnsOf returns the passes spawned for slug.
func (f *passFake) spawnsOf(slug string) []spawnedPass {
	var out []spawnedPass
	for _, s := range f.spawned {
		if s.slug == slug {
			out = append(out, s)
		}
	}
	return out
}

// passHarness drives a daemon's ticks over a passFake.
type passHarness struct {
	t     *testing.T
	d     *daemon
	clock *loopClock
	fake  *passFake
}

func newPassHarness(t *testing.T, runs ...RunView) *passHarness {
	t.Helper()
	fake := &passFake{runs: runs, open: map[string]chan PassExit{}, maxRuns: 3, statuses: map[string]bool{}, covers: map[string]bool{}}
	clock := newLoopClock()
	h := &passHarness{t: t, clock: clock, fake: fake}
	h.d = &daemon{
		geom: Geometry{StatePath: filepath.Join(t.TempDir(), StateFileName), WorktreeName: "prime"},
		deps: Deps{
			Now: clock.now, Awake: clock.awake, Sleep: clock.sleep,
			Runs:      func() ([]RunView, error) { return fake.listed(), nil },
			SpawnPass: fake.spawn,
			Notice: func(_ context.Context, line string) error {
				fake.notices = append(fake.notices, line)
				return nil
			},
			SettleFronts: func() error {
				fake.settles++
				fake.spawnedAtSettle = append(fake.spawnedAtSettle, len(fake.spawned))
				return fake.settleErr
			},
			Tasks:             func() ([]TaskView, error) { return append([]TaskView(nil), fake.tasks...), nil },
			LoadConfig:        func() (Config, error) { return Config{MaxRuns: fake.maxRuns, TaskHeadroom: fake.taskHeadroom}, nil },
			TaskLimit:         func() (proc.TaskLimit, bool) { return fake.limit, fake.limitFound },
			StatusExists:      func(slug string) (bool, error) { return fake.statuses[slug], nil },
			PauseCovers:       func(slug string) (bool, error) { return fake.covers[slug], nil },
			ReleaseParentLock: func(context.Context, string) error { fake.releases++; return nil },
			SlugOwner:         func(string) (string, error) { return fake.owner, nil },
			AdoptSubject:      func(string) (string, error) { return fake.subject, fake.subjectErr },
		},
		probe:   10 * time.Second,
		flights: map[string]flight{}, childSeen: map[string]time.Time{}, wasCovered: map[string]bool{}, liftPending: map[string]bool{},
		handedOver: map[string]bool{},
	}
	// A record with a pid is a dobby already started, so a tick finds no start to owe passes for.
	if err := UpdateState(h.d.geom.StatePath, func(s *State) error { s.PID = 1; return nil }); err != nil {
		t.Fatalf("UpdateState() = %v; want nil", err)
	}
	return h
}

// tick advances the clock one probe interval and runs one tick, a probe tick when probe is set.
func (h *passHarness) tick(probe bool) {
	h.t.Helper()
	h.clock.sleep(context.Background(), 10*time.Second)
	h.d.probeDue = probe
	if err := h.d.tick(context.Background(), h.clock.now()); err != nil {
		h.t.Fatalf("tick() = %v; want nil", err)
	}
}

// failingTick advances the clock one probe interval and runs one tick that must fail, a probe tick when probe is set.
func (h *passHarness) failingTick(probe bool) {
	h.t.Helper()
	h.clock.sleep(context.Background(), 10*time.Second)
	h.d.probeDue = probe
	if err := h.d.tick(context.Background(), h.clock.now()); err == nil {
		h.t.Fatalf("tick() = nil; want the listing's error")
	}
}

func (h *passHarness) state() RunState {
	h.t.Helper()
	return h.stateOf("task")
}

func (h *passHarness) stateOf(slug string) RunState {
	h.t.Helper()
	return h.stateRecord().Runs[slug]
}

func (h *passHarness) stateRecord() State {
	h.t.Helper()
	record, _, err := ReadState(h.d.geom.StatePath)
	if err != nil {
		h.t.Fatalf("ReadState() = %v; want nil", err)
	}
	return record
}

// recordLog makes the harness's daemon record each log line it writes without its timestamp, and returns the recording.
func (h *passHarness) recordLog() *[]string {
	var lines []string
	h.d.geom.LogPath = "/beam/dobby.log"
	h.d.deps.Log = func(path, line string, rotate bool) {
		if path != "/beam/dobby.log" || !rotate {
			h.t.Errorf("Log(%q, _, %v); want the log path with rotate set", path, rotate)
		}
		_, text, _ := strings.Cut(line, " ")
		lines = append(lines, text)
	}
	return &lines
}

// recordOwnLog makes the harness's daemon record its own log lines without their timestamps, and returns the recording.
// It takes either rotate value, since the daemon rotates its own lines only while it holds its lock.
func (h *passHarness) recordOwnLog() *[]string {
	var lines []string
	h.d.deps.Log = func(_, line string, _ bool) {
		_, text, _ := strings.Cut(line, " ")
		lines = append(lines, text)
	}
	return &lines
}

//testtiming:keep pins the changes-only log lines of the pass loop, which the covering tests never assert
func TestLog_ChangesOnly(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("a tick that spawns passes and starts a task logs the start and no pass line", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t, runningRun("r"), runningRun("c"))
		lines := h.recordLog()
		h.fake.tasks = []TaskView{readyTask("a")}
		h.d.owesAll = true

		h.tick(true)

		if len(h.fake.spawned) != 3 {
			t.Fatalf("passes spawned = %d; want the two runs' passes and the task's first pass", len(h.fake.spawned))
		}
		want := []string{"run r: running", "run c: running", "start a"}
		if !slices.Equal(*lines, want) {
			t.Errorf("log lines = %q; want %q", *lines, want)
		}
	})

	t.Run("a run's state change logs once with its producer and an unchanged tick logs nothing", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t, runningRun("task"))
		lines := h.recordLog()
		h.tick(false)
		h.tick(false)
		if want := []string{"run task: running"}; !slices.Equal(*lines, want) {
			t.Fatalf("log lines after two unchanged ticks = %q; want %q", *lines, want)
		}

		h.fake.runs[0].State, h.fake.runs[0].Run, h.fake.runs[0].Producer = "blocked", runfsm.Halted, "Plan"
		h.tick(false)
		h.tick(false)
		if want := []string{"run task: running", "run task: running -> halted at Plan"}; !slices.Equal(*lines, want) {
			t.Errorf("log lines after the change = %q; want %q", *lines, want)
		}
	})

	t.Run("a run no longer listed is forgotten and logs as first seen when it returns", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t, runningRun("task"))
		lines := h.recordLog()
		h.tick(false)
		listed := h.fake.runs
		h.fake.runs = nil
		h.tick(false)
		h.fake.runs = listed
		h.tick(false)
		if want := []string{"run task: running", "run task: running"}; !slices.Equal(*lines, want) {
			t.Errorf("log lines = %q; want %q", *lines, want)
		}
	})

	t.Run("a failing episode logs once and the exit 0 after it logs the recovery", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t, runningRun("task"))
		lines := h.recordLog()
		failing := PassExit{Code: 1, Error: "pre-run refused\nsecond line"}
		h.fake.exits = []PassExit{failing, failing, failing}
		for range 5 {
			h.tick(true)
		}
		want := []string{"run task: running", "pass task failing: pre-run refused second line", "pass task succeeds again"}
		if !slices.Equal(*lines, want) {
			t.Errorf("log lines = %q; want %q", *lines, want)
		}
	})
}

// haltedRun is a run batten blocked at producer, which no trigger gives a pass.
func haltedRun(slug, producer string) RunView {
	return RunView{Slug: slug, State: runStateBlocked, Run: runfsm.Halted, Producer: producer}
}

// narrowedHarness is a pass harness whose listing reads named runs through RunsOf and whose watch reports changes.
// Its changes are taken by the tick's listing, and runsOfErr fails RunsOf while set.
type narrowedHarness struct {
	*passHarness
	changes   WatchChanges
	runsOfErr error
}

func newNarrowedHarness(t *testing.T, runs ...RunView) *narrowedHarness {
	t.Helper()
	h := &narrowedHarness{passHarness: newPassHarness(t, runs...)}
	h.d.changed = func() WatchChanges {
		taken := h.changes
		h.changes = WatchChanges{}
		return taken
	}
	h.d.deps.RunsOf = func(slugs []string) ([]RunView, error) {
		if h.runsOfErr != nil {
			return nil, h.runsOfErr
		}
		return slices.DeleteFunc(h.fake.listed(), func(run RunView) bool { return !slices.Contains(slugs, run.Slug) }), nil
	}
	return h
}

// producers returns the producer of each run the last tick listed, by slug.
func (h *narrowedHarness) producers() map[string]string {
	listed := map[string]string{}
	for _, run := range h.d.listedRuns {
		listed[run.Slug] = run.Producer
	}
	return listed
}

// moveEveryRun moves every fake run to producer, so a listing that reads a run again shows it there.
func (h *narrowedHarness) moveEveryRun(producer string) {
	for i := range h.fake.runs {
		h.fake.runs[i].Producer = producer
	}
}

func TestDrivePasses_ReadsAgainOnlyTheRunsThatChanged(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		probe   bool
		changes WatchChanges
		gone    bool
		want    map[string]string
	}{
		{"AChangeNamingOneRunReadsThatRunAlone", false, WatchChanges{Slugs: []string{"a"}}, false, map[string]string{"a": "Land", "b": "Plan"}},
		{"AChangeThatMayTouchEveryRunReadsEveryRun", false, WatchChanges{All: true}, false, map[string]string{"a": "Land", "b": "Land"}},
		{"AProbeTickReadsEveryRun", true, WatchChanges{}, false, map[string]string{"a": "Land", "b": "Land"}},
		{"ATickWithNoChangeKeepsEveryView", false, WatchChanges{}, false, map[string]string{"a": "Plan", "b": "Plan"}},
		{"ANamedRunNoLongerListedLeavesTheListing", false, WatchChanges{Slugs: []string{"a"}}, true, map[string]string{"b": "Plan"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newNarrowedHarness(t, haltedRun("a", "Plan"), haltedRun("b", "Plan"))
			h.tick(true)

			h.moveEveryRun("Land")
			if tt.gone {
				h.fake.runs = h.fake.runs[1:]
			}
			h.changes = tt.changes
			h.tick(tt.probe)

			if got := h.producers(); !maps.Equal(got, tt.want) {
				t.Errorf("listed producers = %v; want %v", got, tt.want)
			}
		})
	}

	t.Run("a pass exit names its run", func(t *testing.T) {
		t.Parallel()
		h := newNarrowedHarness(t, runningRun("a"), haltedRun("b", "Plan"))
		h.tick(true)
		if len(h.fake.spawnsOf("a")) != 1 {
			t.Fatalf("passes of a after the probe tick = %v; want one", h.fake.spawnsOf("a"))
		}

		h.moveEveryRun("Land")
		h.tick(false)

		if got, want := h.producers(), map[string]string{"a": "Land", "b": "Plan"}; !maps.Equal(got, want) {
			t.Errorf("listed producers = %v; want %v", got, want)
		}
	})

	t.Run("a failed listing has the next tick read every run", func(t *testing.T) {
		t.Parallel()
		h := newNarrowedHarness(t, haltedRun("a", "Plan"), haltedRun("b", "Plan"))
		h.tick(true)

		h.runsOfErr = errors.New("unreadable")
		h.changes = WatchChanges{Slugs: []string{"a"}}
		h.failingTick(false)

		h.runsOfErr = nil
		h.moveEveryRun("Land")
		h.tick(false)

		if got, want := h.producers(), map[string]string{"a": "Land", "b": "Land"}; !maps.Equal(got, want) {
			t.Errorf("listed producers = %v; want %v", got, want)
		}
	})

	t.Run("a named run the read leaves out is listed again by the next tick", func(t *testing.T) {
		t.Parallel()
		h := newNarrowedHarness(t, haltedRun("a", "Plan"), haltedRun("b", "Plan"))
		h.tick(true)

		h.d.deps.RunsOf = func([]string) ([]RunView, error) { return nil, nil }
		h.moveEveryRun("Land")
		h.changes = WatchChanges{Slugs: []string{"a"}}
		h.tick(false)
		if got, want := h.producers(), map[string]string{"b": "Plan"}; !maps.Equal(got, want) {
			t.Fatalf("listed producers after the read left a out = %v; want %v", got, want)
		}

		h.tick(false)
		if got, want := h.producers(), map[string]string{"a": "Land", "b": "Land"}; !maps.Equal(got, want) {
			t.Errorf("listed producers after the next tick = %v; want %v", got, want)
		}
	})

	t.Run("a named run the last listing lacked joins the kept runs", func(t *testing.T) {
		t.Parallel()
		h := newNarrowedHarness(t, haltedRun("a", "Plan"), haltedRun("b", "Plan"))
		h.tick(true)

		h.fake.runs = append(h.fake.runs, haltedRun("c", "Land"))
		h.changes = WatchChanges{Slugs: []string{"c"}}
		h.tick(false)

		if got, want := h.producers(), map[string]string{"a": "Plan", "b": "Plan", "c": "Land"}; !maps.Equal(got, want) {
			t.Errorf("listed producers = %v; want %v", got, want)
		}
	})

	// Each row leaves a tick owing a listing of every run, and a change naming one run follows it.
	fullReads := []struct {
		name    string
		arrange func(h *narrowedHarness)
	}{
		{"ATickThatOwesEveryRunAFullPass", func(h *narrowedHarness) { h.d.owesAll = true }},
		{"NoWatchToTakeChangesFrom", func(h *narrowedHarness) { h.d.changed = nil }},
		{"ATickThatHeldItsScheduling", func(h *narrowedHarness) {
			h.d.adoptHolds = true
			h.tick(false)
			h.d.adoptHolds = false
		}},
		{"AFullListingThatFailed", func(h *narrowedHarness) {
			listAll := h.d.deps.Runs
			h.d.deps.Runs = func() ([]RunView, error) { return nil, errors.New("unreadable") }
			h.failingTick(true)
			h.d.deps.Runs = listAll
		}},
	}
	for _, tt := range fullReads {
		t.Run("ReadsEveryRunAfter"+tt.name, func(t *testing.T) {
			t.Parallel()
			h := newNarrowedHarness(t, haltedRun("a", "Plan"), haltedRun("b", "Plan"))
			h.tick(true)
			tt.arrange(h)

			h.moveEveryRun("Land")
			h.changes = WatchChanges{Slugs: []string{"a"}}
			h.tick(false)

			if got, want := h.producers(), map[string]string{"a": "Land", "b": "Land"}; !maps.Equal(got, want) {
				t.Errorf("listed producers = %v; want %v", got, want)
			}
		})
	}
}

func TestDrivePasses_RecordsTheListingItRead(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	h := newPassHarness(t, haltedRun("a", "Plan"), haltedRun("b", "Plan"))
	h.d.geom.ListingPath = filepath.Join(t.TempDir(), ListingFileName)
	h.d.startTicks = "ticks-1"
	check := func(read string, want map[string]string) {
		t.Helper()
		recorded, found, err := ReadListing(h.d.geom.ListingPath)
		if err != nil || !found {
			t.Fatalf("ReadListing() %s = _, %v, %v; want the record", read, found, err)
		}
		if recorded.PID != os.Getpid() || recorded.StartTicks != "ticks-1" {
			t.Errorf("recorded stamp %s = %d, %q; want this process, %d, \"ticks-1\"", read, recorded.PID, recorded.StartTicks, os.Getpid())
		}
		if !recorded.WrittenAt.Equal(h.clock.now()) {
			t.Errorf("recorded write time %s = %v; want the tick's time %v", read, recorded.WrittenAt, h.clock.now())
		}
		got := map[string]string{}
		for _, run := range recorded.Runs {
			got[run.Slug] = run.Producer
		}
		if !maps.Equal(got, want) {
			t.Errorf("recorded producers %s = %v; want %v", read, got, want)
		}
	}

	h.tick(true)
	check("after the first tick", map[string]string{"a": "Plan", "b": "Plan"})

	h.fake.runs[0].Producer = "Land"
	h.fake.runs = h.fake.runs[:1]
	h.tick(true)
	check("after a tick that read a change", map[string]string{"a": "Land"})

	// A tick whose runs are unchanged writes nothing, so a removed record stays removed.
	if err := os.Remove(h.d.geom.ListingPath); err != nil {
		t.Fatalf("remove the listing record: %v", err)
	}
	h.tick(true)
	if _, found, err := ReadListing(h.d.geom.ListingPath); err != nil || found {
		t.Errorf("ReadListing() after a tick with unchanged runs = _, %v, %v; want not found, as nothing was written", found, err)
	}

	// A write that fails is retried by the next tick, though the runs did not change since the failed one.
	goodPath := h.d.geom.ListingPath
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatalf("write %s: %v", blocker, err)
	}
	h.d.geom.ListingPath = filepath.Join(blocker, ListingFileName)
	h.fake.runs[0].Producer = "Plan"
	h.tick(true)
	h.d.geom.ListingPath = goodPath
	h.tick(true)
	check("after the retry of a failed write", map[string]string{"a": "Plan"})
}

func runningRun(slug string) RunView {
	return RunView{Slug: slug, State: runStateRunning, Run: runfsm.Running, Verdict: actVerdict, Producer: producerRunShed}
}

func TestDrivePasses_ExitHandling(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("a dobby start owes every listed run a full pass and a re-exec owes none", func(t *testing.T) {
		t.Parallel()
		started := newPassHarness(t, runningRun("a"), runningRun("b"))
		started.d.owesAll = true
		started.tick(false)
		if got := started.fake.spawned; len(got) != 2 || got[0].continuePass || got[1].continuePass {
			t.Errorf("passes after a start = %+v; want a full pass for each of the two runs", got)
		}

		reexec := newPassHarness(t, runningRun("a"), runningRun("b"))
		reexec.tick(true)
		if got := reexec.fake.spawned; len(got) != 2 || !got[0].continuePass || !got[1].continuePass {
			t.Errorf("passes after a re-exec = %+v; want a continue pass for each of the two runs", got)
		}
		if reexec.stateOf("a").FullPassOwed {
			t.Errorf("a re-exec owes a full pass; want none")
		}
	})

	t.Run("a recorded sleep owes every run a full pass", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t, runningRun("task"))
		h.d.owesAll = true
		h.tick(true)
		h.tick(true)
		h.clock.suspend(5 * time.Minute)
		h.tick(true)
		h.tick(true)
		spawned := h.fake.spawnsOf("task")
		if len(spawned) < 3 || spawned[0].continuePass || !spawned[1].continuePass || spawned[2].continuePass {
			t.Errorf("passes = %+v; want a full pass at the start, a continue pass, and a full pass once the sleep is seen", spawned)
		}
	})

	t.Run("a refused continue pass owes a full pass and counts no failure", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t, runningRun("task"))
		h.fake.exits = []PassExit{{Code: PassExitContinueRefused, Error: "not a run dobby may continue"}}
		h.tick(true)
		h.tick(true)
		spawned := h.fake.spawnsOf("task")
		if len(spawned) != 2 || !spawned[0].continuePass || spawned[1].continuePass {
			t.Errorf("passes = %+v; want a continue pass and then a full pass", spawned)
		}
		if rs := h.state(); rs.FailingPassCount != 0 || len(h.fake.notices) != 0 {
			t.Errorf("failures, notices = %d, %d; want none", rs.FailingPassCount, len(h.fake.notices))
		}
	})

	t.Run("a first pass's exit gives its listed run a pass without a probe tick", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t)
		h.fake.tasks = []TaskView{readyTask("a")}
		h.tick(true)

		run := runningRun("a")
		run.HistoryLen = 1
		h.fake.runs, h.fake.tasks, h.fake.statuses["a"] = []RunView{run}, nil, true
		h.tick(false)

		if got := h.fake.spawnsOf("a"); len(got) != 2 || !got[1].continuePass {
			t.Errorf("passes = %+v; want the first pass and then a continue pass", got)
		}
	})

	t.Run("a full pass that exits 0 clears the owed full pass and spawns with no reopen", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t, runningRun("task"))
		h.d.owesAll = true
		h.tick(true)
		h.tick(true)
		if h.state().FullPassOwed {
			t.Errorf("FullPassOwed = true after a full pass exited 0; want it cleared")
		}
		if first := h.fake.spawnsOf("task")[0]; first.continuePass || first.noReopen {
			t.Errorf("first pass = %+v; want a full pass with no reopen flag", first)
		}
	})

	t.Run("a replaced binary holds every pass, and the exit that called for a run's next pass stands until the hold lifts", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t, runningRun("task"))
		h.tick(true)

		logged := h.recordOwnLog()
		replaced := true
		h.d.deps.BinaryReplaced = func() bool { return replaced }
		advanced := runningRun("task")
		advanced.HistoryLen = 1
		h.fake.runs = []RunView{advanced}
		h.tick(false)
		h.tick(false)
		if got := h.fake.spawnsOf("task"); len(got) != 1 {
			t.Fatalf("passes while the binary is replaced = %+v; want only the first", got)
		}

		replaced = false
		h.tick(false)
		if got := h.fake.spawnsOf("task"); len(got) != 2 {
			t.Errorf("passes on the first tick after the hold lifted = %+v; want the run's next pass", got)
		}
		want := []string{
			"a replaced lym binary holds every pass until the re-exec, for 4m0s at most",
			"the hold for the re-exec ended after 20s: the lym binary did not read replaced on this tick",
		}
		if !slices.Equal(*logged, want) {
			t.Errorf("log lines of the hold = %q; want %q", *logged, want)
		}
	})

	t.Run("a replaced binary's hold lasts four minutes at most, and one tick that does not read it replaced starts a fresh bound", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t, runningRun("task"))
		h.tick(true)

		logged := h.recordOwnLog()
		replaced := true
		h.d.deps.BinaryReplaced = func() bool { return replaced }
		advanced := runningRun("task")
		advanced.HistoryLen = 1
		h.fake.runs = []RunView{advanced}
		h.tick(false)
		h.clock.sleep(context.Background(), 2*time.Minute+50*time.Second)
		h.tick(false)
		if got := h.fake.spawnsOf("task"); len(got) != 1 {
			t.Fatalf("passes after the hold stood 3m0s = %+v; want only the first", got)
		}

		replaced = false
		h.tick(false)
		if got := h.fake.spawnsOf("task"); len(got) != 2 {
			t.Fatalf("passes on the tick that did not read the binary replaced =%+v; want the run's next pass", got)
		}

		replaced = true
		advanced.HistoryLen = 2
		h.fake.runs = []RunView{advanced}
		h.tick(false)
		h.clock.sleep(context.Background(), 3*time.Minute)
		h.tick(false)
		if got := h.fake.spawnsOf("task"); len(got) != 2 {
			t.Fatalf("passes after the fresh hold stood 3m10s = %+v; want none since it started", got)
		}

		h.clock.sleep(context.Background(), time.Minute)
		h.tick(false)
		if got := h.fake.spawnsOf("task"); len(got) != 3 {
			t.Errorf("passes after the fresh hold stood 4m20s = %+v; want the run's next pass", got)
		}
		want := []string{
			"a replaced lym binary holds every pass until the re-exec, for 4m0s at most",
			"the hold for the re-exec ended after 3m10s: the lym binary did not read replaced on this tick",
			"a replaced lym binary holds every pass until the re-exec, for 4m0s at most",
			"passes start again: the hold for the re-exec stood 4m20s; the re-exec waits for a moment with no pass in flight",
		}
		if !slices.Equal(*logged, want) {
			t.Errorf("log lines of the hold = %q; want %q", *logged, want)
		}
	})

	t.Run("a panicked pass halts its run past a status write of its own image and holds every pass until the re-exec", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t, runningRun("task"), runningRun("other"))
		reexecs := 0
		h.d.deps.Reexec = func(func(), func(error)) { reexecs++ }
		h.fake.hold = true
		h.tick(true)
		h.fake.open["task"] <- PassExit{Code: PassExitPanicked, Error: "boom"}
		h.tick(true)
		h.d.reexecWhenIdle(context.Background())
		if reexecs != 0 {
			t.Fatalf("re-execs with another pass in flight = %d; want 0", reexecs)
		}
		if rs := h.state(); rs.PassPanic == nil || rs.PassPanic.Error != "boom" || rs.FailingPassCount != 0 {
			t.Errorf("state after the panicked exit = %+v; want a halt mark carrying the text and no failing pass", rs)
		}
		if len(h.fake.notices) != 1 || !strings.HasPrefix(h.fake.notices[0], "task: a batten pass panicked: boom; the dobby halts the run") {
			t.Errorf("notices = %q; want one naming the run, the text and the halt", h.fake.notices)
		}

		// A write by a goroutine of the panicked pass, still running in this image, lifts nothing.
		h.fake.runs[0].StatusModified = h.clock.now()
		h.fake.open["other"] <- PassExit{}
		h.fake.hold = false
		h.tick(true)
		h.d.reexecWhenIdle(context.Background())
		if got := len(h.fake.spawned); got != 2 || reexecs != 1 {
			t.Fatalf("passes, re-execs once the other pass exited = %d, %d; want no new pass and one re-exec", got, reexecs)
		}

		h.restartDobby()
		h.fake.runs[0].LoopLockHeld = true
		h.tick(true)
		if got, others := len(h.fake.spawnsOf("task")), len(h.fake.spawnsOf("other")); got != 1 || others != 2 {
			t.Fatalf("passes of the halted run, of the other run after the re-exec = %d, %d; want 1, 2", got, others)
		}
		// A step of the run's shed loop, which outlived the panicked image, lifts nothing, during the loop or after it.
		h.fake.runs[0].StatusModified = h.clock.now()
		h.tick(true)
		h.fake.runs[0].LoopLockHeld = false
		h.tick(true)
		if got := len(h.fake.spawnsOf("task")); got != 1 {
			t.Fatalf("passes of the halted run after its loop's status write = %d; want 1", got)
		}
		h.fake.runs[0].StatusModified = h.clock.now()
		h.tick(false)
		if got := len(h.fake.spawnsOf("task")); got != 2 || h.state().PassPanic != nil {
			t.Errorf("passes of the run after a status write past the baseline = %d, mark = %+v; want 2 and the mark gone", got, h.state().PassPanic)
		}
	})

	t.Run("a failed panic re-exec releases the passes and is tried again a probe interval later", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t, runningRun("task"), runningRun("other"))
		reexecs := 0
		h.d.deps.CheckBinary = func(func(), func(error)) {}
		h.d.deps.Reexec = func(_ func(), failed func(error)) {
			reexecs++
			failed(errors.New("text file busy"))
		}
		h.fake.hold = true
		h.tick(true)
		h.fake.open["task"] <- PassExit{Code: PassExitPanicked, Error: "boom"}
		h.fake.open["other"] <- PassExit{}
		h.fake.hold = false
		h.tick(true)
		h.d.reexecWhenIdle(context.Background())
		h.d.reexecWhenIdle(context.Background())
		if reexecs != 1 {
			t.Fatalf("re-execs within the probe interval of the failed one = %d; want 1", reexecs)
		}

		// The loop sleeps at least a probe interval, so the retry is due at the next timer tick, which must still start passes.
		h.clock.sleep(context.Background(), h.d.probe)
		h.tick(true)
		if got := len(h.fake.spawnsOf("other")); got != 2 {
			t.Fatalf("passes of the other run on the probe tick after the failed re-exec = %d; want 2", got)
		}
		h.tick(true)
		h.d.reexecWhenIdle(context.Background())
		if reexecs != 2 || len(h.fake.notices) != 2 {
			t.Errorf("re-execs, notices after that tick = %d, %q; want 2, and the halt's and one failure's", reexecs, h.fake.notices)
		}
	})

	t.Run("an origin-wait or owned-elsewhere exit owes the catch-up", func(t *testing.T) {
		t.Parallel()
		for _, code := range []int{PassExitOriginWait, PassExitCatchUpRefused, PassExitOwnedElsewhere} {
			h := newPassHarness(t, runningRun("task"))
			catchUps := 0
			h.d.deps.CatchUp = fakeCatchUpDeps(func() error { catchUps++; return nil })
			h.fake.exits = []PassExit{{Code: code}}
			h.tick(true)
			h.tick(true)
			if catchUps != 0 {
				t.Fatalf("catch-ups in the tick that read exit %d = %d; want none before the next tick", code, catchUps)
			}
			h.tick(true)
			if catchUps != 1 {
				t.Errorf("catch-ups after exit %d = %d; want 1", code, catchUps)
			}
		}
	})

	t.Run("an origin-wait exit counts no failure and sends no notice", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t, runningRun("task"))
		h.fake.exits = []PassExit{{Code: PassExitOriginWait}, {Code: PassExitOriginWait}, {Code: PassExitOriginWait}, {Code: PassExitOriginWait}}
		for range 5 {
			h.tick(true)
		}
		if rs := h.state(); rs.FailingPassCount != 0 || len(h.fake.notices) != 0 {
			t.Errorf("failures, notices = %d, %d; want none", rs.FailingPassCount, len(h.fake.notices))
		}
	})

	t.Run("a failed full pass is retried as a full pass on the next probe tick", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t, runningRun("task"))
		h.d.owesAll = true
		h.fake.exits = []PassExit{{Code: 1, Error: "boom"}}
		h.tick(false)
		h.tick(true)
		spawned := h.fake.spawnsOf("task")
		if len(spawned) != 2 || spawned[1].continuePass {
			t.Errorf("passes = %+v; want the retry to be a full pass", spawned)
		}
	})

	t.Run("a covered or live-driver exit counts no failure and sends no notice", func(t *testing.T) {
		t.Parallel()
		for _, code := range []int{PassExitCovered, PassExitDriverLive} {
			h := newPassHarness(t, runningRun("task"))
			exit := PassExit{Code: code, Error: "refused"}
			h.fake.exits = []PassExit{exit, exit, exit, exit}
			for range 5 {
				h.tick(true)
			}
			if rs := h.state(); rs.FailingPassCount != 0 || len(h.fake.notices) != 0 {
				t.Errorf("failures, notices after exit %d = %d, %d; want none", code, rs.FailingPassCount, len(h.fake.notices))
			}
		}
	})

	t.Run("three failures with one text send one notice, a fourth none, and an exit 0 clears the count and the noticed text", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t, runningRun("task"))
		failing := PassExit{Code: 1, Error: "pre-run refused"}
		h.fake.exits = []PassExit{failing, failing, failing, failing, failing}
		for range 3 {
			h.tick(true)
		}
		if len(h.fake.notices) != 0 {
			t.Fatalf("notices after two failures = %d; want 0", len(h.fake.notices))
		}
		h.tick(true)
		if len(h.fake.notices) != 1 || !strings.Contains(h.fake.notices[0], "task: batten pass keeps failing: pre-run refused; way forward:") {
			t.Fatalf("notices after three failures = %q; want one naming the run and the text", h.fake.notices)
		}
		h.tick(true)
		h.tick(true)
		if len(h.fake.notices) != 1 {
			t.Errorf("notices after a fourth failure = %d; want still 1", len(h.fake.notices))
		}

		h.fake.exits = nil
		h.tick(true)
		h.tick(true)
		if rs := h.state(); rs.FailingPassCount != 0 || rs.FailingPassError != "" || len(rs.Noticed) != 0 {
			t.Errorf("state after an exit 0 = %+v; want the count and the noticed texts cleared", rs)
		}
	})

	t.Run("a run dropped from the listing is no longer passed", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t, runningRun("kept"), runningRun("dropped"))
		h.d.owesAll = true
		h.tick(true)
		h.fake.runs = h.fake.runs[:1]
		h.tick(true)
		h.tick(true)
		if got := len(h.fake.spawnsOf("dropped")); got != 1 {
			t.Errorf("passes of the dropped run = %d; want only the one before it was dropped", got)
		}
		if record, _, err := ReadState(h.d.geom.StatePath); err != nil {
			t.Fatalf("ReadState() = %v; want nil", err)
		} else if _, found := record.Runs["dropped"]; found {
			t.Errorf("state still holds the dropped run: %+v", record.Runs)
		}
	})

	t.Run("a dobby whose runs are all halted is idle for the backoff and one with a passable run is busy", func(t *testing.T) {
		t.Parallel()
		halted := runningRun("task")
		halted.State = "blocked"
		idle := newPassHarness(t, halted)
		idle.tick(true)
		if idle.d.inFlight {
			t.Errorf("inFlight = true with every run halted; want false")
		}

		busy := newPassHarness(t, runningRun("task"))
		busy.fake.hold = true
		busy.tick(true)
		if !busy.d.inFlight {
			t.Errorf("inFlight = false with a pass in flight; want true")
		}
	})

	t.Run("a lift while a pass is in flight gives the run its pass once that pass exits", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t, runningRun("task"))
		h.fake.hold = true
		h.tick(true)
		h.fake.runs[0].Covered = true
		h.tick(false)
		h.fake.runs[0].Covered = false
		h.tick(false)
		if got := len(h.fake.spawned); got != 1 {
			t.Fatalf("passes with one in flight across a lift = %d; want 1", got)
		}

		h.fake.open["task"] <- PassExit{}
		h.fake.hold = false
		h.tick(false)
		if got := len(h.fake.spawned); got != 2 {
			t.Errorf("passes after the in-flight pass exited = %d; want the lift's pass, 2", got)
		}
		if got := h.fake.spawned[1]; got.continuePass {
			t.Errorf("the lift's pass = %+v; want a full pass", got)
		}
	})

	t.Run("a lift seen while the run is not running gives no pass once it runs again", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t, runningRun("task"))
		h.tick(true)
		h.fake.runs[0].Covered = true
		h.tick(false)
		h.fake.runs[0].Covered = false
		h.fake.runs[0].State = "blocked"
		h.tick(false)
		h.fake.runs[0].State = runStateRunning
		h.tick(true)
		spawned := h.fake.spawnsOf("task")
		if len(spawned) != 2 || !spawned[1].continuePass {
			t.Errorf("passes = %+v; want a continue pass at the first probe tick and a continue pass after the run runs again", spawned)
		}
	})

	t.Run("a lift seen while the verdict waits gives no pass once it acts again", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t, runningRun("task"))
		h.tick(true)
		h.fake.runs[0].Covered = true
		h.tick(false)
		h.fake.runs[0].Covered = false
		h.fake.runs[0].Verdict = waitVerdict(runfsm.ReasonCancelling)
		h.tick(false)
		h.fake.runs[0].Verdict = actVerdict
		h.tick(true)
		spawned := h.fake.spawnsOf("task")
		if len(spawned) != 2 || !spawned[1].continuePass {
			t.Errorf("passes = %+v; want a continue pass at the first probe tick and a continue pass once the verdict acts", spawned)
		}
	})

	t.Run("a lift seen by a paused run whose work reached its parent gives no pass", func(t *testing.T) {
		t.Parallel()
		run := runningRun("task")
		run.State, run.Run, run.ReachedParent = runStatePaused, runfsm.Paused, true
		run.Verdict = waitVerdict(runfsm.ReasonPaused)
		h := newPassHarness(t, run)
		h.fake.runs[0].Covered = true
		h.tick(false)
		h.fake.runs[0].Covered = false
		h.tick(false)
		h.tick(true)
		if got := len(h.fake.spawned); got != 0 {
			t.Errorf("passes after the lift = %d; want 0", got)
		}
	})
}
