// worktreelist.go holds the rules that read a pair off a repository's worktree list.
// It also holds the rules that read a pair off the paths it leaves on disk.

package fabriccore

import (
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// LiveWorktreeOnBranch returns the path of the first live worktree in entries that stands on branch.
// A prunable entry never matches, and the main flag plays no role.
// The path is normalized to the host's separators.
// It returns ("", false) when no live entry stands on branch.
func LiveWorktreeOnBranch(entries []fabriclayout.WorktreeEntry, branch string) (path string, ok bool) {
	for _, entry := range entries {
		if entry.Prunable {
			continue
		}
		if entry.Branch == branch {
			return filepath.FromSlash(entry.Path), true
		}
	}
	return "", false
}

// WorktreeListsLinked reports whether entries, the worktree list of a repository, holds target as a linked worktree.
// The main worktree never counts, and paths compare after cleaning and normalizing separators.
func WorktreeListsLinked(entries []fabriclayout.WorktreeEntry, target string) bool {
	cleanTarget := filepath.Clean(target)
	for _, entry := range entries {
		if entry.Main {
			continue
		}
		if filepath.Clean(filepath.FromSlash(entry.Path)) == cleanTarget {
			return true
		}
	}
	return false
}

// TaskPathKind says what stands at a pair's task worktree path.
type TaskPathKind string

const (
	// TaskPathAbsent means nothing exists at the path.
	TaskPathAbsent TaskPathKind = "absent"
	// TaskPathWorktree means a registered linked worktree stands at the path.
	TaskPathWorktree TaskPathKind = "worktree"
	// TaskPathStray means something exists at the path that no worktree registration accounts for.
	TaskPathStray TaskPathKind = "stray"
)

// ClassifyTaskPath says what stands at a task worktree path.
// The inputs are whether anything is present there and whether the repository registers it as a linked worktree.
// A registration whose directory is gone reads as absent.
func ClassifyTaskPath(present, registered bool) TaskPathKind {
	switch {
	case !present:
		return TaskPathAbsent
	case registered:
		return TaskPathWorktree
	}
	return TaskPathStray
}

// RecordPathsPresent returns the names, in their given order, that exist in the sibling worktree.
// A pathspec naming a path that is not there makes git refuse the add, so only present names are staged.
// It returns nil when none exists.
func RecordPathsPresent(names []string, existing map[string]bool) []string {
	var present []string
	for _, name := range names {
		if existing[name] {
			present = append(present, name)
		}
	}
	return present
}

// NewestCommitTime returns the latest of times, the commit times of the sides of a pair that are present.
// With no side present it returns the zero time.
func NewestCommitTime(times []time.Time) time.Time {
	var newest time.Time
	for _, commitTime := range times {
		if commitTime.After(newest) {
			newest = commitTime
		}
	}
	return newest
}
