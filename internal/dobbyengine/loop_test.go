// loop_test.go pins dobby's daemon loop over a fake clock, a fake watch and a temp state record.
// It covers the lock, the owner exit, the wakeups, the start-or-re-exec reading and the start's scope.

package dobbyengine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRun_LockOwnerAndWakeups(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("an owner read naming another machine exits at start and logs the adopt way forward", func(t *testing.T) {
		t.Parallel()
		h := newLoopHarness(t, 5)
		h.deps.Owner = func() (string, bool, error) { return "m2", true, nil }
		if err := h.run(t); err != nil {
			t.Errorf("Run() = %v; want nil", err)
		}
		if len(h.ticks) != 0 {
			t.Errorf("ticks = %d; want 0", len(h.ticks))
		}
		if _, ok := h.loggedLine("stop: another machine owns this beam (m2); lym adopt root takes it over here"); !ok {
			t.Errorf("log = %+v; want the owner stop line naming lym adopt root", h.logged())
		}
	})

	t.Run("a beam dobby's owner stop line names its slug", func(t *testing.T) {
		t.Parallel()
		h := newLoopHarness(t, 5)
		h.geom.Slug, h.geom.WorktreeRoot = "beam-a", t.TempDir()
		if err := os.WriteFile(filepath.Join(h.geom.WorktreeRoot, ".git"), []byte("gitdir: elsewhere\n"), 0o644); err != nil {
			t.Fatalf("WriteFile() = %v; want nil", err)
		}
		h.deps.Owner = func() (string, bool, error) { return "m2", true, nil }
		if err := h.run(t); err != nil {
			t.Errorf("Run() = %v; want nil", err)
		}
		if _, ok := h.loggedLine("lym adopt beam-a takes it over here"); !ok {
			t.Errorf("log = %+v; want the owner stop line naming lym adopt beam-a", h.logged())
		}
	})

	t.Run("an owner that moves to another machine on a probe tick exits then", func(t *testing.T) {
		t.Parallel()
		h := newLoopHarness(t, 5)
		reads := 0
		h.deps.Owner = func() (string, bool, error) {
			reads++
			if reads == 1 {
				return "m1", false, nil
			}
			return "m2", true, nil
		}
		if err := h.run(t); err != nil {
			t.Errorf("Run() = %v; want nil", err)
		}
		if len(h.ticks) != 1 || reads != 2 {
			t.Errorf("ticks, owner reads = %d, %d; want 1, 2", len(h.ticks), reads)
		}
	})

	t.Run("a watch that fails to open still ticks on the timer", func(t *testing.T) {
		t.Parallel()
		h := newLoopHarness(t, 3)
		h.deps.Watch = func() (<-chan struct{}, func() WatchChanges, func(), error) {
			return nil, nil, nil, errors.New("no inotify")
		}
		kept := 0
		h.deps.KeepMailDaemon = func() error { kept++; return errors.New("no daemon") }
		if err := h.run(t); err != nil {
			t.Fatalf("Run() = %v; want nil", err)
		}
		if kept != 3 {
			t.Errorf("checks of the message daemon = %d; want one on each of the 3 probe ticks, a failed one included", kept)
		}
		if len(h.ticks) != 3 || h.clock.waits[0] != h.deps.ProbeInterval {
			t.Errorf("ticks, first wait = %d, %v; want 3, the probe interval", len(h.ticks), h.clock.waits[0])
		}
		if call, ok := h.loggedLine("stop: the context ended"); !ok || !call.rotate {
			t.Errorf("stop log = %+v, %v; want the cancel line with rotate true", call, ok)
		}
	})

	t.Run("a tick after a watch change naming one run reads that run alone", func(t *testing.T) {
		t.Parallel()
		h := newLoopHarness(t, 2)
		events := make(chan struct{}, 1)
		events <- struct{}{}
		// The first tick takes nothing; the second takes the change naming a.
		takes := 0
		h.deps.Watch = func() (<-chan struct{}, func() WatchChanges, func(), error) {
			changed := func() WatchChanges {
				takes++
				if takes == 2 {
					return WatchChanges{Slugs: []string{"a"}}
				}
				return WatchChanges{}
			}
			return events, changed, func() {}, nil
		}
		fullListings := 0
		var namedReads [][]string
		h.deps.Runs = func() ([]RunView, error) { fullListings++; return []RunView{haltedRun("a", "Plan")}, nil }
		h.deps.RunsOf = func(slugs []string) ([]RunView, error) {
			namedReads = append(namedReads, slices.Clone(slugs))
			return []RunView{haltedRun("a", "Plan")}, nil
		}
		var fullListingsAtTick []int
		h.perTick = func(int) error { fullListingsAtTick = append(fullListingsAtTick, fullListings); return nil }

		if err := h.run(t); err != nil {
			t.Fatalf("Run() = %v; want nil", err)
		}
		if len(fullListingsAtTick) != 2 || fullListingsAtTick[1] != fullListingsAtTick[0] {
			t.Errorf("full listings at the end of each tick = %v; want none during the second tick", fullListingsAtTick)
		}
		if len(namedReads) != 1 || !slices.Equal(namedReads[0], []string{"a"}) {
			t.Errorf("named reads = %q; want one naming a", namedReads)
		}
	})

	t.Run("a state record holding the dobby's own pid reads as a re-exec and another pid as a start", func(t *testing.T) {
		t.Parallel()
		for _, tt := range []struct {
			name    string
			pid     int
			wantOwe bool
		}{
			{"OwnPid", os.Getpid(), false},
			{"OtherPid", os.Getpid() + 1, true},
		} {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h := newLoopHarness(t, 1)
				if err := UpdateState(h.geom.StatePath, func(s *State) error { s.PID, s.StartTicks = tt.pid, loopStartTicks; return nil }); err != nil {
					t.Fatalf("UpdateState() = %v; want nil", err)
				}
				if err := h.run(t); err != nil {
					t.Fatalf("Run() = %v; want nil", err)
				}
				if h.ticks[0].owesAll != tt.wantOwe {
					t.Errorf("first tick owesAll = %v; want %v", h.ticks[0].owesAll, tt.wantOwe)
				}
			})
		}
	})

	t.Run("a record made undecodable between two ticks is rewritten fresh and owes every run a full pass", func(t *testing.T) {
		t.Parallel()
		h := newLoopHarness(t, 3)
		h.perTick = func(n int) error {
			if n == 2 {
				return os.WriteFile(h.geom.StatePath, []byte("{not json"), 0o644)
			}
			return nil
		}
		if err := h.run(t); err != nil {
			t.Fatalf("Run() = %v; want nil", err)
		}
		record, found, err := ReadState(h.geom.StatePath)
		if err != nil || !found || record.PID != os.Getpid() || record.StartTicks != loopStartTicks {
			t.Errorf("ReadState() = %+v, %v, %v; want the pid and start ticks recorded again", record, found, err)
		}
		if h.ticks[1].owesAll || !h.ticks[2].owesAll {
			t.Errorf("owesAll on ticks two and three = %v, %v; want false, true", h.ticks[1].owesAll, h.ticks[2].owesAll)
		}
	})

	t.Run("a fresh start with a free lock registers through Locked and logs the start", func(t *testing.T) {
		t.Parallel()
		h := newLoopHarness(t, 1)
		if err := h.run(t); err != nil {
			t.Fatalf("Run() = %v; want nil", err)
		}
		if _, ok := h.loggedLine(fmt.Sprintf("start fresh pid %d", os.Getpid())); !ok || h.locked != 1 {
			t.Errorf("log, Locked calls = %+v, %d; want the fresh start line and one call", h.logged(), h.locked)
		}
	})

	t.Run("a record with this pid and other ticks under a free lock owes a full pass and is left holding this process's ticks", func(t *testing.T) {
		t.Parallel()
		h := newLoopHarness(t, 1)
		writeLoopRecord(t, h, os.Getpid(), "other")
		if err := h.run(t); err != nil {
			t.Fatalf("Run() = %v; want nil", err)
		}
		record, _, err := ReadState(h.geom.StatePath)
		if err != nil || record.StartTicks != loopStartTicks || !h.ticks[0].owesAll {
			t.Errorf("record, first tick = %+v, %+v; want this process's ticks and a full pass owed (err %v)", record, h.ticks[0], err)
		}
		if _, ok := h.loggedLine(fmt.Sprintf("start fresh pid %d", os.Getpid())); !ok {
			t.Errorf("log = %+v; want the fresh start line", h.logged())
		}
	})

	t.Run("a Locked error returns the error, logs the stop and posts a notice only after a re-exec", func(t *testing.T) {
		t.Parallel()
		for _, tt := range []struct {
			name        string
			ticks       string
			wantNotices int
		}{
			{"AfterReexec", loopStartTicks, 1},
			{"AfterFreshStart", "other", 0},
		} {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h := newLoopHarness(t, 1)
				writeLoopRecord(t, h, os.Getpid(), tt.ticks)
				boom := errors.New("registry unwritable")
				h.deps.Locked = func() error { return boom }
				if err := h.run(t); !errors.Is(err, boom) {
					t.Fatalf("Run() = %v; want the Locked error", err)
				}
				call, ok := h.loggedLine("dobby: stopped on error: registry unwritable; way forward: fix the cause, then run lym beam start")
				if !ok || !call.rotate {
					t.Errorf("stop log = %+v, %v; want the line with rotate true, the lock being held", call, ok)
				}
				if notices := h.noticed(); len(notices) != tt.wantNotices {
					t.Errorf("notices = %v; want %d", notices, tt.wantNotices)
				}
			})
		}
	})

	t.Run("a state record that cannot be read fails the re-exec test, logs the stop unrotated and posts nothing", func(t *testing.T) {
		t.Parallel()
		h := newLoopHarness(t, 1)
		if err := os.MkdirAll(h.geom.StatePath, 0o755); err != nil {
			t.Fatalf("MkdirAll() = %v; want nil", err)
		}
		if err := h.run(t); err == nil {
			t.Fatalf("Run() = nil; want the read error")
		}
		call, ok := h.loggedLine("; way forward: fix the cause, then run lym beam start")
		if !ok || call.rotate || !strings.Contains(call.line, "dobby: stopped on error: ") {
			t.Errorf("stop log = %+v, %v; want the stop line with rotate false", call, ok)
		}
		if notices := h.noticed(); len(notices) != 0 {
			t.Errorf("notices = %v; want none", notices)
		}
	})

	t.Run("a fresh start moves the dobby into a scope capped at its config, records the scope and logs the OOM kill that ended the dobby before it", func(t *testing.T) {
		t.Parallel()
		h := newLoopHarness(t, 1)
		const paneScope = "/user.slice/user-1000.slice/user@1000.service/app.slice/lym-pane-3711678.scope"
		const ownScope = "/user.slice/user-1000.slice/user@1000.service/app.slice/lym-dobby-4242.scope"
		if err := UpdateState(h.geom.StatePath, func(s *State) error {
			s.PID, s.StartTicks, s.Cgroup = 3549189, "earlier", paneScope
			return nil
		}); err != nil {
			t.Fatalf("UpdateState() = %v; want nil", err)
		}
		h.deps.LoadConfig = func() (Config, error) { return Config{DobbyMemoryMaxMiB: 2}, nil }
		var limits []int64
		h.deps.Confine = func(limit int64) (string, error) {
			limits = append(limits, limit)
			return ownScope, nil
		}
		var journalReads []string
		h.deps.OOMKills = func(cgroup string) ([]proc.OOMKill, error) {
			journalReads = append(journalReads, cgroup)
			return []proc.OOMKill{{PID: 3549190, Name: "lym"}, {PID: 3549189, Name: "lym"}}, nil
		}

		if err := h.run(t); err != nil {
			t.Fatalf("Run() = %v; want nil", err)
		}
		if !slices.Equal(limits, []int64{2097152}) {
			t.Errorf("Confine limits = %v; want one of 2097152 bytes", limits)
		}
		if !slices.Equal(journalReads, []string{paneScope}) {
			t.Errorf("journal reads = %q; want one of the pane scope the record named", journalReads)
		}
		if _, ok := h.loggedLine("the previous dobby, pid 3549189, was ended by the kernel's OOM killer in " + paneScope); !ok {
			t.Errorf("log = %+v; want the line naming the OOM kill of pid 3549189", h.logged())
		}
		record, _, err := ReadState(h.geom.StatePath)
		if err != nil || record.PID != os.Getpid() || record.Cgroup != ownScope {
			t.Errorf("ReadState() = %+v, %v; want this pid and its own scope recorded", record, err)
		}
	})
}

// TestRun_TickFailuresLogOncePerEpisode captures the process-global logger output, so it does not run in parallel.
func TestRun_TickFailuresLogOncePerEpisode(t *testing.T) {
	tiergate.Require(t, 0)
	var captured bytes.Buffer
	logger.SetVerbosity(1)
	logger.SetOutput(&captured)
	t.Cleanup(func() {
		logger.SetVerbosity(0)
		logger.SetOutput(logger.DefaultOutput())
	})

	h := newLoopHarness(t, 5)
	h.perTick = func(n int) error {
		if n <= 3 {
			return errors.New("board unreadable")
		}
		return nil
	}
	if err := h.run(t); err != nil {
		t.Fatalf("Run() = %v; want nil", err)
	}
	out := captured.String()
	for _, line := range []string{"a tick failed", "ticks succeed again"} {
		if got := strings.Count(out, line); got != 1 {
			t.Errorf("log lines %q = %d; want 1\n%s", line, got, out)
		}
	}
	for prefix, want := range map[string]int{"tick failing: board unreadable": 1, "ticks succeed again": 1} {
		if got := h.countLogged(prefix); got != want {
			t.Errorf("dobby log lines starting %q = %d; want %d\n%v", prefix, got, want, h.logged())
		}
	}

	owner := newLoopHarness(t, 5)
	reads := 0
	owner.deps.Owner = func() (string, bool, error) {
		reads++
		if reads <= 2 {
			return "", false, errors.New("board unreadable")
		}
		return "", false, nil
	}
	if err := owner.run(t); err != nil {
		t.Fatalf("Run() = %v; want nil", err)
	}
	for prefix, want := range map[string]int{"owner unreadable: board unreadable": 1, "owner reads again": 1} {
		if got := owner.countLogged(prefix); got != want {
			t.Errorf("dobby log lines starting %q = %d; want %d\n%v", prefix, got, want, owner.logged())
		}
	}
}

func TestRun_Heartbeat(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	listedRun := RunView{Slug: "a", State: runStateRunning, Run: runfsm.Running, Producer: producerRunShed}

	// ticksAcrossTen runs three ticks and returns the count of heartbeat lines before the third tick and in total.
	// The clock reads nine minutes and ten seconds past the start at the second tick and past ten minutes at the third.
	// A non-nil atThird runs before the third tick.
	ticksAcrossTen := func(t *testing.T, h *loopHarness, atThird func()) (beforeThird, total int) {
		t.Helper()
		h.perTick = func(n int) error {
			switch n {
			case 1:
				h.clock.suspend(9 * time.Minute)
			case 2:
				beforeThird = h.countLogged("heartbeat:")
				h.clock.suspend(time.Minute)
				if atThird != nil {
					atThird()
				}
			}
			return nil
		}
		if err := h.run(t); err != nil {
			t.Fatalf("Run() = %v; want nil", err)
		}
		return beforeThird, h.countLogged("heartbeat:")
	}

	t.Run("the start writes a heartbeat naming each run, and a tick at ten minutes writes the next, not one at nine", func(t *testing.T) {
		t.Parallel()
		h := newLoopHarness(t, 3)
		h.deps.Runs = func() ([]RunView, error) { return []RunView{listedRun}, nil }
		h.deps.SpawnPass = func(string, bool, bool) (<-chan PassExit, error) { return make(chan PassExit), nil }
		before, after := ticksAcrossTen(t, h, nil)
		if before != 1 || after != 2 {
			t.Errorf("heartbeats before the third tick, after it = %d, %d; want 1, 2", before, after)
		}
		if h.countLogged("heartbeat: a running Run-Shed") != 2 {
			t.Errorf("log = %+v; want both heartbeats to name the run's state and producer", h.logged())
		}
	})

	t.Run("a re-exec with an unchanged run logs no change line on its first tick", func(t *testing.T) {
		t.Parallel()
		h := newLoopHarness(t, 1)
		h.deps.Runs = func() ([]RunView, error) { return []RunView{listedRun}, nil }
		h.deps.SpawnPass = func(string, bool, bool) (<-chan PassExit, error) { return make(chan PassExit), nil }
		writeLoopRecord(t, h, os.Getpid(), loopStartTicks)
		if err := h.run(t); err != nil {
			t.Fatalf("Run() = %v; want nil", err)
		}
		if got := h.countLogged("run a:"); got != 0 {
			t.Errorf("change lines = %d; want 0\n%+v", got, h.logged())
		}
	})

	t.Run("a re-exec whose start heartbeat cannot read the runs logs no change line on its first tick", func(t *testing.T) {
		t.Parallel()
		h := newLoopHarness(t, 1)
		reads := 0
		h.deps.Runs = func() ([]RunView, error) {
			if reads++; reads == 1 {
				return nil, errors.New("status unreadable")
			}
			return []RunView{listedRun}, nil
		}
		h.deps.SpawnPass = func(string, bool, bool) (<-chan PassExit, error) { return make(chan PassExit), nil }
		writeLoopRecord(t, h, os.Getpid(), loopStartTicks)
		if err := h.run(t); err != nil {
			t.Fatalf("Run() = %v; want nil", err)
		}
		if got := h.countLogged("heartbeat: runs unreadable"); got != 1 {
			t.Fatalf("unreadable heartbeats = %d; want 1\n%+v", got, h.logged())
		}
		if got := h.countLogged("run a:"); got != 0 {
			t.Errorf("change lines = %d; want 0\n%+v", got, h.logged())
		}
	})

	t.Run("no runs listed says so", func(t *testing.T) {
		t.Parallel()
		h := newLoopHarness(t, 1)
		if err := h.run(t); err != nil {
			t.Fatalf("Run() = %v; want nil", err)
		}
		if got := h.countLogged("heartbeat: no runs"); got != 1 {
			t.Errorf("no-runs heartbeats = %d; want 1\n%+v", got, h.logged())
		}
	})

	t.Run("a standing anchor change keeps no heartbeat from the ten-minute tick", func(t *testing.T) {
		t.Parallel()
		h := newLoopHarness(t, 3)
		record := filepath.Join(t.TempDir(), "move.json")
		if err := os.WriteFile(record, []byte("{}"), 0o644); err != nil {
			t.Fatalf("WriteFile() = %v; want nil", err)
		}
		h.geom.MoveRecords = []string{record}
		if _, after := ticksAcrossTen(t, h, nil); after != 2 {
			t.Errorf("heartbeats = %d; want 2", after)
		}
	})

	t.Run("a run listing that fails from the ten-minute tick on writes the unreadable heartbeat", func(t *testing.T) {
		t.Parallel()
		h := newLoopHarness(t, 3)
		failing, failedReads := false, 0
		h.deps.Runs = func() ([]RunView, error) {
			if !failing {
				return nil, nil
			}
			// The failing tick never reaches the Tick seam that stops the loop, so the heartbeat's second read ends it.
			if failedReads++; failedReads == 2 {
				h.cancel()
			}
			return nil, errors.New("status unreadable")
		}
		ticksAcrossTen(t, h, func() { failing = true })
		if got := h.countLogged("heartbeat: runs unreadable: status unreadable"); got != 1 {
			t.Errorf("unreadable heartbeats = %d; want 1\n%+v", got, h.logged())
		}
	})
}

func TestRun_PassExitWakesTheLoop(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const unreported = "the pass ended without reporting an exit"
	tests := []struct {
		name string
		// atRunShed starts the run at Run-Shed under a re-exec, so its first pass is a continue pass.
		atRunShed bool
		// pass moves run as its nth pass does and ends that pass's exit channel.
		pass   func(run *RunView, n int, exit chan PassExit)
		stopAt int
		// wantContinue holds the continue flag of each pass spawned, in order.
		wantContinue []bool
		// wantFailures and wantFailure are the run's failing-pass count and text in the state record at the end.
		wantFailures int
		wantFailure  string
	}{
		{
			name: "APassThatMovedTheRunOnStartsTheNextAtOnce",
			pass: func(run *RunView, n int, exit chan PassExit) {
				run.HistoryLen++
				run.Producer = fmt.Sprintf("Row-%d", n)
				exit <- PassExit{}
			},
			stopAt: 3, wantContinue: []bool{false, false, false},
		},
		{
			name: "APassThatOnlyGrewTheHistoryStartsTheNextAtOnce",
			pass: func(run *RunView, _ int, exit chan PassExit) {
				run.HistoryLen++
				exit <- PassExit{}
			},
			stopAt: 3, wantContinue: []bool{false, false, false},
		},
		{
			name:   "APassThatYieldedWhereTheRunStoodStartsNone",
			pass:   func(_ *RunView, _ int, exit chan PassExit) { exit <- PassExit{} },
			stopAt: 2, wantContinue: []bool{false},
		},
		{
			name:      "ARefusedContinuePassStartsTheFullPassAtOnce",
			atRunShed: true,
			pass: func(_ *RunView, n int, exit chan PassExit) {
				if n == 1 {
					exit <- PassExit{Code: PassExitContinueRefused}
					return
				}
				exit <- PassExit{}
			},
			stopAt: 2, wantContinue: []bool{true, false},
		},
		{
			name: "AFailedPassThatMovedTheRunOnStartsNone",
			pass: func(run *RunView, _ int, exit chan PassExit) {
				run.HistoryLen++
				run.Producer = "Row-1"
				exit <- PassExit{Code: 1, Error: "boom"}
			},
			stopAt: 2, wantContinue: []bool{false}, wantFailures: 1, wantFailure: "boom",
		},
		{
			name:   "AnExitChannelClosedWithoutAnExitWakesTheLoopAsAFailedPass",
			pass:   func(_ *RunView, _ int, exit chan PassExit) { close(exit) },
			stopAt: 2, wantContinue: []bool{false}, wantFailures: 1, wantFailure: unreported,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newLoopHarness(t, tt.stopAt)
			run := RunView{Slug: "task", State: runStateRunning, Run: runfsm.Running, Verdict: actVerdict, Producer: "Worktree-Create"}
			if tt.atRunShed {
				run.Producer = producerRunShed
				writeLoopRecord(t, h, os.Getpid(), loopStartTicks)
			}
			h.deps.Runs = func() ([]RunView, error) { return []RunView{run}, nil }
			var continued []bool
			h.deps.SpawnPass = func(_ string, continuePass, _ bool) (<-chan PassExit, error) {
				continued = append(continued, continuePass)
				exit := make(chan PassExit, 1)
				tt.pass(&run, len(continued), exit)
				return exit, nil
			}
			// The probe timer never fires, so every tick after the first is one a pass exit woke.
			h.deps.Sleep = func(ctx context.Context, d time.Duration) {
				if d >= h.deps.ProbeInterval {
					<-ctx.Done()
					return
				}
				h.clock.sleep(ctx, d)
			}
			if err := h.run(t); err != nil {
				t.Fatalf("Run() = %v; want nil", err)
			}
			if len(h.ticks) != tt.stopAt || !slices.Equal(continued, tt.wantContinue) {
				t.Errorf("ticks, continue flags of the passes = %d, %v; want %d, %v", len(h.ticks), continued, tt.stopAt, tt.wantContinue)
			}
			for i, tick := range h.ticks[1:] {
				if tick.probeDue {
					t.Errorf("tick %d probeDue = true; want a tick the pass exit woke within the probe interval", i+2)
				}
			}
			if want := slices.Repeat([]time.Duration{time.Second}, tt.stopAt-1); !slices.Equal(h.clock.waits, want) {
				t.Errorf("waits = %v; want %v, the one-second floor before each woken tick", h.clock.waits, want)
			}
			record, _, err := ReadState(h.geom.StatePath)
			if err != nil {
				t.Fatalf("ReadState() = %v; want nil", err)
			}
			if rs := record.Runs["task"]; rs.FailingPassCount != tt.wantFailures || rs.FailingPassError != tt.wantFailure {
				t.Errorf("failing passes, text = %d, %q; want %d, %q", rs.FailingPassCount, rs.FailingPassError, tt.wantFailures, tt.wantFailure)
			}
		})
	}
}
