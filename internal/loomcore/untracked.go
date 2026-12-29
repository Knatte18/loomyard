// untracked.go decides which untracked paths of a run's worktree came after the run started.
// It also picks those that a caller's ids name.

package loomcore

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
)

// untrackedIDLength is the number of hex digits in an untracked path's id.
const untrackedIDLength = 12

// UntrackedFacts is what git lists of a worktree now, and what it listed when the run started.
// Every path is slash-separated and relative to the worktree root, and a directory's path ends in a slash.
type UntrackedFacts struct {
	// Files are the untracked files that no ignore rule matches, one by one.
	Files []string
	// Collapsed are the same files with each wholly untracked directory as one entry, empty directories included.
	Collapsed []string
	// Ignored are the untracked paths an ignore rule matches.
	Ignored []string
	// AtStart are the files and the collapsed entries listed when the run started.
	AtStart []string
	// IgnoredAtStart are the paths an ignore rule matched when the run started.
	// A directory with another of these paths below it stands for those paths alone.
	IgnoredAtStart []string
}

// UntrackedPath is one untracked file or directory, with an ID a shell command can carry whatever the path holds.
type UntrackedPath struct {
	ID   string
	Path string
}

// SplitUntracked returns the untracked paths that came after the run started, and those that were there before.
// A directory is one path of since only when all it holds came after the start, none of it is ignored,
// and no directory above it was there at the start.
// Of any other directory, since names the later files one by one.
func SplitUntracked(f UntrackedFacts) (since []UntrackedPath, before []string) {
	atStart := make(map[string]bool, len(f.AtStart))
	for _, path := range f.AtStart {
		atStart[path] = true
	}
	ignoredDirs := wholeIgnoredDirs(f.IgnoredAtStart)
	sort := func(path string) {
		if atStart[path] || slices.Contains(f.IgnoredAtStart, path) || liesBelow(path, ignoredDirs) {
			before = append(before, path)
			return
		}
		since = append(since, UntrackedPath{ID: untrackedID(path), Path: path})
	}
	for _, entry := range f.Collapsed {
		inEntry := func(path string) bool { return strings.HasPrefix(path, entry) }
		isDir := strings.HasSuffix(entry, "/")
		mustSplit := slices.ContainsFunc(f.AtStart, inEntry) || slices.ContainsFunc(f.Ignored, inEntry) ||
			slices.ContainsFunc(f.IgnoredAtStart, inEntry) || liesBelow(entry, f.AtStart)
		if !isDir || !mustSplit {
			sort(entry)
			continue
		}
		holdsFile := false
		for _, file := range f.Files {
			if inEntry(file) {
				holdsFile = true
				sort(file)
			}
		}
		if !holdsFile && atStart[entry] {
			before = append(before, entry)
		}
	}
	return since, before
}

// wholeIgnoredDirs returns the directories of ignored that have no other path of ignored below them.
func wholeIgnoredDirs(ignored []string) []string {
	var dirs []string
	for _, dir := range ignored {
		below := func(path string) bool { return path != dir && strings.HasPrefix(path, dir) }
		if strings.HasSuffix(dir, "/") && !slices.ContainsFunc(ignored, below) {
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

// liesBelow reports whether one of paths is a directory above path.
func liesBelow(path string, paths []string) bool {
	return slices.ContainsFunc(paths, func(dir string) bool {
		return dir != path && strings.HasSuffix(dir, "/") && strings.HasPrefix(path, dir)
	})
}

// PickUntracked returns the paths of since that ids name, each once.
// It refuses an id that names none of them.
func PickUntracked(since []UntrackedPath, ids []string) ([]UntrackedPath, error) {
	var picked []UntrackedPath
	for _, id := range ids {
		index := slices.IndexFunc(since, func(path UntrackedPath) bool { return path.ID == id })
		if index < 0 {
			return nil, fmt.Errorf("no untracked path that came after the run started has the id %q; way forward: run the command without an id, and pass an id its \"untracked\" list gives", id)
		}
		if !slices.Contains(picked, since[index]) {
			picked = append(picked, since[index])
		}
	}
	return picked, nil
}

// untrackedID returns the id of path, the same at every call.
func untrackedID(path string) string {
	sum := sha256.Sum256([]byte(path))
	return hex.EncodeToString(sum[:])[:untrackedIDLength]
}
