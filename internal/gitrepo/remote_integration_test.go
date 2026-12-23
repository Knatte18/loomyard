// remote_integration_test.go covers RemoteFetchRefspecs against a real git repository with a configured origin remote.

package gitrepo_test

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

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
