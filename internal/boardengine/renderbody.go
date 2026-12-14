// renderbody.go shifts the headings of a project's body to sit under its board file's own heading.
// It reads the body's markdown for ATX headings outside fenced code blocks.

package boardengine

import "strings"

// bodyTopHeadingLevel is the level the shallowest heading of a project's body renders at in its board file.
// It sits one below the file's own heading.
const bodyTopHeadingLevel = 2

// projectBodyLines is a project's body as lines of its board file, trailing newlines dropped.
// Its ATX headings shift down together until the shallowest sits at `bodyTopHeadingLevel`.
// The shift stops at `maxHeadingLevel`, so the body never adds a heading beside the file's own.
// A body whose headings already sit that deep keeps them.
// A line inside a fenced code block is never read as a heading.
func projectBodyLines(body string) []string {
	lines := strings.Split(strings.TrimRight(body, "\r\n"), "\n")
	shallowest := maxHeadingLevel
	forEachBodyHeading(lines, func(_, level int, _ string) {
		shallowest = min(shallowest, level)
	})
	shift := max(0, bodyTopHeadingLevel-shallowest)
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
	openFence := ""
	for index, line := range lines {
		outside := openFence == ""
		openFence = openFenceAfter(openFence, line)
		if !outside || openFence != "" {
			continue
		}
		if level, rest := atxHeading(line); level > 0 {
			visit(index, level, rest)
		}
	}
}

// openFenceAfter returns the fence that stands open after line, given the one open before it, "" for none.
func openFenceAfter(openFence, line string) string {
	fence, info := codeFence(line)
	if openFence == "" {
		return fence
	}
	// A closing fence repeats the opening character at least as many times and carries no info string.
	if fence != "" && fence[0] == openFence[0] && len(fence) >= len(openFence) && strings.TrimSpace(info) == "" {
		return ""
	}
	return openFence
}

// markdownMaxIndent is the deepest indent, in spaces, at which a heading or code fence still starts a line.
// A deeper line is an indented code block.
const markdownMaxIndent = 3

// codeFence reports the run of three or more backticks or tildes that opens line as a code fence.
// It also returns the text after the run, and both results are empty when line is no fence.
func codeFence(line string) (fence, info string) {
	trimmed := strings.TrimLeft(line, " ")
	if len(line)-len(trimmed) > markdownMaxIndent || trimmed == "" || (trimmed[0] != '`' && trimmed[0] != '~') {
		return "", ""
	}
	info = strings.TrimLeft(trimmed, trimmed[:1])
	fence = trimmed[:len(trimmed)-len(info)]
	if len(fence) < 3 || (fence[0] == '`' && strings.Contains(info, "`")) {
		return "", ""
	}
	return fence, info
}

// atxHeading is the level of line as an ATX heading and the text after its hashes, or level 0 when line is no heading.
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
