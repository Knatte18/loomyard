// carryover.go implements WriteCarryOver, which writes one review segment's carry-over entry into a decision record.
// The entry sits in the record's `## Open risks` section.
// It lists the findings a closing review round left open.

package discussionparser

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/Knatte18/loomyard/internal/codefence"
)

// openRisksHeading is the H2 heading of the section that holds carry-over entries.
const openRisksHeading = "## Open risks"

const (
	carryOverOpenPrefix  = "<!-- lym:carry-over "
	carryOverClosePrefix = "<!-- /lym:carry-over "
	carryOverMarkerEnd   = " -->"
)

// ErrNoOpenRisksHeading reports a decision record with no `## Open risks` heading to write under.
var ErrNoOpenRisksHeading = errors.New("decision record has no \"## Open risks\" heading")

// CarryOverClosing says how a review segment's closing round ended.
type CarryOverClosing string

const (
	// CarryOverConverged is a round closed as converged.
	// Each listed finding was fixed or disputed by the round's fixer,
	// and no fresh reviewer has seen the result.
	// The fixer report says which.
	CarryOverConverged CarryOverClosing = "converged"

	// CarryOverAccepted is a round closed by a recorded circling accept.
	// A listed finding may also be unfixed.
	CarryOverAccepted CarryOverClosing = "accepted"
)

// CarryOverFinding is one finding that was open when its segment closed.
// It holds the key, the class and severity labels (the caller passes "unlabelled" for a missing label),
// and the ledger rounds the key was open in.
// AddedSince holds the titles of the `Added after Discussion` entries.
// It lists only entries recorded since the finding was escalated to the run's parent, in record order.
// It is nil when there are none.
type CarryOverFinding struct {
	Key        string
	Class      string
	Severity   string
	Rounds     []int
	AddedSince []string
}

// CarryOver is one review segment's carry-over entry.
// It holds the closing round's number and the anchor-relative, slash-separated paths of its review and fixer report.
type CarryOver struct {
	Segment         string
	Round           int
	Closing         CarryOverClosing
	ReviewPath      string
	FixerReportPath string
	Findings        []CarryOverFinding
}

// WriteCarryOver writes entry into the `## Open risks` section of the decision record at decisionRecordPath.
// It replaces the segment's existing entry or appends one after the section's last non-blank line.
// When entry has no findings, it removes the segment's entry.
// An entry is delimited by marker lines naming the segment.
// Writing the same entry again gives the same bytes.
//
// Every line outside the written entry stays byte-identical, except for one blank line before it.
// An append adds that line, and a removal drops it.
// A record with no entry for the segment is not rewritten when the entry has no findings.
// entry.Segment must be a non-empty run of ASCII letters, digits and hyphens.
//
// Do not write the record from another process during the call: that write can be overwritten without notice.
func WriteCarryOver(decisionRecordPath string, entry CarryOver) error {
	if err := writeCarryOver(decisionRecordPath, entry, carryOverHooks{}); err != nil {
		return fmt.Errorf("%s: %w", decisionRecordPath, err)
	}
	return nil
}

// writeCarryOver writes entry into the `## Open risks` section of the decision record at path,
// and calls the hooks that are set around the replacement of the record's bytes.
func writeCarryOver(path string, entry CarryOver, hooks carryOverHooks) error {
	if err := validateCarryOverSegment(entry.Segment); err != nil {
		return err
	}
	if len(entry.Findings) > 0 && entry.Closing != CarryOverConverged && entry.Closing != CarryOverAccepted {
		return fmt.Errorf("unknown carry-over closing %q", entry.Closing)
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
	section, err := locateOpenRisks(lines)
	if err != nil {
		return err
	}
	pairs, err := scanCarryOverPairs(lines, section)
	if err != nil {
		return err
	}
	existing, found := pairs[entry.Segment]

	var next []string
	var priorStart, priorEnd, nextEnd int
	switch {
	case len(entry.Findings) == 0 && !found:
		return nil
	case len(entry.Findings) == 0:
		priorStart, priorEnd = existing.open, existing.close+1
		if priorStart > section.head+1 && strings.TrimSpace(lines[priorStart-1]) == "" {
			priorStart--
		}
		next = slices.Concat(lines[:priorStart], lines[priorEnd:])
		nextEnd = priorStart
	case found:
		rendered := renderCarryOver(entry)
		priorStart, priorEnd = existing.open, existing.close+1
		next = slices.Concat(lines[:priorStart], rendered, lines[priorEnd:])
		nextEnd = priorStart + len(rendered)
	default:
		rendered := renderCarryOver(entry)
		priorStart = lastNonBlankEnd(lines, section)
		priorEnd = priorStart
		next = slices.Concat(lines[:priorStart], []string{""}, rendered, lines[priorStart:])
		nextEnd = priorStart + 1 + len(rendered)
	}

	if err := checkCarryOverSplice(lines, next, priorStart, priorEnd, nextEnd, entry.Segment, len(entry.Findings) > 0); err != nil {
		return fmt.Errorf("refusing to write: %w", err)
	}
	return replaceFile(path, prior, []byte(strings.Join(next, "\n")), info.Mode().Perm(), hooks)
}

// validateCarryOverSegment returns nil when segment is a non-empty run of ASCII letters, digits and hyphens.
func validateCarryOverSegment(segment string) error {
	if segment == "" {
		return errors.New("carry-over segment is empty")
	}
	for _, r := range segment {
		if !isSegmentRune(r) {
			return fmt.Errorf("carry-over segment %q holds a character other than a letter, digit or hyphen", segment)
		}
	}
	return nil
}

// isSegmentRune reports whether r is an ASCII letter, an ASCII digit or a hyphen.
func isSegmentRune(r rune) bool {
	return r == '-' || (r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r)))
}

// renderCarryOver renders entry as its marker-delimited lines.
func renderCarryOver(entry CarryOver) []string {
	var closing string
	switch entry.Closing {
	case CarryOverConverged:
		closing = "converged; each finding below was fixed or disputed by the round's fixer, and no fresh reviewer has seen the result; the fixer report says which"
	case CarryOverAccepted:
		closing = "closed by an accepted circling decision; a finding below was addressed by the round's fixer or is still unfixed"
	}

	lines := []string{
		carryOverOpenPrefix + entry.Segment + carryOverMarkerEnd,
		fmt.Sprintf("- %s, round %d: %s.", entry.Segment, entry.Round, closing),
		fmt.Sprintf("  Review: %s; fixer report: %s.", sanitizeCarryOverField(entry.ReviewPath), sanitizeCarryOverField(entry.FixerReportPath)),
	}
	for _, finding := range entry.Findings {
		rounds := make([]string, len(finding.Rounds))
		for i, round := range finding.Rounds {
			rounds[i] = strconv.Itoa(round)
		}
		var answeredSince string
		if len(finding.AddedSince) > 0 {
			titles := make([]string, len(finding.AddedSince))
			for i, title := range finding.AddedSince {
				titles[i] = sanitizeCarryOverField(title)
			}
			answeredSince = "; answered since by: " + strings.Join(titles, "; ")
		}
		lines = append(lines, fmt.Sprintf("  - %s (class %s, severity %s, open in rounds %s%s)",
			sanitizeCarryOverField(finding.Key), sanitizeCarryOverField(finding.Class),
			sanitizeCarryOverField(finding.Severity), strings.Join(rounds, ", "), answeredSince))
	}
	return append(lines, carryOverClosePrefix+entry.Segment+carryOverMarkerEnd)
}

// sanitizeCarryOverField makes a field render on one line without opening a heading, a fence or a marker line.
// Line breaks and other control characters become spaces,
// and backticks are escaped.
func sanitizeCarryOverField(field string) string {
	var b strings.Builder
	for _, r := range field {
		switch {
		case r == '`':
			b.WriteString("\\`")
		case unicode.IsControl(r), r == ' ', r == ' ':
			b.WriteRune(' ')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// openRisksSection is the line range of the `## Open risks` section.
// end is the next H2 line, or len(lines) when there is none.
// inFence marks the fence lines and the lines inside a fenced block.
type openRisksSection struct {
	head, end int
	inFence   []bool
}

// locateOpenRisks finds the `## Open risks` section, ignoring headings inside fenced blocks.
func locateOpenRisks(lines []string) (openRisksSection, error) {
	section := openRisksSection{head: -1, end: len(lines), inFence: codefence.Lines(lines)}
	for i, line := range lines {
		if section.inFence[i] {
			continue
		}
		trimmed := strings.TrimRight(line, " \t\r")
		if section.head < 0 {
			if trimmed == openRisksHeading {
				section.head = i
			}
			continue
		}
		if section.end == len(lines) && strings.HasPrefix(trimmed, "## ") {
			section.end = i
		}
	}
	if section.head < 0 {
		return section, ErrNoOpenRisksHeading
	}
	return section, nil
}

// lastNonBlankEnd returns the index just after the section's last non-blank line.
func lastNonBlankEnd(lines []string, section openRisksSection) int {
	end := section.end
	for end-1 > section.head && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	return end
}

// carryOverPair is the line span of one well-formed entry: its opening and closing marker lines.
type carryOverPair struct{ open, close int }

// carryOverMarker reports whether line is a marker line, and returns its segment and whether it opens the entry.
func carryOverMarker(line string) (segment string, isOpen, ok bool) {
	trimmed := strings.TrimRight(line, " \t\r")
	prefix := carryOverOpenPrefix
	isOpen = true
	if strings.HasPrefix(trimmed, carryOverClosePrefix) {
		prefix = carryOverClosePrefix
		isOpen = false
	}
	if !strings.HasPrefix(trimmed, prefix) || !strings.HasSuffix(trimmed, carryOverMarkerEnd) {
		return "", false, false
	}
	segment = strings.TrimSuffix(strings.TrimPrefix(trimmed, prefix), carryOverMarkerEnd)
	if validateCarryOverSegment(segment) != nil {
		return "", false, false
	}
	return segment, isOpen, true
}

// scanCarryOverPairs returns the section's entries by segment.
// Marker text outside the section or inside a fence is ordinary prose.
func scanCarryOverPairs(lines []string, section openRisksSection) (map[string]carryOverPair, error) {
	pairs := map[string]carryOverPair{}
	openSegment, openLine := "", -1
	for i := section.head + 1; i < section.end; i++ {
		if section.inFence[i] {
			continue
		}
		segment, isOpen, ok := carryOverMarker(lines[i])
		if !ok {
			continue
		}
		switch {
		case isOpen && openLine >= 0:
			return nil, fmt.Errorf("carry-over entry %q opens at line %d inside the entry %q opened at line %d", segment, i+1, openSegment, openLine+1)
		case isOpen:
			if _, dup := pairs[segment]; dup {
				return nil, fmt.Errorf("carry-over entry %q appears twice; second opening at line %d", segment, i+1)
			}
			openSegment, openLine = segment, i
		case openLine < 0:
			return nil, fmt.Errorf("carry-over closing line %d for %q has no opening line", i+1, segment)
		case segment != openSegment:
			return nil, fmt.Errorf("carry-over closing line %d names %q but the open entry is %q", i+1, segment, openSegment)
		default:
			pairs[segment] = carryOverPair{open: openLine, close: i}
			openSegment, openLine = "", -1
		}
	}
	if openLine >= 0 {
		return nil, fmt.Errorf("carry-over entry %q opened at line %d has no closing line", openSegment, openLine+1)
	}
	return pairs, nil
}

// checkCarryOverSplice verifies the spliced lines before they are written.
// They must keep the same H2 heading sequence and a well-formed marker set.
// The set holds exactly one entry for the written segment, or none after a removal;
// every line outside the replaced span must equal the prior file's.
// The replaced span is prior[priorStart:priorEnd] and next[priorStart:nextEnd].
func checkCarryOverSplice(prior, next []string, priorStart, priorEnd, nextEnd int, segment string, wantEntry bool) error {
	nextSection, err := locateOpenRisks(next)
	if err != nil {
		return err
	}
	if !slices.Equal(h2Headings(prior), h2Headings(next)) {
		return errors.New("the splice changed the record's H2 headings")
	}
	pairs, err := scanCarryOverPairs(next, nextSection)
	if err != nil {
		return err
	}
	if _, present := pairs[segment]; present != wantEntry {
		return fmt.Errorf("the splice left the entry for %q present=%t, want %t", segment, present, wantEntry)
	}
	if !slices.Equal(prior[:priorStart], next[:priorStart]) || !slices.Equal(prior[priorEnd:], next[nextEnd:]) {
		return errors.New("the splice changed a line outside the replaced span")
	}
	return nil
}

// h2Headings returns the H2 lines outside fenced blocks, in order.
func h2Headings(lines []string) []string {
	var headings []string
	fenced := codefence.Lines(lines)
	for i, line := range lines {
		trimmed := strings.TrimRight(line, " \t\r")
		if !fenced[i] && strings.HasPrefix(trimmed, "## ") {
			headings = append(headings, trimmed)
		}
	}
	return headings
}

// carryOverHooks are optional callbacks run around the rename of a file.
// Both are nil in the zero value, so no callback runs.
type carryOverHooks struct {
	beforeRename func()
	afterRename  func()
}

// replaceFile replaces the file at path with data.
// prior is the content of path the caller read before computing data.
// When path no longer holds prior before the rename, it keeps its current content.
// When path does not hold data after the rename, the other writer's bytes stay in place.
func replaceFile(path string, prior, data []byte, perm os.FileMode, hooks carryOverHooks) error {
	temp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	_, writeErr := temp.Write(data)
	closeErr := temp.Close()
	if err := errors.Join(writeErr, closeErr, os.Chmod(tempPath, perm)); err != nil {
		os.Remove(tempPath)
		return err
	}

	if hooks.beforeRename != nil {
		hooks.beforeRename()
	}
	current, err := os.ReadFile(path)
	if err != nil {
		os.Remove(tempPath)
		return err
	}
	if !bytes.Equal(current, prior) {
		os.Remove(tempPath)
		return errors.New("the decision record changed during the carry-over write, by a concurrent writer such as `lym loom decision add`; nothing was written; run `lym loom start` to re-run the settle once the other writer is done")
	}

	if err := os.Rename(tempPath, path); err != nil {
		os.Remove(tempPath)
		return err
	}

	if hooks.afterRename != nil {
		hooks.afterRename()
	}
	current, err = os.ReadFile(path)
	if err != nil {
		return err
	}
	if !bytes.Equal(current, data) {
		return errors.New("the decision record changed during the carry-over write, by a concurrent writer such as `lym loom decision add`; the other writer's bytes are in place; run `lym loom start` to re-run the settle once the other writer is done")
	}
	return nil
}
