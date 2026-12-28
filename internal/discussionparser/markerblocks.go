// markerblocks.go reads the blocks that a pair of marker lines delimits in one section of a decision record.
// Carry-over entries and rulings are the two kinds.

package discussionparser

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/Knatte18/loomyard/internal/codefence"
)

// markerEnd closes every marker line.
const markerEnd = " -->"

// markerKind is one kind of marker-delimited block: the section that holds it, its marker lines and its words in errors.
type markerKind struct {
	// heading is the H2 heading of the section that holds the blocks.
	heading                 string
	openPrefix, closePrefix string
	// noun names the kind, block one block of it, and other a second block named beside the first.
	noun, block, other string
	// idNoun names what a marker line identifies its block by.
	idNoun string
	// changeCheck is the check name of a finding on a block that another version of the record holds differently.
	changeCheck string
}

// The kinds of marker-delimited block a decision record holds.
var (
	carryOverMarkers = markerKind{
		heading:    openRisksHeading,
		openPrefix: "<!-- lym:carry-over ", closePrefix: "<!-- /lym:carry-over ",
		noun: "carry-over", block: "carry-over entry", other: "entry", idNoun: "carry-over segment",
		changeCheck: checkCarryOverChanged,
	}
	rulingMarkers = markerKind{
		heading:    rulingsHeading,
		openPrefix: "<!-- lym:ruling ", closePrefix: "<!-- /lym:ruling ",
		noun: "ruling", block: "ruling", other: "ruling", idNoun: "ruling id",
		changeCheck: checkRulingChanged,
	}
)

// markerBlock is one well-formed block: its id and the indexes of its opening and closing marker lines.
type markerBlock struct {
	id          string
	open, close int
}

// openLine returns the marker line that opens the block with the given id.
func (k markerKind) openLine(id string) string { return k.openPrefix + id + markerEnd }

// closeLine returns the marker line that closes the block with the given id.
func (k markerKind) closeLine(id string) string { return k.closePrefix + id + markerEnd }

// validateID returns nil when id is a non-empty run of ASCII letters, digits and hyphens.
func (k markerKind) validateID(id string) error {
	if id == "" {
		return errors.New(k.idNoun + " is empty")
	}
	for _, r := range id {
		if !isSegmentRune(r) {
			return fmt.Errorf("%s %q holds a character other than a letter, digit or hyphen", k.idNoun, id)
		}
	}
	return nil
}

// marker reports whether line is a marker line, and returns its id and whether it opens the block.
func (k markerKind) marker(line string) (id string, isOpen, ok bool) {
	rest, ok := strings.CutSuffix(strings.TrimRight(line, " \t\r"), markerEnd)
	if !ok {
		return "", false, false
	}
	id, isOpen = strings.CutPrefix(rest, k.openPrefix)
	if !isOpen {
		if id, ok = strings.CutPrefix(rest, k.closePrefix); !ok {
			return "", false, false
		}
	}
	if k.validateID(id) != nil {
		return "", false, false
	}
	return id, isOpen, true
}

// scan returns the blocks of lines[first:end], in order.
// Marker text on a fenced line is ordinary prose.
func (k markerKind) scan(lines []string, fenced []bool, first, end int) ([]markerBlock, error) {
	var blocks []markerBlock
	openID, openedAt := "", -1
	for i := first; i < end; i++ {
		if fenced[i] {
			continue
		}
		id, isOpen, ok := k.marker(lines[i])
		switch {
		case !ok:
		case isOpen && openedAt >= 0:
			return nil, fmt.Errorf("%s %q opens at line %d inside the %s %q opened at line %d", k.block, id, i+1, k.other, openID, openedAt+1)
		case isOpen:
			if _, twice := findMarkerBlock(blocks, id); twice {
				return nil, fmt.Errorf("%s %q appears twice; second opening at line %d", k.block, id, i+1)
			}
			openID, openedAt = id, i
		case openedAt < 0:
			return nil, fmt.Errorf("%s closing line %d for %q has no opening line", k.noun, i+1, id)
		case id != openID:
			return nil, fmt.Errorf("%s closing line %d names %q but the open %s is %q", k.noun, i+1, id, k.other, openID)
		default:
			blocks = append(blocks, markerBlock{id: id, open: openedAt, close: i})
			openedAt = -1
		}
	}
	if openedAt >= 0 {
		return nil, fmt.Errorf("%s %q opened at line %d has no closing line", k.block, openID, openedAt+1)
	}
	return blocks, nil
}

// blocksOf returns the blocks of the kind's section in lines, a whole record, in order.
// A record without the section holds none.
func (k markerKind) blocksOf(lines []string) ([]markerBlock, error) {
	fenced := codefence.Lines(lines)
	first, end := sectionBounds(lines, fenced, k.heading)
	return k.scan(lines, fenced, first, end)
}

// drop marks every block of the kind's section, and the blank line above it, in dropped.
// When the markers are malformed, nothing is marked.
func (k markerKind) drop(lines []string, dropped []bool) {
	blocks, err := k.blocksOf(lines)
	if err != nil {
		return
	}
	for _, block := range blocks {
		for i := block.open; i <= block.close; i++ {
			dropped[i] = true
		}
		dropBlankAbove(lines, dropped, block.open)
	}
}

// blockChange is one block that differs between two versions of a record.
// what is dropped, changed or added, as the later version did it.
type blockChange struct{ id, what string }

// changes returns the blocks of the kind that next drops or changes, in current's order, then those it adds in its own.
// Blocks are compared byte for byte, marker lines included.
// When the markers of either record are malformed, it returns one finding per such record and no change.
func (k markerKind) changes(current, next []byte) ([]blockChange, []Finding) {
	currentIDs, currentTexts, currentErr := k.texts(current)
	nextIDs, nextTexts, nextErr := k.texts(next)
	var malformed []Finding
	for _, side := range []struct {
		owner string
		err   error
	}{{"the current record's", currentErr}, {"the file's", nextErr}} {
		if side.err != nil {
			malformed = append(malformed, Finding{Check: k.changeCheck,
				Detail: fmt.Sprintf("%s %s blocks are malformed: %v", side.owner, k.noun, side.err)})
		}
	}
	if len(malformed) > 0 {
		return nil, malformed
	}

	var changes []blockChange
	for _, id := range currentIDs {
		nextText, held := nextTexts[id]
		switch {
		case !held:
			changes = append(changes, blockChange{id, "dropped"})
		case nextText != currentTexts[id]:
			changes = append(changes, blockChange{id, "changed"})
		}
	}
	for _, id := range nextIDs {
		if _, held := currentTexts[id]; !held {
			changes = append(changes, blockChange{id, "added"})
		}
	}
	return changes, nil
}

// texts returns the ids of record's blocks in order and the text of each, marker lines included, keyed by id.
func (k markerKind) texts(record []byte) ([]string, map[string]string, error) {
	lines := strings.Split(string(record), "\n")
	blocks, err := k.blocksOf(lines)
	if err != nil {
		return nil, nil, err
	}
	var ids []string
	texts := make(map[string]string, len(blocks))
	for _, block := range blocks {
		ids = append(ids, block.id)
		texts[block.id] = strings.Join(lines[block.open:block.close+1], "\n")
	}
	return ids, texts, nil
}

// findMarkerBlock returns the block with the given id, and whether blocks holds one.
func findMarkerBlock(blocks []markerBlock, id string) (markerBlock, bool) {
	index := slices.IndexFunc(blocks, func(b markerBlock) bool { return b.id == id })
	if index < 0 {
		return markerBlock{}, false
	}
	return blocks[index], true
}

// isSegmentRune reports whether r is an ASCII letter, an ASCII digit or a hyphen.
func isSegmentRune(r rune) bool {
	return r == '-' || (r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r)))
}
