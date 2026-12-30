// literals.go tells whether a rewrite left the string literals of its files as they were.

package sourceformat

import (
	"bytes"
	"path"
	"path/filepath"
	"slices"
)

// keepsLiterals reports whether each file of the rewrite, as it stands in the worktree, holds the strings it held before.
// A file of a language that reads every line break in a string alike always does.
// In any other language a file does not when its bytes before the rewrite are unknown.
func (r Rewrite) keepsLiterals() bool {
	for _, file := range r.Files {
		row, _ := r.Languages.RowOfSourceExtension(path.Ext(file))
		literals := formatters[row.Plan.Formatter].literals
		if literals == nil {
			continue
		}
		before, held := r.Before[file]
		after, ok := readRegular(filepath.Join(r.Root, filepath.FromSlash(file)))
		if !held || !ok || isWideText(before) || isWideText(after) || !slices.Equal(literals(before), literals(after)) {
			return false
		}
	}
	return true
}

// isWideText reports whether source is text in an encoding of more than one byte per ASCII character, such as UTF-16.
func isWideText(source []byte) bool {
	return bytes.IndexByte(source, 0) >= 0
}
