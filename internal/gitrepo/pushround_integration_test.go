// pushround_integration_test.go covers the push round: plain pushes of one repository queued together share one git push.
// It runs them against a real bare remote whose pre-receive hook counts the pushes it receives.

package gitrepo_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// queuedPushDeadline bounds the wait for the test's pushes to queue behind the held round lock.
const queuedPushDeadline = 30 * time.Second

// awaitQueuedPushes waits until dir holds want queued pushes, failing the test once queuedPushDeadline passes.
func awaitQueuedPushes(t *testing.T, dir string, want int) {
	t.Helper()

	deadline := time.Now().Add(queuedPushDeadline)
	for {
		entries, _ := os.ReadDir(dir)
		queued := 0
		for _, entry := range entries {
			if strings.HasSuffix(entry.Name(), gitrepo.RoundRequestSuffix) {
				queued++
			}
		}
		if queued == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("queued pushes in %s = %d; want %d", dir, queued, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestPushRound_SendsTheQueuedBranchesOfARepositoryInOnePush queues several branch pushes behind a held round lock.
// Once the lock is released, one round pushes them all, and a ref that fails holds back no other.
func TestPushRound_SendsTheQueuedBranchesOfARepositoryInOnePush(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	tests := []struct {
		name     string
		branches []string
		// declined is the branch the remote's hook declines, empty for none.
		declined string
		// prepare runs before the pushes start.
		prepare func(t *testing.T, container, clonePath string)
		// whileQueued runs once every push is queued, while the round lock is held.
		whileQueued func(t *testing.T, clonePath string)
		// wantFailure holds the branches whose push fails, each with the error it matches; nil matches any error.
		wantFailure map[string]error
		// wantPushes is the count of pushes the remote receives.
		wantPushes int
	}{
		{name: "SeveralBranchesGoOutInOnePush", branches: []string{"one", "two", "three"}, wantPushes: 1},
		// The hook declines the whole push, so each ref is pushed again alone: one push and three.
		{
			name: "ADeclinedRefHoldsBackNoOther", branches: []string{"one", "declined", "two"}, declined: "declined", wantPushes: 4,
			wantFailure: map[string]error{"declined": gitrepo.ErrPushRejected},
		},
		{
			name: "ANonFastForwardRefHoldsBackNoOther", branches: []string{"one", "diverged", "two"}, wantPushes: 1,
			prepare: func(t *testing.T, _, clonePath string) {
				sibling := commitOnUncheckedBranch(t, clonePath, "sibling")
				gitkit.Git(t, clonePath, "push", "origin", sibling+":refs/heads/diverged")
			},
			wantFailure: map[string]error{"diverged": gitrepo.ErrPushRejected},
		},
		{
			name: "ABranchDeletedWhileQueuedHoldsBackNoOther", branches: []string{"one", "gone", "two"}, wantPushes: 1,
			whileQueued: func(t *testing.T, clonePath string) { gitkit.Git(t, clonePath, "branch", "-D", "gone") },
			wantFailure: map[string]error{"gone": nil},
		},
		{
			name: "AnUnreachableRemoteFailsEveryRef", branches: []string{"one", "two", "three"},
			prepare: func(t *testing.T, container, clonePath string) {
				gitkit.Git(t, clonePath, "remote", "set-url", "origin", filepath.Join(container, "missing.git"))
			},
			wantFailure: map[string]error{"one": nil, "two": nil, "three": nil},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			container, bareRemote, clonePath, _ := gitrepo.NewPushedMainClone(t)
			tips := make([]string, len(tt.branches))
			for i, branch := range tt.branches {
				tips[i] = commitOnUncheckedBranch(t, clonePath, branch)
			}
			if tt.prepare != nil {
				tt.prepare(t, container, clonePath)
			}
			hookRuns := filepath.Join(container, "hook-runs")
			hook := "#!/bin/sh\n" +
				"echo ran >> '" + filepath.ToSlash(hookRuns) + "'\n" +
				"while read old new ref; do\n" +
				"  if [ \"$ref\" = 'refs/heads/" + tt.declined + "' ]; then echo declined >&2; exit 1; fi\n" +
				"done\n"
			if err := os.WriteFile(filepath.Join(bareRemote, "hooks", "pre-receive"), []byte(hook), 0o755); err != nil {
				t.Fatalf("write pre-receive hook: %v", err)
			}
			commonDir := filepath.Join(clonePath, ".git")
			held, err := lock.AcquireWriteLock(filepath.Join(commonDir, gitrepo.PushRoundLockFileName))
			if err != nil {
				t.Fatalf("take the round lock: %v", err)
			}

			errs := make([]error, len(tt.branches))
			var pushes sync.WaitGroup
			for i, branch := range tt.branches {
				pushes.Go(func() { errs[i] = gitrepo.New(clonePath).PushBranch("origin", branch, gitrepo.RefNamespace{}) })
			}
			awaitQueuedPushes(t, filepath.Join(commonDir, gitrepo.PushRoundDirName), len(tt.branches))
			if tt.whileQueued != nil {
				tt.whileQueued(t, clonePath)
			}
			if err := held.Release(); err != nil {
				t.Fatalf("release the round lock: %v", err)
			}
			pushes.Wait()

			for i, branch := range tt.branches {
				if wantErr, failing := tt.wantFailure[branch]; failing {
					if errs[i] == nil || (wantErr != nil && !errors.Is(errs[i], wantErr)) {
						t.Errorf("PushBranch(%s) = %v; want a failure matching %v", branch, errs[i], wantErr)
					}
					for _, ref := range []string{"refs/heads/" + branch, "refs/remotes/origin/" + branch} {
						location, globalArgs := bareRemote, []string{"--git-dir=."}
						if strings.HasPrefix(ref, "refs/remotes/") {
							location, globalArgs = clonePath, nil
						}
						if got, _, code, _ := runGit(t, location, append(globalArgs, "rev-parse", "--verify", "--quiet", ref)...); code == 0 && strings.TrimSpace(got) == tips[i] {
							t.Errorf("%s holds %s; want the failed push's tip absent", ref, tips[i])
						}
					}
					continue
				}
				if errs[i] != nil {
					t.Errorf("PushBranch(%s) = %v; want nil", branch, errs[i])
				}
				if got := remoteBranchSHA(t, bareRemote, branch); got != tips[i] {
					t.Errorf("origin %s = %s; want %s", branch, got, tips[i])
				}
			}
			runs, err := os.ReadFile(hookRuns)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("read the hook's run log: %v", err)
			}
			if got := strings.Count(string(runs), "ran"); got != tt.wantPushes {
				t.Errorf("pushes origin received = %d; want %d", got, tt.wantPushes)
			}
		})
	}
}
