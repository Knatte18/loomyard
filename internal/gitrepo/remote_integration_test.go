// remote_integration_test.go covers LocalConfig against a real git repository with a configured origin remote.

package gitrepo_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestLocalConfig covers LocalConfig against keys the repository's own config file sets, lacks or cannot hold.
// A branch name with dots keeps them, and the key's last part matches without regard to case.
func TestLocalConfig(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	container := t.TempDir()
	bareRemote := newBareRemote(t, container)
	repoPath, repo := newRepoWithRemote(t, container, "clone", bareRemote)
	gitkit.Git(t, repoPath, "config", "branch.task.v1.remote", "origin")
	gitkit.Git(t, repoPath, "config", "branch.blank.merge", "")
	// Git merges two blocks of one branch name, which the command above never writes, so the file is appended to.
	const repeatedBlocks = "[branch \"split\"]\n\tremote = origin\n[branch \"split\"]\n\tmerge = refs/heads/split\n"
	configFile, err := os.OpenFile(filepath.Join(repoPath, ".git", "config"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatalf("open the repository config: %v", err)
	}
	if _, err := configFile.WriteString(repeatedBlocks); err != nil {
		t.Fatalf("append to the repository config: %v", err)
	}
	if err := configFile.Close(); err != nil {
		t.Fatalf("close the repository config: %v", err)
	}

	tests := []struct {
		name    string
		key     string
		want    string
		wantSet bool
		wantErr bool
	}{
		{name: "a remote's URL", key: "remote.origin.url", want: bareRemote, wantSet: true},
		{name: "a branch name with dots", key: "branch.task.v1.remote", want: "origin", wantSet: true},
		{name: "the last part in another case", key: "branch.task.v1.REMOTE", want: "origin", wantSet: true},
		{name: "a key set to the empty value", key: "branch.blank.merge", want: "", wantSet: true},
		{name: "an unset key of a set branch", key: "branch.task.v1.merge"},
		{name: "a branch with no section", key: "branch.absent.remote"},
		{name: "a key outside remote and branch", key: "user.name", wantErr: true},
		{name: "a key with no name", key: "branch.remote", wantErr: true},
		{name: "a key with an empty last part", key: "branch.task.", wantErr: true},
		{name: "a key set in the first of two blocks", key: "branch.split.remote", want: "origin", wantSet: true},
		{name: "a key set in the last of two blocks", key: "branch.split.merge", want: "refs/heads/split", wantSet: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, set, err := repo.LocalConfig(tt.key)
			if (err != nil) != tt.wantErr {
				t.Fatalf("LocalConfig(%s) error = %v; wantErr %v", tt.key, err, tt.wantErr)
			}
			if got != tt.want || set != tt.wantSet {
				t.Errorf("LocalConfig(%s) = (%q, %v); want (%q, %v)", tt.key, got, set, tt.want, tt.wantSet)
			}
		})
	}
}
