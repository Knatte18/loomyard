// identity.go implements IdentityText, the decision record's identity under re-entry.
// It strips the carry-over blocks, added-decision entries and ruling blocks that a record gains after its Discussion.
// Only the reviewed text decides whether the record changed.

package discussionparser

import (
	"strings"

	"github.com/Knatte18/loomyard/internal/codefence"
)

// IdentityText returns record without what the record gains after its Discussion.
// It drops every `<!-- lym:carry-over … -->` block of the `## Open risks` section, marker lines included.
// It drops every `### Added after Discussion (…)` entry of the `## Decisions` section.
// It drops every `<!-- lym:ruling … -->` block of the `## Rulings` section.
// Each removal also takes the blank line above the block,
// so a record with such blocks and the same record without them give equal text.
// A `## Rulings` section left with no block loses its heading and the blank line above it too.
// Every other byte stays, so an edit anywhere else changes the text.
// Nothing is removed from a section that is missing, or whose marker set is malformed.
// It is a pure function of record.
func IdentityText(record []byte) []byte {
	lines := strings.Split(string(record), "\n")
	fenced := codefence.Lines(lines)
	drop := make([]bool, len(lines))
	dropCarryOverBlocks(lines, drop)
	dropAddedDecisionEntries(lines, fenced, drop)
	dropRulingBlocks(lines, fenced, drop)

	kept := make([]string, 0, len(lines))
	for i, line := range lines {
		if !drop[i] {
			kept = append(kept, line)
		}
	}
	return []byte(strings.Join(kept, "\n"))
}

// dropCarryOverBlocks marks every well-formed carry-over block of the `## Open risks` section, and the blank line above it, in drop.
func dropCarryOverBlocks(lines []string, drop []bool) {
	section, err := locateOpenRisks(lines)
	if err != nil {
		return
	}
	pairs, err := scanCarryOverPairs(lines, section)
	if err != nil {
		return
	}
	for _, pair := range pairs {
		for i := pair.open; i <= pair.close; i++ {
			drop[i] = true
		}
		dropBlankAbove(lines, drop, pair.open, section.head)
	}
}

// dropAddedDecisionEntries marks every added-decision entry of the `## Decisions` section, and the blank line above it, in drop.
func dropAddedDecisionEntries(lines []string, fenced, drop []bool) {
	head, spans := addedDecisionSpans(lines, fenced)
	for _, span := range spans {
		for j := span.first; j <= span.last; j++ {
			drop[j] = true
		}
		dropBlankAbove(lines, drop, span.first, head)
	}
}

// lineSpan is an inclusive range of line indexes.
type lineSpan struct {
	first, last int
}

// addedDecisionSpans returns the line index of the `## Decisions` heading, or -1 when the record has none.
// It also returns the span of every added-decision entry of that section, in order.
// An entry runs from its heading to its last non-blank line before the next heading of any level.
func addedDecisionSpans(lines []string, fenced []bool) (head int, spans []lineSpan) {
	head, end := -1, len(lines)
	for i, line := range lines {
		if fenced[i] {
			continue
		}
		trimmed := strings.TrimRight(line, " \t\r")
		if head < 0 {
			if trimmed == decisionsHeading {
				head = i
			}
			continue
		}
		if strings.HasPrefix(trimmed, "## ") {
			end = i
			break
		}
	}
	if head < 0 {
		return head, nil
	}

	for i := head + 1; i < end; i++ {
		if fenced[i] || !isAddedDecisionHeading(lines[i]) {
			continue
		}
		next := i + 1
		for next < end && (fenced[next] || !isHeadingLine(lines[next])) {
			next++
		}
		last := next - 1
		for last > i && strings.TrimSpace(lines[last]) == "" {
			last--
		}
		spans = append(spans, lineSpan{first: i, last: last})
		i = last
	}
	return head, spans
}

// dropBlankAbove marks the line above first in drop when it is blank and below the section's heading line.
func dropBlankAbove(lines []string, drop []bool, first, head int) {
	if first-1 > head && strings.TrimSpace(lines[first-1]) == "" {
		drop[first-1] = true
	}
}

// isAddedDecisionHeading reports whether line is a well-formed `### Added after Discussion (<by>, <date>): <title>` heading.
func isAddedDecisionHeading(line string) bool {
	rest, ok := strings.CutPrefix(strings.TrimRight(line, " \t\r"), addedDecisionHeadingPrefix)
	if !ok {
		return false
	}
	_, ok = parseAddedDecisionHeading(rest)
	return ok
}

// isHeadingLine reports whether line is a markdown ATX heading: one to six `#` and a space.
func isHeadingLine(line string) bool {
	hashes := len(line) - len(strings.TrimLeft(line, "#"))
	return hashes >= 1 && hashes <= 6 && strings.HasPrefix(line[hashes:], " ")
}
