// rulings.go implements the decision record's `## Rulings` section:
// WriteRuling keeps one ruling's block there;
// RulingLines and RecordedRulings read every block back.

package discussionparser

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/codefence"
)

// rulingsHeading is the H2 heading of the section that holds ruling blocks, written last in the record.
const rulingsHeading = "## Rulings"

const (
	rulingOpenPrefix  = "<!-- lym:ruling "
	rulingClosePrefix = "<!-- /lym:ruling "
)

// Ruling is one call made on a run after its task's scope closed, such as a ruling on a review finding.
// A ruling records how the run went on and sets no scope.
type Ruling struct {
	// ID names the ruling's block and holds only letters, digits and hyphens.
	// Writing a ruling whose ID the record already holds rewrites that block.
	ID string
	// By names who ruled, such as arbiter or parent.
	By string
	// Date is the day of the ruling.
	Date time.Time
	// Finding is the id of the review finding the ruling settles; empty for a ruling on no finding.
	Finding string
	// Where names the review round the ruling closed;
	// empty when it closed none.
	Where string
	// Call is the ruling itself.
	Call string
	// FollowUp names the board note that carries the work the ruling leaves outside the run;
	// empty when it leaves none.
	FollowUp string
}

// rulingBlock is the line span of one well-formed ruling block, marker lines included.
type rulingBlock struct {
	id          string
	open, close int
}

// rulingsSection is the line range of the `## Rulings` section.
// head is its heading line, -1 when the record has none;
// end is the next H2 line, or the line count when there is none.
type rulingsSection struct {
	head, end int
}

// WriteRuling writes ruling's block into the `## Rulings` section of the decision record at decisionRecordPath.
// The block replaces any block with the same ID, or goes after the section's last non-blank line.
// A record without the section gets it, heading included, after its last non-blank line.
// Every line outside the written block stays byte-identical, except the blank lines and heading the write adds.
// Writing the same ruling again leaves the same bytes.
//
// The ID must be non-empty and hold only letters, digits and hyphens.
// By and Call must each hold text after trimming spaces.
// The record changes only when these hold and the section's markers are well formed.
// It takes no lock: the caller must hold the decision lock across the write and its commit.
// Errors name decisionRecordPath, and a missing record satisfies `errors.Is(err, os.ErrNotExist)`.
func WriteRuling(decisionRecordPath string, ruling Ruling) error {
	if err := writeRuling(decisionRecordPath, ruling); err != nil {
		return fmt.Errorf("%s: %w", decisionRecordPath, err)
	}
	return nil
}

// writeRuling writes ruling's block into the `## Rulings` section of the decision record at path.
// The block replaces any block with the same ID, or goes after the section's last non-blank line.
// A record without the section gets it, heading included, after its last non-blank line.
// Every line outside the written block stays byte-identical, except the blank lines and heading the write adds.
// Writing the same ruling again leaves the same bytes.
// The ID must be non-empty and hold only letters, digits and hyphens.
// By and Call must each hold text after trimming spaces.
// The record changes only when these hold and the section's markers are well formed.
func writeRuling(path string, ruling Ruling) error {
	if err := validateRulingID(ruling.ID); err != nil {
		return err
	}
	if strings.TrimSpace(ruling.By) == "" || strings.TrimSpace(ruling.Call) == "" {
		return fmt.Errorf("ruling %q needs both who ruled and the call", ruling.ID)
	}
	prior, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}

	lines := strings.Split(string(prior), "\n")
	fenced := codefence.Lines(lines)
	section := locateRulings(lines, fenced)
	blocks, err := scanRulingBlocks(lines, fenced, section)
	if err != nil {
		return err
	}
	rendered := renderRuling(ruling)
	var next []string
	switch index := slices.IndexFunc(blocks, func(b rulingBlock) bool { return b.id == ruling.ID }); {
	case index >= 0:
		next = slices.Concat(lines[:blocks[index].open], rendered, lines[blocks[index].close+1:])
	case section.head < 0:
		at := lastNonBlankBefore(lines, -1, len(lines))
		next = slices.Concat(lines[:at], []string{"", rulingsHeading, ""}, rendered, lines[at:])
	default:
		at := lastNonBlankBefore(lines, section.head, section.end)
		next = slices.Concat(lines[:at], []string{""}, rendered, lines[at:])
	}

	nextFenced := codefence.Lines(next)
	written, err := scanRulingBlocks(next, nextFenced, locateRulings(next, nextFenced))
	if err != nil {
		return fmt.Errorf("refusing to write: %w", err)
	}
	if slices.IndexFunc(written, func(b rulingBlock) bool { return b.id == ruling.ID }) < 0 {
		return fmt.Errorf("refusing to write: the splice left no block for ruling %q", ruling.ID)
	}
	return os.WriteFile(path, []byte(strings.Join(next, "\n")), info.Mode().Perm())
}

// RulingLines returns the text lines of every ruling block of record's `## Rulings` section in record order.
// The marker lines are left out.
// It returns none for a record with no such section or no block.
func RulingLines(record []byte) ([]string, error) {
	lines := strings.Split(string(record), "\n")
	fenced := codefence.Lines(lines)
	blocks, err := scanRulingBlocks(lines, fenced, locateRulings(lines, fenced))
	if err != nil {
		return nil, err
	}
	var text []string
	for _, block := range blocks {
		text = append(text, lines[block.open+1:block.close]...)
	}
	return text, nil
}

// RulingText returns the lines of ruling's block as a decision record holds them.
// The marker lines are left out,
// and the rest are joined by newlines.
func RulingText(ruling Ruling) string {
	lines := renderRuling(ruling)
	return strings.Join(lines[1:len(lines)-1], "\n")
}

// RecordedRulings returns the text of every ruling block of the decision record at recordPath, in record order.
// A block's text is its lines, marker lines left out, joined by newlines.
// An empty recordPath, a missing record and a record with no block give none and no error.
func RecordedRulings(recordPath string) ([]string, error) {
	if recordPath == "" {
		return nil, nil
	}
	data, err := os.ReadFile(recordPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	lines := strings.Split(string(data), "\n")
	fenced := codefence.Lines(lines)
	blocks, err := scanRulingBlocks(lines, fenced, locateRulings(lines, fenced))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", recordPath, err)
	}
	rulings := make([]string, len(blocks))
	for i, block := range blocks {
		rulings[i] = strings.Join(lines[block.open+1:block.close], "\n")
	}
	return rulings, nil
}

// validateRulingID returns nil for an ID that can be spelled inside a marker line.
func validateRulingID(id string) error {
	if id == "" {
		return errors.New("ruling id is empty")
	}
	for _, r := range id {
		if !isSegmentRune(r) {
			return fmt.Errorf("ruling id %q holds a character other than a letter, digit or hyphen", id)
		}
	}
	return nil
}

// renderRuling renders ruling as its marker-delimited lines.
func renderRuling(ruling Ruling) []string {
	header := fmt.Sprintf("- Ruled by %s on %s", sanitizeCarryOverField(strings.TrimSpace(ruling.By)), ruling.Date.Format(time.DateOnly))
	if finding := strings.TrimSpace(ruling.Finding); finding != "" {
		header += ", on finding " + sanitizeCarryOverField(finding)
	}
	if where := strings.TrimSpace(ruling.Where); where != "" {
		header += ", at " + sanitizeCarryOverField(where)
	}
	lines := []string{
		rulingOpenPrefix + ruling.ID + carryOverMarkerEnd,
		header + ": " + sanitizeCarryOverField(strings.TrimSpace(ruling.Call)),
	}
	if followUp := strings.TrimSpace(ruling.FollowUp); followUp != "" {
		lines = append(lines, "  Follow-up work outside the run, filed as the board note "+sanitizeCarryOverField(followUp)+".")
	}
	return append(lines, rulingClosePrefix+ruling.ID+carryOverMarkerEnd)
}

// locateRulings returns the line range of the `## Rulings` section;
// a heading inside a fenced block does not count.
func locateRulings(lines []string, fenced []bool) rulingsSection {
	section := rulingsSection{head: -1, end: len(lines)}
	for i, line := range lines {
		if fenced[i] {
			continue
		}
		trimmed := strings.TrimRight(line, " \t\r")
		if section.head < 0 {
			if trimmed == rulingsHeading {
				section.head = i
			}
			continue
		}
		if strings.HasPrefix(trimmed, "## ") {
			section.end = i
			break
		}
	}
	return section
}

// lastNonBlankBefore returns the index just after the last non-blank line strictly between head and end.
// It returns head+1 when every line there is blank.
func lastNonBlankBefore(lines []string, head, end int) int {
	for end-1 > head && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	return end
}

// rulingMarker reports whether line is a ruling marker line, and returns its ID and whether it opens the block.
func rulingMarker(line string) (id string, isOpen, ok bool) {
	trimmed := strings.TrimRight(line, " \t\r")
	prefix := rulingOpenPrefix
	isOpen = true
	if strings.HasPrefix(trimmed, rulingClosePrefix) {
		prefix = rulingClosePrefix
		isOpen = false
	}
	if !strings.HasPrefix(trimmed, prefix) || !strings.HasSuffix(trimmed, carryOverMarkerEnd) {
		return "", false, false
	}
	id = strings.TrimSuffix(strings.TrimPrefix(trimmed, prefix), carryOverMarkerEnd)
	if validateRulingID(id) != nil {
		return "", false, false
	}
	return id, isOpen, true
}

// scanRulingBlocks returns the section's ruling blocks in order.
// A record with no section holds none,
// and marker text inside a fence is ordinary prose.
func scanRulingBlocks(lines []string, fenced []bool, section rulingsSection) ([]rulingBlock, error) {
	if section.head < 0 {
		return nil, nil
	}
	var blocks []rulingBlock
	openID, openLine := "", -1
	for i := section.head + 1; i < section.end; i++ {
		if fenced[i] {
			continue
		}
		id, isOpen, ok := rulingMarker(lines[i])
		switch {
		case !ok:
		case isOpen && openLine >= 0:
			return nil, fmt.Errorf("ruling %q opens at line %d inside the ruling %q opened at line %d", id, i+1, openID, openLine+1)
		case isOpen:
			if slices.ContainsFunc(blocks, func(b rulingBlock) bool { return b.id == id }) {
				return nil, fmt.Errorf("ruling %q appears twice; second opening at line %d", id, i+1)
			}
			openID, openLine = id, i
		case openLine < 0:
			return nil, fmt.Errorf("ruling closing line %d for %q has no opening line", i+1, id)
		case id != openID:
			return nil, fmt.Errorf("ruling closing line %d names %q but the open ruling is %q", i+1, id, openID)
		default:
			blocks = append(blocks, rulingBlock{id: id, open: openLine, close: i})
			openID, openLine = "", -1
		}
	}
	if openLine >= 0 {
		return nil, fmt.Errorf("ruling %q opened at line %d has no closing line", openID, openLine+1)
	}
	return blocks, nil
}

// dropRulingBlocks marks every well-formed ruling block, and the blank line above it, in drop.
// When the section then holds nothing but blank lines, it also marks the heading and the blank line above it.
// When the markers are malformed, nothing is marked.
func dropRulingBlocks(lines []string, fenced, drop []bool) {
	section := locateRulings(lines, fenced)
	blocks, err := scanRulingBlocks(lines, fenced, section)
	if err != nil || section.head < 0 {
		return
	}
	for _, block := range blocks {
		for i := block.open; i <= block.close; i++ {
			drop[i] = true
		}
		dropBlankAbove(lines, drop, block.open, section.head)
	}
	for i := section.head + 1; i < section.end; i++ {
		if !drop[i] && strings.TrimSpace(lines[i]) != "" {
			return
		}
	}
	drop[section.head] = true
	dropBlankAbove(lines, drop, section.head, -1)
}
