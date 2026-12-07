// derive_integration_test.go drives DeriveDiff over a real git repository holding the shared TypeScript tree.

package typescriptimpact

import (
	"context"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestDeriveDiff_TreeSettingTurnsANarrowingDiffWhole(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	files := tsTree()
	files["package.json"] = `{"name": "root", "workspaces": ["packages/*"]}`
	worktree := plankit.Repo(t, files)
	gitkit.Git(t, worktree, "init", "-q")
	gitkit.Git(t, worktree, "add", "-A")
	gitkit.Git(t, worktree, "commit", "-q", "-m", "base")
	base := gitkit.Git(t, worktree, "rev-parse", "HEAD")
	plankit.WriteTree(t, worktree, map[string]string{"web/src/lib/math.ts": "export const add = 1\n"})

	got, err := DeriveDiff(context.Background(), worktree, treeDir, base, typescriptRow, isMarkdown)
	if err != nil {
		t.Fatalf("DeriveDiff() error = %v; want nil", err)
	}
	if diff := cmp.Diff(Scope{Whole: true, Fallback: "package.json sets workspaces"}, got); diff != "" {
		t.Errorf("DeriveDiff() mismatch (-want +got):\n%s", diff)
	}
}
