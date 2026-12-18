// parentguard_test.go drives the parent lock guard against a real parentlock.Store in a temporary directory.
// The tip reads are fakes.

package landingshed

import (
	"context"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/landingwait"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

var (
	guardOwnerMe    = parentlock.Owner{Slug: "me", Pair: "/p/me", RunID: "r1", PID: 222, StartTime: "t2"}
	guardOwnerOther = parentlock.Owner{Slug: "other", Pair: "/p/other", RunID: "r9", PID: 111, StartTime: "t1"}
)

// newGuardFixture returns a guard over a fresh store in which every process reads as alive,
// and the wait marks it set in order.
func newGuardFixture(t *testing.T) (g parentGuard, store *parentlock.Store, marks *[]string) {
	t.Helper()

	dir := t.TempDir()
	store = &parentlock.Store{
		Dir:   filepath.Join(dir, "locks"),
		Alive: func(int, string) bool { return true },
	}
	var recorded []string
	var mu sync.Mutex
	g = parentGuard{
		lock: ParentLockDeps{
			Store:    store,
			Owner:    func() (parentlock.Owner, error) { return guardOwnerMe, nil },
			WaitPath: filepath.Join(dir, "wait.json"),
		},
		parentBranch: "main",
		waitMark: func(label string, _ time.Time) error {
			mu.Lock()
			defer mu.Unlock()
			recorded = append(recorded, label)
			return nil
		},
	}
	return g, store, &recorded
}

func TestParentGuard_EnsureTakesFreeLockAndWaitsBehindAnother(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("a free lock is taken at once", func(t *testing.T) {
		t.Parallel()
		g, store, marks := newGuardFixture(t)

		reason, err := g.ensure(context.Background(), "Publish", false)
		if reason != "" || err != nil {
			t.Fatalf("ensure() = %q, %v; want held", reason, err)
		}
		if rec, found, _ := store.Read("main"); !found || !rec.Owner.SameProcess(guardOwnerMe) {
			t.Errorf("record = %+v, %v; want it owned by the run", rec, found)
		}
		if len(*marks) != 0 {
			t.Errorf("marks = %v; want none without a wait", *marks)
		}
	})

	t.Run("it waits behind another owner with the record and mark set, then is granted", func(t *testing.T) {
		t.Parallel()
		g, store, marks := newGuardFixture(t)
		if _, err := store.TryAcquire("main", guardOwnerOther); err != nil {
			t.Fatal(err)
		}
		sleeping := make(chan struct{})
		proceed := make(chan struct{})
		var once sync.Once
		g.sleep = func(context.Context, time.Duration) error {
			once.Do(func() { close(sleeping) })
			<-proceed
			return nil
		}

		type outcome struct {
			reason string
			err    error
		}
		done := make(chan outcome, 1)
		go func() {
			reason, err := g.ensure(context.Background(), "Publish", false)
			done <- outcome{reason, err}
		}()

		<-sleeping
		wait, found, err := parentlock.ReadWait(g.lock.WaitPath, func(int, string) bool { return true })
		if err != nil || !found || wait.Branch != "main" || wait.Holder != "other" {
			t.Errorf("wait record = %+v, %v, %v; want a wait on main held by other", wait, found, err)
		}
		if released, err := store.Release("main", guardOwnerOther); err != nil || !released {
			t.Fatalf("Release() = %v, %v; want released", released, err)
		}
		close(proceed)

		got := <-done
		if got.reason != "" || got.err != nil {
			t.Fatalf("ensure() = %q, %v; want held after the release", got.reason, got.err)
		}
		if _, found, _ := parentlock.ReadWait(g.lock.WaitPath, func(int, string) bool { return true }); found {
			t.Error("wait record still present after the wait ended")
		}
		if want := []string{"parent lock main", ""}; strings.Join(*marks, "|") != strings.Join(want, "|") {
			t.Errorf("marks = %q; want set then cleared %q", *marks, want)
		}
	})

	t.Run("it tells each stretch of its wait by kind: behind the holder, behind a turn queued first, then behind that run", func(t *testing.T) {
		t.Parallel()
		g, store, _ := newGuardFixture(t)
		queued := parentlock.Owner{Slug: "queued", Pair: "/p/queued", RunID: "r5", PID: 333, StartTime: "t3"}
		if _, err := store.TryAcquire("main", guardOwnerOther); err != nil {
			t.Fatal(err)
		}
		if attempt, err := store.TryAcquire("main", queued); err != nil || attempt.Granted {
			t.Fatalf("TryAcquire(queued) = %+v, %v; want a queued ticket", attempt, err)
		}
		// Each sleep of the wait moves the lock one step: the holder frees it, the queued run takes it, then frees it.
		steps := []func() error{
			func() error { _, err := store.Release("main", guardOwnerOther); return err },
			func() error {
				attempt, err := store.TryAcquire("main", queued)
				if err == nil && !attempt.Granted {
					return errors.New("the queued run was not granted the free lock")
				}
				return err
			},
			func() error { _, err := store.Release("main", queued); return err },
		}
		slept := 0
		g.sleep = func(context.Context, time.Duration) error {
			if slept == len(steps) {
				return errors.New("slept past the last step")
			}
			slept++
			return steps[slept-1]()
		}
		type stretch struct {
			kind     string
			from, to time.Time
		}
		var stretches []stretch
		g.onWaitEnd = func(kind string, from, to time.Time) { stretches = append(stretches, stretch{kind, from, to}) }

		reason, err := g.ensure(context.Background(), "Finalize", false)

		if reason != "" || err != nil {
			t.Fatalf("ensure() = %q, %v; want held", reason, err)
		}
		var kinds []string
		for i, s := range stretches {
			kinds = append(kinds, s.kind)
			if s.to.Before(s.from) || (i > 0 && !s.from.Equal(stretches[i-1].to)) {
				t.Errorf("stretch %d = %v to %v; want it to start where the one before ended and end no earlier than it starts", i, s.from, s.to)
			}
		}
		if want := []string{landingwait.KindParentLock, landingwait.KindLockQueue, landingwait.KindParentLock}; !slices.Equal(kinds, want) {
			t.Errorf("stretch kinds = %v; want %v", kinds, want)
		}
	})

	t.Run("a wait that ends without the lock still tells its last stretch", func(t *testing.T) {
		t.Parallel()
		g, store, _ := newGuardFixture(t)
		if _, err := store.TryAcquire("main", guardOwnerOther); err != nil {
			t.Fatal(err)
		}
		g.sleep = func(context.Context, time.Duration) error { return errors.New("stop") }
		var kinds []string
		g.onWaitEnd = func(kind string, from, to time.Time) {
			kinds = append(kinds, kind)
			if to.Before(from) {
				t.Errorf("stretch = %v to %v; want it to end no earlier than it starts", from, to)
			}
		}

		reason, err := g.ensure(context.Background(), "Finalize", false)

		if err == nil {
			t.Fatalf("ensure() = %q, nil; want the failed sleep's error", reason)
		}
		if want := []string{landingwait.KindParentLock}; !slices.Equal(kinds, want) {
			t.Errorf("stretch kinds = %v; want %v", kinds, want)
		}
	})

	t.Run("a wait at the front is granted ahead of a ticket queued before it", func(t *testing.T) {
		t.Parallel()
		g, store, _ := newGuardFixture(t)
		queued := parentlock.Owner{Slug: "queued", Pair: "/p/queued", RunID: "r5", PID: 333, StartTime: "t3"}
		if _, err := store.TryAcquire("main", guardOwnerOther); err != nil {
			t.Fatal(err)
		}
		if attempt, err := store.TryAcquire("main", queued); err != nil || attempt.Granted {
			t.Fatalf("TryAcquire(queued) = %+v, %v; want a queued ticket", attempt, err)
		}
		g.sleep = func(context.Context, time.Duration) error {
			_, err := store.Release("main", guardOwnerOther)
			return err
		}

		reason, err := g.ensure(context.Background(), "Finalize", true)

		if reason != "" || err != nil {
			t.Fatalf("ensure() = %q, %v; want held", reason, err)
		}
		if rec, found, _ := store.Read("main"); !found || !rec.Owner.SameProcess(guardOwnerMe) {
			t.Errorf("record = %+v, %v; want it owned by the run waiting at the front", rec, found)
		}
	})
}

func TestParentGuard_EnsureReasonsAndErrors(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// arrange leaves the guard and store in the state under test and returns the context to wait in.
		arrange    func(t *testing.T, g *parentGuard, store *parentlock.Store) context.Context
		wantReason string
		wantErr    error
	}{
		{
			name: "a pause during the wait returns the paused reason and clears the wait",
			arrange: func(t *testing.T, g *parentGuard, store *parentlock.Store) context.Context {
				if _, err := store.TryAcquire("main", guardOwnerOther); err != nil {
					t.Fatal(err)
				}
				g.lock.PauseRequested = func() (bool, error) { return true, nil }
				return context.Background()
			},
			wantReason: `halted while waiting for the parent lock on "main" held by other, as "lym loom pause --after Publish" asked, and that pause is now cleared; way forward: run "lym loom resume", which waits in the queue again until other frees the lock`,
			wantErr:    parentlock.ErrPaused,
		},
		{
			name: "a pause behind a queued turn on a free lock names the queue and no holder",
			arrange: func(t *testing.T, g *parentGuard, store *parentlock.Store) context.Context {
				queued := parentlock.Owner{Slug: "queued", Pair: "/p/queued", RunID: "r5", PID: 333, StartTime: "t3"}
				if _, err := store.TryAcquire("main", guardOwnerOther); err != nil {
					t.Fatal(err)
				}
				if attempt, err := store.TryAcquire("main", queued); err != nil || attempt.Granted {
					t.Fatalf("TryAcquire(queued) = %+v, %v; want a queued ticket", attempt, err)
				}
				if _, err := store.Release("main", guardOwnerOther); err != nil {
					t.Fatal(err)
				}
				g.lock.PauseRequested = func() (bool, error) { return true, nil }
				return context.Background()
			},
			wantReason: `halted while waiting in the parent lock queue on "main" behind other runs, as "lym loom pause --after Publish" asked, and that pause is now cleared; way forward: run "lym loom resume", which waits in the queue again until its turn comes`,
			wantErr:    parentlock.ErrPaused,
		},
		{
			name: "an undecodable record returns the release-verb reason",
			arrange: func(t *testing.T, g *parentGuard, store *parentlock.Store) context.Context {
				if err := os.MkdirAll(store.Dir, 0o755); err != nil {
					t.Fatal(err)
				}
				recordFile := filepath.Join(store.Dir, hex.EncodeToString([]byte("main"))+".json")
				if err := os.WriteFile(recordFile, []byte("{nope"), 0o644); err != nil {
					t.Fatal(err)
				}
				return context.Background()
			},
			wantReason: `way forward: run "lym batten lock release main" from the prime, then "lym loom resume" in the task worktree`,
		},
		{
			name: "a cancelled context is an error",
			arrange: func(t *testing.T, g *parentGuard, store *parentlock.Store) context.Context {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				return ctx
			},
			wantErr: context.Canceled,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g, store, _ := newGuardFixture(t)
			ctx := tt.arrange(t, &g, store)

			reason, err := g.ensure(ctx, "Publish", false)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("ensure() error = %v; want %v", err, tt.wantErr)
			}
			if tt.wantReason != "" && !strings.Contains(reason, tt.wantReason) {
				t.Errorf("ensure() reason = %q; want it to contain %q", reason, tt.wantReason)
			}
			if tt.wantReason == "" && reason != "" {
				t.Errorf("ensure() reason = %q; want none", reason)
			}
			if _, found, _ := parentlock.ReadWait(g.lock.WaitPath, func(int, string) bool { return true }); found {
				t.Error("wait record left behind")
			}
		})
	}
}

func TestParentGuard_ReleaseFreesOwnRecordAndLeavesAnotherProcessAlone(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	g, store, _ := newGuardFixture(t)
	if _, err := store.TryAcquire("main", guardOwnerOther); err != nil {
		t.Fatal(err)
	}
	g.release("Publish")
	if rec, found, _ := store.Read("main"); !found || !rec.Owner.SameProcess(guardOwnerOther) {
		t.Fatalf("record = %+v, %v; want the other owner's record kept", rec, found)
	}

	if _, err := store.ForceRelease("main"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.TryAcquire("main", guardOwnerMe); err != nil {
		t.Fatal(err)
	}
	g.release("Publish")
	if rec, found, _ := store.Read("main"); found {
		t.Errorf("record = %+v; want the run's own record freed", rec)
	}
}

// TestParentGuard_PauseReadFailureLogsOncePerEpisode pins the logging of a pause-flag read that fails on every poll.
// It logs one Warn, then Debug while the failure repeats, then one Info at the next good read.
// The guard reads as not paused throughout.
// It is serial: it captures the process-global logger.
func TestParentGuard_PauseReadFailureLogsOncePerEpisode(t *testing.T) {
	tiergate.Require(t, 0)
	buf := logcapture.CaptureVerbose(t)
	logger.SetVerbosity(2)
	g, _, _ := newGuardFixture(t)
	reads := 0
	g.lock.PauseRequested = func() (bool, error) {
		reads++
		if reads <= 3 {
			return false, errors.New("unreadable")
		}
		return false, nil
	}
	var failures logger.Episode

	for i := 0; i < 4; i++ {
		if g.pauseRequested(&failures) {
			t.Errorf("pauseRequested() call %d = true; want false", i+1)
		}
	}

	const failure = "could not read the pause flag during the parent lock wait"
	for _, want := range []struct {
		level, text string
		count       int
	}{
		{"WARN", failure, 1},
		{"DEBUG", failure, 2},
		{"INFO", "the pause flag reads again during the parent lock wait", 1},
	} {
		if got := countLogLines(buf.String(), want.level, want.text); got != want.count {
			t.Errorf("%s lines containing %q = %d; want %d\n%s", want.level, want.text, got, want.count, buf.String())
		}
	}
}

// countLogLines counts the lines of log at level that contain text.
func countLogLines(log, level, text string) int {
	count := 0
	for _, line := range strings.Split(log, "\n") {
		if strings.Contains(line, "level="+level) && strings.Contains(line, text) {
			count++
		}
	}
	return count
}
