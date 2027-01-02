// boardweft.go materializes the Bolt checkout as a second worktree of the weft repo, on the board branch it is handed.

package fabricengine

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
)

// ensureBoardWorktree materializes boardPath as a second worktree of the weft repo, checked out on boardBranch.
// A local boardBranch is adopted;
// one only origin carries starts a local tracking branch;
// otherwise the weft remote is empty and the worktree is created as an orphan.
func ensureBoardWorktree(repo *gitrepo.Repo, weftRepoRoot, boardBranch, boardPath string) error {
	branchExistsLocally, err := repo.BranchExists(boardBranch)
	if err != nil {
		return fmt.Errorf("check for local records branch %q: %w", boardBranch, err)
	}
	remoteBranch := originRemoteName + "/" + boardBranch
	_, remoteErr := repo.RefSHA("refs/remotes/" + remoteBranch)
	if remoteErr != nil && !errors.Is(remoteErr, gitrepo.ErrRefNotFound) {
		return fmt.Errorf("check for remote records branch %q: %w", remoteBranch, remoteErr)
	}

	// containedWorktreeAdd keeps a symlink standing at boardPath from carrying the Bolt checkout outside the hub.
	boardContainer := filepath.Dir(boardPath)
	if branchExistsLocally {
		if err := containedWorktreeAdd(repo, weftRepoRoot, boardContainer, boardPath, gitrepo.WorktreeAdd{Start: boardBranch}); err != nil {
			return fmt.Errorf("add %s worktree on existing branch %q: %w", fabriclayout.BoltDirName, boardBranch, err)
		}
		return nil
	}

	if remoteErr == nil {
		if err := containedWorktreeAdd(repo, weftRepoRoot, boardContainer, boardPath, gitrepo.WorktreeAdd{NewBranch: boardBranch, Start: remoteBranch, Track: true}); err != nil {
			return fmt.Errorf("add %s worktree tracking %q: %w", fabriclayout.BoltDirName, remoteBranch, err)
		}
		return nil
	}

	if err := containedWorktreeAdd(repo, weftRepoRoot, boardContainer, boardPath, gitrepo.WorktreeAdd{NewBranch: boardBranch, Orphan: true}); err != nil {
		return fmt.Errorf("add orphan %s worktree on branch %q: %w", fabriclayout.BoltDirName, boardBranch, err)
	}
	return nil
}
