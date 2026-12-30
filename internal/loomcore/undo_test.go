// undo_test.go covers which file an undo's argument names, and that one outside the worktree is refused.

package loomcore_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestUndoPath_NamesOnlyFilesOfTheWorktree(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	hub := t.TempDir()
	worktree := filepath.Join(hub, "task")
	below := filepath.Join(worktree, "sub")
	tests := []struct {
		name        string
		cwd, arg    string
		want        string
		wantRefusal string
	}{
		{"ARelativePathIsReadFromTheCwd", below, "a.go", "sub/a.go", ""},
		{"APathUpAndBackInside", below, "../b/./c.go", "b/c.go", ""},
		{"AnAbsolutePathInside", below, filepath.Join(worktree, "a.go"), "a.go", ""},
		{"ANameThatOpensWithTwoDots", worktree, "..a.go", "..a.go", ""},
		{"AnotherWorktree", worktree, "../other/a.go", "", "outside this worktree"},
		{"AWorktreeWhoseNameOpensTheSame", worktree, filepath.Join(hub, "task-weft", "a.md"), "", "outside this worktree"},
		{"TheHubItself", worktree, "..", "", "outside this worktree"},
		{"TheWorktreeItself", worktree, ".", "", "name each file"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := loomcore.UndoPath(worktree, tt.cwd, tt.arg)
			if tt.wantRefusal == "" {
				if err != nil || got != tt.want {
					t.Errorf("UndoPath(%q) = %q, %v; want %q", tt.arg, got, err, tt.want)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantRefusal) || !strings.Contains(err.Error(), "way forward: ") {
				t.Errorf("UndoPath(%q) = %q, %v; want a refusal holding %q and a way forward", tt.arg, got, err, tt.wantRefusal)
			}
		})
	}
}
