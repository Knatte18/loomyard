// review.go holds what batten does differently for a task that reviews a branch origin already holds:
// the branch its pair is made over, the record of that review in the run, and the refusals of its pair.

package battencli

import (
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// reviewedBranch returns the branch on origin the board task slug reviews, empty for any other task.
func reviewedBranch(prime *lymcwd.Location, slug string) (string, error) {
	tasks, err := boardengine.ReadTasks(fabriclayout.BoardDir(prime.HubPath))
	if err != nil {
		return "", fmt.Errorf("read the board entry of %s: %w", slug, err)
	}
	for _, task := range tasks {
		if task.Slug == slug {
			return task.OriginBranch, nil
		}
	}
	return "", nil
}

// recordReviewedBranch returns the branch on origin the board task slug reviews, empty for any other task.
// A review is also written to the run's own directory, which still says so once the pair and the board entry are gone.
func recordReviewedBranch(prime *lymcwd.Location, slug string) (string, error) {
	branch, err := reviewedBranch(prime, slug)
	if err != nil || branch == "" {
		return branch, err
	}
	if err := shedrun.WriteReviewRecord(prime, slug, branch); err != nil {
		return "", fmt.Errorf("record the review of %s: %w", slug, err)
	}
	return branch, nil
}

// reviewCreateRefusal maps a refused add of a review pair to a *battenshed.PreconditionError with its way forward.
// The branch is another author's, so no way forward deletes it on origin.
// Every refusal that does not turn on the branch is worded as for any other pair, over the local branch named branch.
func reviewCreateRefusal(err error, slug, branch string, taskPathStands func() bool) error {
	var branchExists *fabricengine.ErrBranchExists
	if errors.As(err, &branchExists) {
		return &battenshed.PreconditionError{
			Unmet:      fmt.Sprintf("the hub already has a local branch %s, so the review pair cannot track origin's", branchExists.Branch),
			WayForward: fmt.Sprintf(`delete the copy with "git branch -D %s" in the prime when it is a leftover with no unpushed commits and nothing holds it checked out, then run "lym batten run %s"`, branchExists.Branch, slug),
			Err:        err,
		}
	}
	var missing *fabricengine.ErrOriginBranchMissing
	if errors.As(err, &missing) {
		return &battenshed.PreconditionError{
			Unmet:      fmt.Sprintf("origin no longer holds the branch %s, so there is nothing to review", missing.Branch),
			WayForward: fmt.Sprintf(`end the review with "lym batten cancel %s --remove", or run "lym batten run %s" once the branch is back on origin`, slug, slug),
			Err:        err,
		}
	}
	return createRefusal(err, slug, branch, taskPathStands)
}
