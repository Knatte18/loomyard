// excludelines.go holds the rules of the lines fabric writes to and strips from a repository's `info/exclude`.

package fabriccore

import (
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// SiblingCensus is what is read of a repository's other worktrees.
// It serves keeping the exclude lines a worktree that unwires still shares with them.
type SiblingCensus struct {
	// ListFailed reports that the repository's worktrees could not be listed.
	ListFailed bool
	Siblings   []SiblingFacts
}

// SiblingFacts is what is read of one other worktree of a repository.
type SiblingFacts struct {
	// AnchorError is the failure to read the worktree's anchor, empty when AnchorRel was read.
	AnchorError string
	AnchorRel   string
	// Needed holds the names whose exclude line the worktree's own anchored directory still needs.
	Needed map[string]bool
	// ScratchPresent reports that an entry, a link or not, stands at the census's anchored `.scratch` path.
	// ScratchError is the failure to inspect that path.
	ScratchPresent bool
	ScratchError   string
}

// NamesWiredInSiblings returns the names among names whose line another worktree still needs at anchorRel.
// A sibling at another anchor has its entries at other paths, so it holds no line of anchorRel.
// A census that could not list the worktrees reports every name as wired.
// So does a census that holds a sibling whose anchor could not be read.
// Keeping a dead line costs a stale line in a file only lym writes.
// Stripping a live one shows a sibling's junctions as untracked dirt.
func NamesWiredInSiblings(census SiblingCensus, anchorRel string, names []string) map[string]bool {
	unread := census.ListFailed || slices.ContainsFunc(census.Siblings, func(sibling SiblingFacts) bool { return sibling.AnchorError != "" })
	wired := make(map[string]bool, len(names))
	for _, name := range names {
		wired[name] = unread || slices.ContainsFunc(census.Siblings, func(sibling SiblingFacts) bool {
			return filepath.Clean(sibling.AnchorRel) == filepath.Clean(anchorRel) && sibling.Needed[name]
		})
	}
	return wired
}

// ScratchHeldBySibling reports whether another worktree has an entry at the census's anchored `.scratch` path,
// so that path's exclude line stays.
// A census that could not list the worktrees, or a sibling entry that could not be inspected, holds the line:
// keeping a dead line costs less than dirtying a live entry.
func ScratchHeldBySibling(census SiblingCensus) bool {
	return census.ListFailed || slices.ContainsFunc(census.Siblings, func(sibling SiblingFacts) bool {
		return sibling.ScratchPresent || sibling.ScratchError != ""
	})
}

// ExcludePattern returns the gitignore pattern that excludes the link named name at the anchor subpath anchorRel only.
// A bare name would match at any depth, and so untrack every same-named directory elsewhere in the repository.
// The leading slash anchors the pattern to the repository root, where `info/exclude` is evaluated.
// There is no trailing slash: git matches a directory link as a file, so a directory-only pattern would not exclude it.
func ExcludePattern(anchorRel, name string) string {
	return "/" + filepath.ToSlash(filepath.Join(anchorRel, name))
}

// WithExcludeLines returns content with each of lines appended that it does not already hold.
// A line is held when some line of content equals it once trimmed.
// Appended lines keep their order, content lacking a final newline gets one first, and no line is removed.
// With nothing to append it returns content unchanged.
func WithExcludeLines(content string, lines []string) string {
	present := make(map[string]bool)
	for _, line := range strings.Split(content, "\n") {
		present[strings.TrimSpace(line)] = true
	}
	for _, line := range lines {
		if present[line] {
			continue
		}
		if content != "" && !strings.HasSuffix(content, "\n") {
			content += "\n"
		}
		content += line + "\n"
		present[line] = true
	}
	return content
}

// WithoutExcludeLines returns content without the lines that trim to a key of strip.
// The remaining lines keep their order and spacing.
func WithoutExcludeLines(content string, strip map[string]bool) string {
	lines := strings.Split(content, "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		if strip[strings.TrimSpace(line)] {
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n")
}

// ExcludeLinesToStrip returns the exclude lines an unwire of names at anchorRel may remove.
// sameAnchor holds the names whose line another worktree still needs at the same anchored path.
// Their lines stay, because the exclude file is shared by every worktree of the repository.
func ExcludeLinesToStrip(anchorRel string, names []string, sameAnchor map[string]bool) map[string]bool {
	strip := make(map[string]bool)
	for _, name := range names {
		if !sameAnchor[name] {
			strip[ExcludePattern(anchorRel, name)] = true
		}
	}
	return strip
}

// WarpExcludeLines returns one root-anchored exclude line per path, each path taken under the anchor subpath anchorRel.
// The lines are anchored because a slash-free pattern matches at every depth.
func WarpExcludeLines(anchorRel string, paths []string) []string {
	anchorPrefix := filepath.ToSlash(anchorRel)
	lines := make([]string, 0, len(paths))
	for _, listed := range paths {
		lines = append(lines, "/"+path.Join(anchorPrefix, listed))
	}
	return lines
}

// AnchoredDirExclude names the real directory dirName at the anchor subpath anchorRel for an exclude file.
// It returns the directory's repository-relative path relDir and the entry that ignores that one directory.
// The entry carries a trailing slash, since the directory is a real one and not a link.
func AnchoredDirExclude(anchorRel, dirName string) (relDir, entry string) {
	relDir = dirName
	if slashed := filepath.ToSlash(anchorRel); slashed != "." && slashed != "" {
		relDir = slashed + "/" + dirName
	}
	return relDir, "/" + relDir + "/"
}
