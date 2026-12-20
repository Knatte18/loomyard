// loopflow_test.go drives Run through the dobby's lock, wakeups, re-exec, catch-up, anchor move and worktree exit.
// It also drives rig.tick through two days of the daily jobs.

package dobbyengine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// loopLockHold is how long a held dobby lock stands before a test releases it or rewrites the state record.
const loopLockHold = 100 * time.Millisecond

// releaseLoopLockAfterHold takes the dobby lock and releases it after loopLockHold on its own goroutine.
// The returned function waits for that release, so the test leaves no goroutine behind.
// It fails the test unless the fresh-start wait is below the hold, so a start misread as fresh returns first.
func releaseLoopLockAfterHold(t *testing.T, h *loopHarness) (wait func()) {
	t.Helper()
	if h.deps.FreshLockWait == 0 || h.deps.FreshLockWait >= loopLockHold {
		t.Fatalf("FreshLockWait = %v; want it set and below %v", h.deps.FreshLockWait, loopLockHold)
	}
	if err := os.MkdirAll(filepath.Dir(h.geom.LockPath), 0o755); err != nil {
		t.Fatalf("MkdirAll() = %v; want nil", err)
	}
	held, acquired, err := lock.TryAcquireWriteLock(h.geom.LockPath)
	if err != nil || !acquired {
		t.Fatalf("TryAcquireWriteLock() = %v, %v; want it acquired", acquired, err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		time.Sleep(loopLockHold)
		_ = held.Release()
	}()
	return func() { <-done }
}

func TestLoopFlow_LocksWakesReexecsCatchesUpAndExits(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// freshWait is below every hold a step keeps the lock for.
	const freshWait = 20 * time.Millisecond
	const refusal = "dobby: start refused: another dobby holds the lock"

	t.Run("AFreshStartOverAHeldLockIsRefusedQuietly", func(t *testing.T) {
		t.Parallel()
		h := newLoopHarness(t, 1)
		h.deps.FreshLockWait = freshWait
		// A start misread as a re-exec would wait this out, past the minute the step allows.
		h.deps.ReexecLockWait = 10 * time.Minute
		writeLoopRecord(t, h, os.Getpid(), "other")
		holdLoopLock(t, h)

		started := time.Now()
		if err := h.run(t); !errors.Is(err, ErrDobbyRunning) {
			t.Fatalf("Run() = %v; want ErrDobbyRunning", err)
		}

		if waited := time.Since(started); waited > time.Minute {
			t.Errorf("Run() waited %v; want only the fresh-start wait", waited)
		}
		record, _, err := ReadState(h.geom.StatePath)
		if err != nil || record.StartTicks != "other" {
			t.Errorf("record = %+v, %v; want it left as written", record, err)
		}
		if len(h.ticks) != 0 || h.locked != 0 || len(h.noticed()) != 0 {
			t.Errorf("ticks, Locked calls, notices = %d, %d, %v; want 0, 0, none", len(h.ticks), h.locked, h.noticed())
		}
		if call, ok := h.loggedLine(refusal); !ok || call.rotate || call.path != h.geom.LogPath {
			t.Errorf("refusal log = %+v, %v; want the line on the log path with rotate false", call, ok)
		}
	})

	t.Run("AReexecOverAHeldLockIsRefusedWithOneNotice", func(t *testing.T) {
		t.Parallel()
		h := newLoopHarness(t, 1)
		h.deps.FreshLockWait, h.deps.ReexecLockWait = freshWait, loopLockHold
		writeLoopRecord(t, h, os.Getpid(), "")
		holdLoopLock(t, h)

		if err := h.run(t); !errors.Is(err, ErrDobbyRunning) {
			t.Fatalf("Run() = %v; want ErrDobbyRunning", err)
		}

		if h.locked != 0 {
			t.Errorf("Locked calls = %d; want 0", h.locked)
		}
		if call, ok := h.loggedLine(refusal); !ok || call.rotate {
			t.Errorf("refusal log = %+v, %v; want the line with rotate false", call, ok)
		}
		if notices := h.noticed(); len(notices) != 1 || !strings.Contains(notices[0], "lym beam start") {
			t.Errorf("notices = %v; want one naming lym beam start", notices)
		}
	})

	t.Run("AReexecTakesALockReleasedDuringItsWait", func(t *testing.T) {
		t.Parallel()
		h := newLoopHarness(t, 1)
		h.deps.FreshLockWait, h.deps.ReexecLockWait = freshWait, time.Minute
		writeLoopRecord(t, h, os.Getpid(), loopStartTicks)
		wait := releaseLoopLockAfterHold(t, h)

		if err := h.run(t); err != nil {
			t.Fatalf("Run() = %v; want nil", err)
		}
		wait()

		if len(h.ticks) != 1 || h.ticks[0].OwesAll {
			t.Errorf("ticks = %+v; want one tick owing no full pass", h.ticks)
		}
		if _, ok := h.loggedLine(fmt.Sprintf("start re-exec pid %d", os.Getpid())); !ok {
			t.Errorf("log = %+v; want the re-exec start line", h.logged())
		}
	})

	t.Run("ARecordAnotherDobbyRewritesDuringTheWaitPostsNothing", func(t *testing.T) {
		t.Parallel()
		h := newLoopHarness(t, 1)
		h.deps.FreshLockWait, h.deps.ReexecLockWait = freshWait, 500*time.Millisecond
		writeLoopRecord(t, h, os.Getpid(), loopStartTicks)
		holdLoopLock(t, h)
		rewritten := make(chan error, 1)
		go func() {
			time.Sleep(loopLockHold)
			rewritten <- UpdateState(h.geom.StatePath, func(s *State) error { s.PID = os.Getpid() + 1; return nil })
		}()

		if err := h.run(t); !errors.Is(err, ErrDobbyRunning) {
			t.Fatalf("Run() = %v; want ErrDobbyRunning", err)
		}

		select {
		case err := <-rewritten:
			if err != nil {
				t.Fatalf("UpdateState() = %v; want nil", err)
			}
		default:
			t.Fatal("Run returned before the record was rewritten; want the rewrite to land during its wait")
		}
		if notices := h.noticed(); len(notices) != 0 {
			t.Errorf("notices = %v; want none", notices)
		}
	})

	t.Run("ARecordWithNoTicksReadsAsAReexecOwingAFullPass", func(t *testing.T) {
		t.Parallel()
		h := newLoopHarness(t, 1)
		h.deps.FreshLockWait, h.deps.ReexecLockWait = freshWait, time.Minute
		writeLoopRecord(t, h, os.Getpid(), "")
		wait := releaseLoopLockAfterHold(t, h)

		if err := h.run(t); err != nil {
			t.Fatalf("Run() = %v; want nil", err)
		}
		wait()

		record, _, err := ReadState(h.geom.StatePath)
		if err != nil || record.StartTicks != loopStartTicks || !h.ticks[0].OwesAll {
			t.Errorf("record, first tick = %+v, %+v; want this process's ticks and a full pass owed (err %v)", record, h.ticks[0], err)
		}
	})

	t.Run("Wakeups", func(t *testing.T) {
		t.Parallel()

		t.Run("ABurstOfEventsRunsOneTick", func(t *testing.T) {
			t.Parallel()
			h := newLoopHarness(t, 2)
			events := make(chan struct{}, 5)
			for range 5 {
				events <- struct{}{}
			}
			h.deps.Watch = func() (<-chan struct{}, func() WatchChanges, func(), error) { return events, nil, func() {}, nil }

			if err := h.run(t); err != nil {
				t.Fatalf("Run() = %v; want nil", err)
			}

			if len(h.ticks) != 2 || len(events) != 0 {
				t.Errorf("ticks, undrained events = %d, %d; want 2, 0", len(h.ticks), len(events))
			}
			if !slices.Equal(h.clock.waits, []time.Duration{time.Second}) {
				t.Errorf("waits = %v; want the one second the coalescing holds", h.clock.waits)
			}
		})

		t.Run("ASleepBetweenTicksIsRecordedAndOwesAFullPass", func(t *testing.T) {
			t.Parallel()
			h := newLoopHarness(t, 3)
			h.perTick = func(n int) error {
				if n == 1 {
					h.clock.suspend(5 * time.Minute)
				}
				return nil
			}

			if err := h.run(t); err != nil {
				t.Fatalf("Run() = %v; want nil", err)
			}

			record, found, err := ReadState(h.geom.StatePath)
			if err != nil || !found || len(record.Sleeps) != 1 {
				t.Fatalf("ReadState() = %+v, %v, %v; want one recorded sleep", record, found, err)
			}
			if got := record.Sleeps[0].End.Sub(record.Sleeps[0].Start); got < 4*time.Minute || got > 5*time.Minute {
				t.Errorf("recorded sleep = %v; want about five minutes", got)
			}
			if owes := []bool{h.ticks[0].OwesAll, h.ticks[1].OwesAll, h.ticks[2].OwesAll}; !slices.Equal(owes, []bool{true, true, false}) {
				t.Errorf("OwesAll over three ticks = %v; want true (start), true (the sleep), false", owes)
			}
		})

		t.Run("AFailedReexecIsLoggedAndNoticedAndTheLoopGoesOn", func(t *testing.T) {
			t.Parallel()
			h := newLoopHarness(t, 3)
			calls := 0
			h.checkBinary = func(beforeExec func(), failed func(error)) {
				calls++
				if calls == 1 {
					beforeExec()
					failed(errors.New("exec refused"))
				}
			}

			if err := h.run(t); err != nil {
				t.Fatalf("Run() = %v; want nil", err)
			}

			for _, line := range []string{"re-exec onto the changed lym binary", "re-exec failed: exec refused; the dobby keeps running"} {
				if _, ok := h.loggedLine(line); !ok {
					t.Errorf("log = %+v; want the line %q", h.logged(), line)
				}
			}
			if notices := h.noticed(); len(notices) != 1 || !strings.Contains(notices[0], "exec refused") || len(h.ticks) != 3 {
				t.Errorf("notices, ticks = %v, %d; want one naming the error, and 3 ticks", notices, len(h.ticks))
			}
		})
	})

	t.Run("CatchUpMoveAndExit", func(t *testing.T) {
		t.Parallel()

		t.Run("AnOwedCatchUpRunsBeforeThePasses", func(t *testing.T) {
			t.Parallel()
			h := newLoopHarness(t, 2)
			var events []string
			h.deps.CatchUp = fakeCatchUpDeps(func() error { events = append(events, "catch-up"); return nil })
			h.deps.Runs = func() ([]RunView, error) { return []RunView{handOverRun("h", true), runningRun("r1")}, nil }
			h.deps.SpawnPass = func(slug string, _, _ bool) (<-chan PassExit, error) {
				events = append(events, "pass "+slug)
				exit := make(chan PassExit, 1)
				exit <- PassExit{}
				return exit, nil
			}
			h.deps.ReleaseParentLock = func(context.Context, string) error { return nil }

			if err := h.run(t); err != nil {
				t.Fatalf("Run() = %v; want nil", err)
			}

			// The handed-over run's verdict owes a second catch-up, and it gets no pass.
			want := []string{"catch-up", "pass r1", "catch-up"}
			if len(events) < len(want) || !slices.Equal(events[:len(want)], want) || slices.Contains(events, "pass h") {
				t.Errorf("events = %q; want them to open %q with no pass of h", events, want)
			}
		})

		t.Run("AStandingMoveHoldsThePasses", func(t *testing.T) {
			t.Parallel()
			h := newLoopHarness(t, 2)
			record := filepath.Join(t.TempDir(), "move.json")
			if err := os.WriteFile(record, []byte("{}"), 0o644); err != nil {
				t.Fatalf("WriteFile() = %v; want nil", err)
			}
			h.geom.MoveRecords = []string{record}
			h.deps.Runs = func() ([]RunView, error) { return []RunView{runningRun("r1")}, nil }
			passes := 0
			h.deps.SpawnPass = func(_ string, continuePass, _ bool) (<-chan PassExit, error) {
				passes++
				if continuePass {
					t.Error("the pass after the move continues; want the full pass the dobby's start owed")
				}
				return make(chan PassExit), nil
			}
			var passesAtTick []int
			h.perTick = func(int) error {
				passesAtTick = append(passesAtTick, passes)
				return os.RemoveAll(record)
			}

			if err := h.run(t); err != nil {
				t.Fatalf("Run() = %v; want nil", err)
			}

			if !slices.Equal(passesAtTick, []int{0, 1}) {
				t.Errorf("passes by the end of each tick = %v; want none while the move stands, then one", passesAtTick)
			}
		})

		t.Run("AGoneWorktreeEndsRun", func(t *testing.T) {
			t.Parallel()
			r := newGoneRig(t, "beam-a", nil)
			r.h.perTick = func(int) error {
				r.removeWorktree(t)
				return nil
			}

			if err := r.h.run(t); err != nil {
				t.Fatalf("Run() = %v; want nil", err)
			}

			if len(r.h.ticks) != 1 || !strings.Contains(r.primeLogText(t), "stop: the worktree of beam beam-a is gone") {
				t.Errorf("ticks, prime log = %d, %q; want 1 and the exit line", len(r.h.ticks), r.primeLogText(t))
			}
		})
	})
}

// awaitDailyJobs waits for each daily job in flight and leaves its outcome for the next tick to read.
func awaitDailyJobs(r *rig) {
	if r.d.archiveTagExpiry != nil {
		kept := make(chan archiveTagExpiryOutcome, 1)
		kept <- <-r.d.archiveTagExpiry
		r.d.archiveTagExpiry = kept
	}
	if r.d.boltSquash != nil {
		kept := make(chan boltSquashOutcome, 1)
		kept <- <-r.d.boltSquash
		r.d.boltSquash = kept
	}
	if r.d.cacheTrim != nil {
		r.cacheTrim.d = r.d
		r.cacheTrim.awaitTrim()
	}
}

func TestDailyJobsFlow_ExpiresSquashesTrimsTearsDownAndClears(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	r := newRig(t, []RunView{strandedRun("x"), cancelledRun("z", true)}, withDailyJobs())
	r.d.keptNoticeOwed = true
	r.teardown.results = []map[string]error{{"x": nil}}
	trims := 0
	trim := r.d.deps.TrimBuildCache
	r.d.deps.TrimBuildCache = func(ctx context.Context, now time.Time) (string, error) {
		trims++
		return trim(ctx, now)
	}
	day := r.clock.now().Format(time.DateOnly)
	tick := func() {
		r.tick(true)
		awaitDailyJobs(r)
	}
	requireJobs := func(want int) {
		t.Helper()
		if r.archiveTags.calls != want || r.boltSquash.calls != want || trims != want {
			t.Fatalf("expiries, squashes, trims = %d, %d, %d; want %d of each", r.archiveTags.calls, r.boltSquash.calls, trims, want)
		}
	}

	tick()
	r.fake.runs[0].PairPresent = false
	requireJobs(1)
	tick()
	requireJobs(1)

	record := r.stateRecord()
	if record.ArchiveTagExpiry.DoneDay != day || record.BoltSquash.DoneDay != day || record.CacheTrim.LastStart.IsZero() {
		t.Errorf("recorded expiry, squash, trim = %+v, %+v, %+v; want each done on %s", record.ArchiveTagExpiry, record.BoltSquash, record.CacheTrim, day)
	}
	if want := [][]LeftoverPair{{{Slug: "x", Kind: LeftoverEnded}}}; !slices.EqualFunc(r.teardown.calls, want, slices.Equal[[]LeftoverPair]) {
		t.Errorf("teardown calls = %v; want %v", r.teardown.calls, want)
	}
	if len(r.fake.notices) != 1 {
		t.Errorf("notices = %q; want the one of the kept pair", r.fake.notices)
	}

	// The done run's landing is not counted while a tidy stands, so the run is not cleared yet.
	setTidy := func(tidy *TidyState) {
		if err := UpdateState(r.d.geom.StatePath, func(s *State) error { s.Tidy = tidy; return nil }); err != nil {
			t.Fatalf("UpdateState() = %v; want nil", err)
		}
	}
	// Listed past its Land row, so no landing notice is remembered for it and only the count holds its clear.
	r.fake.runs = append(r.fake.runs, RunView{Slug: "done", State: runStateDone, Run: runfsm.Landed, Producer: "Done", PastLand: true, Landed: true})
	r.cacheTrim.landed = []string{"done"}
	setTidy(&TidyState{})
	r.advance(24 * time.Hour)
	tick()
	requireJobs(2)
	if len(*r.doneCleared) != 0 {
		t.Errorf("cleared = %q; want none while the landing is uncounted", *r.doneCleared)
	}

	setTidy(nil)
	tick()

	if !slices.Equal(*r.doneCleared, []string{"done"}) {
		t.Errorf("cleared = %q; want [done] once its landing is counted", *r.doneCleared)
	}
	if counted := r.stateRecord().CountedLandings["done"]; counted {
		t.Errorf("the cleared run's landing stays counted; want it dropped")
	}
}
