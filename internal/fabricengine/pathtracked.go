// pathtracked.go answers one read-only question: does the repo's index track a given path.
// It lives in fabricengine with the other git calls the package makes.

package fabricengine

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/gitrepo"
)

// PathTracked reports whether relPath is in the index of the repository checked out at worktreeDir.
// relPath is slash-separated and relative to worktreeDir.
// The answer is index-only: an untracked file present on disk and an absent path both report false.
func PathTracked(worktreeDir, relPath string) (bool, error) {
	tracked, err := gitrepo.New(worktreeDir).Files(gitrepo.FileQuery{Pathspec: []string{relPath}})
	if err != nil {
		return false, fmt.Errorf("fabricengine: list the tracked files of %q matching %q: %w", worktreeDir, relPath, err)
	}
	return len(tracked) > 0, nil
}
