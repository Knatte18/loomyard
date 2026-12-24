// paths.go holds cliwire's pure path helpers.
// They produce no operator-facing message, so they need no Module descriptor to drive them.

package cliwire

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/standalonestate"
)

// gitDirName is the per-repository git administrative entry.
// It is a directory in an ordinary clone and a file in a linked worktree.
const gitDirName = ".git"

// ResolveToldDir makes one told directory flag absolute against cwd.
// An empty flagValue stays empty.
// An absolute value is cleaned, and a relative one is joined onto cwd.
//
// Resolve a flag once, while the working directory the operator typed it from is still known.
// A relative path handed on does not fail, but silently names two directories,
// because a spawned process runs in another working directory.
//
// PRECONDITION, not checked: cwd must be non-empty and absolute whenever flagValue is a non-empty relative value.
// An empty cwd returns flagValue unresolved.
func ResolveToldDir(cwd, flagValue string) string {
	if flagValue == "" {
		return ""
	}
	if filepath.IsAbs(flagValue) {
		return filepath.Clean(flagValue)
	}
	return filepath.Join(cwd, flagValue)
}

// pathContains reports whether inner is outer itself or a descendant of it.
// Both paths must already be absolute and cleaned.
func pathContains(outer, inner string) bool {
	// filepath.Rel is case-sensitive, but Windows paths are not.
	// The project's hosts are Linux, so this branch is never run live and is unverified.
	if runtime.GOOS == "windows" {
		outer, inner = strings.ToLower(outer), strings.ToLower(inner)
	}
	rel, err := filepath.Rel(outer, inner)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// NormalizeForContainment returns the spelling of path that a containment or equality test must use.
// path need not exist: symlinks are resolved up to its deepest existing ancestor, and the missing remainder is kept.
//
// Do not compare an unresolved path with a resolved one:
// they can look disjoint although one reaches inside the other through a symlink.
func NormalizeForContainment(path string) string {
	existing := filepath.Clean(path)
	var missing []string
	for {
		if _, err := os.Lstat(existing); err == nil {
			break
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			return filepath.Clean(path)
		}
		missing = append([]string{filepath.Base(existing)}, missing...)
		existing = parent
	}
	return filepath.Join(append([]string{standalonestate.Normalize(existing)}, missing...)...)
}

// RepositoryRootOf returns the nearest repository root at or above dir.
// That is the closest ancestor, dir itself included, that carries a ".git" entry.
// It returns dir unchanged when no ancestor carries one.
//
// Nearest, never topmost: a submodule and a nested repository are each their own repository.
// Climbing past the first ".git" would target the superproject that contains it.
// A ".git" file counts, as a linked worktree records it, and so does a symlink.
// It spawns no process.
//
// PRECONDITION, not checked: dir is an already-resolved path, non-empty and absolute.
// An empty dir searches from the process's own working directory.
//
// It honors GIT_CEILING_DIRECTORIES as git does.
// It never climbs into a listed directory, and a search stopped there returns dir unchanged.
// dir itself is checked even when it is listed.
func RepositoryRootOf(dir string) string {
	return repositoryRootBelowCeilings(dir, gitCeilingDirectories(os.Getenv("GIT_CEILING_DIRECTORIES")))
}

// repositoryRootBelowCeilings returns the nearest repository root at or above dir,
// and dir unchanged when it finds none.
// The search ends below the nearest ancestor of dir that ceilings lists,
// and dir itself is checked even when it is listed.
func repositoryRootBelowCeilings(dir string, ceilings []string) string {
	for candidate := dir; ; {
		if _, err := os.Lstat(filepath.Join(candidate, gitDirName)); err == nil {
			return candidate
		}
		parent := filepath.Dir(candidate)
		if parent == candidate || slices.Contains(ceilings, parent) {
			return dir
		}
		candidate = parent
	}
}

// gitCeilingDirectories returns the absolute directories that a GIT_CEILING_DIRECTORIES value lists.
// Each is normalized, so a symlinked spelling still matches a resolved path.
// Relative and empty entries are dropped, since git ignores them too.
func gitCeilingDirectories(value string) []string {
	var ceilings []string
	for _, entry := range filepath.SplitList(value) {
		if filepath.IsAbs(entry) {
			ceilings = append(ceilings, standalonestate.Normalize(entry))
		}
	}
	return ceilings
}
