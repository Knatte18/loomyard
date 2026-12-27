// target.go turns a path or glyph the caller spelled with an absolute path into its repository-relative spelling.

package quarrycli

import (
	"fmt"
	"os"
	"path/filepath"
)

// glyphSeparator parts a glyph's unit from its member.
const glyphSeparator = "#"

// repositoryPath returns path as a slash-separated path from repoRoot when it is absolute, and unchanged otherwise.
// The path need not exist, may reach repoRoot through a link, and keeps the links below repoRoot as spelled.
// An absolute path outside repoRoot is refused.
func repositoryPath(repoRoot, path string) (string, error) {
	if !filepath.IsAbs(path) {
		return path, nil
	}
	root, err := os.Stat(repoRoot)
	if err != nil {
		return "", err
	}

	cleaned := filepath.Clean(path)
	for dir := cleaned; ; dir = filepath.Dir(dir) {
		if info, err := os.Stat(dir); err == nil && os.SameFile(info, root) {
			relative, err := filepath.Rel(dir, cleaned)
			return filepath.ToSlash(relative), err
		}
		if dir == filepath.Dir(dir) {
			return "", fmt.Errorf("%s lies outside the repository %s; give a path inside it, relative to its root", path, repoRoot)
		}
	}
}

// repositoryGlyph returns glyph with an absolute path before its separator made relative to repoRoot,
// and any other glyph unchanged.
// An absolute path outside repoRoot is refused.
func repositoryGlyph(repoRoot, glyph string) (string, error) {
	unit, member, found := cutLast(glyph, glyphSeparator)
	relative, err := repositoryPath(repoRoot, unit)
	if err != nil || !found {
		return relative, err
	}
	return relative + glyphSeparator + member, nil
}

// repositoryGlyphs returns glyphs, in order, with every absolute path in them made relative to repoRoot.
// An absolute path outside repoRoot is refused.
func repositoryGlyphs(repoRoot string, glyphs []string) ([]string, error) {
	relative := make([]string, 0, len(glyphs))
	for _, glyph := range glyphs {
		converted, err := repositoryGlyph(repoRoot, glyph)
		if err != nil {
			return nil, err
		}
		relative = append(relative, converted)
	}
	return relative, nil
}
