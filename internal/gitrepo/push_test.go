// push_test.go covers PushRebaseFree and UpdateRemoteBranchLeased against a real bare remote and clones.

package gitrepo_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// requireNoRebaseInProgress fails the test when dir carries rebase state.
// The failure names call as the operation that must not have left that state.
func requireNoRebaseInProgress(t *testing.T, dir, call string) {
	t.Helper()

	for _, rebaseDir := range []string{"rebase-merge", "rebase-apply"} {
		if _, statErr := os.Stat(filepath.Join(dir, ".git", rebaseDir)); statErr == nil {
			t.Errorf(".git/%s exists after %s; want no rebase left in progress", rebaseDir, call)
		}
	}
}

// TestPush checks PushRebaseFree against a bare remote and its clones.
// A non-fast-forward rejection returns gitrepo.ErrPushRejected and leaves the working tree untouched.
// On a fresh clone, the first push also establishes upstream tracking.
// A remote that refuses for want of permission makes it return gitrepo.ErrPushAuthRefused after one attempt.
func TestPush(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	container := t.TempDir()
	bareRemote := newBareRemote(t, container)

	cloneAPath, repoA := newRepoWithRemote(t, container, "cloneA", bareRemote)
	writeFile(t, cloneAPath, "a.txt", "from A")
	commitAll(t, cloneAPath, "commit from A")
	if err := repoA.PushRebaseFree(gitrepo.RefNamespace{}); err != nil {
		t.Fatalf("PushRebaseFree() (establish upstream) error = %v; want nil", err)
	}

	steps := []struct {
		name string
		run  func(t *testing.T)
	}{
		{"PushRebaseFree against a diverged remote returns ErrPushRejected and touches nothing", func(t *testing.T) {
			pushFromOtherClone(t, container, bareRemote)

			// Clone A is behind the remote.
			// It makes a further local commit, then leaves a tracked file dirty on purpose:
			// PushRebaseFree must leave that state untouched.
			writeFile(t, cloneAPath, "a.txt", "from A, second")
			commitAll(t, cloneAPath, "second commit from A")
			const dirtyContent = "dirty uncommitted edit"
			writeFile(t, cloneAPath, "a.txt", dirtyContent)
			localHead := requireCurrentSHA(t, repoA)

			err := repoA.PushRebaseFree(gitrepo.RefNamespace{})
			if err == nil {
				t.Fatal("PushRebaseFree() against a diverged remote error = nil; want ErrPushRejected")
			}
			if !errors.Is(err, gitrepo.ErrPushRejected) {
				t.Errorf("PushRebaseFree() error = %v; want it to satisfy errors.Is(err, gitrepo.ErrPushRejected)", err)
			}

			// The error carries git's own rejection line and claims no divergence, since a declining hook is rejected the same way.
			if line := strings.TrimPrefix(err.Error(), gitrepo.ErrPushRejected.Error()+": "); strings.Contains(err.Error(), "remote diverged") || line == "" || line == err.Error() {
				t.Errorf("PushRebaseFree() error = %q; want git's rejection line and no \"remote diverged\" claim", err)
			}

			// No pull --rebase ever ran, so the dirty tracked file must be exactly as left, and no rebase state must exist.
			got, readErr := os.ReadFile(filepath.Join(cloneAPath, "a.txt"))
			if readErr != nil {
				t.Fatalf("read a.txt: %v", readErr)
			}
			if string(got) != dirtyContent {
				t.Errorf("a.txt content after rejected PushRebaseFree() = %q; want unchanged %q", got, dirtyContent)
			}
			requireNoRebaseInProgress(t, cloneAPath, "PushRebaseFree()")
			if head := requireCurrentSHA(t, repoA); head != localHead {
				t.Errorf("HEAD after rejected PushRebaseFree() = %q; want unchanged %q", head, localHead)
			}
		}},
		// A checkout with no upstream tracking branch yet must succeed on PushRebaseFree's first push.
		// The first push establishes tracking and lands the local HEAD on the bare remote.
		// The fresh clone pushes a branch of its own, since its unrelated root commit could never fast-forward main.
		{"PushRebaseFree's first push establishes upstream tracking", func(t *testing.T) {
			const branch = "rebasefree-first"
			repoPath, repo := newRepoWithRemote(t, container, "cloneC", bareRemote)
			gitkit.MustRun(t, repoPath, "git", "checkout", "-b", branch)
			writeFile(t, repoPath, "a.txt", "from clone, commit 1")
			commitAll(t, repoPath, "commit 1")
			localHead := requireCurrentSHA(t, repo)

			if err := repo.PushRebaseFree(gitrepo.RefNamespace{}); err != nil {
				t.Fatalf("PushRebaseFree() (first push, no upstream) error = %v; want nil", err)
			}
			if got := upstreamRef(t, repoPath); got == "" {
				t.Fatal("upstream ref after first PushRebaseFree() = \"\"; want PushRebaseFree() to have established tracking")
			}
			if got := remoteBranchSHA(t, bareRemote, branch); got != localHead {
				t.Errorf("bare remote %s = %q; want it to match local HEAD %q", branch, got, localHead)
			}

			// The push's record is the bytes git's update-ref and two config calls write, and leaves no lock file.
			gitDir := filepath.Join(repoPath, ".git")
			config, err := os.ReadFile(filepath.Join(gitDir, "config"))
			if err != nil {
				t.Fatalf("read config: %v", err)
			}
			wantSection := "[branch \"" + branch + "\"]\n\tremote = origin\n\tmerge = refs/heads/" + branch + "\n"
			if !strings.HasSuffix(string(config), wantSection) {
				t.Errorf("config after the first push = %q; want it to end with %q", config, wantSection)
			}
			trackingRef := filepath.Join("refs", "remotes", "origin", branch)
			reflog, err := os.ReadFile(filepath.Join(gitDir, "logs", trackingRef))
			if err != nil {
				t.Fatalf("read the tracking ref's reflog: %v", err)
			}
			wantEntry := regexp.MustCompile(`^0{40} ` + localHead + ` Test <test@test\.com> [0-9]+ [+-][0-9]{4}\tupdate by push\n$`)
			if !wantEntry.Match(reflog) {
				t.Errorf("tracking ref reflog = %q; want one entry matching %q", reflog, wantEntry)
			}
			for _, lock := range []string{filepath.Join(gitDir, "config.lock"), filepath.Join(gitDir, trackingRef+".lock")} {
				if _, err := os.Stat(lock); !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("stat %s = %v; want no lock file left", lock, err)
				}
			}
		}},
		// The remote's pre-receive hook prints GitHub's 403 wording and declines.
		// Its "rejected" line must not read as a divergence.
		// The refusal is attempted once and never retried.
		{"PushRebaseFree classifies an auth refusal as ErrPushAuthRefused and never retries it", func(t *testing.T) {
			authContainer := t.TempDir()
			authRemote := newBareRemote(t, authContainer)
			hookRuns := filepath.Join(authContainer, "hook-runs")
			hook := "#!/bin/sh\n" +
				"echo ran >> '" + filepath.ToSlash(hookRuns) + "'\n" +
				"echo 'remote: Permission to acme/records.git denied to someone.' >&2\n" +
				"echo \"fatal: unable to access 'https://github.com/acme/records.git/': The requested URL returned error: 403\" >&2\n" +
				"exit 1\n"
			if err := os.WriteFile(filepath.Join(authRemote, "hooks", "pre-receive"), []byte(hook), 0o755); err != nil {
				t.Fatalf("write pre-receive hook: %v", err)
			}
			repoPath, repo := newRepoWithRemote(t, authContainer, "cloneAuth", authRemote)
			writeFile(t, repoPath, "a.txt", "refused")
			commitAll(t, repoPath, "refused commit")

			err := repo.PushRebaseFree(gitrepo.RefNamespace{})
			if !errors.Is(err, gitrepo.ErrPushAuthRefused) {
				t.Fatalf("PushRebaseFree() error = %v; want errors.Is(err, gitrepo.ErrPushAuthRefused)", err)
			}
			if errors.Is(err, gitrepo.ErrPushRejected) || errors.Is(err, gitrepo.ErrPushRetriesExhausted) {
				t.Errorf("PushRebaseFree() error = %v; want neither ErrPushRejected nor ErrPushRetriesExhausted", err)
			}
			if !strings.Contains(err.Error(), "The requested URL returned error: 403") {
				t.Errorf("PushRebaseFree() error = %q; want it to carry git's refusal line", err)
			}
			runs, readErr := os.ReadFile(hookRuns)
			if readErr != nil {
				t.Fatalf("read hook run log: %v", readErr)
			}
			if got := strings.Count(string(runs), "ran"); got != 1 {
				t.Errorf("pre-receive hook ran %d times; want exactly 1 (an auth refusal is never retried)", got)
			}
		}},
	}
	for _, step := range steps {
		if !t.Run(step.name, step.run) {
			return
		}
	}
}

// TestUpdateRemoteBranchLeased drives UpdateRemoteBranchLeased against one bare remote.
// The remote's main holds two commits, pushed from one clone.
// A leased update naming the remote's current tip moves the branch backwards to the first commit.
// A lease naming the stale second commit then fails with ErrLeaseRejected and leaves the remote branch where it was.
// An invalid SHA returns ErrInvalidSHA before any git spawn;
// without that, the not-a-repository clone path would surface a different error.
// A pre-receive hook that exits non-zero rejects a correctly leased update.
// Its error is not ErrLeaseRejected, so a moved remote and a refusing one stay distinguishable.
// The steps run serially in that order and share the remote; the hook step is last because the hook stays installed.
// The top-level test calls t.Parallel; no step does, because the steps share the fixture.
func TestUpdateRemoteBranchLeased(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	container := t.TempDir()
	bareRemote := newBareRemote(t, container)
	clonePath, repo := newRepoWithRemote(t, container, "clone", bareRemote)

	writeFile(t, clonePath, "a.txt", "one")
	commitAll(t, clonePath, "commit one")
	firstSHA := requireCurrentSHA(t, repo)
	if err := repo.PushRebaseFree(gitrepo.RefNamespace{}); err != nil {
		t.Fatalf("PushRebaseFree() (first commit) error = %v; want nil", err)
	}
	writeFile(t, clonePath, "a.txt", "two")
	commitAll(t, clonePath, "commit two")
	secondSHA := requireCurrentSHA(t, repo)
	if err := repo.PushRebaseFree(gitrepo.RefNamespace{}); err != nil {
		t.Fatalf("PushRebaseFree() (second commit) error = %v; want nil", err)
	}

	steps := []struct {
		name string
		run  func(t *testing.T)
	}{
		{"a lease at the remote's tip moves the branch backwards", func(t *testing.T) {
			if err := repo.UpdateRemoteBranchLeased("origin", "main", firstSHA, secondSHA, gitrepo.RefNamespace{}); err != nil {
				t.Fatalf("UpdateRemoteBranchLeased(main, %s, lease %s) error = %v; want nil", firstSHA, secondSHA, err)
			}
			if got := remoteBranchSHA(t, bareRemote, "main"); got != firstSHA {
				t.Errorf("bare remote main = %q; want %q", got, firstSHA)
			}
		}},
		{"a stale lease returns ErrLeaseRejected and leaves the branch", func(t *testing.T) {
			err := repo.UpdateRemoteBranchLeased("origin", "main", secondSHA, secondSHA, gitrepo.RefNamespace{})
			if !errors.Is(err, gitrepo.ErrLeaseRejected) {
				t.Fatalf("UpdateRemoteBranchLeased() with a stale lease error = %v; want errors.Is(err, ErrLeaseRejected)", err)
			}
			if got := remoteBranchSHA(t, bareRemote, "main"); got != firstSHA {
				t.Errorf("bare remote main after a rejected lease = %q; want unchanged %q", got, firstSHA)
			}
		}},
		{"an empty lease lands on an absent branch and fails on a present one", func(t *testing.T) {
			if err := repo.UpdateRemoteBranchLeased("origin", "absent-lease", firstSHA, "", gitrepo.RefNamespace{}); err != nil {
				t.Fatalf("UpdateRemoteBranchLeased() with an empty lease on an absent branch error = %v; want nil", err)
			}
			if got := remoteBranchSHA(t, bareRemote, "absent-lease"); got != firstSHA {
				t.Errorf("bare remote absent-lease = %q; want %q", got, firstSHA)
			}
			err := repo.UpdateRemoteBranchLeased("origin", "absent-lease", secondSHA, "", gitrepo.RefNamespace{})
			if !errors.Is(err, gitrepo.ErrLeaseRejected) {
				t.Errorf("UpdateRemoteBranchLeased() with an empty lease on a present branch error = %v; want errors.Is(err, ErrLeaseRejected)", err)
			}
			if got := remoteBranchSHA(t, bareRemote, "absent-lease"); got != firstSHA {
				t.Errorf("bare remote absent-lease after a rejected empty lease = %q; want unchanged %q", got, firstSHA)
			}
		}},
		{"a namespaced branch is created and moved under its full ref name", func(t *testing.T) {
			namespace := gitrepo.RefNamespace{Heads: "refs/lym/heads/", Tags: "refs/lym/tags/"}
			if err := repo.UpdateRemoteBranchLeased("origin", "namespaced", secondSHA, "", namespace); err != nil {
				t.Fatalf("UpdateRemoteBranchLeased() creating a namespaced branch error = %v; want nil", err)
			}
			if err := repo.UpdateRemoteBranchLeased("origin", "namespaced", firstSHA, secondSHA, namespace); err != nil {
				t.Fatalf("UpdateRemoteBranchLeased() moving a namespaced branch error = %v; want nil", err)
			}
			if got := remoteBranchSHA(t, bareRemote, "refs/lym/heads/namespaced"); got != firstSHA {
				t.Errorf("bare remote refs/lym/heads/namespaced = %q; want %q", got, firstSHA)
			}
			if got := bareBranchSHA(t, bareRemote, "refs/heads/namespaced"); got != "" {
				t.Errorf("bare remote refs/heads/namespaced = %q; want none", got)
			}
		}},
		{"an invalid SHA returns ErrInvalidSHA", func(t *testing.T) {
			for _, args := range [][2]string{{"not-a-sha", firstSHA}, {firstSHA, "not-a-sha"}} {
				err := repo.UpdateRemoteBranchLeased("origin", "main", args[0], args[1], gitrepo.RefNamespace{})
				if !errors.Is(err, gitrepo.ErrInvalidSHA) {
					t.Errorf("UpdateRemoteBranchLeased(%q, lease %q) error = %v; want ErrInvalidSHA", args[0], args[1], err)
				}
			}
		}},
		{"a hook rejection is not a lease loss", func(t *testing.T) {
			hook := filepath.Join(bareRemote, "hooks", "pre-receive")
			if err := os.WriteFile(hook, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
				t.Fatalf("write pre-receive hook: %v", err)
			}

			err := repo.UpdateRemoteBranchLeased("origin", "main", secondSHA, firstSHA, gitrepo.RefNamespace{})
			if err == nil {
				t.Fatal("UpdateRemoteBranchLeased() against a rejecting hook error = nil; want an error")
			}
			if errors.Is(err, gitrepo.ErrLeaseRejected) {
				t.Errorf("UpdateRemoteBranchLeased() hook rejection error = %v; want it not to satisfy ErrLeaseRejected", err)
			}
			if got := remoteBranchSHA(t, bareRemote, "main"); got != firstSHA {
				t.Errorf("bare remote main after a hook rejection = %q; want unchanged %q", got, firstSHA)
			}
		}},
	}
	for _, step := range steps {
		if !t.Run(step.name, step.run) {
			return
		}
	}
}
