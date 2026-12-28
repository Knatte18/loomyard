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
	"github.com/Knatte18/loomyard/internal/fsx"
)

// rulingsHeading is the H2 heading of the section that holds ruling blocks, written last in the record.
const rulingsHeading = "## Rulings"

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
	if err := rulingMarkers.validateID(ruling.ID); err != nil {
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
	first, end := sectionBounds(lines, codefence.Lines(lines), rulingsHeading)
	blocks, err := rulingMarkers.blocksOf(lines)
	if err != nil {
		return err
	}
	rendered := renderRuling(ruling)
	var next []string
	switch existing, found := findMarkerBlock(blocks, ruling.ID); {
	case found:
		next = slices.Concat(lines[:existing.open], rendered, lines[existing.close+1:])
	case first < 0:
		at := lastNonBlankEnd(lines, 0, len(lines))
		next = slices.Concat(lines[:at], []string{"", rulingsHeading, ""}, rendered, lines[at:])
	default:
		at := lastNonBlankEnd(lines, first, end)
		next = slices.Concat(lines[:at], []string{""}, rendered, lines[at:])
	}

	written, err := rulingMarkers.blocksOf(next)
	if err != nil {
		return fmt.Errorf("refusing to write: %w", err)
	}
	if _, found := findMarkerBlock(written, ruling.ID); !found {
		return fmt.Errorf("refusing to write: the splice left no block for ruling %q", ruling.ID)
	}
	return fsx.AtomicWriteInExistingDir(path, []byte(strings.Join(next, "\n")), info.Mode().Perm())
}

// RulingLines returns the text lines of every ruling block of record's `## Rulings` section in record order.
// The marker lines are left out.
// It returns none for a record with no such section or no block.
func RulingLines(record []byte) ([]string, error) {
	lines := strings.Split(string(record), "\n")
	blocks, err := rulingMarkers.blocksOf(lines)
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
	blocks, err := rulingMarkers.blocksOf(lines)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", recordPath, err)
	}
	rulings := make([]string, len(blocks))
	for i, block := range blocks {
		rulings[i] = strings.Join(lines[block.open+1:block.close], "\n")
	}
	return rulings, nil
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
		rulingMarkers.openLine(ruling.ID),
		header + ": " + sanitizeCarryOverField(strings.TrimSpace(ruling.Call)),
	}
	if followUp := strings.TrimSpace(ruling.FollowUp); followUp != "" {
		lines = append(lines, "  Follow-up work outside the run, filed as the board note "+sanitizeCarryOverField(followUp)+".")
	}
	return append(lines, rulingMarkers.closeLine(ruling.ID))
}

// dropRulingBlocks marks every well-formed ruling block, and the blank line above it, in drop.
// When the section then holds nothing but blank lines, it also marks the heading and the blank line above it.
// When the markers are malformed, nothing is marked.
func dropRulingBlocks(lines []string, fenced, drop []bool) {
	rulingMarkers.drop(lines, drop)
	first, end := sectionBounds(lines, fenced, rulingsHeading)
	if first < 0 {
		return
	}
	for i := first; i < end; i++ {
		if !drop[i] && strings.TrimSpace(lines[i]) != "" {
			return
		}
	}
	drop[first-1] = true
	dropBlankAbove(lines, drop, first-1)
}
