// recordsreads.go holds the rules of setting uncommitted paths aside and of first-parent positions.

package fabriccore

import (
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// UncommittedPath is one uncommitted path of a worktree.
type UncommittedPath struct {
	// Rel is the slash-separated path relative to the worktree.
	Rel string
	// TreePath is Rel under the directory the path is set aside in.
	TreePath string
}

// UncommittedPaths places each of the changed paths of a worktree's status under treeDir.
// A path equal to or under one of the skip entries, which are relative to the worktree, is left out.
func UncommittedPaths(changedPaths []string, treeDir string, skip []string) []UncommittedPath {
	var paths []UncommittedPath
	for _, rel := range changedPaths {
		skipped := slices.ContainsFunc(skip, func(entry string) bool {
			entry = path.Clean(filepath.ToSlash(entry))
			return rel == entry || strings.HasPrefix(rel, entry+"/")
		})
		if !skipped {
			paths = append(paths, UncommittedPath{Rel: rel, TreePath: path.Join(treeDir, rel)})
		}
	}
	return paths
}

// SetAsideTagName returns the name of the tag that keeps the commit sha set aside for slug: `<prefix><slug>/<short sha>`.
// sha must hold at least fabriclayout.ArchiveTagSHALen characters.
func SetAsideTagName(prefix, slug, sha string) string {
	return prefix + slug + "/" + sha[:fabriclayout.ArchiveTagSHALen]
}

// FirstParentPositions maps each commit of a first-parent list, newest first, to its position:
// the root is 0 and each later commit is one more.
func FirstParentPositions(newestFirst []string) map[string]int {
	positions := make(map[string]int, len(newestFirst))
	for i, sha := range newestFirst {
		positions[sha] = len(newestFirst) - 1 - i
	}
	return positions
}
