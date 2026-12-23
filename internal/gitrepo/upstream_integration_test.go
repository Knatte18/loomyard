// upstream_integration_test.go covers the reads of a branch's upstream, which follow the remote's fetch refspecs.
// It also covers whether a branch and its upstream hold commits the other lacks.

package gitrepo_test

import (
	"errors"
	"path/filepath"
	"testing"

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

// TestRemoteFetchRefspecs reads origin's refspecs as git's default leaves them and once they are namespaced.
// A remote name the repository does not have is ErrRemoteNotConfigured.
func TestRemoteFetchRefspecs(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	container := t.TempDir()
	repoPath, repo := newRepoWithRemote(t, container, "clone", filepath.Join(container, "remote.git"))

	refspecs, err := repo.RemoteFetchRefspecs("origin")
	requireList(t, "RemoteFetchRefspecs(origin) of a default clone", refspecs, err, "+refs/heads/*:refs/remotes/origin/*")

	gitkit.Git(t, repoPath, "config", "--replace-all", "remote.origin.fetch", "+refs/lym/heads/*:refs/remotes/origin/*")
	gitkit.Git(t, repoPath, "config", "--add", "remote.origin.fetch", "+refs/lym/tags/*:refs/tags/*")
	refspecs, err = repo.RemoteFetchRefspecs("origin")
	requireList(t, "RemoteFetchRefspecs(origin) of a namespaced store", refspecs, err,
		"+refs/lym/heads/*:refs/remotes/origin/*", "+refs/lym/tags/*:refs/tags/*")

	if _, err := repo.RemoteFetchRefspecs("upstream"); !errors.Is(err, gitrepo.ErrRemoteNotConfigured) {
		t.Errorf("RemoteFetchRefspecs(upstream) error = %v; want one wrapping ErrRemoteNotConfigured", err)
	}
}
