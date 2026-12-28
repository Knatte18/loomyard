// parentmerge.go merges the parent branch for a budget-only result that names landings the worktree's branch lacks.
// The merge itself is told by the caller.

package verifytree

import (
	"context"
	"fmt"

	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/logger"
)

// ParentMerge merges the run's parent branch into the worktree's branch.
// It returns the parent tip merged, or the reason it did not merge, which names its own way forward.
type ParentMerge func(ctx context.Context) (mergedTip, refusal string, err error)

// MergeForBaselines runs merge once for the call site labelled siteLabel, over the worktree at worktreeRoot.
// moved reports whether the merge moved HEAD's tree, so the verify command can run again on what it brought in.
// note words the outcome for the findings: the tip merged, or why the merge did not help.
// The merged tip is the parent's upstream one, which can lack a landing the local parent branch holds,
// so the caller takes the way forward from what its next verify reports.
// A merge that is refused or fails is no error, so the caller still halts on its own findings.
func MergeForBaselines(worktreeRoot, siteLabel string, attempt int, merge ParentMerge) (moved bool, note string, err error) {
	repo := gitrepo.New(worktreeRoot)
	before, err := repo.HeadTree()
	if err != nil {
		return false, "", fmt.Errorf("verifytree: read HEAD's tree before the parent merge: %w", err)
	}
	tip, refusal, err := merge(context.Background())
	if err != nil {
		logger.Warn("verifytree: the parent merge failed", "gate", siteLabel, "attempt", attempt, "error", err)
		return false, fmt.Sprintf("The gate tried to merge the parent branch, which holds the landings those cost findings name, and the merge failed: %v.\n\n", err), nil
	}
	if refusal != "" {
		logger.Warn("verifytree: could not merge the parent branch for its cost baselines", "gate", siteLabel, "attempt", attempt, "reason", refusal)
		return false, fmt.Sprintf("The gate tried to merge the parent branch, which holds the landings those cost findings name, and did not: %s.\n\n", refusal), nil
	}
	after, err := repo.HeadTree()
	if err != nil {
		return false, "", fmt.Errorf("verifytree: read HEAD's tree after the parent merge: %w", err)
	}
	if after == before {
		logger.Warn("verifytree: the parent merge left the tree as it was", "gate", siteLabel, "attempt", attempt, "tip", tip)
		return false, fmt.Sprintf("The gate merged the parent branch's tip %s, which left the tree as it was, so the findings stand.\n\n", tip), nil
	}
	logger.Info("verifytree: merged the parent branch for its cost baselines and the verify runs again", "gate", siteLabel, "attempt", attempt, "tip", tip)
	return true, fmt.Sprintf("The gate merged the parent branch's tip %s and ran again on the merged tree.\n\n", tip), nil
}
