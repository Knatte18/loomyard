// patternbase_integration_test.go covers PatternBaseReader against a real git repository, so it carries the integration tag.

package loomshed

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestPatternBaseReader(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	worktree := t.TempDir()
	gitkit.Git(t, worktree, "init", "-b", "main")
	gitkit.Git(t, worktree, "config", "user.email", "test@test.com")
	gitkit.Git(t, worktree, "config", "user.name", "Test")
	withoutPattern := gitkit.CommitFile(t, worktree, "a.txt", "a\n", "no overview yet")
	const firstOverview = "- `PATTERN-a` — a.\n"
	const grownOverview = firstOverview + "- `PATTERN-b` — b.\n"
	first := gitkit.CommitFile(t, worktree, "PATTERN.md", firstOverview, "overview")
	grown := gitkit.CommitFile(t, worktree, "PATTERN.md", grownOverview, "grown overview")
	const anchoredOverview = grownOverview + "- `PATTERN-c` — c.\n"
	gitkit.CommitFile(t, worktree, "sub/PATTERN.md", anchoredOverview, "overview at the anchor")
	anchor := filepath.Join(worktree, "sub")

	mergeBaseFault := errors.New("no merge base")
	tests := []struct {
		name      string
		anchor    string
		mergeBase func() (string, error)
		want      string
		// wantErr is a fragment the returned error holds; empty means no error.
		wantErr string
	}{
		{"nil merge base reads HEAD", worktree, nil, grownOverview, ""},
		{"merge base naming the first commit reads its bytes", worktree, func() (string, error) { return first, nil }, firstOverview, ""},
		{"revision without the overview reads nil", worktree, func() (string, error) { return withoutPattern, nil }, "", ""},
		{"merge base error is returned", worktree, func() (string, error) { return "", mergeBaseFault }, "", mergeBaseFault.Error()},
		{"empty merge base is refused", worktree, func() (string, error) { return "", nil }, "", "no revision"},
		{"overview at the anchor is read before the root's", anchor, nil, anchoredOverview, ""},
		{"revision with no overview at the anchor reads the root's", anchor, func() (string, error) { return grown, nil }, grownOverview, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := PatternBaseReader(worktree, tt.anchor, tt.mergeBase)()
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("PatternBaseReader()() error = %v; want one holding %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("PatternBaseReader()() error = %v; want nil", err)
			}
			if string(got.Overview) != tt.want || (tt.want == "" && got.Overview != nil) || got.MergedBytes != 0 {
				t.Errorf("PatternBaseReader()() = %q, %d merged bytes; want %q and none", got.Overview, got.MergedBytes, tt.want)
			}
		})
	}
}
