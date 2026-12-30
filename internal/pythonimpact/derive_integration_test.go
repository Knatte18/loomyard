// derive_integration_test.go drives DeriveDiff over real git repositories holding the shared Python tree.

package pythonimpact

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/importimpact"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestDeriveDiff(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	const unknownBase = "0123456789abcdef0123456789abcdef01234567"
	circleChange := Scope{Files: circleTests, Changes: []importimpact.Change{{File: "app/src/shapes/circle.py", Tests: circleTests}}}
	tests := []struct {
		name string
		// edit changes the repository after its base commit.
		edit func(t *testing.T, worktree string)
		// base overrides the base commit; "" takes the repository's first commit, and noBase takes none.
		base string
		want Scope
	}{
		{
			name: "ChangedModuleAndUntrackedToolOutput_SelectsImporters",
			edit: func(t *testing.T, worktree string) {
				plankit.WriteTree(t, worktree, map[string]string{
					"app/src/shapes/circle.py":                      "class Circle:\n    r = 1\n",
					"app/.venv/lib/new.py":                          "import shapes.circle\n",
					"app/src/shapes/__pycache__/circle.cpython.pyc": "x",
				})
			},
			want: circleChange,
		},
		{
			name: "RenamedModule_SelectsTestsImportingTheOldPath",
			edit: func(t *testing.T, worktree string) {
				gitkit.Git(t, worktree, "mv", "app/src/shapes/square.py", "app/src/shapes/block.py")
			},
			want: Scope{Files: []string{"tests/test_square.py"}, Changes: []importimpact.Change{
				{File: "app/src/shapes/block.py"},
				{File: "app/src/shapes/square.py", Tests: []string{"tests/test_square.py"}},
			}},
		},
		{
			name: "DeletedModule_SelectsTestsStillImportingIt",
			edit: func(t *testing.T, worktree string) {
				if err := os.Remove(filepath.Join(worktree, "app/src/shapes/circle.py")); err != nil {
					t.Fatalf("Remove failed: %v", err)
				}
			},
			want: circleChange,
		},
		{
			name: "EmptyBase_Whole",
			edit: func(*testing.T, string) {},
			base: noBase,
			want: Scope{Whole: true, Fallback: "no base commit to diff from"},
		},
		{
			name: "NonAncestorBase_Whole",
			edit: func(*testing.T, string) {},
			base: unknownBase,
			want: Scope{Whole: true, Fallback: "base " + unknownBase + " is not an ancestor of HEAD"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			worktree := plankit.Repo(t, pyTree())
			gitkit.Git(t, worktree, "init", "-q")
			// The tools' files stay untracked, as in a real project.
			gitkit.Git(t, worktree, "add", "-A", "--", ".", ":(exclude)app/.venv", ":(exclude)app/src/shapes/__pycache__")
			gitkit.Git(t, worktree, "commit", "-q", "-m", "base")
			base := gitkit.Git(t, worktree, "rev-parse", "HEAD")
			tt.edit(t, worktree)
			switch tt.base {
			case "":
			case noBase:
				base = ""
			default:
				base = tt.base
			}

			got, err := DeriveDiff(context.Background(), worktree, treeDir, base, pythonRow, isMarkdown)
			if err != nil {
				t.Fatalf("DeriveDiff() error = %v; want nil", err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("DeriveDiff() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// noBase marks a row that diffs from the empty base.
const noBase = "<none>"
