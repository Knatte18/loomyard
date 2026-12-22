// mergetree_integration_test.go covers a merge of two commits that touches no worktree and no index.

package gitrepo_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestMergeTreeStages(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	dir, repo := gitrepo.NewRigEmptyRepo(t)
	writeFile(t, dir, "f", "one\n")
	commitAll(t, dir, "one")
	base := requireCurrentSHA(t, repo)
	writeFile(t, dir, "f", "two\n")
	commitAll(t, dir, "two")
	ours := requireCurrentSHA(t, repo)
	gitkit.MustRun(t, dir, "git", "checkout", "-q", "-b", "side", base)
	writeFile(t, dir, "f", "theirs\n")
	commitAll(t, dir, "theirs")
	theirs := requireCurrentSHA(t, repo)
	gitkit.MustRun(t, dir, "git", "checkout", "-q", "main")

	result, err := repo.MergeTreeStages(ours, theirs)
	if err != nil {
		t.Fatalf("MergeTreeStages() error = %v", err)
	}
	want := []gitrepo.IndexStage{
		{Mode: "100644", Object: gitkit.RevParse(t, dir, base+":f"), Stage: 1, Path: "f"},
		{Mode: "100644", Object: gitkit.RevParse(t, dir, ours+":f"), Stage: 2, Path: "f"},
		{Mode: "100644", Object: gitkit.RevParse(t, dir, theirs+":f"), Stage: 3, Path: "f"},
	}
	if result.Clean || !slices.Equal(result.Stages, want) {
		t.Errorf("MergeTreeStages() = clean %v, stages %v; want conflicted with %v", result.Clean, result.Stages, want)
	}
	if merged := gitkit.Git(t, dir, "show", result.Tree+":f"); !strings.Contains(merged, "<<<<<<<") {
		t.Errorf("the merged tree's f = %q; want conflict markers", merged)
	}

	clean, err := repo.MergeTreeStages(base, theirs)
	wantTree := gitkit.RevParse(t, dir, theirs+"^{tree}")
	if err != nil || !clean.Clean || clean.Tree != wantTree || len(clean.Stages) != 0 {
		t.Errorf("MergeTreeStages(base, theirs) = %+v, %v; want a clean merge to tree %s", clean, err, wantTree)
	}
}
