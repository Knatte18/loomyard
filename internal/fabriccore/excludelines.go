// excludelines.go holds the rules of the lines fabric writes to and strips from a repository's `info/exclude`.

package fabriccore

import (
	"path"
	"path/filepath"
	"strings"
)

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
// sameAnchor holds the names another worktree still links at the same anchored path.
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
