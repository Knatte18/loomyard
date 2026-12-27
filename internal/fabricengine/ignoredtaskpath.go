// ignoredtaskpath.go reads the files under a task worktree path and asks whether git ignores every one of them.

package fabricengine

import (
	"fmt"
	"io/fs"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/gitrepo"
)

// filesUnderTaskPath returns the slash paths, relative to root, of every non-directory under root.
// A `.git` entry under root sets holdsRepository, and files is then incomplete.
func filesUnderTaskPath(root string) (files []string, holdsRepository bool, err error) {
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.Name() == ".git" {
			holdsRepository = true
			return filepath.SkipAll
		}
		if entry.IsDir() {
			return nil
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return relErr
		}
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, false, fmt.Errorf("list the files under %s: %w", root, err)
	}
	return files, holdsRepository, nil
}

// ignoresEveryPath reports whether git ignores every path in rels, relative to the root of worktree.
// A tracked path is never ignored, and an empty rels is ignored vacuously.
func ignoresEveryPath(worktree *gitrepo.Repo, rels []string) (bool, error) {
	if len(rels) == 0 {
		return true, nil
	}
	paths, err := worktree.IgnoredPaths(rels, gitrepo.IgnoreQuery{})
	if err != nil {
		return false, err
	}
	ignored := make(map[string]bool, len(paths))
	for _, path := range paths {
		ignored[path] = true
	}
	for _, rel := range rels {
		if !ignored[rel] {
			return false, nil
		}
	}
	return true, nil
}
