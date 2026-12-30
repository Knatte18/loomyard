// derive_integration_test.go drives the derivations over a real git repository holding the shared TypeScript tree.

package typescriptimpact

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/importimpact"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestDerivations_TakeATrackedFolderNamedCoverageForSource(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	files := tsTree()
	files[".gitignore"] = "local/\n"
	files["web/src/coverage/limits.ts"] = "export const limit = 1\n"
	files["web/src/coverage/limits.test.ts"] = "import { limit } from './limits'\n"
	files["web/test/limits.test.ts"] = "import { limit } from '../src/coverage/limits'\n"
	files["web/src/coverage/rates.ts"] = "import { o } from '../orphan'\nexport const rate = o\n"
	files["web/test/rates.test.ts"] = "import { rate } from '../src/coverage/rates'\n"
	files["web/src/coverage/tsconfig.json"] = "{}\n"
	worktree := plankit.Repo(t, files)
	gitkit.Git(t, worktree, "init", "-q")
	// The installed package stays untracked, so the diff also holds a path that is tool output.
	gitkit.Git(t, worktree, "add", "-A", "--", ".", ":(exclude)web/node_modules")
	gitkit.Git(t, worktree, "commit", "-q", "-m", "base")
	if err := os.Remove(filepath.Join(worktree, "web", "src", "coverage", "limits.ts")); err != nil {
		t.Fatalf("Remove failed: %v", err)
	}
	plankit.WriteTree(t, worktree, map[string]string{
		"web/src/coverage/rates.ts": "import { o } from '../orphan'\nexport const rate = o + 1\n",
	})

	checkDiff := func(state string, want Scope) {
		t.Helper()
		got, err := DeriveDiff(context.Background(), worktree, treeDir, "HEAD", typescriptRow, isMarkdown)
		if err != nil {
			t.Errorf("%s: DeriveDiff() error = %v; want nil", state, err)
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("%s: DeriveDiff() mismatch (-want +got):\n%s", state, diff)
		}
	}
	orphanSeed := []planparser.Seed{{Ref: "web/src/orphan.ts", File: "web/src/orphan.ts"}}
	checkCards := func(state string, want Scope) {
		t.Helper()
		got, err := DeriveCards(context.Background(), worktree, treeDir, orphanSeed, typescriptRow, isMarkdown)
		if err != nil {
			t.Errorf("%s: DeriveCards() error = %v; want nil", state, err)
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("%s: DeriveCards() mismatch (-want +got):\n%s", state, diff)
		}
	}

	checkDiff("one file of the folder deleted and one changed",
		Scope{Files: []string{"src/coverage/limits.test.ts", "test/limits.test.ts", "test/rates.test.ts"}, Changes: []importimpact.Change{
			{File: "web/src/coverage/limits.ts", Tests: []string{"src/coverage/limits.test.ts", "test/limits.test.ts"}},
			{File: "web/src/coverage/rates.ts", Tests: []string{"test/rates.test.ts"}},
		}})
	checkCards("a file imported only from the folder", Scope{
		Files:   []string{"test/rates.test.ts"},
		Changes: []importimpact.Change{{File: "web/src/orphan.ts", Tests: []string{"test/rates.test.ts"}}},
	})

	plankit.WriteTree(t, worktree, map[string]string{"web/src/coverage/tsconfig.json": `{"compilerOptions": {"baseUrl": "."}}`})
	checkCards("a tracked tsconfig in the folder sets baseUrl",
		Scope{Whole: true, Fallback: "web/src/coverage/tsconfig.json sets paths or baseUrl"})

	// git ignores the second tsconfig, so the tree's settings alone can turn the diff whole.
	plankit.WriteTree(t, worktree, map[string]string{
		"web/src/coverage/tsconfig.json": "{}\n",
		"web/local/tsconfig.json":        `{"compilerOptions": {"baseUrl": "."}}`,
	})
	checkDiff("a tree setting beside a narrowing diff",
		Scope{Whole: true, Fallback: "web/local/tsconfig.json sets paths or baseUrl"})
}
