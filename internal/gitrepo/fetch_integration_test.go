// fetch_integration_test.go covers what Fetch prunes and keeps under a records store's refspecs.
// It also covers the remote-failure paths of Fetch and Pull.
// Its tests run against real git repositories.

package gitrepo_test

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestFetch_RecordsRefspecs_PrunesTrackingRefsButKeepsLocalTags checks that Fetch prunes only under refs/remotes/.
// The clone is configured as a one-repository records store is.
// It maps the remote's refs/lym/heads/ to tracking refs.
// It maps the remote's refs/lym/tags/ to local tags.
// A branch deleted on the remote loses its tracking ref.
// A local-only tag survives, and a remote tag is fetched.
func TestFetch_RecordsRefspecs_PrunesTrackingRefsButKeepsLocalTags(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	container := t.TempDir()
	bareRemote := newBareRemote(t, container)

	cloneAPath, repoA := newRepoWithRemote(t, container, "cloneA", bareRemote)
	writeFile(t, cloneAPath, "a.txt", "from A")
	commitAll(t, cloneAPath, "commit from A")
	if err := repoA.Push(gitrepo.RefNamespace{}); err != nil {
		t.Fatalf("Push() (establish upstream) error = %v; want nil", err)
	}
	gitkit.MustRun(t, cloneAPath, "git", "push", "origin", "main:refs/lym/heads/removed-run", "main:refs/lym/heads/kept-run")

	cloneBPath, repoB := cloneFromBare(t, container, "cloneB", bareRemote)
	gitkit.MustRun(t, cloneBPath, "git", "config", "--unset-all", "remote.origin.fetch")
	gitkit.MustRun(t, cloneBPath, "git", "config", "--add", "remote.origin.fetch", "+refs/lym/heads/*:refs/remotes/origin/*")
	gitkit.MustRun(t, cloneBPath, "git", "config", "--add", "remote.origin.fetch", "+refs/lym/tags/*:refs/tags/*")
	if err := repoB.Fetch(); err != nil {
		t.Fatalf("Fetch() (first) error = %v; want nil", err)
	}
	const removedTracking = "refs/remotes/origin/removed-run"
	if _, err := repoB.RefSHA(removedTracking); err != nil {
		t.Fatalf("RefSHA(%q) before the delete error = %v; want the clone to hold it", removedTracking, err)
	}
	gitkit.MustRun(t, cloneBPath, "git", "tag", "set-aside/x/abc", "HEAD")
	gitkit.MustRun(t, cloneAPath, "git", "push", "origin", "--delete", "refs/lym/heads/removed-run")
	gitkit.MustRun(t, cloneAPath, "git", "push", "origin", "main:refs/lym/tags/archive/y")

	if err := repoB.Fetch(); err != nil {
		t.Fatalf("Fetch() (second) error = %v; want nil", err)
	}

	if sha, err := repoB.RefSHA(removedTracking); !errors.Is(err, gitrepo.ErrRefNotFound) {
		t.Errorf("RefSHA(%q) after Fetch() = %q, %v; want ErrRefNotFound", removedTracking, sha, err)
	}
	if _, err := repoB.RefSHA("refs/remotes/origin/kept-run"); err != nil {
		t.Errorf("RefSHA(refs/remotes/origin/kept-run) after Fetch() error = %v; want the live branch kept", err)
	}
	if _, err := repoB.RefSHA("refs/tags/set-aside/x/abc"); err != nil {
		t.Errorf("RefSHA(refs/tags/set-aside/x/abc) after Fetch() error = %v; want the local-only tag kept", err)
	}
	if _, err := repoB.RefSHA("refs/tags/archive/y"); err != nil {
		t.Errorf("RefSHA(refs/tags/archive/y) after Fetch() error = %v; want the remote tag fetched", err)
	}
}

// TestRemoteFailurePaths covers how Fetch and Pull report a repository whose remote is missing or unreachable.
// Bare `git fetch` with no remote configured exits 0 having done nothing, because it never needs a merge target.
// Fetch's error path is exercised with a remote whose URL cannot be reached.
// Each error must name the repo path and must never leak git's raw "fatal:"-prefixed stderr.
// Only a failure in transit wraps ErrFetchTransport.
func TestRemoteFailurePaths(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	tests := []struct {
		name string
		// setup receives the repo directory after its first commit.
		setup         func(t *testing.T, dir string)
		call          func(repo *gitrepo.Repo) error
		wantErr       bool
		wantInTransit bool
	}{
		{
			name:    "Fetch with no remote configured is a no-op",
			call:    (*gitrepo.Repo).Fetch,
			wantErr: false,
		},
		{
			name: "Fetch against an unreachable remote errors",
			setup: func(t *testing.T, dir string) {
				gitkit.MustRun(t, dir, "git", "remote", "add", "origin", filepath.Join(dir, "does-not-exist.git"))
			},
			call:          (*gitrepo.Repo).Fetch,
			wantErr:       true,
			wantInTransit: true,
		},
		{
			name: "Fetch against a path that holds no repository is refused",
			setup: func(t *testing.T, dir string) {
				gitkit.MustRun(t, dir, "git", "remote", "add", "origin", t.TempDir())
			},
			call:    (*gitrepo.Repo).Fetch,
			wantErr: true,
		},
		{
			name:    "Pull with no remote configured errors",
			call:    (*gitrepo.Repo).Pull,
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir, repo := gitrepo.NewRigEmptyRepo(t)
			writeFile(t, dir, "a.txt", "content")
			commitAll(t, dir, "init")
			if tt.setup != nil {
				tt.setup(t, dir)
			}

			err := tt.call(repo)
			if !tt.wantErr {
				if err != nil {
					t.Fatalf("call error = %v; want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatal("call error = nil; want an error")
			}
			if !strings.Contains(err.Error(), dir) {
				t.Errorf("error = %q; want it to name the repo path %q", err, dir)
			}
			if strings.Contains(err.Error(), "fatal:") {
				t.Errorf("error = %q; must not leak raw git stderr", err)
			}
			if got := errors.Is(err, gitrepo.ErrFetchTransport); got != tt.wantInTransit {
				t.Errorf("errors.Is(%q, ErrFetchTransport) = %t; want %t", err, got, tt.wantInTransit)
			}
		})
	}
}
