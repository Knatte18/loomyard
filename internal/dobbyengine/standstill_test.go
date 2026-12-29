// standstill_test.go pins the steps the dobby takes while a goal project stands still.

package dobbyengine

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestStandstill_WakesTheOrchThenRestartsItThenTellsTheOperator(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	h, _, s := newKnockOffHarness(t)
	auto, restarts := false, 0
	h.d.deps.Module.Runs = func() bool { return auto }
	h.d.deps.Goals.RestartOrch = func() error {
		restarts++
		return nil
	}
	var filed, closed []string
	h.d.deps.WaitReminders.FileNote = func(_ context.Context, note UserNote) error {
		filed = append(filed, note.Title+"|"+note.Run)
		return nil
	}
	h.d.deps.WaitReminders.CloseNote = func(_ context.Context, slug string) error {
		closed = append(closed, slug)
		return nil
	}
	s.orchReading = OrchReading{Worktree: "prime", Live: true}
	halted := "halted · Run-Shed"
	member := memberTask("task", "game")
	member.Status = &halted
	h.fake.runs = []RunView{haltedRun("task", producerRunShed)}
	h.fake.maxRuns = 3
	h.fake.tasks = []TaskView{{Slug: "game", Kind: "project", GoalStands: true}, member}
	wakes := func() int {
		return len(slices.DeleteFunc(slices.Clone(h.fake.notices), func(line string) bool { return !strings.HasPrefix(line, "project game stands still") }))
	}
	// check compares what the standstill has led to so far.
	check := func(when string, wantWakes, wantRestarts, wantTold int) {
		t.Helper()
		posts := slices.DeleteFunc(slices.Clone(s.slack), func(line string) bool { return !strings.HasPrefix(line, knockOffPrefix+" game standstill: ") })
		if wakes() != wantWakes || restarts != wantRestarts || len(filed) != wantTold || len(posts) != wantTold {
			t.Fatalf("%s: %d wakes, %d restarts, notes %q, posts %q; want %d, %d and %d of each",
				when, wakes(), restarts, filed, posts, wantWakes, wantRestarts, wantTold)
		}
	}

	h.tick(true)
	h.tickAfter(time.Hour)
	check("with auto off", 0, 0, 0)
	auto = true
	h.tick(true)
	h.tickAfter(4 * time.Minute)
	check("within the first minutes", 0, 0, 0)
	h.tickAfter(2 * time.Minute)
	check("before ten minutes have passed", 1, 0, 0)

	// The orch leaves its mail unread, so it is started anew and woken once more, but not in the middle of a turn.
	s.orchReading.UnreadSince, s.orchReading.TurnRunning = h.clock.now(), true
	h.tickAfter(11 * time.Minute)
	check("with a turn in progress", 1, 0, 0)
	s.orchReading.TurnRunning = false
	h.tickAfter(time.Minute)
	check("with a silent orch", 2, 1, 0)
	h.tickAfter(11 * time.Minute)
	h.tickAfter(time.Hour)
	check("after a start that did not help", 2, 1, 1)
	if want := []string{"Project game stands still|"}; !slices.Equal(filed, want) {
		t.Errorf("user notes = %q; want %q, which stands outside the project", filed, want)
	}

	h.fake.tasks = append(h.fake.tasks, memberTask("next", "game"))
	h.tick(true)
	if len(closed) != 1 || len(h.stateRecord().Standstills) != 0 {
		t.Errorf("once a task started: notes closed %q, standstills %+v; want the note closed and none left", closed, h.stateRecord().Standstills)
	}

	// standing returns a harness with auto on over a live orch, whose goal project holds member.
	standing := func(t *testing.T, member TaskView) (*passHarness, *knockOffFake) {
		h, _, s := newKnockOffHarness(t)
		h.d.deps.Module.Runs = func() bool { return true }
		s.orchReading = OrchReading{Worktree: "prime", Live: true}
		h.fake.runs = nil
		h.fake.tasks = []TaskView{{Slug: "game", Kind: "project", GoalStands: true}, member}
		return h, s
	}
	elsewhere := memberTask("task", "game")
	elsewhere.Status = &halted
	ready := memberTask("task", "game")
	childBeam := memberTask("child", "game")
	runShed := "running · Run-Shed"
	childBeam.Kind, childBeam.Status = "project", &runShed
	// waitsOnMembers gives the child beam a run that only waits on its members.
	waitsOnMembers := func(h *passHarness) {
		run := runningRun("child")
		run.WaitsOnOthers = true
		h.fake.runs = []RunView{run}
	}
	for _, tt := range []struct {
		name    string
		member  TaskView
		maxRuns int
		setUp   func(h *passHarness)
		// want is the part the one wake holds, empty where the project moves and no wake goes out.
		want string
	}{
		{name: "a child beam that only waits on its members", member: childBeam, maxRuns: 3, setUp: waitsOnMembers, want: "nothing runs, and no run of it is at work"},
		// This dobby's own max_runs does not bind the dobby of a child beam.
		{name: "a task waits for its turn in a child beam", member: childBeam, setUp: func(h *passHarness) {
			waitsOnMembers(h)
			queued := memberTask("queued", "child")
			queued.Parent = "child"
			h.fake.tasks = append(h.fake.tasks, queued)
		}},
		{name: "a task waits for its turn in a beam under a child beam", member: childBeam, maxRuns: 3, setUp: func(h *passHarness) {
			waitsOnMembers(h)
			nested := memberTask("nested", "child")
			nested.Kind, nested.Status = "project", &runShed
			queued := memberTask("queued", "nested")
			queued.Parent = "nested"
			h.fake.tasks = append(h.fake.tasks, nested, queued)
		}},
		{name: "a run halted under another dobby", member: elsewhere, maxRuns: 3, want: "nothing runs"},
		{name: "the only task is paused", member: ready, maxRuns: 3, setUp: func(h *passHarness) { h.fake.covers["task"] = true }, want: "nothing runs"},
		{name: "max_runs starts none", member: ready, want: "while beam.max_runs is 0"},
		{name: "hub_max_runs starts none", member: ready, maxRuns: 3, setUp: func(h *passHarness) {
			h.d.deps.HubSlots = func() (HubSlots, error) { return HubSlots{}, nil }
		}, want: "while beam.hub_max_runs is 0"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, _ := standing(t, tt.member)
			h.fake.maxRuns = tt.maxRuns
			if tt.setUp != nil {
				tt.setUp(h)
			}
			h.tick(true)
			h.tickAfter(6 * time.Minute)
			woken := len(h.fake.notices) == 1 && strings.Contains(h.fake.notices[0], tt.want)
			if tt.want == "" && len(h.fake.notices) != 0 || tt.want != "" && !woken {
				t.Errorf("notices = %q; want one wake holding %q, or none where that is empty", h.fake.notices, tt.want)
			}
		})
	}

	t.Run("a wake that cannot be mailed still counts", func(t *testing.T) {
		t.Parallel()
		h, _ := standing(t, elsewhere)
		restarted, down := 0, true
		h.d.deps.Goals.RestartOrch = func() error {
			restarted++
			return nil
		}
		var sent []string
		h.d.deps.Notice = func(_ context.Context, line string) error {
			if down {
				return errors.New("creel is down")
			}
			sent = append(sent, line)
			return nil
		}
		h.tick(true)
		h.tickAfter(6 * time.Minute)
		for range 3 {
			h.tickAfter(11 * time.Minute)
		}
		if restarted != 1 {
			t.Fatalf("restarts after wakes that all failed = %d; want 1", restarted)
		}
		// The orch started anew is sent the line once the mail goes out, and only once.
		down = false
		h.tickAfter(time.Minute)
		h.tickAfter(time.Minute)
		if len(sent) != 1 || !strings.HasPrefix(sent[0], "project game stands still") {
			t.Errorf("notices once the mail goes out = %q; want the one line of the standstill", sent)
		}
	})
}
