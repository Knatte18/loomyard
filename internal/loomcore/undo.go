// undo.go decides which file of a worktree an undo's argument names, and words the refusal of one it may not write.

package loomcore

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// UndoObstacle is why a path of the worktree cannot be put back as the last commit holds it.
type UndoObstacle int

const (
	// UndoAbsent means the last commit holds nothing at the path.
	UndoAbsent UndoObstacle = iota
	// UndoDirectory means the path is a directory.
	UndoDirectory
	// UndoSubmodule means the path is a submodule.
	UndoSubmodule
	// UndoBehindLink means a directory on the way to the path is a symbolic link.
	UndoBehindLink
)

// UndoPath returns the path that arg names, slash-separated and relative to worktree.
// A relative arg is read from cwd.
// worktree and cwd are absolute.
// It refuses an arg that names the worktree itself or anything outside it.
func UndoPath(worktree, cwd, arg string) (string, error) {
	path := arg
	if !filepath.IsAbs(path) {
		path = filepath.Join(cwd, path)
	}
	rel, err := filepath.Rel(worktree, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%q lies outside this worktree, %s; way forward: name a file of this worktree, and leave another worktree's file to its own session", arg, worktree)
	}
	if rel == "." {
		return "", UndoRefusal(arg, UndoDirectory)
	}
	return filepath.ToSlash(rel), nil
}

// UndoRefusal returns the refusal to put path back over obstacle.
func UndoRefusal(path string, obstacle UndoObstacle) error {
	switch obstacle {
	case UndoAbsent:
		return fmt.Errorf("the last commit holds no file %q, so there is nothing to put back; way forward: check the path, which is read from the directory the command runs in, or remove a file you added with `rm`, and then run `git add -- <file>` when it was staged", path)
	case UndoDirectory:
		return fmt.Errorf("%q is a directory; way forward: name each file to put back", path)
	case UndoSubmodule:
		return fmt.Errorf("%q is a submodule; way forward: undo the change inside the submodule with an edit", path)
	case UndoBehindLink:
		return fmt.Errorf("a directory on the way to %q is now a symbolic link, so the write would land elsewhere; way forward: remove the link with `rm`, then run the command again", path)
	}
	panic(errors.New("loomcore: unknown undo obstacle"))
}
