// passflow_test.go drives whole ticks over the rig: the plan pass with its starts, holds, notices and reminders,
// and the intake and triage steps at the levels halts and full.

package dobbyengine

import (
	"context"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/autonomyengine"
	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestPassFlow_PlansStartsNoticesAndReminds(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("StartsRefusalsAndAccountWaits", func(t *testing.T) {
		t.Parallel()
		r := newRig(t, nil, withNotices(), withReminders())
		r.fake.tasks = []TaskView{readyTask("a"), readyTask("waiting"), readyTask("refused"), memberTask("l1", "p1"), laneProject("p1")}
		r.fake.exits = []PassExit{{}, {}, {Code: 1, Error: "pre-run refused"}}
		r.fake.statuses = map[string]bool{"a": true, "l1": true}
		r.d.deps.AdmitStart = func(slug string) (StartAdmission, error) {
			return StartAdmission{Admitted: slug != "waiting", Account: "A [1]", Reason: "over its limit"}, nil
		}

		r.tick(true)

		want := []spawnedPass{{slug: "l1"}, {slug: "a"}, {slug: "refused"}}
		if !slices.Equal(r.fake.spawned, want) {
			t.Fatalf("first passes = %+v; want the fast-lane task, then the queue less the waiting one: %+v", r.fake.spawned, want)
		}
		r.fake.tasks = []TaskView{readyTask("waiting"), readyTask("refused")}
		r.tick(true)

		starts := r.stateRecord().Starts
		if len(r.fake.spawned) != 3 || len(r.fake.notices) != 1 {
			t.Errorf("passes, notices after the refusal = %+v, %q; want no retry yet and one notice", r.fake.spawned, r.fake.notices)
		}
		if got := starts["refused"]; got.Refusal != "pre-run refused" || !got.NextTry.After(r.clock.now()) {
			t.Errorf("refused start record = %+v; want the refusal with a pending backoff", got)
		}
		if got := starts["waiting"]; got.AccountWait == nil || got.AccountWait.Account != "A [1]" || !got.NextTry.IsZero() {
			t.Errorf("waiting start record = %+v; want the account wait and no backoff", got)
		}
	})

	t.Run("HoldsKeepAReadyTaskWaiting", func(t *testing.T) {
		t.Parallel()
		r := newRig(t, nil)
		r.fake.tasks = []TaskView{readyTask("a")}
		hub := HubSlots{MaxRuns: 1, OtherRuns: 1}
		r.d.deps.HubSlots = func() (HubSlots, error) { return hub, nil }
		r.tick(true)

		hub.OtherRuns = 0
		r.fake.taskHeadroom = 500
		r.fake.limit, r.fake.limitFound = proc.TaskLimit{Current: 2997, Max: 3000, Cgroup: "/user.slice"}, true
		r.tick(true)

		r.fake.limitFound = false
		r.fake.maxRuns = 2
		r.fake.runs = []RunView{parkedAheadRun("p1"), parkedAheadRun("p2")}
		r.fake.tasks = []TaskView{aheadTask("a", "dep")}
		r.tick(true)

		if len(r.fake.spawned) != 0 || len(r.stateRecord().Starts) != 0 {
			t.Fatalf("passes, start records under the holds = %+v, %+v; want none", r.fake.spawned, r.stateRecord().Starts)
		}
		r.fake.runs = nil
		r.tick(true)
		if len(r.fake.spawnsOf("a")) != 1 {
			t.Errorf("passes once no hold stands = %+v; want the task started", r.fake.spawned)
		}
	})

	t.Run("AnUnreachableOriginOwesTheCatchUpOnce", func(t *testing.T) {
		t.Parallel()
		r := newRig(t, nil)
		r.fake.tasks = []TaskView{readyTask("a")}
		stopped := PassExit{Code: PassExitOriginWait, Error: "origin is unreachable"}
		r.fake.exits = []PassExit{stopped, stopped}
		pulls := 0
		r.d.deps.CatchUp = fakeCatchUpDeps(func() error { pulls++; return nil })

		for range 4 {
			r.tick(true)
		}

		if pulls != 1 || len(r.fake.spawned) != 2 || len(r.fake.notices) != 1 {
			t.Errorf("catch-ups, passes, notices = %d, %d, %q; want 1, 2 and one for the second stop", pulls, len(r.fake.spawned), r.fake.notices)
		}
		if got := r.stateRecord().Starts["a"]; !got.NextTry.After(r.clock.now()) {
			t.Errorf("start record = %+v; want a backoff", got)
		}
	})

	t.Run("ADeferredBoardPushSyncsTheBoardOnce", func(t *testing.T) {
		t.Parallel()
		r := newRig(t, nil)
		r.fake.tasks = []TaskView{readyTask("a")}
		deferred := PassExit{Code: PassExitBoardPushDeferred, Error: "a held board lock deferred the push"}
		r.fake.exits = []PassExit{deferred, deferred}
		syncs := 0
		r.d.deps.SyncBoard = func() error { syncs++; return nil }

		for range 3 {
			r.tick(true)
		}

		if syncs != 1 || len(r.fake.spawned) != 2 || len(r.fake.notices) != 1 {
			t.Errorf("syncs, passes, notices = %d, %d, %q; want 1, 2 and one for the second deferred push", syncs, len(r.fake.spawned), r.fake.notices)
		}
		if got := r.stateRecord().Starts["a"]; !got.NextTry.After(r.clock.now()) {
			t.Errorf("start record = %+v; want a backoff", got)
		}
	})

	t.Run("AFastLaneProjectWithARunGoingKeepsItsPlace", func(t *testing.T) {
		t.Parallel()
		running := "running · Run-Shed"
		busy := memberTask("busy", "p1")
		busy.Status = &running
		r := newRig(t, []RunView{haltedRun("busy", producerRunShed)})
		r.fake.maxRuns = 2
		r.fake.tasks = []TaskView{readyTask("a"), memberTask("l1", "p1"), busy, laneProject("p1")}

		r.tick(true)

		if want := []spawnedPass{{slug: "a"}}; !slices.Equal(r.fake.spawned, want) {
			t.Errorf("first passes = %+v; want %+v", r.fake.spawned, want)
		}
	})

	t.Run("AStalledRunIsNoticedOncePerEpisode", func(t *testing.T) {
		t.Parallel()
		r := newRig(t, []RunView{runningRun("task")}, withNotices())
		r.notices.alive = false
		r.advance(driverStartGrace)

		r.tick(true)
		r.tick(true)

		if !slices.Equal(r.notices.postedSlugs, []string{"task"}) || len(readNoticeKeys(r.notices.marker)) != 1 {
			t.Errorf("notices for %q, marker keys %q; want one for task and one key", r.notices.postedSlugs, readNoticeKeys(r.notices.marker))
		}
	})

	t.Run("AnOperatorWaitIsRemindedOnceItsIntervalPasses", func(t *testing.T) {
		t.Parallel()
		r := newRig(t, []RunView{runningRun("task")}, withReminders())

		r.minutes(29)
		if len(r.reminders.posts) != 0 {
			t.Fatalf("reminders inside the interval = %q; want none", r.reminders.posts)
		}
		r.minutes(2)

		if len(r.reminders.posts) != 1 {
			t.Errorf("reminders = %q; want one", r.reminders.posts)
		}
		if got := r.stateOf("task").OperatorWait; got.Row != "PR-Review" || got.Since.IsZero() {
			t.Errorf("recorded wait = %+v; want the wait at PR-Review", got)
		}
	})
}

func TestIntakeTriageFlow_ConcludesAndListsAtEachLevel(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// start returns a rig at level whose first tick stamped the triage, then concluded a finished intake on its second.
	// It also returns the lines the autonomy module is handed.
	start := func(t *testing.T, level AutonomyLevel, moduleOff bool) (*rig, *[]autonomyengine.Line) {
		t.Helper()
		r := newRig(t, nil, withIntake(level))
		r.triage.moduleOff = moduleOff
		handed := &[]autonomyengine.Line{}
		hand := r.d.deps.Module.Hand
		r.d.deps.Module.Hand = func(ctx context.Context, line autonomyengine.Line) autonomyengine.Outcome {
			*handed = append(*handed, line)
			return hand(ctx, line)
		}
		r.tick(false)
		r.intake.startAgent(r.clock.now())
		r.intake.writeReport("#5 closed noise\ndone\n")
		r.tick(false)
		if got := r.intake.postsWith(intakeLinePrefix); len(got) != 1 || got[0].level != level {
			t.Fatalf("intake lines = %+v; want one stamped %s", got, level)
		}
		return r, handed
	}
	freshNote := func(r *rig, level AutonomyLevel) NoteView {
		note := bugNoteAt("fresh", "B1", r.clock.now())
		note.Level, note.Triage.Cadence = level, beamsetting.TriageCadenceImmediate
		return note
	}

	t.Run("AtHaltsTheLinesGoToTheOrch", func(t *testing.T) {
		t.Parallel()
		r, handed := start(t, AutonomyHalts, true)
		r.intake.notes = []NoteView{freshNote(r, AutonomyHalts)}

		r.tick(false)

		if len(*handed) != 0 {
			t.Errorf("handed to the module = %+v; want nothing while it does not run", *handed)
		}
		if got := r.intake.postsWith(triageLinePrefix); len(got) != 1 || got[0].level != AutonomyHalts {
			t.Errorf("triage lines = %+v; want one stamped halts", got)
		}
		if seen := r.stateRecord().Triage.Seen; !slices.Equal(seen, []string{"fresh"}) {
			t.Errorf("seen = %v; want [fresh]", seen)
		}
	})

	t.Run("AtFullTheModuleTakesThemAndTheAgentSettles", func(t *testing.T) {
		t.Parallel()
		r, handed := start(t, AutonomyFull, false)
		if len(*handed) != 1 || (*handed)[0].Kind != autonomyengine.LineIntakeConclusion {
			t.Fatalf("handed to the module = %+v; want the intake conclusion", *handed)
		}
		r.intake.notes = []NoteView{freshNote(r, AutonomyFull)}

		r.tick(false)

		if len(*handed) != 2 || (*handed)[1].Kind != autonomyengine.LineTriage || len(r.triage.payloads) != 1 {
			t.Fatalf("handed = %+v, agent starts = %+v; want the triage line starting one agent", *handed, r.triage.payloads)
		}
		writeTriageReport(r.intake, "verdict: settled\nwhy: noise\nnotes:\n  fresh: skipped\n")
		r.tick(false)

		if _, standing := standingRecord(t, r.intake); standing || !slices.Equal(r.triage.shuttle.stopped, []string{"strand-1"}) {
			t.Errorf("record standing %t, strands stopped %q; want the agent concluded", standing, r.triage.shuttle.stopped)
		}
		if seen := r.stateRecord().Triage.Seen; !slices.Equal(seen, []string{"fresh"}) {
			t.Errorf("seen = %v; want [fresh]", seen)
		}
		if got := r.intake.postsWith(triageAgentLinePrefix); len(got) != 1 {
			t.Errorf("settle lines = %+v; want one", r.intake.posts)
		}
	})
}
