// dirtiness.go holds the package's status probes: dirtiness checks and tracked dirty-path listings.
// worktreeDirty is the one primitive for the dirtiness check,
// so every call site shares its error wording and its failure path.
// Each call site declares its scope (dirtyScope), so a reader sees which files that site would lose.
// Worktree enumeration lives in worktreelist.go, not here.
//
// The probe stays package-private rather than moving to internal/gitrepo:
// most call sites are topology verbs with no Repo handle, and a gitrepo method would force one per probe.
package fabricengine

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/gitrepo"
)

// dirtyScope selects which files worktreeDirty considers when deciding whether a worktree is dirty.
type dirtyScope int

const (
	// scopeTracked considers only tracked files.
	// Untracked files are ignored.
	// Use it where the destructive action to be gated leaves untracked files alone.
	scopeTracked dirtyScope = iota
	// scopeAll considers tracked and untracked files alike.
	// Use it where the destructive action would take untracked files with it.
	scopeAll
)

// worktreeDirty reads the status of the worktree at dir, scoped by the caller's declared choice.
// It reports whether the worktree is dirty.
//
// A failed read returns one error.
// The error names what the probe was for and where,
// and it wraps the read's own error, which already renders the command, the exit code, and stderr.
//
// detail is the trimmed listing of the changed paths, one per line, returned even when err is nil.
// Callers that report the listing use it; the rest ignore it.
//
// pathspec, when given, limits the probe to the paths it matches, relative to dir.
// repo is the handle on dir.
func worktreeDirty(scope dirtyScope, repo *gitrepo.Repo, dir string, pathspec ...string) (dirty bool, detail string, err error) {
	entries, err := repo.Status(gitrepo.StatusQuery{Untracked: scope.untrackedMode(), Pathspec: pathspec})
	if err != nil {
		return false, "", fmt.Errorf("check for uncommitted changes in %s: %w", dir, err)
	}
	return len(entries) > 0, statusListing(entries), nil
}

// untrackedMode returns the untracked mode of a status read within scope.
func (scope dirtyScope) untrackedMode() gitrepo.UntrackedMode {
	if scope == scopeTracked {
		return gitrepo.UntrackedNone
	}
	return gitrepo.UntrackedDefault
}

// statusListing renders entries as the trimmed listing of the changed paths, one per line.
func statusListing(entries []gitrepo.StatusEntry) string {
	lines := make([]string, len(entries))
	for i, entry := range entries {
		lines[i] = entry.String()
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// trackedDirtyPaths returns the tracked uncommitted paths of the checkout at dir, as absolute paths under dir.
// A path with a space or a non-ASCII character comes back verbatim.
// A rename or copy names its destination alone.
// repo is the handle on dir.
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
