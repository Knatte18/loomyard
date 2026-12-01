// recordsreads.go holds the rules of records tags, of setting uncommitted paths aside and of first-parent positions.

package fabriccore

import (
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// OriginOnlyTags returns the names of the tags in origin that local lacks, sorted.
// origin maps each tag name origin holds to the commit it names.
func OriginOnlyTags(local []fabriclayout.RecordsTag, origin map[string]string) []string {
	held := make(map[string]bool, len(local))
	for _, tag := range local {
		held[tag.Name] = true
	}
	var names []string
	for name := range origin {
		if !held[name] {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// RecordsTagOrder returns the local tags and the tags only origin holds, ordered by committer time, then by name.
// A local tag is marked as on origin when origin lists its name.
// origin maps each tag name origin holds to the commit it names.
// originTimes gives the committer time of every tag only origin holds.
func RecordsTagOrder(local []fabriclayout.RecordsTag, origin map[string]string, originTimes map[string]time.Time) []fabriclayout.RecordsTag {
	var tags []fabriclayout.RecordsTag
	for _, tag := range local {
		_, tag.OnOrigin = origin[tag.Name]
		tags = append(tags, tag)
	}
	for _, name := range OriginOnlyTags(local, origin) {
		tags = append(tags, fabriclayout.RecordsTag{Name: name, Commit: origin[name], OnOrigin: true, OriginOnly: true, CommitterTime: originTimes[name]})
	}
	slices.SortStableFunc(tags, func(a, b fabriclayout.RecordsTag) int {
		if byTime := a.CommitterTime.Compare(b.CommitterTime); byTime != 0 {
			return byTime
		}
		return strings.Compare(a.Name, b.Name)
	})
	return tags
}

// UncommittedPath is one uncommitted path of a worktree.
type UncommittedPath struct {
	// Rel is the slash-separated path relative to the worktree.
	Rel string
	// TreePath is Rel under the directory the path is set aside in.
	TreePath string
}

// UncommittedPaths parses a `git status --porcelain -z` listing into its paths, each placed under treeDir.
// A record shorter than a status and a path is skipped, and so is the source of a rename or copy.
// A path equal to or under one of the skip entries, which are relative to the worktree, is left out.
func UncommittedPaths(porcelain, treeDir string, skip []string) []UncommittedPath {
	var paths []UncommittedPath
	records := strings.Split(porcelain, "\x00")
	for i := 0; i < len(records); i++ {
		record := records[i]
		if len(record) < 4 {
			continue
		}
		rel := record[3:]
		// A rename or copy record is followed by one holding its source.
		if strings.ContainsAny(record[:2], "RC") {
			i++
		}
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
