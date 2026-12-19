// dotgit.go reads a `.git` entry into a Geometry, checks it is a usable repository, and walks to a worktree root.
// It also names the paths of a Geometry whose content makes git run a program.

package dotgit

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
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

// The entries of git data whose content makes git run a program, such as a hook, a filter driver or an ssh command.
const (
	// configFileName is the repository's config file in the common dir.
	configFileName = "config"
	// worktreeConfigFileName is a worktree's own config file in its git dir.
	worktreeConfigFileName = "config.worktree"
	// hooksDirName is the repository's hooks directory in the common dir.
	hooksDirName = "hooks"
)

// worktreesDirName is the common dir's directory of the linked worktrees' git dirs.
const worktreesDirName = "worktrees"

// ProgramPaths answers the paths of g whose content makes git run a program:
// the common dir's config and hooks directory, and the worktree's own config in the git dir.
// The config and the hooks directory are answered whether or not they exist.
// A missing worktree config is left out unless the common dir's config turns `extensions.worktreeConfig` on.
// Git reads no such file until then.
// It fails when the common dir's config exists and cannot be read.
func (g Geometry) ProgramPaths() ([]string, error) {
	config, err := readRepositoryConfig(g.CommonDir)
	if err != nil {
		return nil, err
	}
	paths := []string{filepath.Join(g.CommonDir, configFileName), filepath.Join(g.CommonDir, hooksDirName)}
	worktreeConfig := filepath.Join(g.GitDir, worktreeConfigFileName)
	if _, err := os.Lstat(worktreeConfig); config.worktreeConfig || !errors.Is(err, os.ErrNotExist) {
		paths = append(paths, worktreeConfig)
	}
	return paths, nil
}

// RepositoryProgramPaths answers, sorted, the program-running paths of every worktree of g's repository.
// They are the common dir's config and hooks directory,
// and the worktree config of the main git dir and of each linked worktree's git dir.
// A missing worktree config is left out unless the common dir's config turns `extensions.worktreeConfig` on.
// It fails when the common dir's config or its list of linked worktrees cannot be read.
func (g Geometry) RepositoryProgramPaths() ([]string, error) {
	adminRoot := filepath.Join(g.CommonDir, worktreesDirName)
	entries, err := os.ReadDir(adminRoot)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("dotgit: read %s: %w", adminRoot, err)
	}
	gitDirs := []string{g.CommonDir}
	for _, entry := range entries {
		if entry.IsDir() {
			gitDirs = append(gitDirs, filepath.Join(adminRoot, entry.Name()))
		}
	}
	var paths []string
	for _, gitDir := range gitDirs {
		own, err := Geometry{GitDir: gitDir, CommonDir: g.CommonDir}.ProgramPaths()
		if err != nil {
			return nil, err
		}
		paths = append(paths, own...)
	}
	slices.Sort(paths)
	return slices.Compact(paths), nil
}

// ErrNotRepository is returned, wrapped with the offending path, when a directory has no usable `.git` entry.
var ErrNotRepository = errors.New("dotgit: not a git repository")

// Read reads dir's `.git` entry into a Geometry; dir must be absolute.
// A `.git` directory is the git dir;
// a `.git` file is a gitfile whose `gitdir:` line, relative to dir when not absolute, names it.
// The git dir's `commondir` file, relative to the git dir when not absolute, names the common dir;
// without the file, the git dir is the common dir.
// A missing `.git` entry or a gitfile without a `gitdir:` line is ErrNotRepository.
// So is a `gitdir:` or `commondir` target that does not exist.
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

// FindRoot walks up from start to the nearest worktree root, as `git rev-parse --show-toplevel` does.
// start must be absolute, and FindRoot returns the root with its Geometry.
// A directory whose `.git` is a directory ends the walk only when it is a usable repository;
// otherwise the walk skips it, as git does.
// A directory whose `.git` is a file also ends the walk.
// A missing target, or one that is not a usable repository, is ErrNotRepository;
// the walk never resolves to an enclosing repository.
// Reaching the filesystem root without a repository is ErrNotRepository.
// The returned root is spelled as walked from start, with symlinks left unresolved where git resolves them.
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

// ParseMergeHead returns the commits the content of a MERGE_HEAD file names, in its order.
func ParseMergeHead(content []byte) []string {
	return strings.Fields(string(content))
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
