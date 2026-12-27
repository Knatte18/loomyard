// dirtiness.go holds the package's status probes:
// dirtiness checks, tracked dirty-path listings and whether a merge would bring a branch anything.
// The probes stay package-private rather than moving to internal/gitrepo:
// most call sites are topology verbs with no Repo handle, and a gitrepo method would force one per probe.

package fabricengine

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/gitrepo"
)

// dirtyScope selects which files count when deciding whether a worktree is dirty.
type dirtyScope int

const (
	// scopeTracked considers only tracked files, for a destructive action that leaves untracked files alone.
	scopeTracked dirtyScope = iota
	// scopeAll considers tracked and untracked files alike, for a destructive action that takes untracked files with it.
	scopeAll
)

// worktreeDirty reports whether the worktree at dir is dirty within the caller's declared scope.
// detail is the trimmed listing of the changed paths, one per line.
// pathspec, when given, limits the probe to the paths it matches, relative to dir.
func worktreeDirty(scope dirtyScope, repo *gitrepo.Repo, dir string, pathspec ...string) (dirty bool, detail string, err error) {
	entries, err := repo.Status(gitrepo.StatusQuery{Untracked: scope.untrackedMode(), Pathspec: pathspec})
	if err != nil {
		return false, "", fmt.Errorf("check for uncommitted changes in %s: %w", dir, err)
	}
	return len(entries) > 0, statusListing(entries), nil
}

// untrackedMode returns which untracked files a status query of this scope includes.
func (scope dirtyScope) untrackedMode() gitrepo.UntrackedMode {
	if scope == scopeTracked {
		return gitrepo.UntrackedNone
	}
	return gitrepo.UntrackedDefault
}

// statusListing returns entries as text, one per line, with no surrounding space.
func statusListing(entries []gitrepo.StatusEntry) string {
	lines := make([]string, len(entries))
	for i, entry := range entries {
		lines[i] = entry.String()
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// mergeChangesNothing reports whether merging theirs into parent is clean and leaves parent's own tree.
func mergeChangesNothing(repo *gitrepo.Repo, parent, theirs string) bool {
	parentSHA, err := repo.VerifyCommit(parent)
	if err != nil {
		return false
	}
	theirSHA, err := repo.VerifyCommit(theirs)
	if err != nil {
		return false
	}
	mergedTree, clean, err := repo.MergeTree(parentSHA, theirSHA)
	if err != nil || !clean {
		return false
	}
	parentTree, err := repo.RefTree(parent)
	return err == nil && mergedTree == parentTree
}

// parentContains reports whether the local branch parent contains the commit rev names.
// An empty parent, or an answer git cannot give, reports false, the direction that keeps the work.
func parentContains(repo *gitrepo.Repo, parent, rev string) bool {
	if parent == "" {
		return false
	}
	sha, err := repo.VerifyCommit(rev)
	if err != nil {
		return false
	}
	contained, err := isAncestorOrEqual(repo, sha, "refs/heads/"+parent)
	return err == nil && contained
}

// trackedDirtyPaths returns the tracked uncommitted paths of the checkout at dir, as absolute paths under dir.
// A path with a space or a non-ASCII character comes back verbatim.
// A rename or copy names its destination alone.
func trackedDirtyPaths(repo *gitrepo.Repo, dir string) ([]string, error) {
	entries, err := repo.Status(gitrepo.StatusQuery{Untracked: gitrepo.UntrackedNone})
	if err != nil {
		return nil, fmt.Errorf("check for uncommitted changes in %s: %w", dir, err)
	}
	var paths []string
	for _, entry := range entries {
		paths = append(paths, filepath.Join(dir, filepath.FromSlash(entry.Path)))
	}
	return paths, nil
}
