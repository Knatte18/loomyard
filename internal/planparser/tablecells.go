// tablecells.go reads the card numbers that the cells of a markdown table hold with no `card` word before them.

package planparser

import (
	"regexp"
	"strings"

	"github.com/Knatte18/loomyard/internal/lazyregexp"
)

var (
	// tableDelimiterRe matches the row of dashes below a table's header row.
	tableDelimiterRe = lazyregexp.New(`^\s*\|?\s*:?-+:?\s*(?:\|\s*:?-+:?\s*)*\|?\s*$`)
	// cardColumnRe matches the header of a column whose cells hold card numbers.
	cardColumnRe = lazyregexp.New("(?i)^[\\s*_`]*cards?[\\s*_`]*$")
	// cardWordRe matches a header that speaks of cards at all, such as `Tests per card`.
	cardWordRe = lazyregexp.New(`(?i)\bcards?\b`)
	// cellNumberListRe matches a cell that holds one number list and nothing else but emphasis, and captures the list.
	cellNumberListRe = lazyregexp.New("^[\\s*_`]*(" + numberListPattern + ")[\\s*_`]*$")
	// bareNumberRe matches a number that is no part of a longer word.
	bareNumberRe = lazyregexp.New(`\b\d+\b`)
	// blockquoteMarkerRe matches the blockquote markers opening a line, with their spaces.
	blockquoteMarkerRe = lazyregexp.New(`^[ \t]*(?:>[ \t]*)+`)
	// blockMarkerRe matches the blockquote markers and the list marker opening a line, with their spaces.
	blockMarkerRe = lazyregexp.New(`^[ \t]*(?:>[ \t]*)*(?:(?:[-*+]|\d+[.)])[ \t]+)?`)
)

// blankPrefix returns line with what prefix matches at its start replaced by as many spaces.
func blankPrefix(line string, prefix *regexp.Regexp) string {
	length := len(prefix.FindString(line))
	return strings.Repeat(" ", length) + line[length:]
}

// tableCell is one body cell of a markdown table: its byte span in its line, and the header text of its column.
type tableCell struct {
	start, end int
	header     string
}

// tableCells returns the body cells of every markdown table in lines, keyed by the index of their line.
// A table may stand in a blockquote or a list item.
func tableCells(source []string) map[int][]tableCell {
	lines := make([]string, len(source))
	for i, line := range source {
		lines[i] = blankPrefix(line, blockquoteMarkerRe())
	}
	cells := map[int][]tableCell{}
	for i := 0; i+1 < len(lines); i++ {
		delimiter := lines[i+1]
		if !strings.Contains(lines[i], "|") || !strings.Contains(delimiter, "|") || !tableDelimiterRe().MatchString(delimiter) {
			continue
		}
		// Only a header row opens with a list marker; a `-` opening a later row is a cell.
		headerLine := blankPrefix(lines[i], blockMarkerRe())
		headers := cellSpans(headerLine)
		for i += 2; i < len(lines) && strings.Contains(lines[i], "|"); i++ {
			for column, span := range cellSpans(lines[i]) {
				if column < len(headers) {
					header := headerLine[headers[column][0]:headers[column][1]]
					cells[i] = append(cells[i], tableCell{start: span[0], end: span[1], header: header})
				}
			}
		}
	}
	return cells
}

// cellSpans returns the byte span of each cell of a table row, without the pipes.
// An escaped pipe is part of its cell.
func cellSpans(row string) [][2]int {
	start := len(row) - len(strings.TrimLeft(row, " \t"))
	if strings.HasPrefix(row[start:], "|") {
		start++
	}
	var spans [][2]int
	for i := start; i < len(row); i++ {
		switch row[i] {
		case '\\':
			i++
		case '|':
			spans = append(spans, [2]int{start, i})
			start = i + 1
		}
	}
	if strings.TrimSpace(row[start:]) != "" {
		spans = append(spans, [2]int{start, len(row)})
	}
	return spans
}

// cellReferences returns the byte span of each number list that is a whole cell of a card column.
// masked is the row with its card ids blanked, and cells are its cells.
// unclear reports whether another cell holds a number edit changes that may name a card.
// Such a number stands beside other text in a card column or under a header that speaks of cards.
// It may also stand in a cell of numbers alone under any header.
// In one part's text, unclear is also set for a mixed cell of a card column that may name a card outside the part.
func cellReferences(masked string, cells []tableCell, edit referenceEdit) (spans [][]int, unclear bool) {
	for _, cell := range cells {
		text := masked[cell.start:cell.end]
		list := cellNumberListRe().FindStringSubmatchIndex(text)
		if list != nil && cardColumnRe().MatchString(cell.header) {
			spans = append(spans, []int{cell.start + list[2], cell.start + list[3]})
			continue
		}
		if list != nil || cardWordRe().MatchString(cell.header) {
			// An underscore of emphasis would otherwise join its number into a word.
			rest := strings.ReplaceAll(cardMentionRe().ReplaceAllString(text, ""), "_", " ")
			unclear = unclear || edit.changesNumberIn(rest) || cardColumnRe().MatchString(cell.header) && edit.mayLeavePart(rest, 0, len(rest))
		}
	}
	return spans, unclear
}
