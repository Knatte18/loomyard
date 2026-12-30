// dotgit.go reads a `.git` entry into a Geometry, checks it is a usable repository, and walks to a worktree root.

package dotgit

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Geometry locates a directory's git data.
// GitDir is the directory holding HEAD and the worktree's own state.
// CommonDir is the directory holding objects and refs.
// Both are absolute; they are equal for a plain clone and differ for a linked worktree.
type Geometry struct {
	GitDir    string
	CommonDir string
}

// The names of a repository's config files and of its directory of linked worktrees.
const (
	// configFileName is the repository's config file in the common dir.
	configFileName = "config"
	// worktreeConfigFileName is a worktree's own config file in its git dir.
	worktreeConfigFileName = "config.worktree"
	// worktreesDirName is the common dir's directory of the linked worktrees' git dirs.
	worktreesDirName = "worktrees"
)

// ErrNotRepository is returned, wrapped with the offending path, when a directory has no usable `.git` entry.
var ErrNotRepository = errors.New("dotgit: not a git repository")

// Read reads dir's `.git` entry into a Geometry; dir must be absolute.
// A `.git` directory is the git dir;
// a `.git` file is a gitfile whose `gitdir:` line, relative to dir when not absolute, names it.
// The git dir's `commondir` file, relative to the git dir when not absolute, names the common dir;
// without the file, the git dir is the common dir.
// The error for a directory with no usable `.git` entry wraps ErrNotRepository.
func Read(dir string) (Geometry, error) {
	entry := filepath.Join(dir, ".git")
	info, err := os.Stat(entry)
	if err != nil {
		return Geometry{}, fmt.Errorf("%w: %s: %v", ErrNotRepository, entry, err)
	}

	gitDir := entry
	if !info.IsDir() {
		target, err := ReadGitFile(entry)
		if err != nil {
			return Geometry{}, err
		}
		gitDir = resolveAgainst(dir, target)
		if err := requireDir(gitDir); err != nil {
			return Geometry{}, fmt.Errorf("%w: %s: gitdir target: %v", ErrNotRepository, entry, err)
		}
	}

	commonDir, err := readCommonDir(gitDir)
	if err != nil {
		return Geometry{}, err
	}
	return Geometry{GitDir: gitDir, CommonDir: commonDir}, nil
}

// IsRepository reports whether g is a usable repository:
// HEAD is present in the git dir, and the objects and refs directories are present in the common dir.
func IsRepository(g Geometry) bool {
	if g.GitDir == "" || g.CommonDir == "" {
		return false
	}
	head, err := os.Stat(filepath.Join(g.GitDir, "HEAD"))
	if err != nil || head.IsDir() {
		return false
	}
	return requireDir(filepath.Join(g.CommonDir, "objects")) == nil && requireDir(filepath.Join(g.CommonDir, "refs")) == nil
}

// FindRoot returns the nearest worktree root at or above start, as `git rev-parse --show-toplevel` does.
// start must be absolute, and FindRoot returns the root with its Geometry.
// A directory whose `.git` is a directory is a root only when it is a usable repository;
// otherwise it is passed over, as git does.
// A directory whose `.git` is a file hides every enclosing repository,
// even when its target is missing or not a usable repository.
// The error when there is no root to return wraps ErrNotRepository.
// The returned root is spelled as in start, with symlinks left unresolved where git resolves them.
func FindRoot(start string) (root string, g Geometry, err error) {
	dir := filepath.Clean(start)
	for {
		entry := filepath.Join(dir, ".git")
		info, statErr := os.Stat(entry)
		switch {
		case statErr == nil && info.IsDir():
			if found, readErr := Read(dir); readErr == nil && IsRepository(found) {
				return dir, found, nil
			}
		case statErr == nil:
			found, readErr := Read(dir)
			if readErr != nil {
				return "", Geometry{}, readErr
			}
			if !IsRepository(found) {
				return "", Geometry{}, fmt.Errorf("%w: %s: gitfile target is not a repository", ErrNotRepository, entry)
			}
			return dir, found, nil
		case !errors.Is(statErr, os.ErrNotExist):
			return "", Geometry{}, fmt.Errorf("%w: %s: %v", ErrNotRepository, entry, statErr)
		}

		parent := filepath.Dir(dir)
		if parent == dir {
			return "", Geometry{}, fmt.Errorf("%w: no .git above %s", ErrNotRepository, start)
		}
		dir = parent
	}
}

// ParseHead reads the content of a HEAD file.
// A symbolic ref to a branch answers that branch's short name, and one to any other ref an empty branch.
// Content that is no symbolic ref is a detached HEAD: detached is true and branch is empty.
func ParseHead(content []byte) (branch string, detached bool) {
	target, symbolic := strings.CutPrefix(strings.TrimSpace(string(content)), "ref:")
	if !symbolic {
		return "", true
	}
	name, isBranch := strings.CutPrefix(strings.TrimSpace(target), "refs/heads/")
	if !isBranch {
		return "", false
	}
	return name, false
}

// ReadGitFile returns the path on the `gitdir:` line of the gitfile at path, as written.
// A file that cannot be read or has no such line is ErrNotRepository.
func ReadGitFile(path string) (string, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("%w: %s: %v", ErrNotRepository, path, err)
	}
	for _, line := range strings.Split(string(content), "\n") {
		if target, ok := strings.CutPrefix(strings.TrimSpace(line), "gitdir:"); ok {
			return strings.TrimSpace(target), nil
		}
	}
	return "", fmt.Errorf("%w: %s: no gitdir line", ErrNotRepository, path)
}

// GitDirOutside returns the full path that dir's `.git` file names as its git dir, when that path lies outside root.
// It is empty when dir has no `.git` file, and when the file names a git dir in root or names one by a relative path.
// dir and root must be absolute, and a git dir in root counts as such under every spelling of either path.
// Nothing needs to exist at the returned path.
func GitDirOutside(dir, root string) (string, error) {
	entry := filepath.Join(dir, ".git")
	info, err := os.Stat(entry)
	if errors.Is(err, os.ErrNotExist) || err == nil && info.IsDir() {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	named, err := ReadGitFile(entry)
	if err != nil {
		return "", err
	}
	gitDir := filepath.Clean(filepath.FromSlash(named))
	if !filepath.IsAbs(gitDir) || liesIn(root, gitDir) {
		return "", nil
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	if liesIn(realRoot, gitDir) {
		return "", nil
	}
	if realGitDir, err := filepath.EvalSymlinks(gitDir); err == nil && liesIn(realRoot, realGitDir) {
		return "", nil
	}
	return gitDir, nil
}

// liesIn reports whether path is root or lies below it, by their spelling alone.
func liesIn(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}

// readCommonDir returns the common dir of gitDir:
// the directory its `commondir` file names, or gitDir itself when it has none.
func readCommonDir(gitDir string) (string, error) {
	content, err := os.ReadFile(filepath.Join(gitDir, "commondir"))
	if errors.Is(err, os.ErrNotExist) {
		return gitDir, nil
	}
	if err != nil {
		return "", fmt.Errorf("%w: %s: %v", ErrNotRepository, gitDir, err)
	}

	commonDir := resolveAgainst(gitDir, strings.TrimSpace(string(content)))
	if err := requireDir(commonDir); err != nil {
		return "", fmt.Errorf("%w: %s: commondir target: %v", ErrNotRepository, gitDir, err)
	}
	return commonDir, nil
}

// resolveAgainst returns target as an absolute clean path, joined onto base when target is relative.
func resolveAgainst(base, target string) string {
	target = filepath.FromSlash(target)
	if filepath.IsAbs(target) {
		return filepath.Clean(target)
	}
	return filepath.Join(base, target)
}

// requireDir returns nil only when path is a directory.
func requireDir(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("not a directory")
	}
	return nil
}
