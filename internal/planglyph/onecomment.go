// onecomment.go tells whether lines of a source file belong to the same comment.

package planglyph

import (
	"path"
	"strings"

	"github.com/Knatte18/quarry/glyph"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/linemove"
)

// InOneComment reports whether the lines first to last of source belong to one comment, with no code after its opening.
// A block comment may open after code on its line, and that line is then one of the comment's lines.
// Such an opening counts only when it starts the line or follows white space, "{", "(", ";" or ",".
// The code before it must hold no quote character and no line comment.
// Line comments on consecutive lines are one comment, and a blank line between them parts them.
// Lines count from 1, and first is never after last.
// file is source's path, whose extension picks the language among languages.
// It is false for a file of a language with no glyph alphabet.
func InOneComment(languages langtable.Table, file string, source []byte, first, last int) bool {
	row, ok := languages.RowOfSourceExtension(path.Ext(file))
	if !ok || row.Plan.GlyphAlphabet == "" {
		return false
	}
	skip := codeOf(glyph.Language(row.Plan.GlyphAlphabet)).skipComments

	lines := strings.SplitAfter(strings.TrimPrefix(string(source), linemove.ByteOrderMark), "\n")[:last]
	text := strings.Join(lines, "")
	start := len(strings.Join(lines[:first], ""))
	// A block comment may open on any line above first.
	for line := first - 1; line >= 0; line-- {
		start -= len(lines[line])
		if isOneComment(text[start:], skip) {
			return true
		}
		if at, ok := blockOpeningAfterCode(lines[line]); ok && isOneComment(text[start+at:], skip) {
			return true
		}
	}
	return false
}

// blockOpeningAfterCode returns the offset in line of a block comment that opens there and does not close on it.
// It reports false for a line with none, and for one with a quote or a line comment before the opening.
// It reports false too when the byte before the opening is not white space, "{", "(", ";" or ",".
func blockOpeningAfterCode(line string) (int, bool) {
	at := strings.LastIndex(line, "/*")
	if at < 0 {
		return 0, false
	}
	before, after := line[:at], line[at+len("/*"):]
	// A "/*" that follows any other byte may be part of a regular expression, such as /\/*$/.
	if before != "" && strings.IndexByte(" \t{(;,", before[len(before)-1]) < 0 {
		return 0, false
	}
	if strings.ContainsAny(before, "\"'`") || strings.Contains(before, "//") || strings.Contains(after, "*/") {
		return 0, false
	}
	return at, true
}

// isOneComment reports whether text holds one comment and no code.
// text starts at the start of a line or at a comment's opening.
// The comment may run on past the end of text.
// skip returns the offset of the first byte at or after at that is neither white space nor in a comment.
func isOneComment(text string, skip func(source string, at int) int) bool {
	if skip(text, 0) < len(text) {
		return false
	}
	at := 0
	for line := range strings.SplitAfterSeq(text, "\n") {
		// Code put on a blank line is skipped only when a block comment is open there.
		if line != "" && strings.TrimSpace(line) == "" && skip(text[:at]+"x", 0) == at {
			return false
		}
		at += len(line)
	}
	return true
}
