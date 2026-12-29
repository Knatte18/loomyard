// loop_catchup_test.go pins when the dobby runs the catch-up from origin and what it holds while one is owed.
// It also pins how the dobby keeps its runs' bolt-hold entries in step with the hold.

package dobbyengine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRun_CatchUp(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("a fresh start runs the catch-up before the first pass, and a re-exec only while a wait is recorded", func(t *testing.T) {
		t.Parallel()
		for _, tt := range []struct {
			name         string
			reexec       bool
			waiting      bool
			wantFirst    string
			wantCatchUps int
		}{
			{"FreshStart", false, false, "catch-up", 1},
			{"ReExec", true, false, "pass r1 continue", 0},
			{"ReExecDuringAWait", true, true, "catch-up", 1},
		} {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h := newLoopHarness(t, 2)
				if tt.reexec {
					err := UpdateState(h.geom.StatePath, func(s *State) error {
						s.PID, s.StartTicks = os.Getpid(), loopStartTicks
						if tt.waiting {
							s.CatchUp = &CatchUpWait{Reason: CatchUpWaitOrigin}
						}
						return nil
					})
					if err != nil {
						t.Fatalf("UpdateState() = %v; want nil", err)
					}
				}
				var events []string
				h.deps.CatchUp = fakeCatchUpDeps(func() error { events = append(events, "catch-up"); return nil })
				h.deps.Runs = func() ([]RunView, error) { return []RunView{runningRun("r1")}, nil }
				h.deps.SpawnPass = func(slug string, continuePass, _ bool) (<-chan PassExit, error) {
					kind := "full"
					if continuePass {
						kind = "continue"
					}
					events = append(events, "pass "+slug+" "+kind)
					exit := make(chan PassExit, 1)
					exit <- PassExit{}
					return exit, nil
				}

				if err := h.run(t); err != nil {
					t.Fatalf("Run() = %v; want nil", err)
				}

				if len(events) == 0 || events[0] != tt.wantFirst {
					t.Errorf("events = %q; want %q first", events, tt.wantFirst)
				}
				if got := strings.Count(strings.Join(events, ";"), "catch-up"); got != tt.wantCatchUps {
					t.Errorf("catch-ups = %d; want %d", got, tt.wantCatchUps)
				}
			})
		}
	})

	t.Run("a fresh start counts a wait from its own failure, not from the one a stopped dobby recorded", func(t *testing.T) {
		t.Parallel()
		h := newLoopHarness(t, 1)
		recorded := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
		err := UpdateState(h.geom.StatePath, func(s *State) error {
			s.CatchUp = &CatchUpWait{Reason: CatchUpWaitOrigin, At: recorded, Since: recorded}
			return nil
		})
		if err != nil {
			t.Fatalf("UpdateState() = %v; want nil", err)
		}
		h.deps.CatchUp = fakeCatchUpDeps(func() error { return ErrOriginUnreachable })

		if err := h.run(t); err != nil {
			t.Fatalf("Run() = %v; want nil", err)
		}

		record, _, err := ReadState(h.geom.StatePath)
		if err != nil {
			t.Fatalf("ReadState() = %v; want nil", err)
		}
		if record.CatchUp == nil || !record.CatchUp.Since.After(recorded) {
			t.Errorf("recorded wait = %+v; want one that began after %v", record.CatchUp, recorded)
		}
	})

	t.Run("a sleep the watch sees runs the catch-up before the next pass, which is a full pass", func(t *testing.T) {
		t.Parallel()
		h := newLoopHarness(t, 4)
		if err := UpdateState(h.geom.StatePath, func(s *State) error { s.PID, s.StartTicks = os.Getpid(), loopStartTicks; return nil }); err != nil {
			t.Fatalf("UpdateState() = %v; want nil", err)
		}
		var events []string
		h.deps.CatchUp = fakeCatchUpDeps(func() error { events = append(events, "catch-up"); return nil })
		h.deps.Runs = func() ([]RunView, error) { return []RunView{runningRun("r1")}, nil }
		h.deps.SpawnPass = func(slug string, continuePass, _ bool) (<-chan PassExit, error) {
			kind := "full"
			if continuePass {
				kind = "continue"
			}
			events = append(events, "pass "+slug+" "+kind)
			exit := make(chan PassExit, 1)
			exit <- PassExit{}
			return exit, nil
		}
		h.perTick = func(n int) error {
			if n == 1 {
				h.clock.suspend(5 * time.Minute)
			}
			return nil
		}

		if err := h.run(t); err != nil {
			t.Fatalf("Run() = %v; want nil", err)
		}

		at := slices.Index(events, "catch-up")
		if at < 0 || strings.Count(strings.Join(events, ";"), "catch-up") != 1 || at+1 >= len(events) || events[at+1] != "pass r1 full" {
			t.Errorf("events = %q; want one catch-up followed by a full pass", events)
		}
	})

	t.Run("an unreachable origin spawns no pass, records the origin wait and retries after the delay", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t, runningRun("r1"))
		pulls := 0
		h.d.deps.CatchUp = fakeCatchUpDeps(func() error {
			pulls++
			if pulls == 1 {
				return fmt.Errorf("pull: %w", ErrOriginUnreachable)
			}
			return nil
		})
		h.d.catchUpOwed = true

		h.tick(false)

		wait := h.stateRecord().CatchUp
		if wait == nil || wait.Reason != CatchUpWaitOrigin || !strings.Contains(wait.Detail, "origin is unreachable") {
			t.Errorf("recorded wait = %+v; want the origin wait", wait)
		}
		if len(h.fake.spawned) != 0 || len(h.fake.notices) != 0 {
			t.Errorf("passes, notices = %d, %d; want none while the catch-up is owed", len(h.fake.spawned), len(h.fake.notices))
		}

		h.tickAfter(500 * time.Millisecond)
		if pulls != 1 {
			t.Errorf("tries before the delay ran out = %d; want 1", pulls)
		}
		h.tickAfter(time.Second)
		if pulls != 2 || h.stateRecord().CatchUp != nil {
			t.Errorf("tries, wait after the delay = %d, %+v; want a second try that clears the wait", pulls, h.stateRecord().CatchUp)
		}
		if got := h.fake.spawned; len(got) != 1 || got[0].continuePass {
			t.Errorf("passes after the catch-up = %+v; want one full pass", got)
		}
	})

	t.Run("a refusal records refused, posts one notice and spawns nothing", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t, runningRun("r1"))
		deps := fakeCatchUpDeps(func() error { return nil })
		deps.Register = func() error {
			return &boardengine.RegistrationError{Reason: "the config directory does not resolve", WayForward: "set XDG_CONFIG_HOME"}
		}
		h.d.deps.CatchUp = deps
		h.d.catchUpOwed = true

		h.tick(false)
		h.tick(false)

		wait := h.stateRecord().CatchUp
		if wait == nil || wait.Reason != CatchUpWaitRefused || !strings.Contains(wait.Detail, "set XDG_CONFIG_HOME") {
			t.Errorf("recorded wait = %+v; want the refused wait carrying the refusal's way forward", wait)
		}
		if len(h.fake.spawned) != 0 || len(h.fake.notices) != 1 {
			t.Fatalf("passes, notices = %d, %d; want no pass and one notice", len(h.fake.spawned), len(h.fake.notices))
		}
		for _, want := range []string{"set XDG_CONFIG_HOME", "lym beam stop", "lym beam start"} {
			if !strings.Contains(h.fake.notices[0], want) {
				t.Errorf("notice = %q; want it to carry %q", h.fake.notices[0], want)
			}
		}
	})

	t.Run("any other failure is logged at once, posts one notice after 15 awake minutes and a later success clears the wait", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t, runningRun("r1"))
		failure := errors.New("the board diverged")
		h.d.deps.CatchUp = fakeCatchUpDeps(func() error { return failure })
		h.d.catchUpOwed = true
		logged := h.recordLog()

		h.tick(false)
		if !slices.Contains(*logged, "catch-up failed: dobbyengine: the catch-up could not pull Bolt: the board diverged") {
			t.Errorf("log lines = %q; want the failure at its first tick", *logged)
		}
		h.clock.suspend(time.Hour)
		h.tickAfter(14 * time.Minute)
		if len(h.fake.notices) != 0 {
			t.Errorf("notices after 14 awake minutes = %q; want none", h.fake.notices)
		}
		h.tickAfter(time.Minute)
		h.tickAfter(time.Minute)
		freshStart := func() {
			t.Helper()
			h.restartDobby()
			// Another process's pid in the record makes the start read as fresh.
			if err := UpdateState(h.d.geom.StatePath, func(s *State) error { s.PID = 1; return nil }); err != nil {
				t.Fatalf("UpdateState() = %v; want nil", err)
			}
			if err := h.d.recordStart(); err != nil {
				t.Fatalf("recordStart() = %v; want nil", err)
			}
		}
		freshStart()
		h.tickAfter(time.Minute)
		freshStart()
		failure = ErrOriginUnreachable
		h.tickAfter(time.Minute)
		failure = errors.New("the board diverged")
		h.tickAfter(time.Minute)
		h.tickAfter(16 * time.Minute)

		wait := h.stateRecord().CatchUp
		if wait == nil || wait.Reason != CatchUpWaitFailed || !strings.Contains(wait.Detail, "the board diverged") {
			t.Errorf("recorded wait = %+v; want the failed wait with its detail", wait)
		}
		if len(h.fake.spawned) != 0 || len(h.fake.notices) != 1 || !strings.Contains(h.fake.notices[0], "the board diverged") {
			t.Errorf("passes, notices = %d, %q; want no pass and one notice naming the detail, a restart included", len(h.fake.spawned), h.fake.notices)
		}

		failure = nil
		h.tickAfter(time.Minute)

		if h.stateRecord().CatchUp != nil {
			t.Errorf("recorded wait after the success = %+v; want it cleared", h.stateRecord().CatchUp)
		}
		if got := h.fake.spawned; len(got) != 1 || got[0].continuePass {
			t.Errorf("passes after the success = %+v; want a full pass", got)
		}
	})

	t.Run("the wait's start restarts when the failure reason changes and holds while it repeats", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t)
		failure := errors.New("the board diverged")
		h.d.deps.CatchUp = fakeCatchUpDeps(func() error { return failure })
		h.d.catchUpOwed = true
		first := h.clock.now()
		second, third := first.Add(time.Hour), first.Add(2*time.Hour)

		h.d.catchUp(t.Context(), first)
		failure = ErrOriginUnreachable
		h.d.catchUp(t.Context(), second)
		h.d.catchUp(t.Context(), third)

		wait := h.stateRecord().CatchUp
		if wait == nil || !wait.Since.Equal(second) || !wait.At.Equal(third) {
			t.Errorf("recorded wait = %+v; want Since %v and At %v", wait, second, third)
		}
	})

	t.Run("a listed run handing over with its pair present owes the catch-up, gets no pass and is handed over", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t, handOverRun("r1", true))
		var handOvers []string
		deps := fakeCatchUpDeps(func() error { return nil })
		deps.Runs = func() ([]string, error) { return []string{"r1"}, nil }
		deps.ReadRun = func(string) (CatchUpRun, error) { return CatchUpRun{Owner: "m2", OwnedElsewhere: true}, nil }
		deps.HandOver = func(slug, owner string) error { handOvers = append(handOvers, slug+" "+owner); return nil }
		h.d.deps.CatchUp = deps

		h.tick(true)
		h.tick(true)

		if !slices.Equal(handOvers, []string{"r1 m2"}) {
			t.Errorf("hand-overs = %q; want r1 handed over to m2", handOvers)
		}
		if len(h.fake.spawned) != 0 {
			t.Errorf("passes = %+v; want none for a run another machine owns", h.fake.spawned)
		}
	})

	t.Run("a listed run handing over with no pair present owes no catch-up", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t, handOverRun("r1", false))
		catchUps := 0
		h.d.deps.CatchUp = fakeCatchUpDeps(func() error { catchUps++; return nil })

		for range 4 {
			h.tick(true)
		}

		if catchUps != 0 {
			t.Errorf("catch-ups = %d; want none, since the run has no pair here", catchUps)
		}
	})

	t.Run("a listed run handing over whose pair stays present after a successful catch-up owes it once", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t, handOverRun("r1", true))
		catchUps := 0
		h.d.deps.CatchUp = fakeCatchUpDeps(func() error { catchUps++; return nil })

		for range 5 {
			h.tick(true)
		}
		if catchUps != 1 {
			t.Errorf("catch-ups while the run lists as handed over = %d; want 1", catchUps)
		}

		h.fake.runs[0] = runningRun("r1")
		h.tick(true)
		h.fake.runs[0] = handOverRun("r1", true)
		h.tick(true)
		h.tick(true)
		if catchUps != 2 {
			t.Errorf("catch-ups after the run stopped answering hand over and answered again = %d; want 2", catchUps)
		}
	})

	t.Run("a run left unpushed for a detached code worktree is noticed once and scheduling goes on", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t, runningRun("r1"))
		var pushes []string
		deps := fakeCatchUpDeps(func() error { return nil })
		deps.Runs = func() ([]string, error) { return []string{"r1"}, nil }
		deps.ReadRun = func(string) (CatchUpRun, error) { return CatchUpRun{Owner: "m1", Ahead: true, Detached: true}, nil }
		deps.PushOwed = func(slug string) error { pushes = append(pushes, slug); return nil }
		h.d.deps.CatchUp = deps
		h.d.catchUpOwed = true

		h.tick(false)

		if len(pushes) != 0 || h.stateRecord().CatchUp != nil {
			t.Errorf("pushes, wait = %q, %+v; want no push and no wait", pushes, h.stateRecord().CatchUp)
		}
		if len(h.fake.notices) != 1 || !strings.Contains(h.fake.notices[0], "r1 has a detached HEAD") {
			t.Errorf("notices = %q; want one naming r1's detached HEAD", h.fake.notices)
		}
		if got := h.fake.spawnsOf("r1"); len(got) != 1 {
			t.Errorf("passes of r1 = %+v; want one, since the catch-up succeeded", got)
		}

		h.d.catchUpOwed = true
		h.tickAfter(time.Second)
		if len(h.fake.notices) != 1 {
			t.Errorf("notices after a second catch-up listing r1 = %q; want still one", h.fake.notices)
		}
	})

	t.Run("a detach told elsewhere is not posted, and its end is handed to the record", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t, runningRun("r1"))
		detached := true
		var handed []string
		deps := fakeCatchUpDeps(func() error { return nil })
		deps.Runs = func() ([]string, error) { return []string{"r1"}, nil }
		deps.ReadRun = func(string) (CatchUpRun, error) { return CatchUpRun{Owner: "m1", Ahead: true, Detached: detached}, nil }
		// The record holds the detach already, so it never calls post.
		deps.NoticeDetachOnce = func(slug string, detached bool, _ func() (bool, error)) {
			handed = append(handed, fmt.Sprintf("%s %t", slug, detached))
		}
		h.d.deps.CatchUp = deps
		h.d.catchUpOwed = true
		h.tick(false)

		detached = false
		h.d.catchUpOwed = true
		h.tickAfter(time.Second)

		if len(h.fake.notices) != 0 {
			t.Errorf("notices = %q; want none for a detach already told", h.fake.notices)
		}
		if got, want := strings.Join(handed, ", "), "r1 true, r1 false"; got != want {
			t.Errorf("record calls = %q; want %q", got, want)
		}
	})

	t.Run("a zero CatchUp runs passes as before", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t, handOverRun("away", true), runningRun("r1"))

		h.tick(true)

		if got := h.fake.spawnsOf("r1"); len(got) != 1 {
			t.Errorf("passes of r1 = %+v; want one with no catch-up configured", got)
		}
		if h.d.catchUpOwed {
			t.Errorf("catchUpOwed = true; want a dobby with no catch-up seams to owe none")
		}
	})
}

func TestRun_SyncsBoltHoldEntries(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	type syncCall struct{ scope, held []string }
	newHarness := func(t *testing.T, syncErr *error) (*passHarness, *[]syncCall) {
		t.Helper()
		held, owed, acting := runningRun("r-held"), runningRun("r-owed"), runningRun("r-act")
		held.Verdict, owed.Verdict = waitVerdict(runfsm.ReasonHeld), waitVerdict(runfsm.ReasonPushOwed)
		h := newPassHarness(t, held, owed, acting)
		var calls []syncCall
		h.d.deps.CatchUp = CatchUpDeps{Runs: func() ([]string, error) { return []string{"r-held", "r-owed", "r-act", "stray"}, nil }}
		h.d.deps.SyncBoltHold = func(_ context.Context, scope, heldSlugs []string) error {
			calls = append(calls, syncCall{slices.Clone(scope), slices.Clone(heldSlugs)})
			return *syncErr
		}
		return h, &calls
	}

	t.Run("the scope is every slug the catch-up covers and a run whose push is owed is left out of the held list", func(t *testing.T) {
		t.Parallel()
		var syncErr error
		h, calls := newHarness(t, &syncErr)

		h.tick(false)

		want := syncCall{scope: []string{"r-held", "r-owed", "r-act", "stray"}, held: []string{"r-held"}}
		if len(*calls) != 1 || !slices.Equal((*calls)[0].scope, want.scope) || !slices.Equal((*calls)[0].held, want.held) {
			t.Errorf("sync calls = %+v; want %+v", *calls, want)
		}

		h.fake.runs[0].Unread = "read /records/r-held.json: permission denied"
		h.tick(false)

		if len(*calls) != 2 || !slices.Equal((*calls)[1].held, want.held) {
			t.Errorf("sync calls once the held run does not read = %+v; want it still held", *calls)
		}

		h.fake.runs[0].Verdict = runfsm.Verdict{}
		h.tick(false)

		wantScope := []string{"r-owed", "r-act", "stray"}
		if len(*calls) != 3 || !slices.Equal((*calls)[2].scope, wantScope) {
			t.Errorf("sync calls once the run has no verdict = %+v; want the last scope %q", *calls, wantScope)
		}
	})

	t.Run("the held list is empty once no run reads held", func(t *testing.T) {
		t.Parallel()
		var syncErr error
		h, calls := newHarness(t, &syncErr)
		h.tick(false)

		h.fake.runs[0].Verdict = actVerdict
		h.tick(false)

		if len(*calls) != 2 || len((*calls)[1].held) != 0 {
			t.Errorf("sync calls = %+v; want a second call with an empty held list", *calls)
		}
	})

	t.Run("a failed sync is logged once and the tick goes on", func(t *testing.T) {
		t.Parallel()
		syncErr := errors.New("pause record locked")
		h, calls := newHarness(t, &syncErr)
		lines := h.recordLog()

		for range 3 {
			h.tick(true)
		}

		failing := 0
		for _, line := range *lines {
			if strings.HasPrefix(line, "bolt hold sync failing: pause record locked") {
				failing++
			}
		}
		if failing != 1 || len(*calls) != 3 {
			t.Errorf("failing lines, sync calls = %d, %d; want 1 and 3", failing, len(*calls))
		}
		if got := h.fake.spawnsOf("r-act"); len(got) == 0 {
			t.Errorf("passes of r-act = none; want the tick to go on past the failed sync")
		}
	})
}
