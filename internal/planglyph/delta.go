// delta.go implements Delta, the whole-repository delta between two states of a worktree.

package planglyph

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/quarry/quarry"
)

// Delta returns the whole-repository delta between fromSHA and toSHA in the worktree at worktreeRoot.
// The delta must not be narrowed to part of the repository, since that would hide out-of-scope changes.
//
// A quarry failure is wrapped with ErrQuarryUnavailable, the infrastructure category,
// and can never be mistaken for an empty delta.
// A git call can fail other than by git rejecting it, as a refused start or a git below lym's minimum does.
// That is no quarry outage: Delta returns the error as itself, not folded into ErrQuarryUnavailable.
func Delta(worktreeRoot, fromSHA, toSHA string) (quarry.GitDeltaAnswer, error) {
	repo, git, err := openRepoWithGit(worktreeRoot)
	if err != nil {
		return quarry.GitDeltaAnswer{}, err
	}

	logger.Info("planglyph: spawning git for DeltaGit", "worktree_root", worktreeRoot, "from_sha", fromSHA, "to_sha", toSHA)
	answer, err := repo.DeltaGit(fromSHA, toSHA, ".")
	// The git failure outranks even a successful answer:
	// quarry skips a file whose read failed, so the answer can miss that file's changes.
	if err := gitQueryError(gitQueryFacts{
		GitFailure: git.failure,
		QuarryErr:  err,
		Op:         fmt.Sprintf("delta %s..%s", fromSHA, toSHA),
	}); err != nil {
		return quarry.GitDeltaAnswer{}, err
	}
	return answer, nil
}
