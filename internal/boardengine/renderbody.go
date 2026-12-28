// renderbody.go shifts the headings of a project's body to sit under its board file's own heading.
// Only ATX headings outside fenced code blocks shift.

package boardengine

import (
	"strings"

	"github.com/Knatte18/loomyard/internal/codefence"
)

// bodyTopHeadingLevel is the level the shallowest heading of a project's body renders at in its board file.
// It sits one below the file's own heading.
const bodyTopHeadingLevel = 2

// shiftedBodyLines returns body, or a part of one, as lines of a board file, with trailing newlines dropped.
// Its ATX headings shift down together until the shallowest sits at the level top.
// The shift stops at `maxHeadingLevel`.
// A body whose headings already sit that deep keeps them.
// A line inside a fenced code block is never read as a heading.
func shiftedBodyLines(body string, top int) []string {
	lines := strings.Split(strings.TrimRight(body, "\r\n"), "\n")
	shallowest := maxHeadingLevel
	forEachBodyHeading(lines, func(_, level int, _ string) {
		shallowest = min(shallowest, level)
	})
	shift := max(0, top-shallowest)
	if shift == 0 {
		return lines
	}
	forEachBodyHeading(lines, func(index, level int, rest string) {
		lines[index] = strings.Repeat("#", min(level+shift, maxHeadingLevel)) + rest
	})
	return lines
}

// forEachBodyHeading calls visit for every ATX heading line of lines outside a fenced code block.
// It passes the line's index, its level and the text after its hashes.
func forEachBodyHeading(lines []string, visit func(index, level int, rest string)) {
	fenced := codefence.Lines(lines)
	for index, line := range lines {
		if fenced[index] {
			continue
		}
		if level, rest := atxHeading(line); level > 0 {
			visit(index, level, rest)
		}
	}
}

// markdownMaxIndent is the deepest indent, in spaces, at which a heading still starts a line.
// A deeper line is an indented code block.
const markdownMaxIndent = 3

// atxHeading returns the level of line as an ATX heading and the text after its hashes,
// or level 0 when line is no heading.
func atxHeading(line string) (level int, rest string) {
	trimmed := strings.TrimLeft(line, " ")
	if len(line)-len(trimmed) > markdownMaxIndent {
		return 0, ""
	}
	rest = strings.TrimLeft(trimmed, "#")
	level = len(trimmed) - len(rest)
	if level == 0 || level > maxHeadingLevel || (rest != "" && rest[0] != ' ' && rest[0] != '\t') {
		return 0, ""
	}
	return level, rest
}
