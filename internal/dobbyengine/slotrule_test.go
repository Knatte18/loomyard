// slotrule_test.go tables which runs take a slot.

package dobbyengine

import (
	"encoding/json"
	"testing"

	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestSlotRule(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	runs := []struct {
		name   string
		change func(run *RunView)
		// ownedElsewhere marks the run so in the state record, and inFlight has a pass of the dobby's own in flight.
		ownedElsewhere, inFlight bool
		// viewOnly marks a run the dobby itself drops before it counts.
		viewOnly bool
		// own is whether the dobby counts the run, and view whether a view counts it, which sees no pass in flight.
		own, view bool
	}{
		{name: "running", change: func(*RunView) {}, own: true, view: true},
		{name: "halted", change: func(run *RunView) { run.State, run.Run = runStateFailed, runfsm.Halted }, own: true, view: true},
		{name: "status unread", change: func(run *RunView) { *run = RunView{Slug: "r", Unread: "read the status"} }, own: true, view: true},
		{name: "owned elsewhere", change: func(*RunView) {}, ownedElsewhere: true},
		{name: "entry ended", change: func(run *RunView) { run.EntryEnded = true }},
		{name: "entry waits on others", change: func(run *RunView) { run.WaitsOnOthers = true }},
		{name: "review", change: func(run *RunView) { run.Review = true }},
		{name: "listed with NoSlot by an earlier build", change: func(run *RunView) {
			if err := json.Unmarshal([]byte(`{"Slug":"r","State":"running","Run":"running","NoSlot":true}`), run); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "done", change: func(run *RunView) { run.State = runStateDone }, viewOnly: true},
		{name: "done, driver lock held", change: func(run *RunView) { run.State, run.DriverLockHeld = runStateDone, true }, viewOnly: true, view: true},
		{name: "done, pass in flight", change: func(run *RunView) { run.State = runStateDone }, inFlight: true, own: true},
		{name: "cancelled, driver lock held", change: func(run *RunView) { run.State, run.DriverLockHeld = runStateCancelled, true }, viewOnly: true},
		{name: "cancelled, pass in flight", change: func(run *RunView) { run.State = runStateCancelled }, inFlight: true, own: true},
		{name: "parked, dependency pending", change: func(run *RunView) { *run = parkedRun("r", true) }},
		{name: "parked, dependency pending, resuming", change: func(run *RunView) {
			*run = parkedRun("r", true)
			run.DriverLockHeld, run.ChildDriverLockHeld = true, true
		}, inFlight: true},
		{name: "parked, awaiting its resume", change: func(run *RunView) { *run = parkedRun("r", false) }},
		{name: "parked, resume in flight", change: func(run *RunView) { *run = parkedRun("r", false) }, inFlight: true, own: true},
		{name: "parked, driver lock held", change: func(run *RunView) { *run = parkedRun("r", false); run.DriverLockHeld = true }, own: true, view: true},
		{name: "parked, child driver lock held", change: func(run *RunView) { *run = parkedRun("r", false); run.ChildDriverLockHeld = true }, own: true, view: true},
	}
	for _, tt := range runs {
		run := runningRun("r")
		tt.change(&run)
		record := State{Runs: map[string]RunState{"r": {OwnedElsewhere: tt.ownedElsewhere}}}
		if !tt.viewOnly {
			taken := slotsTaken([]RunView{run}, record, func(string) bool { return tt.inFlight })
			if got := taken == 1; got != tt.own {
				t.Errorf("%s: slotsTaken() = %d; want the slot taken = %t", tt.name, taken, tt.own)
			}
		}
		view := BuildView(ViewInput{
			Worktree: "prime", Config: Config{MaxRuns: 1}, Record: record, Runs: []RunView{run},
			Tasks: []TaskView{readyTask("next")}, Covers: func(string) bool { return false },
		})
		if len(view.Waiting) != 1 || view.Waiting[0].AtMaxRuns != tt.view {
			t.Errorf("%s: BuildView() Waiting = %+v; want the next task held at max_runs = %t", tt.name, view.Waiting, tt.view)
		}
	}

	// Each row of facts read one at a time says what the facts read so far decide, or which fact is due next.
	const no, yes, unread = SlotFactNo, SlotFactYes, SlotFactUnread
	facts := []struct {
		name  string
		facts SlotFacts
		takes bool
		next  SlotRead
	}{
		{"entry ended, nothing read", SlotFacts{State: runStateRunning, EntryEnded: true}, false, SlotReadNone},
		{"review, nothing read", SlotFacts{State: runStateRunning, Review: true}, false, SlotReadNone},
		{"waits on others, nothing read", SlotFacts{State: runStateRunning, WaitsOnOthers: true}, false, SlotReadNone},
		{"cancelled, nothing read", SlotFacts{State: runStateCancelled}, false, SlotReadNone},
		{"done, nothing read", SlotFacts{State: runStateDone}, false, SlotReadDriverLock},
		{"done, lock free", SlotFacts{State: runStateDone, DriverLockHeld: no}, false, SlotReadNone},
		{"done, lock unread", SlotFacts{State: runStateDone, DriverLockHeld: unread}, false, SlotReadNone},
		{"done, lock held", SlotFacts{State: runStateDone, DriverLockHeld: yes}, false, SlotReadOwner},
		{"done, lock held, owner unread", SlotFacts{State: runStateDone, DriverLockHeld: yes, OwnedElsewhere: unread}, true, SlotReadNone},
		{"running, nothing read", SlotFacts{State: runStateRunning}, false, SlotReadOwner},
		{"owned elsewhere", SlotFacts{State: runStateRunning, OwnedElsewhere: yes}, false, SlotReadNone},
		{"owner unread", SlotFacts{State: runStateRunning, OwnedElsewhere: unread}, true, SlotReadNone},
		{"owned here", SlotFacts{State: runStateRunning, OwnedElsewhere: no}, false, SlotReadParked},
		{"not parked", SlotFacts{State: runStateRunning, OwnedElsewhere: no, Parked: no}, true, SlotReadNone},
		{"parked unread", SlotFacts{State: runStateRunning, OwnedElsewhere: no, Parked: unread}, true, SlotReadNone},
		{"parked, dependency pending", SlotFacts{State: runStateRunning, OwnedElsewhere: no, Parked: yes, DependencyPending: true}, false, SlotReadNone},
		{"parked, no lock read", SlotFacts{State: runStateRunning, OwnedElsewhere: no, Parked: yes}, false, SlotReadDriverLock},
		{"parked, lock unread", SlotFacts{State: runStateRunning, OwnedElsewhere: no, Parked: yes, DriverLockHeld: unread}, true, SlotReadNone},
		{"parked, lock held", SlotFacts{State: runStateRunning, OwnedElsewhere: no, Parked: yes, DriverLockHeld: yes}, true, SlotReadNone},
		{"parked, lock free", SlotFacts{State: runStateRunning, OwnedElsewhere: no, Parked: yes, DriverLockHeld: no}, false, SlotReadChildDriverLock},
		{"parked, child lock unread", SlotFacts{State: runStateRunning, OwnedElsewhere: no, Parked: yes, DriverLockHeld: no, ChildDriverLockHeld: unread}, true, SlotReadNone},
		{"parked, child lock held", SlotFacts{State: runStateRunning, OwnedElsewhere: no, Parked: yes, DriverLockHeld: no, ChildDriverLockHeld: yes}, true, SlotReadNone},
		{"parked, both locks free", SlotFacts{State: runStateRunning, OwnedElsewhere: no, Parked: yes, DriverLockHeld: no, ChildDriverLockHeld: no}, false, SlotReadNone},
	}
	for _, tt := range facts {
		if takes, next := TakesSlot(tt.facts); takes != tt.takes || next != tt.next {
			t.Errorf("%s: TakesSlot(%+v) = %t, %d; want %t, %d", tt.name, tt.facts, takes, next, tt.takes, tt.next)
		}
	}
}
