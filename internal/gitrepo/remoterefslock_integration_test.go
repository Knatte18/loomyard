// remoterefslock_integration_test.go covers the remote-refs lock against real git repositories.
// It checks that the host wait and the pause gate are passed before the lock is taken and neither is slept under it,
// and that fetch and pull methods wait on the lock.
// Pushes transfer outside the lock and write their tracking ref only under it; concurrent fetches and pushes succeed.

package gitrepo_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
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

// remoteRefsLockPath returns where the remote-refs lock of the repository at dir lives.
func remoteRefsLockPath(t *testing.T, dir string) string {
	t.Helper()
	commonDir, err := gitrepo.New(dir).CommonDir()
	if err != nil {
		t.Fatalf("CommonDir(%s) error = %v", dir, err)
	}
	return filepath.Join(commonDir, gitrepo.RemoteRefsLockFileName)
}

// publishedClone returns a clone of a bare remote whose main has one commit, with the bare remote's path.
func publishedClone(t *testing.T) (clone, bareRemote string) {
	t.Helper()
	container := t.TempDir()
	bareRemote = newBareRemote(t, container)
	seedPath, seed := newRepoWithRemote(t, container, "seed", bareRemote)
	writeFile(t, seedPath, "seed.txt", "seed")
	commitAll(t, seedPath, "seed")
	if err := seed.Push(gitrepo.RefNamespace{}); err != nil {
		t.Fatalf("Push() of the seed error = %v", err)
	}
	clone, _ = cloneFromBare(t, container, "clone", bareRemote)
	return clone, bareRemote
}

func TestHoldRemoteRefs_OneLockServesEveryWorktreeOfARepository(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	clone, _ := publishedClone(t)
	linked := filepath.Join(t.TempDir(), "linked")
	gitkit.MustRun(t, clone, "git", "worktree", "add", "-b", "linked", linked)

	release, err := gitrepo.New(linked).HoldRemoteRefs()
	if err != nil {
		t.Fatalf("HoldRemoteRefs() in the linked worktree error = %v", err)
	}
	path := remoteRefsLockPath(t, clone)
	probe, acquired, err := lock.TryAcquireWriteLock(path)
	if err != nil {
		t.Fatalf("TryAcquireWriteLock(%s) error = %v", path, err)
	}
	if acquired {
		_ = probe.Release()
		t.Errorf("the primary worktree's remote-refs lock was free while the linked worktree held it; want one lock per repository")
	}

	if err := release(); err != nil {
		t.Fatalf("release() error = %v", err)
	}
	probe, acquired, err = lock.TryAcquireWriteLock(path)
	if err != nil || !acquired {
		t.Fatalf("TryAcquireWriteLock(%s) after release = %v, %v; want the lock free", path, acquired, err)
	}
	_ = probe.Release()
}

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

// remoteRefsHeldWindow is how long a call must stay blocked behind a held remote-refs lock to count as waiting on it.
// A call that ignored the lock finishes a local git operation well inside it;
// a blocked call can never fail the check, so the window only bounds how fast a missing lock is caught.
const remoteRefsHeldWindow = 500 * time.Millisecond

func TestRemoteRefsLock_EveryFetchAndPullMethodWaitsWhileTheLockIsHeld(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	tests := []struct {
		name string
		call func(repo *gitrepo.Repo)
	}{
		{"Fetch", func(repo *gitrepo.Repo) { _ = repo.Fetch() }},
		{"FetchWithArgs", func(repo *gitrepo.Repo) { _, _ = repo.FetchWithArgs("origin") }},
		{"Pull", func(repo *gitrepo.Repo) { _ = repo.Pull() }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			clone, _ := publishedClone(t)
			repo := gitrepo.New(clone)
			release, err := repo.HoldRemoteRefs()
			if err != nil {
				t.Fatalf("HoldRemoteRefs() error = %v", err)
			}
			released := false
			t.Cleanup(func() {
				if !released {
					_ = release()
				}
			})

			done := make(chan struct{})
			go func() {
				defer close(done)
				tt.call(repo)
			}()
			select {
			case <-done:
				t.Fatalf("%s returned while the remote-refs lock was held; want it to wait", tt.name)
			case <-time.After(remoteRefsHeldWindow):
			}

			released = true
			if err := release(); err != nil {
				t.Fatalf("release() error = %v", err)
			}
			<-done
		})
	}
}

// originLandedWithin is how long a push transfer may take to show on the bare remote while the remote-refs lock is held.
const originLandedWithin = 30 * time.Second

// originLandedTick is how often the bare remote is read while waiting for a push transfer to land.
const originLandedTick = 20 * time.Millisecond

// branchSHA returns the full SHA that ref resolves to in the repository at dir, or "" when the ref does not exist.
func branchSHA(t *testing.T, dir, ref string) string {
	t.Helper()
	return verifiedSHA(t, dir, ref)
}

// bareBranchSHA returns the full SHA that ref resolves to in the bare repository at dir.
// It returns "" when the ref does not exist.
func bareBranchSHA(t *testing.T, dir, ref string) string {
	t.Helper()
	return verifiedSHA(t, dir, ref, "--git-dir=.")
}

// verifiedSHA resolves ref in dir with git's global options globalArgs set, and returns "" when the ref does not exist.
func verifiedSHA(t *testing.T, dir, ref string, globalArgs ...string) string {
	t.Helper()
	stdout, _, code, err := runGit(t, dir, append(globalArgs, "rev-parse", "--verify", "--quiet", ref)...)
	if err != nil {
		t.Fatalf("git rev-parse %s in %s error = %v", ref, dir, err)
	}
	if code != 0 {
		return ""
	}
	return strings.TrimSpace(stdout)
}

// pushUnderHeldLock holds the clone's remote-refs lock and starts call.
// It waits until the bare remote's branch reads want, and fails if call returns first.
// It returns the function that releases the lock and then waits for call's error.
func pushUnderHeldLock(t *testing.T, clone, bareRemote, branch, want string, call func() error) (releaseAndWait func() error) {
	t.Helper()
	release, err := gitrepo.New(clone).HoldRemoteRefs()
	if err != nil {
		t.Fatalf("HoldRemoteRefs() error = %v", err)
	}
	released := false
	t.Cleanup(func() {
		if !released {
			_ = release()
		}
	})

	var callErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		callErr = call()
	}()
	deadline := time.Now().Add(originLandedWithin)
	for bareBranchSHA(t, bareRemote, "refs/heads/"+branch) != want {
		select {
		case <-done:
			t.Fatalf("the push returned with error %v before origin's %s read %q; want its transfer to land while the lock is held", callErr, branch, want)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("origin's %s never read %q while the remote-refs lock was held; want the transfer to run outside the lock", branch, want)
		}
		time.Sleep(originLandedTick)
	}
	select {
	case <-done:
		t.Fatalf("the push returned with error %v while the remote-refs lock was held; want its tracking-ref write to wait for the lock", callErr)
	case <-time.After(remoteRefsHeldWindow):
	}

	return func() error {
		released = true
		if err := release(); err != nil {
			t.Fatalf("release() error = %v", err)
		}
		<-done
		return callErr
	}
}

func TestRemoteRefsLock_APushTransfersWhileTheLockIsHeldAndWritesItsTrackingRefOnceReleased(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	tests := []struct {
		name   string
		branch string
		// prepare readies the clone and returns the push to run.
		// It also returns the commit that origin's branch and its tracking ref hold afterwards, or "" for a deleted branch.
		prepare      func(t *testing.T, clone string, repo *gitrepo.Repo) (call func() error, want string)
		wantUpstream string
	}{
		{"PushRebaseFree of a first push, which also sets the upstream", "fresh", func(t *testing.T, clone string, repo *gitrepo.Repo) (func() error, string) {
			gitkit.Git(t, clone, "checkout", "-b", "fresh")
			return func() error { return repo.PushRebaseFree(gitrepo.RefNamespace{}) }, gitkit.CommitFile(t, clone, "fresh.txt", "fresh", "fresh commit")
		}, "origin/fresh"},
		{"PushBranch", "main", func(t *testing.T, clone string, repo *gitrepo.Repo) (func() error, string) {
			want := gitkit.CommitFile(t, clone, "next.txt", "next", "next commit")
			return func() error { return repo.PushBranch("origin", "main", gitrepo.RefNamespace{}) }, want
		}, "origin/main"},
		{"UpdateRemoteBranchLeased", "main", func(t *testing.T, clone string, repo *gitrepo.Repo) (func() error, string) {
			first := gitkit.RevParse(t, clone, "HEAD")
			second := gitkit.CommitFile(t, clone, "second.txt", "second", "second commit")
			gitkit.Git(t, clone, "push", "origin", "main")
			return func() error {
				return repo.UpdateRemoteBranchLeased("origin", "main", first, second, gitrepo.RefNamespace{})
			}, first
		}, "origin/main"},
		{"DeleteRemoteBranchLeased", "doomed", func(t *testing.T, clone string, repo *gitrepo.Repo) (func() error, string) {
			gitkit.Git(t, clone, "push", "origin", "main:doomed")
			tip := gitkit.RevParse(t, clone, "HEAD")
			return func() error { return repo.DeleteRemoteBranchLeased("origin", "doomed", tip, gitrepo.RefNamespace{}) }, ""
		}, ""},
		{"DeleteRemoteBranch", "doomed", func(t *testing.T, clone string, repo *gitrepo.Repo) (func() error, string) {
			gitkit.Git(t, clone, "push", "origin", "main:doomed")
			return func() error {
				deleted, err := repo.DeleteRemoteBranch("origin", "doomed", gitrepo.RefNamespace{})
				if err == nil && !deleted {
					return fmt.Errorf("DeleteRemoteBranch() deleted = false; want true")
				}
				return err
			}, ""
		}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			clone, bareRemote := publishedClone(t)
			call, want := tt.prepare(t, clone, gitrepo.New(clone))
			trackingRef := "refs/remotes/origin/" + tt.branch
			trackingBefore := branchSHA(t, clone, trackingRef)
			upstreamBefore := upstreamRef(t, clone)

			releaseAndWait := pushUnderHeldLock(t, clone, bareRemote, tt.branch, want, call)
			if got := branchSHA(t, clone, trackingRef); got != trackingBefore {
				t.Errorf("%s while the remote-refs lock was held = %q; want it unchanged at %q", trackingRef, got, trackingBefore)
			}
			if got := upstreamRef(t, clone); got != upstreamBefore {
				t.Errorf("upstream while the remote-refs lock was held = %q; want it unchanged at %q", got, upstreamBefore)
			}

			if err := releaseAndWait(); err != nil {
				t.Fatalf("%s error = %v; want nil", tt.name, err)
			}
			if got := branchSHA(t, clone, trackingRef); got != want {
				t.Errorf("%s after the release = %q; want %q", trackingRef, got, want)
			}
			if tt.wantUpstream != "" {
				if got := upstreamRef(t, clone); got != tt.wantUpstream {
					t.Errorf("upstream after the release = %q; want %q", got, tt.wantUpstream)
				}
			}
		})
	}
}

// TestRemoteRefsLock_ATrackingRefAFetchMovedPastThePushedCommitStaysThere covers a fetch that interleaves with a push.
// The fetch reads origin after the push's transfer and writes the tracking ref before the push takes the lock.
func TestRemoteRefsLock_ATrackingRefAFetchMovedPastThePushedCommitStaysThere(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	clone, bareRemote := publishedClone(t)
	repo := gitrepo.New(clone)
	pushed := gitkit.CommitFile(t, clone, "pushed.txt", "pushed", "pushed commit")

	releaseAndWait := pushUnderHeldLock(t, clone, bareRemote, "main", pushed, func() error { return repo.PushBranch("origin", "main", gitrepo.RefNamespace{}) })
	other := filepath.Join(t.TempDir(), "other")
	gitkit.MustRun(t, filepath.Dir(other), "git", "clone", "-b", "main", bareRemote, other)
	later := gitkit.CommitFile(t, other, "later.txt", "later", "later commit")
	gitkit.Git(t, other, "push", "origin", "main")
	// A raw fetch bypasses the held lock, standing in for a fetch that took the lock before the push did.
	gitkit.Git(t, clone, "fetch", "origin")

	if err := releaseAndWait(); err != nil {
		t.Fatalf("PushBranch() error = %v; want nil", err)
	}
	if got := branchSHA(t, clone, "refs/remotes/origin/main"); got != later {
		t.Errorf("origin/main after the push recorded = %q; want the later fetched commit %q, not the pushed %q", got, later, pushed)
	}
}

// TestRemoteRefsLock_ConcurrentFetchesAndPushesOfOneRepositoryAllSucceed reproduces two lym processes at once.
// Both write the tracking refs of one repository.
// Without the lock, git fails the loser with "incorrect old value provided" or "cannot lock ref".
func TestRemoteRefsLock_ConcurrentFetchesAndPushesOfOneRepositoryAllSucceed(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	clone, bareRemote := publishedClone(t)
	other := filepath.Join(t.TempDir(), "other")
	gitkit.MustRun(t, filepath.Dir(other), "git", "clone", "-b", "main", bareRemote, other)

	const writers = 4
	var pushers []*gitrepo.Repo
	for i := range writers {
		worktree := filepath.Join(t.TempDir(), fmt.Sprintf("pusher%d", i))
		gitkit.MustRun(t, clone, "git", "worktree", "add", "-b", fmt.Sprintf("branch%d", i), worktree)
		writeFile(t, worktree, "pushed.txt", worktree)
		commitAll(t, worktree, "pushed")
		pushers = append(pushers, gitrepo.New(worktree))
	}
	writeFile(t, other, "moved.txt", "moved")
	commitAll(t, other, "origin moved main")
	if err := gitrepo.New(other).Push(gitrepo.RefNamespace{}); err != nil {
		t.Fatalf("Push() from the other clone error = %v", err)
	}

	errs := make(chan error, 2*writers)
	var wait sync.WaitGroup
	for i := range writers {
		wait.Add(2)
		go func() {
			defer wait.Done()
			if err := gitrepo.New(clone).Fetch(); err != nil {
				errs <- fmt.Errorf("Fetch(): %w", err)
			}
		}()
		go func() {
			defer wait.Done()
			if err := pushers[i].PushRebaseFree(gitrepo.RefNamespace{}); err != nil {
				errs <- fmt.Errorf("PushRebaseFree() of branch%d: %w", i, err)
			}
		}()
	}
	wait.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("%v; want every concurrent fetch and push of one repository to succeed", err)
	}

	originMain := gitkit.Git(t, bareRemote, "rev-parse", "main")
	if got := gitkit.Git(t, clone, "rev-parse", "refs/remotes/origin/main"); got != originMain {
		t.Errorf("origin/main after the fetches = %q; want origin's main %q", got, originMain)
	}
}
