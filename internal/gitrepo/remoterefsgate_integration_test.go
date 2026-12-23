// remoterefsgate_integration_test.go covers what a taker of the remote-refs lock passes before it takes the lock:
// the host wait and the pause gate, neither of which is slept under it.

package gitrepo_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/hostwait"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestHoldRemoteRefs_PassesTheHostWaitAndPauseGateBeforeTheLockAndSleepsNeitherUnderIt is not parallel.
// The reason is that it installs the process-wide network gate, host gate and host probe.
func TestHoldRemoteRefs_PassesTheHostWaitAndPauseGateBeforeTheLockAndSleepsNeitherUnderIt(t *testing.T) {
	tiergate.Require(t, 1)
	clone, _ := publishedClone(t)
	// The hermetic git environment refuses the https transport, so no call reaches the network.
	gitkit.Git(t, clone, "remote", "set-url", "origin", "https://github.com/o/r.git")
	lockPath := remoteRefsLockPath(t, clone)

	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	now := start
	hostSleeps := 0
	hostGate := hostwait.Gate{
		Dir: t.TempDir(),
		Now: func() time.Time { return now },
		Sleep: func(d time.Duration) {
			hostSleeps++
			probe, acquired, err := lock.TryAcquireWriteLock(lockPath)
			if err != nil || !acquired {
				t.Errorf("TryAcquireWriteLock during a host wait = %v, %v; want the lock free while the wait is slept", acquired, err)
			} else {
				_ = probe.Release()
			}
			now = now.Add(d)
		},
	}
	t.Cleanup(gitexec.SetHostGate(hostGate))
	t.Cleanup(gitexec.SetHostProbe(func(context.Context, string, string) bool { return false }))
	if err := hostGate.NoteNetworkFailure("github.com", now); err != nil {
		t.Fatalf("NoteNetworkFailure() error = %v", err)
	}

	recordPath := filepath.Join(t.TempDir(), pauserecord.RecordFileName)
	pausedAt := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	setLive := func(live ...pauserecord.Entry) {
		t.Helper()
		if _, err := pauserecord.Update(recordPath, pausedAt, func(record *pauserecord.Record) error {
			record.Live = live
			return nil
		}); err != nil {
			t.Fatalf("pauserecord.Update: %v", err)
		}
	}
	setLive(pauserecord.Entry{Scope: pauserecord.ScopeHub, PausedAt: pausedAt})
	waits := 0
	t.Cleanup(pauserecord.InstallGate(pauserecord.Gate{
		Geometry: pauserecord.Geometry{RecordPath: recordPath, Slug: "a"},
		Notify:   func(string) {},
		Sleep: func(context.Context, time.Duration) error {
			waits++
			probe, acquired, err := lock.TryAcquireWriteLock(lockPath)
			if err != nil || !acquired {
				t.Errorf("TryAcquireWriteLock while held at the gate = %v, %v; want the lock free until the gate is passed", acquired, err)
			} else {
				_ = probe.Release()
			}
			setLive()
			return nil
		},
	}))

	repo := gitrepo.New(clone)
	release, err := repo.HoldRemoteRefs()
	if err != nil {
		t.Fatalf("HoldRemoteRefs() error = %v", err)
	}
	if waited := now.Sub(start); waited != 2*time.Minute {
		t.Fatalf("host wait slept before the lock = %v; want 2m", waited)
	}
	if waits != 1 {
		t.Fatalf("gate waits before the lock = %d; want 1", waits)
	}
	setLive(pauserecord.Entry{Scope: pauserecord.ScopeHub, PausedAt: pausedAt.Add(time.Minute)})
	_, done, _ := pauserecord.NetworkContext(context.Background(), "fetch")
	done()
	if waits != 1 {
		t.Errorf("gate waits for a call under the lock = %d; want the holder's calls to pass at once", waits-1)
	}

	if err := hostGate.NoteNetworkFailure("github.com", now); err != nil {
		t.Fatalf("NoteNetworkFailure() under the lock error = %v", err)
	}
	sleepsBeforeFetch := hostSleeps
	_, err = repo.FetchUnderHeldRemoteRefs("origin")
	var gitErr *gitexec.GitError
	if !errors.As(err, &gitErr) || !gitErr.HostWait {
		t.Errorf("FetchUnderHeldRemoteRefs() under a standing host wait error = %v; want a *GitError with HostWait set", err)
	}
	if hostSleeps != sleepsBeforeFetch {
		t.Errorf("host sleeps of a call under the lock = %d; want 0", hostSleeps-sleepsBeforeFetch)
	}

	if err := release(); err != nil {
		t.Fatalf("release() error = %v", err)
	}
	_, done, _ = pauserecord.NetworkContext(context.Background(), "fetch")
	done()
	if waits != 2 {
		t.Errorf("gate waits after the release = %d; want the next call held again", waits)
	}
}

// remoteRefsLockPath returns where the remote-refs lock of the repository at dir lives.
func remoteRefsLockPath(t *testing.T, dir string) string {
	t.Helper()
	commonDir, err := gitrepo.New(dir).CommonDir()
	if err != nil {
		t.Fatalf("CommonDir(%s) error = %v", dir, err)
	}
	return filepath.Join(commonDir, gitrepo.RemoteRefsLockFileName)
}
