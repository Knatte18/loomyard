// codestore_test.go covers which checkouts belong to the code store of a tented session.

package tenting_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestInCodeStore is not parallel, nor are its rows: they set environment variables.
func TestInCodeStore(t *testing.T) {
	tiergate.Require(t, 0)
	// A linked worktree of one repository and a separate sandbox repository, both written by hand.
	root := t.TempDir()
	worktree := filepath.Join(root, "linked")
	store := filepath.Join(root, "main", ".git")
	adminDir := filepath.Join(store, "worktrees", "linked")
	sandbox := filepath.Join(root, "sandbox")
	for _, dir := range []string{worktree, adminDir, filepath.Join(sandbox, ".git")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for path, content := range map[string]string{
		filepath.Join(worktree, ".git"):        "gitdir: " + adminDir + "\n",
		filepath.Join(adminDir, "commondir"):   "../..\n",
		filepath.Join(adminDir, "HEAD"):        "ref: refs/heads/linked\n",
		filepath.Join(sandbox, ".git", "HEAD"): "ref: refs/heads/main\n",
	} {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	tests := []struct {
		name   string
		tented string
		store  string
		dir    string
		want   bool
	}{
		{"OutsideATent", "", store, worktree, false},
		{"ALinkedWorktreeOfTheNamedStore", "1", store, worktree, true},
		{"ASandboxRepositoryOfAnotherStore", "1", store, sandbox, false},
		{"AnUnsetStore", "1", "", worktree, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(tenting.InsideEnv, tt.tented)
			t.Setenv(tenting.CodeStoreEnv, tt.store)
			if got := tenting.InCodeStore(tt.dir); got != tt.want {
				t.Errorf("InCodeStore(%s) = %v; want %v", tt.dir, got, tt.want)
			}
		})
	}
}
