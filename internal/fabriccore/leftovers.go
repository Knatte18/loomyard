// leftovers.go holds the rules of what a verb reports or passes over from what it lists:
// a merge's leftovers, the changed config files, a pair's missing parts and the skipped code worktrees.

package fabriccore

import (
	"path"
	"slices"
	"strings"
)

// ignoreFileName is git's per-directory ignore file.
const ignoreFileName = ".gitignore"

// EmptiedDirs returns the sorted topmost directories that lost a file of deleted and hold no file of tracked.
// Both lists hold slash-separated paths relative to the worktree's root, which is never returned.
func EmptiedDirs(deleted, tracked []string) []string {
	holdsTracked := map[string]bool{}
	for _, file := range tracked {
		for dir := path.Dir(file); dir != "."; dir = path.Dir(dir) {
			holdsTracked[dir] = true
		}
	}

	var emptied []string
	for _, file := range deleted {
		dir := path.Dir(file)
		if dir == "." {
			continue
		}
		prefix := ""
		for _, segment := range strings.Split(dir, "/") {
			prefix = path.Join(prefix, segment)
			if !holdsTracked[prefix] {
				emptied = append(emptied, prefix)
				break
			}
		}
	}
	slices.Sort(emptied)
	return slices.Compact(emptied)
}

// LeftoverIgnoreFile reports whether the tree entry at file with mode is an ignore file whose rules reach emptied:
// a regular ignore file on the path chain of one of those directories, or under it.
// A symlinked ignore file has mode 120000, and git reads no rule through it.
func LeftoverIgnoreFile(file, mode string, emptied []string) bool {
	if !strings.HasPrefix(mode, "100") || path.Base(file) != ignoreFileName {
		return false
	}
	holder := path.Dir(file)
	return holder == "." || slices.ContainsFunc(emptied, func(dir string) bool {
		return holder == dir || strings.HasPrefix(dir, holder+"/") || strings.HasPrefix(holder, dir+"/")
	})
}

// ChangedConfigFiles returns the files of sinceFork that fromParent holds too:
// those changed since the fork point that also differ from the parent's tip.
// With no configRels there is no file to report.
func ChangedConfigFiles(configRels, sinceFork, fromParent []string) []string {
	if len(configRels) == 0 {
		return nil
	}
	var files []string
	for _, name := range sinceFork {
		if slices.Contains(fromParent, name) {
			files = append(files, name)
		}
	}
	return files
}

// PairCompleteFacts is what is read so far of whether a pair is complete.
type PairCompleteFacts struct {
	// SiblingMissing reports that the pair's other-side worktree is missing.
	SiblingMissing bool
	// JunctionReason says why the junctions are unhealthy, empty when they are healthy or unread.
	JunctionReason string
	// OriginRead reports whether the origin record was read.
	// ParentBranch is the parent that record names, empty when the record is missing or names none.
	OriginRead   bool
	ParentBranch string
}

// PairIncompleteReason returns the first reason the facts give that a pair is not complete, and "" when they give none.
func PairIncompleteReason(f PairCompleteFacts) string {
	switch {
	case f.SiblingMissing:
		return "the pair's other-side worktree is missing"
	case f.JunctionReason != "":
		return f.JunctionReason
	case f.OriginRead && f.ParentBranch == "":
		return "the pair's origin record is missing"
	}
	return ""
}

// CodeWorktreeSkip reports whether a code worktree is left out of a listing, and whether that is warned about.
// A prunable entry and a gone directory are left out silently; a missing records sibling is warned about.
func CodeWorktreeSkip(prunable, dirGone, siblingMissing bool) (bool, bool) {
	silent := prunable || dirGone
	return silent || siblingMissing, !silent && siblingMissing
}
