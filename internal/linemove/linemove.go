// linemove.go implements Between and Within, the two moves of a line span.

package linemove

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
)

// Span is a range of whole lines, 1-based and inclusive at both ends.
type Span struct {
	Start int
	End   int
}

// Append is the insertion line that places the block after the last line of its destination.
const Append = 0

// ByteOrderMark is the mark a UTF-8 text may open with, which belongs to the text and to none of its lines.
const ByteOrderMark = "\ufeff"

// Between moves span's lines out of source into destination and returns both new texts.
// The block goes before destination's line at, or after its last line when at is Append.
func Between(source []byte, span Span, destination []byte, at int) (newSource, newDestination []byte, err error) {
	sourceMark, sourceLines := splitLines(source)
	if err := checkSpan(span, len(sourceLines)); err != nil {
		return nil, nil, err
	}
	destinationMark, destinationLines := splitLines(destination)
	index, err := insertionIndex(at, len(destinationLines))
	if err != nil {
		return nil, nil, err
	}

	remaining, _ := cut(sourceLines, span)
	newDestinationLines := insert(destinationLines, index, blockOf(sourceLines, span), joins{})
	return joinLines(sourceMark, remaining), joinLines(destinationMark, newDestinationLines), nil
}

// Within returns content with span's lines moved before line at, or after content's last line when at is Append.
// oneComment reports whether the lines from first to last are all one comment.
// Line at and the lines oneComment is asked about count in content as given, before the move.
func Within(content []byte, span Span, at int, oneComment func(first, last int) bool) ([]byte, error) {
	mark, lines := splitLines(content)
	if err := checkSpan(span, len(lines)); err != nil {
		return nil, err
	}
	index, err := insertionIndex(at, len(lines))
	if err != nil {
		return nil, err
	}
	if index >= span.Start && index < span.End {
		return nil, fmt.Errorf("linemove: line %d lies inside the moved lines %d-%d", at, span.Start, span.End)
	}

	remaining, removed := cut(lines, span)
	shift := 0
	for _, line := range removed {
		if line < index {
			shift++
		}
	}
	joined := joinsOf(len(lines), span, index, removed, oneComment)
	return joinLines(mark, insert(remaining, index-shift, blockOf(lines, span), joined)), nil
}

// joins tells at which ends a moved block continues its new neighbour, so no blank line parts the two.
type joins struct {
	before, after bool
}

// joinsOf returns the ends at which span and its new neighbour were lines of one comment before the move.
// The text had count lines, the block goes before the one at the 0-based index, and removed are those the cut dropped.
func joinsOf(count int, span Span, index int, removed []int, oneComment func(first, last int) bool) joins {
	before, after := index-1, index
	for slices.Contains(removed, before) {
		before--
	}
	for slices.Contains(removed, after) {
		after++
	}
	return joins{
		before: before >= 0 && oneComment(min(before+1, span.Start), max(before+1, span.Start)),
		after:  after < count && oneComment(min(after+1, span.End), max(after+1, span.End)),
	}
}

// checkSpan returns an error unless span names lines of a text of count lines.
func checkSpan(span Span, count int) error {
	if span.Start < 1 || span.End < span.Start || span.End > count {
		return fmt.Errorf("linemove: lines %d-%d lie outside a text of %d lines", span.Start, span.End, count)
	}
	return nil
}

// insertionIndex returns the 0-based index of the line the block goes before in a text of count lines.
// at is the 1-based insertion line;
// Append, and the line one past the last, both give count.
func insertionIndex(at, count int) (int, error) {
	if at == Append {
		return count, nil
	}
	if at < 1 || at > count+1 {
		return 0, fmt.Errorf("linemove: line %d lies outside a text of %d lines; give a line from 1 to %d", at, count, count+1)
	}
	return at - 1, nil
}

// splitLines returns content's opening byte order mark and the lines after it, each with its own line break.
// The mark is empty when content has none.
// Joining the mark and the lines restores content.
func splitLines(content []byte) (mark string, lines []string) {
	text, marked := bytes.CutPrefix(content, []byte(ByteOrderMark))
	if marked {
		mark = ByteOrderMark
	}
	if len(text) == 0 {
		return mark, nil
	}
	lines = strings.SplitAfter(string(text), "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return mark, lines
}

// joinLines concatenates mark and lines back into one text.
func joinLines(mark string, lines []string) []byte {
	return []byte(mark + strings.Join(lines, ""))
}

// isBlank reports whether line holds nothing but white space.
func isBlank(line string) bool {
	return strings.TrimSpace(line) == ""
}

// withBreak returns line ending in a line break, adding lineBreak when it has none.
func withBreak(line, lineBreak string) string {
	if strings.HasSuffix(line, "\n") {
		return line
	}
	return line + lineBreak
}

// blockOf returns a copy of span's lines, its last line ending in a line break.
func blockOf(lines []string, span Span) []string {
	block := append([]string(nil), lines[span.Start-1:span.End]...)
	// Only a text's last line lacks a break, so the line before it shows the text's style.
	block[len(block)-1] = withBreak(block[len(block)-1], breakOf(lines[max(span.End-2, 0)]))
	return block
}

// cut returns lines without span's lines and the 0-based indexes of every line it dropped, in lines as given.
// The blank lines on both sides of the span close to one.
// They close to none when the cut would leave them at the start or the end of the text.
func cut(lines []string, span Span) (remaining []string, removed []int) {
	first, last := span.Start-1, span.End-1
	for line := first; line <= last; line++ {
		removed = append(removed, line)
	}

	before, after := first, last
	for before > 0 && isBlank(lines[before-1]) {
		before--
	}
	for after+1 < len(lines) && isBlank(lines[after+1]) {
		after++
	}
	var gap []int
	for line := before; line < first; line++ {
		gap = append(gap, line)
	}
	for line := last + 1; line <= after; line++ {
		gap = append(gap, line)
	}
	if before > 0 && after+1 < len(lines) && len(gap) > 0 {
		gap = gap[1:]
	}
	removed = append(removed, gap...)

	dropped := make(map[int]bool, len(removed))
	for _, line := range removed {
		dropped[line] = true
	}
	for index, line := range lines {
		if !dropped[index] {
			remaining = append(remaining, line)
		}
	}
	return remaining, removed
}

// breakOf returns the line break line ends in, so a blank line added beside it keeps the text's own break style.
func breakOf(line string) string {
	if strings.HasSuffix(line, "\r\n") {
		return "\r\n"
	}
	return "\n"
}

// insert returns lines with block placed before the line at index.
// A blank line sets the block off at each end that meets a line that is not blank, unless joined holds for that end.
func insert(lines []string, index int, block []string, joined joins) []string {
	result := append([]string(nil), lines[:index]...)
	if index > 0 {
		lineBreak := breakOf(block[0])
		if index > 1 {
			lineBreak = breakOf(result[index-2])
		}
		previous := withBreak(result[index-1], lineBreak)
		result[index-1] = previous
		if !isBlank(previous) && !joined.before {
			result = append(result, breakOf(previous))
		}
	}
	result = append(result, block...)
	if index < len(lines) && !isBlank(lines[index]) && !joined.after {
		result = append(result, breakOf(block[len(block)-1]))
	}
	return append(result, lines[index:]...)
}
