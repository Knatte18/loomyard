// replay_integration_test.go covers the primitives that replay one commit onto another history:
// UpstreamSHA, CherryPick and CherryPickAbort, against real git repositories built under t.TempDir().
// It also covers whether a branch and its upstream hold commits the other lacks.

package gitrepo_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// requireUpstreamState fails the test unless repo's upstream is at want and the two checks answer unpushed and unpulled.
// An empty want stands for a branch with no upstream.
func requireUpstreamState(t *testing.T, stage string, repo *gitrepo.Repo, want string, unpushed, unpulled bool) {
	t.Helper()

	sha, err := repo.UpstreamSHA()
	if want == "" && err != gitrepo.ErrNoUpstream {
		t.Fatalf("%s: UpstreamSHA() = (%q, %v); want gitrepo.ErrNoUpstream bare", stage, sha, err)
	}
	if want != "" && (err != nil || sha != want) {
		t.Fatalf("%s: UpstreamSHA() = (%q, %v); want (%q, nil)", stage, sha, err, want)
	}
	if got, err := repo.HasUnpushed(); err != nil || got != unpushed {
		t.Errorf("%s: HasUnpushed() = (%v, %v); want (%v, nil)", stage, got, err, unpushed)
	}
	if got, err := repo.HasUnpulled(); err != nil || got != unpulled {
		t.Errorf("%s: HasUnpulled() = (%v, %v); want (%v, nil)", stage, got, err, unpulled)
	}
}

// TestUpstreamSHA follows one clone and its upstream through a first push, another clone's push and a long local history.
// It then varies the clone's fetch refspecs and merge ref over the same tracking ref.
func TestUpstreamSHA(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	container := t.TempDir()
	bareRemote := newBareRemote(t, container)
	clonePath, repo := newRepoWithRemote(t, container, "clone", bareRemote)
	writeFile(t, clonePath, "a.txt", "one")
	commitAll(t, clonePath, "first")
	requireUpstreamState(t, "no upstream", repo, "", true, true)

	if err := repo.PushRebaseFree(gitrepo.RefNamespace{}); err != nil {
		t.Fatalf("PushRebaseFree() error = %v; want nil", err)
	}
	pushed := requireCurrentSHA(t, repo)
	requireUpstreamState(t, "pushed", repo, pushed, false, false)

	pushFromOtherClone(t, container, bareRemote)
	requireUpstreamState(t, "remote moved, not fetched", repo, pushed, false, false)
	if err := repo.Fetch(); err != nil {
		t.Fatalf("Fetch() error = %v; want nil", err)
	}
	moved := remoteBranchSHA(t, bareRemote, "main")
	requireUpstreamState(t, "remote moved and fetched", repo, moved, false, true)

	commitLongHistory(t, clonePath)
	requireUpstreamState(t, "diverged past the walk in process", repo, moved, true, true)
	gitkit.Git(t, clonePath, "update-ref", "refs/remotes/origin/main", pushed)
	requireUpstreamState(t, "ahead past the walk in process", repo, pushed, true, false)

	gitkit.Git(t, clonePath, "config", "remote.origin.fetch", "+refs/lym/heads/*:refs/remotes/origin/*")
	if sha, err := repo.UpstreamSHA(); err != gitrepo.ErrNoUpstream {
		t.Errorf("UpstreamSHA() of a merge ref no fetch refspec maps = (%q, %v); want gitrepo.ErrNoUpstream bare", sha, err)
	}
	gitkit.Git(t, clonePath, "config", "branch.main.merge", "refs/lym/heads/main")
	if sha, err := repo.UpstreamSHA(); err != nil || sha != pushed {
		t.Errorf("UpstreamSHA() of a namespaced merge ref = (%q, %v); want (%q, nil)", sha, err, pushed)
	}
	gitkit.Git(t, clonePath, "config", "branch.main.merge", "refs/heads/main")
	gitkit.Git(t, clonePath, "config", "--unset-all", "remote.origin.fetch")
	requireUpstreamState(t, "remote with no fetch refspec", repo, pushed, true, true)
}

// TestCherryPick drives CherryPick and CherryPickAbort over one repository.
// A clean pick lands the commit.
// A pick whose change the branch already carries succeeds with HEAD unmoved and the working tree untouched.
// A conflicting pick returns git's error, and the abort restores HEAD.
// A commit empty from the start is refused with the pick in progress.
// A pick that never started and a pick whose commit step fails return git's error.
// An already-carried root commit is dropped.
// An abort with nothing in progress succeeds, and an option-shaped SHA is refused.
// The steps run serially, each building on the history the one before left.
func TestCherryPick(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	dir, repo := newRepo(t)
	writeFile(t, dir, "a.txt", "base")
	commitAll(t, dir, "base")
	gitkit.Git(t, dir, "checkout", "-b", "side")
	writeFile(t, dir, "b.txt", "from side")
	commitAll(t, dir, "side adds b")
	pickable := requireCurrentSHA(t, repo)
	writeFile(t, dir, "c.txt", "side version")
	commitAll(t, dir, "side adds c")
	conflicting := requireCurrentSHA(t, repo)
	gitkit.Git(t, dir, "commit", "--allow-empty", "-m", "side empty")
	emptyFromStart := requireCurrentSHA(t, repo)
	writeFile(t, dir, "d.txt", "side d")
	commitAll(t, dir, "side adds d")
	lockedPick := requireCurrentSHA(t, repo)
	gitkit.Git(t, dir, "checkout", "main")

	cherryPickHead := filepath.Join(dir, ".git", "CHERRY_PICK_HEAD")
	requirePickInProgress := func(t *testing.T, want bool) {
		t.Helper()
		_, err := os.Stat(cherryPickHead)
		if got := err == nil; got != want {
			t.Errorf("CHERRY_PICK_HEAD present = %v; want %v", got, want)
		}
	}

	steps := []struct {
		name string
		run  func(t *testing.T)
	}{
		{"a clean pick lands the commit", func(t *testing.T) {
			before := requireCurrentSHA(t, repo)
			if err := repo.CherryPick(pickable); err != nil {
				t.Fatalf("CherryPick(%q) error = %v; want nil", pickable, err)
			}
			if after := requireCurrentSHA(t, repo); after == before {
				t.Errorf("HEAD after a clean pick = %q; want it moved", after)
			}
			if got, err := os.ReadFile(filepath.Join(dir, "b.txt")); err != nil || string(got) != "from side" {
				t.Errorf("b.txt after the pick = %q, %v; want the picked content", got, err)
			}
			if subject := strings.TrimSpace(gitkit.Git(t, dir, "log", "-1", "--format=%s")); subject != "side adds b" {
				t.Errorf("HEAD subject after the pick = %q; want the picked commit's", subject)
			}
		}},
		{"a pick whose change is already carried leaves HEAD unmoved", func(t *testing.T) {
			writeFile(t, dir, "a.txt", "dirty")
			before := requireCurrentSHA(t, repo)
			if err := repo.CherryPick(pickable); err != nil {
				t.Fatalf("CherryPick(%q) of an already-carried change error = %v; want nil", pickable, err)
			}
			if after := requireCurrentSHA(t, repo); after != before {
				t.Errorf("HEAD after an already-carried pick = %q; want unmoved %q", after, before)
			}
			gitkit.Git(t, dir, "diff", "--cached", "--quiet")
			requirePickInProgress(t, false)
			if got, err := os.ReadFile(filepath.Join(dir, "a.txt")); err != nil || string(got) != "dirty" {
				t.Errorf("a.txt after the already-carried pick = %q, %v; want the uncommitted change kept", got, err)
			}
			gitkit.Git(t, dir, "checkout", "--", "a.txt")
		}},
		{"a conflicting pick fails and the abort restores HEAD", func(t *testing.T) {
			writeFile(t, dir, "c.txt", "main version")
			commitAll(t, dir, "main adds c")
			before := requireCurrentSHA(t, repo)

			err := repo.CherryPick(conflicting)
			var gitErr *gitexec.GitError
			if !errors.As(err, &gitErr) {
				t.Fatalf("CherryPick(%q) with a conflict error = %v; want a wrapped *gitexec.GitError", conflicting, err)
			}
			requirePickInProgress(t, true)
			if err := repo.CherryPickAbort(); err != nil {
				t.Fatalf("CherryPickAbort() error = %v; want nil", err)
			}
			if after := requireCurrentSHA(t, repo); after != before {
				t.Errorf("HEAD after the abort = %q; want restored %q", after, before)
			}
			if status := statusOf(t, dir); strings.TrimSpace(status) != "" {
				t.Errorf("git status --porcelain after the abort = %q; want a clean tree", status)
			}
		}},
		{"a commit empty from the start is refused with the pick in progress", func(t *testing.T) {
			before := requireCurrentSHA(t, repo)
			err := repo.CherryPick(emptyFromStart)
			if err == nil || errors.Is(err, gitrepo.ErrInvalidSHA) || !strings.Contains(err.Error(), emptyFromStart) {
				t.Fatalf("CherryPick(%q) of an empty commit error = %v; want an error naming the commit", emptyFromStart, err)
			}
			requirePickInProgress(t, true)
			if err := repo.CherryPickAbort(); err != nil {
				t.Fatalf("CherryPickAbort() error = %v; want nil", err)
			}
			if after := requireCurrentSHA(t, repo); after != before {
				t.Errorf("HEAD after the abort = %q; want restored %q", after, before)
			}
		}},
		{"a pick that never started returns git's error", func(t *testing.T) {
			before := requireCurrentSHA(t, repo)
			err := repo.CherryPick("0123456789abcdef0123456789abcdef01234567")
			var gitErr *gitexec.GitError
			if !errors.As(err, &gitErr) {
				t.Fatalf("CherryPick of a missing object error = %v; want a wrapped *gitexec.GitError", err)
			}
			if after := requireCurrentSHA(t, repo); after != before {
				t.Errorf("HEAD after the failed pick = %q; want unmoved %q", after, before)
			}
			requirePickInProgress(t, false)
		}},
		{"an already-carried root commit is dropped", func(t *testing.T) {
			before := requireCurrentSHA(t, repo)
			root := strings.TrimSpace(gitkit.Git(t, dir, "commit-tree", "HEAD^{tree}", "-m", "root"))
			if err := repo.CherryPick(root); err != nil {
				t.Fatalf("CherryPick(%q) of an already-carried root commit error = %v; want nil", root, err)
			}
			if after := requireCurrentSHA(t, repo); after != before {
				t.Errorf("HEAD after the root pick = %q; want unmoved %q", after, before)
			}
			requirePickInProgress(t, false)
		}},
		{"a pick whose commit step fails returns git's error with the pick in progress", func(t *testing.T) {
			// A held lock on the branch ref lets the change apply but fails the commit's ref update.
			// The repository's own hooks never run, so a failing hook cannot stop the commit.
			branchLock := filepath.Join(dir, ".git", "refs", "heads", "main.lock")
			if err := os.WriteFile(branchLock, nil, 0o644); err != nil {
				t.Fatalf("write branch lock: %v", err)
			}
			t.Cleanup(func() { _ = os.Remove(branchLock) })
			before := requireCurrentSHA(t, repo)

			err := repo.CherryPick(lockedPick)
			var gitErr *gitexec.GitError
			if !errors.As(err, &gitErr) {
				t.Fatalf("CherryPick(%q) with the branch ref locked error = %v; want a wrapped *gitexec.GitError", lockedPick, err)
			}
			requirePickInProgress(t, true)
			if err := os.Remove(branchLock); err != nil {
				t.Fatalf("remove branch lock: %v", err)
			}
			if err := repo.CherryPickAbort(); err != nil {
				t.Fatalf("CherryPickAbort() error = %v; want nil", err)
			}
			if after := requireCurrentSHA(t, repo); after != before {
				t.Errorf("HEAD after the abort = %q; want restored %q", after, before)
			}
		}},
		{"an abort with nothing in progress succeeds", func(t *testing.T) {
			if err := repo.CherryPickAbort(); err != nil {
				t.Errorf("CherryPickAbort() with no cherry-pick in progress error = %v; want nil", err)
			}
		}},
		{"an option-shaped SHA is refused", func(t *testing.T) {
			if err := repo.CherryPick("--abort"); !errors.Is(err, gitrepo.ErrInvalidSHA) {
				t.Errorf("CherryPick(\"--abort\") error = %v; want gitrepo.ErrInvalidSHA", err)
			}
		}},
	}
	for _, step := range steps {
		t.Run(step.name, step.run)
	}
}
