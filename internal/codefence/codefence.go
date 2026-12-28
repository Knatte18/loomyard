// Package codefence finds the fenced code blocks of a markdown text,
// so a parser can leave the headings, labels and markers of a quoted example alone.
// Blocks returns each block with the lines of its two fences.
// Lines marks each line of a text that belongs to a block, and Unclosed finds a block that is never closed.
// It imports the standard library only.
package codefence

import "strings"

// Block is one fenced code block of a text, as line indexes.
type Block struct {
	// Open is the line of the opening fence.
	Open int
	// Close is the line of the closing fence, or the number of lines when the block is never closed.
	Close int
	// Fence is the opening fence's run of backticks or tildes, which also closes the block.
	Fence string
}

// Blocks returns the fenced code blocks of lines, in order.
// A line may carry its line ending.
// A fence opens on a line of at most three leading spaces and a run of at least three backticks or tildes.
// A backtick fence whose info string holds a backtick opens none.
// A closing fence has at most three leading spaces and only spaces or tabs after its run.
// Its run is of the opening character and at least as long as the opening run.
// An unclosed fence runs to the end of the lines.
// A line indented four or more spaces neither opens nor closes a fence.
// A fence inside a list item or blockquote is not recognized.
func Blocks(lines []string) []Block {
	var blocks []Block
	inside := false
	for i, line := range lines {
		run, rest := fenceRun(strings.TrimRight(line, "\r\n"))
		if !inside {
			if len(run) >= 3 && !(run[0] == '`' && strings.Contains(rest, "`")) {
				blocks = append(blocks, Block{Open: i, Close: len(lines), Fence: run})
				inside = true
			}
			continue
		}
		current := &blocks[len(blocks)-1]
		if strings.HasPrefix(run, current.Fence) && strings.Trim(rest, " \t") == "" {
			current.Close = i
			inside = false
		}
	}
	return blocks
}

// Lines reports for each line whether it is a fence line or lies inside a fenced code block.
// A heading or marker on such a line is ordinary text.
// What opens and closes a fence is as for Blocks.
func Lines(lines []string) []bool {
	fenced := make([]bool, len(lines))
	for _, block := range Blocks(lines) {
		for i := block.Open; i <= block.Close && i < len(lines); i++ {
			fenced[i] = true
		}
	}
	return fenced
}

// Unclosed returns the index of the line that opens a fence the lines never close, or -1 when every fence is closed.
// What opens and closes a fence is as for Blocks.
func Unclosed(lines []string) int {
	blocks := Blocks(lines)
	if len(blocks) == 0 || blocks[len(blocks)-1].Close < len(lines) {
		return -1
	}
	return blocks[len(blocks)-1].Open
}

// fenceRun splits line into its leading run of one fence character and the text after the run.
// Both are empty when the line is indented four or more spaces.
// They are empty too when the text after the indent starts with neither a backtick nor a tilde.
func fenceRun(line string) (run, rest string) {
	trimmed := strings.TrimLeft(line, " ")
	if len(line)-len(trimmed) > 3 || trimmed == "" || (trimmed[0] != '`' && trimmed[0] != '~') {
		return "", ""
	}
	rest = strings.TrimLeft(trimmed, trimmed[:1])
	return trimmed[:len(trimmed)-len(rest)], rest
}
