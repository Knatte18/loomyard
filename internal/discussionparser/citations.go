// citations.go implements Citations, which extracts the inline code spans of a decision record without judging them.

package discussionparser

import (
	"strings"

	"github.com/Knatte18/loomyard/internal/codefence"
)

// Citation is one backticked inline code span of a decision record.
type Citation struct {
	// Token is the text between the span's two backticks, verbatim.
	Token string
	// Line is the 1-based line of the record holding the span.
	Line int
	// Marked reports whether the closing backtick is followed immediately by ` (new)` or ` (removed)`.
	Marked bool
}

// citationMarks are the suffixes after a closing backtick
// that mark a span as naming something the task creates or removes.
var citationMarks = []string{" (new)", " (removed)"}

// Citations returns every inline code span of the record in record order, without judging any of them.
// A span is the text between two backticks on one line; two backticks with nothing between them are no span.
// It skips the lines inside fenced code blocks.
// It skips the lines of each `### Added after Discussion` entry.
// It skips the bullet lines of the `## PATTERN changes` section that edit a background,
// and those that end in ` — added after Discussion (author, date)`.
// It skips every line of a `<!-- lym:carry-over … -->` block; an unclosed block runs to the end of the record.
// It skips every line of the `## Rulings` section below its heading.
// A heading line is read like any other line.
func Citations(record []byte) []Citation {
	lines := strings.Split(string(record), "\n")
	fenced := codefence.Lines(lines)

	skip := make([]bool, len(lines))
	for _, span := range addedDecisionSpans(lines, fenced) {
		for i := span.first; i <= span.last; i++ {
			skip[i] = true
		}
	}

	inCarryOver, inPatternChanges, inRulings := false, false, false
	for i, line := range lines {
		if fenced[i] {
			continue
		}
		trimmed := strings.TrimRight(line, " \t\r")
		if _, isOpen, ok := carryOverMarkers.marker(line); ok {
			inCarryOver = isOpen
			skip[i] = true
			continue
		}
		if inCarryOver {
			skip[i] = true
			continue
		}
		if strings.HasPrefix(trimmed, "## ") {
			inPatternChanges = trimmed == patternChangesHeading
			inRulings = trimmed == rulingsHeading
			continue
		}
		if inRulings {
			skip[i] = true
			continue
		}
		if inPatternChanges && strings.HasPrefix(trimmed, "- ") {
			change, problem := parsePatternBullet(trimmed)
			// A background bullet quotes the text word for word, a stale name it replaces included.
			editsBackground := problem == "" && change.Action == PatternActionBackground
			skip[i] = editsBackground || patternBulletSuffix.MatchString(trimmed)
		}
	}

	var citations []Citation
	for i, line := range lines {
		if fenced[i] || skip[i] {
			continue
		}
		citations = append(citations, lineCitations(line, i+1)...)
	}
	return citations
}

// lineCitations returns the inline code spans of one line.
func lineCitations(line string, number int) []Citation {
	var citations []Citation
	for from := 0; from < len(line); {
		open := strings.IndexByte(line[from:], '`')
		if open < 0 {
			break
		}
		open += from
		length := strings.IndexByte(line[open+1:], '`')
		if length < 0 {
			break
		}
		closing := open + 1 + length
		from = closing + 1
		if length == 0 {
			continue
		}
		marked := false
		for _, mark := range citationMarks {
			if strings.HasPrefix(line[closing+1:], mark) {
				marked = true
			}
		}
		citations = append(citations, Citation{Token: line[open+1 : closing], Line: number, Marked: marked})
	}
	return citations
}
