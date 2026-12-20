// delta.go implements Delta, this package's one and only call site of (*quarry.Repo).DeltaGit,
// so it is the one place that git spawn is logged.
// Delta classifies the query's answer through gitQueryError.

package planglyph

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/quarry/quarry"
)

// Delta opens a quarry.Repo rooted at worktreeRoot and answers a whole-repository DeltaGit query
// between fromSHA and toSHA, via the fixed "." target: the scope guard (card 35) needs the
// whole-repo delta anyway, and narrowing the range would blind the one consumer that exists to
// catch out-of-scope changes.
//
// DeltaGit starts real git processes through the repository's git runner,
// so the spawn is logged at Info immediately before the call — a lifecycle spawn, per the
// Live-Substrate Spawn Observability invariant, not a spawn inside a polling probe. There is no
// teardown to log separately: DeltaGit waits internally and returns an answer, so the spawn's own
// log line is the whole of this function's observability obligation.
//
// A quarry failure is wrapped with ErrQuarryUnavailable, exactly as openRepo and resolveTargets
// wrap theirs, so a DeltaGit failure reads as the same infrastructure category as an Open or
// Resolve failure and can never be mistaken for an empty delta.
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
