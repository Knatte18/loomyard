// transitionplant_helper_test.go plants a run transition on a pair's records origin.
// The code-tip tests and the pair push's owner-guard tests share it.

package fabricengine_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
)

// plantRunTransition commits a transition of the run slug on origin's records branch from a second clone.
// The commit names codeTip and writes it to a file, so plants of differing code tips each make a commit.
// The pair's own records worktree then fast-forwards to it, so its next push of that branch is no rejection.
func plantRunTransition(t *testing.T, p *pairFixture, slug, codeTip string) {
	t.Helper()

	message := "transition\n\n" + fabriclayout.TransitionTrailerKey + ": " + slug + "\n" + fabriclayout.WarpSHATrailerKey + ": " + codeTip
	p.originCommit(p.weftBranch, "transition-code-tip.txt", codeTip+"\n", message)
	gitkit.Git(t, p.weftPath, "fetch")
	gitkit.Git(t, p.weftPath, "merge", "--ff-only", "origin/"+p.weftBranch)
}
