// Package codefence finds the fenced code blocks of a markdown text,
// so a parser can leave the headings, labels and markers of a quoted example alone.
// Lines marks each line of a text that belongs to such a block, and Unclosed finds a block that is never closed.
// It imports the standard library only.
package codefence

import "strings"

// Lines reports for each line whether it is a fence line or lies inside a fenced code block.
// A heading or marker on such a line is ordinary text.
// A fence opens on a line of at most three leading spaces and a run of at least three backticks or tildes.
// A backtick fence whose info string holds a backtick opens none.
// A closing fence has at most three leading spaces and only spaces or tabs after its run.
// Its run is of the opening character and at least as long as the opening run.
// An unclosed fence runs to the end of the lines.
// A line indented four or more spaces neither opens nor closes a fence.
// A fence inside a list item or blockquote is not recognized.
func Lines(lines []string) []bool {
	fenced, _ := scan(lines)
	return fenced
}

// Unclosed returns the index of the line that opens a fence the lines never close, or -1 when every fence is closed.
// What opens and closes a fence is as for Lines.
func Unclosed(lines []string) int {
	_, openedAt := scan(lines)
	return openedAt
}

// scan returns the marks Lines reports and the index Unclosed returns.
func scan(lines []string) (fenced []bool, openedAt int) {
	fenced = make([]bool, len(lines))
	openedAt = -1
	var openChar byte
	openRun := 0
	for i, line := range lines {
		line = strings.TrimRight(line, "\r")
		char, run, rest := fenceRun(line)
		if openRun == 0 {
			if run >= 3 && !(char == '`' && strings.Contains(rest, "`")) {
				openChar, openRun = char, run
				openedAt = i
				fenced[i] = true
			}
			continue
		}
		fenced[i] = true
		if char == openChar && run >= openRun && strings.Trim(rest, " \t") == "" {
			openRun = 0
			openedAt = -1
		}
	}
	return fenced, openedAt
}

// fenceRun splits line into the fence character, the length of its leading run and the text after the run.
// It returns a zero run when the line is indented four or more spaces.
// It also returns a zero run when, after at most three spaces, the line does not start with a backtick or tilde.
func fenceRun(line string) (char byte, run int, rest string) {
	indent := 0
	for indent < len(line) && line[indent] == ' ' {
		indent++
	}
	if indent > 3 || indent == len(line) || (line[indent] != '`' && line[indent] != '~') {
		return 0, 0, ""
	}
	char = line[indent]
	end := indent
	for end < len(line) && line[end] == char {
		end++
	}
	return char, end - indent, line[end:]
}
