// brieflocks_linux_test.go runs the listing of held brief locks over real locks of this process.

package lock_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestBriefLocksBelowNamesTheHolderAndWaitersOfEachBriefLockAlone(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("EvalSymlinks() = %v; want nil", err)
	}
	take := func(path string) *lock.FileLock {
		held, err := lock.AcquireWriteLock(path)
		if err != nil {
			t.Fatalf("AcquireWriteLock(%s) = %v; want nil", path, err)
		}
		return held
	}
	before := time.Now()
	brief := take(filepath.Join(dir, "brief.lock"))
	lasting := take(filepath.Join(dir, "lasting.lock"))
	lasting.MarkLasting()
	if err := take(filepath.Join(dir, "released.lock")).Release(); err != nil {
		t.Fatalf("Release() = %v; want nil", err)
	}
	outside := take(filepath.Join(t.TempDir(), "outside.lock"))
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		_ = brief.Release()
		_ = lasting.Release()
		_ = outside.Release()
	})
	go func() {
		if waited, err := lock.AcquireWriteLockContext(ctx, filepath.Join(dir, "brief.lock")); err == nil {
			_ = waited.Release()
		}
	}()

	var got []lock.HeldLock
	pollkit.WaitFor(t, time.Minute, 10*time.Millisecond, "the waiter to block on the lock", func() bool {
		if got, err = lock.BriefLocksBelow(dir); err != nil {
			t.Fatalf("BriefLocksBelow() = %v; want nil", err)
		}
		return len(got) > 0 && len(got[0].Waiters) > 0
	})

	if len(got) != 1 {
		t.Fatalf("BriefLocksBelow() = %+v; want the brief lock alone", got)
	}
	held := got[0]
	if held.Path != filepath.Join(dir, "brief.lock") || held.Holder.PID != os.Getpid() || held.Holder.Command == "" {
		t.Errorf("BriefLocksBelow() names %s held by %+v; want brief.lock held by pid %d with its command", held.Path, held.Holder, os.Getpid())
	}
	if held.Since.Before(before) || held.Since.After(time.Now()) {
		t.Errorf("BriefLocksBelow() says the lock is held since %s; want the time it was taken, after %s", held.Since, before)
	}
	if len(held.Waiters) != 1 || held.Waiters[0].PID != os.Getpid() || held.Waiters[0].Command == "" {
		t.Errorf("BriefLocksBelow() names the waiters %+v; want pid %d alone with its command", held.Waiters, os.Getpid())
	}
}
