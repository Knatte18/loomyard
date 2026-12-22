// replay_integration_test.go covers the primitives that replay one commit onto another history:
// UpstreamSHA, CommitDetail, CherryPick and CherryPickAbort, against real git repositories built under t.TempDir().
// It reuses the package's newBareRemote, writeFile and commitAll fixture helpers.

package gitrepo_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestUpstreamSHA drives UpstreamSHA through a repository with no upstream and a first push that establishes tracking.
// It then covers a remote that moves ahead and is fetched.
// The steps run serially over one clone and one bare remote.
func TestUpstreamSHA(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	container := t.TempDir()
	bareRemote := newBareRemote(t, container)
	clonePath, repo := newRepoWithRemote(t, container, "clone", bareRemote)
	writeFile(t, clonePath, "a.txt", "one")
	commitAll(t, clonePath, "first")

	if _, err := repo.UpstreamSHA(); err != gitrepo.ErrNoUpstream {
		t.Fatalf("UpstreamSHA() with no upstream error = %v; want gitrepo.ErrNoUpstream bare", err)
	}

	if err := repo.Push(gitrepo.RefNamespace{}); err != nil {
		t.Fatalf("Push() error = %v; want nil", err)
	}
	pushed := requireCurrentSHA(t, repo)
	got, err := repo.UpstreamSHA()
	if err != nil {
		t.Fatalf("UpstreamSHA() on a tracking branch error = %v; want nil", err)
	}
	if got != pushed {
		t.Errorf("UpstreamSHA() = %q; want the pushed tip %q", got, pushed)
	}

	pushFromOtherClone(t, container, bareRemote)
	if got, _ := repo.UpstreamSHA(); got != pushed {
		t.Errorf("UpstreamSHA() before a fetch = %q; want the unmoved %q", got, pushed)
	}
	if err := repo.Fetch(); err != nil {
		t.Fatalf("Fetch() error = %v; want nil", err)
	}
	moved := remoteBranchSHA(t, bareRemote, "main")
	got, err = repo.UpstreamSHA()
	if err != nil {
		t.Fatalf("UpstreamSHA() after a fetch error = %v; want nil", err)
	}
	if got != moved {
		t.Errorf("UpstreamSHA() after a fetch = %q; want the moved remote tip %q", got, moved)
	}

	// Each row builds a store whose origin tracking ref exists and varies the fetch refspecs and the merge ref.
	refspecRows := []struct {
		name      string
		fetchSpec string
		merge     string
		wantNoUp  bool
	}{
		{"a namespaced merge ref reads the tracking ref its fetch refspec maps", "+refs/lym/heads/*:refs/remotes/origin/*", "refs/lym/heads/main", false},
		{"a merge ref no fetch refspec maps is no upstream", "+refs/lym/heads/*:refs/remotes/origin/*", "refs/heads/main", true},
		{"a remote with no fetch refspec keeps the default tracking ref", "", "refs/heads/main", false},
	}
	for _, tt := range refspecRows {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rowContainer := t.TempDir()
			rowRemote := newBareRemote(t, rowContainer)
			rowPath, rowRepo := newRepoWithRemote(t, rowContainer, "clone", rowRemote)
			writeFile(t, rowPath, "a.txt", "one")
			commitAll(t, rowPath, "first")
			gitkit.Git(t, rowPath, "config", "--unset-all", "remote.origin.fetch")
			if tt.fetchSpec != "" {
				gitkit.Git(t, rowPath, "config", "remote.origin.fetch", tt.fetchSpec)
			}
			gitkit.Git(t, rowPath, "update-ref", "refs/remotes/origin/main", "HEAD")
			gitkit.Git(t, rowPath, "config", "branch.main.remote", "origin")
			gitkit.Git(t, rowPath, "config", "branch.main.merge", tt.merge)

			got, err := rowRepo.UpstreamSHA()
			if tt.wantNoUp {
				if err != gitrepo.ErrNoUpstream {
					t.Fatalf("UpstreamSHA() error = %v; want gitrepo.ErrNoUpstream bare", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("UpstreamSHA() error = %v; want nil", err)
			}
			if want := requireCurrentSHA(t, rowRepo); got != want {
				t.Errorf("UpstreamSHA() = %q; want the tracking ref's %q", got, want)
			}
		})
	}
}

// TestCommitDetail covers a commit's full message and its changed paths against the first parent.
// The changed paths cover added, modified and deleted entries, sorted; a root commit lists every path.
// It also covers an invalid SHA.
func TestCommitDetail(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	dir, repo := gitrepo.NewRigEmptyRepo(t)
	writeFile(t, dir, "a.txt", "one")
	if err := os.MkdirAll(filepath.Join(dir, "dir"), 0o755); err != nil {
		t.Fatalf("mkdir dir: %v", err)
	}
	writeFile(t, dir, "dir/b.txt", "two")
	commitAll(t, dir, "root")
	root := requireCurrentSHA(t, repo)

	writeFile(t, dir, "a.txt", "changed")
	writeFile(t, dir, "c.txt", "added")
	if err := os.Remove(filepath.Join(dir, "dir", "b.txt")); err != nil {
		t.Fatalf("remove dir/b.txt: %v", err)
	}
	gitkit.Git(t, dir, "add", "-A")
	gitkit.Git(t, dir, "commit", "-m", "subject line", "-m", "body line")
	second := requireCurrentSHA(t, repo)

	tests := []struct {
		name        string
		sha         string
		wantMessage string
		wantPaths   []string
		wantErr     error
	}{
		{"changes against the first parent", second, "subject line\n\nbody line\n", []string{"a.txt", "c.txt", "dir/b.txt"}, nil},
		{"root commit lists every path", root, "root\n", []string{"a.txt", "dir/b.txt"}, nil},
		{"invalid SHA", "--all", "", nil, gitrepo.ErrInvalidSHA},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := repo.CommitDetail(tt.sha)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("CommitDetail(%q) error = %v; want %v", tt.sha, err, tt.wantErr)
			}
			if got.Message != tt.wantMessage {
				t.Errorf("CommitDetail(%q).Message = %q; want %q", tt.sha, got.Message, tt.wantMessage)
			}
			if !reflect.DeepEqual(got.Paths, tt.wantPaths) {
				t.Errorf("CommitDetail(%q).Paths = %v; want %v", tt.sha, got.Paths, tt.wantPaths)
			}
		})
	}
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

	dir, repo := gitrepo.NewRigEmptyRepo(t)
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
