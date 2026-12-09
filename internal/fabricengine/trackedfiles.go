// trackedfiles.go answers whether a repository tracks a file matching a glob.

package fabricengine

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
)

// TracksMatching reports whether the repository holding dir tracks a file matching glob.
// glob is a git pathspec read from the repository's top, where `*` also matches `/`,
// so `*.ipynb` matches a notebook in any directory.
// A dir that lies in no repository tracks nothing.
func TracksMatching(dir, glob string) (bool, error) {
	absolute, err := filepath.Abs(dir)
	if err != nil {
		return false, fmt.Errorf("resolve %s: %w", dir, err)
	}
	if _, _, err := dotgit.FindRoot(absolute); err != nil {
		if errors.Is(err, dotgit.ErrNotRepository) {
			return false, nil
		}
		return false, err
	}
	files, err := gitrepo.New(absolute).Files(gitrepo.FileQuery{Tracked: true, Pathspec: []string{":(top)" + glob}})
	if err != nil {
		return false, err
	}
	return len(files) > 0, nil
}
