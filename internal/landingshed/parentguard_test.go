// parentguard_test.go drives the parent lock guard against a real parentlock.Store in a temporary directory.

package landingshed

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestParentGuard_EnsureTakesFreeLockAndWaitsBehindAnother(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	me := parentlock.Owner{Slug: "me", Pair: "/p/me", RunID: "r1", PID: 222, StartTime: "t2"}
	other := parentlock.Owner{Slug: "other", Pair: "/p/other", RunID: "r9", PID: 111, StartTime: "t1"}
	for _, tt := range []struct {
		name string
		// heldByOther gives the lock to another live run, which frees it during the wait's second sleep.
		heldByOther bool
		wantSleeps  int
	}{
		{name: "AFreeLockIsTakenAtOnce"},
		{name: "AHeldLockIsTakenOnceItIsFreed", heldByOther: true, wantSleeps: 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			store := &parentlock.Store{Dir: filepath.Join(dir, "locks"), Alive: func(int, string) bool { return true }}
			if tt.heldByOther {
				if _, err := store.TryAcquire("main", other); err != nil {
					t.Fatal(err)
				}
			}
			sleeps := 0
			g := parentGuard{
				lock:         ParentLockDeps{Store: store, Owner: func() (parentlock.Owner, error) { return me, nil }, WaitPath: filepath.Join(dir, "wait.json")},
				parentBranch: "main",
				sleep: func(context.Context, time.Duration) error {
					sleeps++
					if rec, found, err := store.Read("main"); err != nil || !found || !rec.Owner.SameProcess(other) {
						t.Errorf("lock record during the wait = %+v, %v, %v; want the other run's", rec, found, err)
					}
					if sleeps < 2 {
						return nil
					}
					_, err := store.Release("main", other)
					return err
				},
			}

			reason, err := g.ensure(context.Background(), "Finalize", false)

			if reason != "" || err != nil || sleeps != tt.wantSleeps {
				t.Fatalf("ensure() = %q, %v after %d sleep(s); want the lock held after %d", reason, err, sleeps, tt.wantSleeps)
			}
			if rec, found, _ := store.Read("main"); !found || !rec.Owner.SameProcess(me) {
				t.Errorf("lock record = %+v, %v; want it owned by the run", rec, found)
			}
		})
	}
}
