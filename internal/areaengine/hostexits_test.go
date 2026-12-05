// hostexits_test.go covers what the host exits judge from the area's own words: worktree names, titles and commit ids.

package areaengine_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestHostExitInputs covers which worktree names a window takes and the title built from each.
// It also covers which commit ids a deploy takes.
func TestHostExitInputs(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	names := []struct {
		name      string
		worktree  string
		accepted  bool
		wantTitle string
	}{
		{"PlainName", "my-task", true, "my-task"},
		{"Punctuation", "a;b=c d.e_f", true, "abcd.e_f"},
		{"NonASCII", "tåsk", true, "tsk"},
		{"Nested", "x/wt", false, "xwt"},
		{"Parent", "..", false, ".."},
		{"Self", ".", false, "."},
		{"Empty", "", false, ""},
		{"NUL", "a\x00b", false, "ab"},
	}
	for _, tt := range names {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if err := areaengine.CheckWorktreeName(tt.worktree); (err == nil) != tt.accepted {
				t.Errorf("CheckWorktreeName(%q) = %v; want accepted %v", tt.worktree, err, tt.accepted)
			}
			if got := areaengine.WindowTitle(tt.worktree); got != tt.wantTitle {
				t.Errorf("WindowTitle(%q) = %q; want %q", tt.worktree, got, tt.wantTitle)
			}
		})
	}

	commits := []struct {
		name   string
		commit string
		want   bool
	}{
		{"SHA1", "0123456789abcdef0123456789abcdef01234567", true},
		{"SHA256", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", true},
		{"Short", "0123456", false},
		{"Upper", "0123456789ABCDEF0123456789ABCDEF01234567", false},
		{"Option", "--upload-pack=xxxxxxxxxxxxxxxxxxxxxxxxx", false},
	}
	for _, tt := range commits {
		t.Run("Commit_"+tt.name, func(t *testing.T) {
			t.Parallel()
			if got := areaengine.IsCommitID(tt.commit); got != tt.want {
				t.Errorf("IsCommitID(%q) = %v; want %v", tt.commit, got, tt.want)
			}
		})
	}
}
