// git.go declares Git, the questions Weaver asks about a worktree's git repository, and the real implementation of it.
// A Geometry whose Git is nil uses the real one, so only a test that fakes git sets one.

package weaverengine

import (
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// Git is every question Weaver puts to a worktree's git repository:
// the shared run-plan machinery's questions and Weaver's own.
// Each method takes the worktree to ask about.
type Git interface {
	runplan.Git
	// HeadSHA returns the worktree's current HEAD commit SHA.
	HeadSHA(worktree string) (string, error)
	// DirtyPaths returns the worktree-relative paths of every uncommitted or untracked change, empty for a clean tree.
	DirtyPaths(worktree string) ([]string, error)
	// MergeInProgress reports whether the worktree has a git merge in progress.
	MergeInProgress(worktree string) (bool, error)
	// CommitParents returns the parent SHAs of commit.
	CommitParents(worktree, commit string) ([]string, error)
	// MergeRejection returns why the merge commit is not a clean merge of the run's parent branch, or "" when it is.
	// parents lists the commit's parent SHAs; a parentBranch that cannot be resolved is itself a rejection.
	MergeRejection(worktree, commit string, parents []string, parentBranch ParentBranchFunc) string
	// CommitsNamedBy returns, sorted, the full SHA of every commit whose object name starts with prefix.
	// It returns none when no commit does.
	CommitsNamedBy(worktree, prefix string) ([]string, error)
	// AddedPaths returns, sorted, the repository-relative paths that a commit in base..head adds over its first parent.
	// A path a later commit in the range deletes still counts.
	// A commit reachable from the run's parent branch is left out, unless that branch cannot be resolved.
	AddedPaths(worktree, base, head string, parentBranch ParentBranchFunc) ([]string, error)
}

// realGit is Git over the repository on disk.
type realGit struct{}

var _ Git = realGit{}

// NewGit returns the Git over the repository on disk.
func NewGit() Git { return realGit{} }

func (realGit) HeadSHA(worktree string) (string, error) { return headSHA(worktree) }

func (realGit) DirtyPaths(worktree string) ([]string, error) { return verifytree.DirtyPaths(worktree) }

func (realGit) MergeInProgress(worktree string) (bool, error) { return mergeInProgress(worktree) }

func (realGit) CommitParents(worktree, commit string) ([]string, error) {
	return commitParents(worktree, commit)
}

func (realGit) MergeRejection(worktree, commit string, parents []string, parentBranch ParentBranchFunc) string {
	return mergeRejection(worktree, commit, parents, parentBranch)
}

func (realGit) CommitsNamedBy(worktree, prefix string) ([]string, error) {
	return commitsNamedBy(worktree, prefix)
}

func (realGit) AddedPaths(worktree, base, head string, parentBranch ParentBranchFunc) ([]string, error) {
	return addedPaths(worktree, base, head, parentBranch)
}

func (realGit) CommitLog(worktree, base, head string) ([]runplan.CommitLogEntry, error) {
	return commitLog(worktree, base, head)
}
