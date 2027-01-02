// heldlocks_linux_test.go runs the prime dobby's watch of held locks over real locks of this process.

package dobbyengine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestALockHeldForTenAwakeMinutesIsToldOncePerHoldAndALastingOneNever(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	hub, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("EvalSymlinks() = %v; want nil", err)
	}
	take := func(name string) *lock.FileLock {
		held, err := lock.AcquireWriteLock(filepath.Join(hub, name))
		if err != nil {
			t.Fatalf("AcquireWriteLock(%s) = %v; want nil", name, err)
		}
		return held
	}
	start := time.Now()
	lasting := take("daemon.lock")
	lasting.MarkLasting()
	brief := take("write.lock")
	t.Cleanup(func() {
		_ = lasting.Release()
		_ = brief.Release()
	})

	var orch []string
	var sendErr error
	deps := Deps{
		LockDir: hub,
		Notice:  func(_ context.Context, line string) error { orch = append(orch, line); return sendErr },
	}
	geom := Geometry{WorktreeName: "prime", StatePath: filepath.Join(t.TempDir(), StateFileName)}
	// The machine sleeps for five minutes of the first hold.
	err = UpdateState(geom.StatePath, func(s *State) error {
		s.Sleeps = []pauserecord.Interval{{Start: start.Add(time.Minute), End: start.Add(6 * time.Minute)}}
		return nil
	})
	if err != nil {
		t.Fatalf("UpdateState() = %v; want nil", err)
	}

	for _, step := range []struct {
		name    string
		after   time.Duration
		retake  bool
		sendErr error
		// wantHeld is the held time the one line to the orch names, empty when none is sent.
		wantHeld string
	}{
		{name: "under ten awake minutes", after: 14*time.Minute + 30*time.Second},
		{name: "past them, with a send that fails", after: 16*time.Minute + 30*time.Second, sendErr: errors.New("creel down"), wantHeld: "11m"},
		{name: "the same hold again", after: 17*time.Minute + 30*time.Second, wantHeld: "12m"},
		{name: "the told hold", after: 18*time.Minute + 30*time.Second},
		{name: "a new hold of the same lock", after: 25*time.Minute + 30*time.Second, retake: true, wantHeld: "20m"},
	} {
		if step.retake {
			if err := brief.Release(); err != nil {
				t.Fatalf("%s: Release() = %v; want nil", step.name, err)
			}
			brief = take("write.lock")
		}
		orch, sendErr = nil, step.sendErr
		// Each step runs on a new daemon, so what it knows of the steps before comes from the state record.
		d := &daemon{geom: geom, deps: deps, probeDue: true}
		if err := d.watchHeldLocks(context.Background(), start.Add(step.after)); err != nil {
			t.Errorf("%s: watchHeldLocks() = %v; want nil", step.name, err)
		}
		if step.wantHeld == "" {
			if len(orch) != 0 {
				t.Errorf("%s: the orch got %q; want nothing", step.name, orch)
			}
			continue
		}
		want := fmt.Sprintf("the lock %s has been held for %s,", filepath.Join(hub, "write.lock"), step.wantHeld)
		if len(orch) != 1 || !strings.Contains(orch[0], want) || !strings.Contains(orch[0], fmt.Sprintf("by pid %d running `", os.Getpid())) {
			t.Errorf("%s: the orch got %q; want one line holding %q and the holder's pid %d", step.name, orch, want, os.Getpid())
		}
	}
}
