// decisionids.go implements CheckDecisionIDs, the decision record's decision-id and acceptance-coverage check,
// and the readers of the decisions' ids and texts.

package discussionparser

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Knatte18/loomyard/internal/codefence"
)

// acceptanceHeading is the H2 heading of the section whose bullets must name every decision id.
const acceptanceHeading = "## Acceptance criteria"

// decisionHeadingPrefix starts a decision heading: `### D<n> — <title>`.
const decisionHeadingPrefix = "### D"

// decisionHeadingSeparator separates a decision heading's id from its title.
const decisionHeadingSeparator = " — "

const (
	checkDecisionHeadingMalformed = "decision-heading-malformed"
	checkDecisionIDDuplicate      = "decision-id-duplicate"
	checkDecisionNotInAcceptance  = "decision-not-in-acceptance"
)

// CheckDecisionIDs checks the record's `## Decisions` section for decision ids and their acceptance coverage.
// Each H3 of the section must read `### D<n> — <title>`,
// with n a positive integer without leading zeros and a title that is not blank.
// An added-decision entry heading is exempt and carries no id.
// Ids must be unique.
// When the record has an `## Acceptance criteria` section, each id must appear as a whole word in one of its bullets.
// A range such as "D1 to D4" covers only the ids it spells.
// Lines inside fenced blocks are not read.
// A record without a `## Decisions` section yields no finding,
// and a record without an acceptance section gets no coverage finding.
// The findings leave `Path` empty.
func CheckDecisionIDs(record []byte) []Finding {
	lines := strings.Split(string(record), "\n")
	fenced := codefence.Lines(lines)

	first, end := sectionBounds(lines, fenced, decisionsHeading)
	if first < 0 {
		return nil
	}

	var findings []Finding
	var ids []string
	firstLine := map[string]int{}
	reportedDuplicate := map[string]bool{}
	walkDecisionHeadings(lines, fenced, first, end, func(i int, heading, id string, ok bool) {
		if !ok {
			findings = append(findings, Finding{
				Check:  checkDecisionHeadingMalformed,
				Detail: fmt.Sprintf("line %d: decision heading %q is not `### D<n> — <title>`; way forward: rewrite the heading as `### D<n> — <title>` when it is a decision, or demote it to H4 or plain text when it is not", i+1, heading),
			})
			return
		}
		if firstSeen, seen := firstLine[id]; seen {
			if !reportedDuplicate[id] {
				reportedDuplicate[id] = true
				findings = append(findings, Finding{
					Check:  checkDecisionIDDuplicate,
					Detail: fmt.Sprintf("line %d: decision id %s is already used by the heading on line %d; way forward: renumber one of the decisions and every mention of its id", i+1, id, firstSeen),
				})
			}
			return
		}
		firstLine[id] = i + 1
		ids = append(ids, id)
	})

	acceptanceFirst, acceptanceEnd := sectionBounds(lines, fenced, acceptanceHeading)
	if acceptanceFirst < 0 {
		return findings
	}
	bullets := bulletLines(lines, fenced, acceptanceFirst, acceptanceEnd)
	for _, id := range ids {
		if !anyContainsWord(bullets, id) {
			findings = append(findings, Finding{
				Check:  checkDecisionNotInAcceptance,
				Detail: fmt.Sprintf("decision %s is named in no acceptance criteria bullet; way forward: name it in the criterion that covers it, or add one", id),
			})
		}
	}
	return findings
}

// DecisionIDs returns the ids `D<n>` of the record's `## Decisions` section, in record order, each listed once.
// Each unfenced H3 of the section that reads `### D<n> — <title>` gives its id;
// an added-decision entry heading and a malformed heading give none.
// A record without a `## Decisions` section gives an empty list.
func DecisionIDs(record []byte) []string {
	lines := strings.Split(string(record), "\n")
	fenced := codefence.Lines(lines)
	first, end := sectionBounds(lines, fenced, decisionsHeading)
	if first < 0 {
		return []string{}
	}
	ids := []string{}
	seen := map[string]bool{}
	walkDecisionHeadings(lines, fenced, first, end, func(_ int, _, id string, ok bool) {
		if ok && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	})
	return ids
}

// DecisionTexts returns the decisions of the `## Decisions` section of the record at recordPath, keyed by id `D<n>`.
// Each text is the decision's `### D<n> — <title>` heading and its body verbatim.
// The body runs to its last non-blank line before the next H3 heading or the section's end.
// An added-decision entry and a malformed heading are no decision,
// and each ends the decision before it.
// A heading inside a fenced block starts and ends nothing,
// and a repeated id keeps its first text.
// An empty recordPath, a missing record and a record without a `## Decisions` section return nil and no error,
// and other read errors are returned.
func DecisionTexts(recordPath string) (map[string]string, error) {
	if recordPath == "" {
		return nil, nil
	}
	data, err := os.ReadFile(recordPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	lines := strings.Split(string(data), "\n")
	fenced := codefence.Lines(lines)
	first, end := sectionBounds(lines, fenced, decisionsHeading)
	if first < 0 {
		return nil, nil
	}

	texts := map[string]string{}
	open, openID := -1, ""
	closeBefore := func(stop int) {
		if open < 0 {
			return
		}
		last := stop - 1
		for last > open && strings.TrimSpace(lines[last]) == "" {
			last--
		}
		if _, seen := texts[openID]; !seen {
			texts[openID] = strings.Join(lines[open:last+1], "\n")
		}
		open = -1
	}
	for i := first; i < end; i++ {
		heading := strings.TrimRight(lines[i], " \t\r")
		if fenced[i] || !strings.HasPrefix(heading, "### ") {
			continue
		}
		closeBefore(i)
		if isAddedDecisionHeading(heading) {
			continue
		}
		if id, ok := parseDecisionHeading(heading); ok {
			open, openID = i, id
		}
	}
	closeBefore(end)
	return texts, nil
}

// walkDecisionHeadings calls visit for each unfenced H3 in [first, end) that is not an added-decision entry heading.
// The heading visit gets has its right-hand whitespace trimmed;
// a malformed heading comes with ok false.
func walkDecisionHeadings(lines []string, fenced []bool, first, end int, visit func(i int, heading, id string, ok bool)) {
	for i := first; i < end; i++ {
		if fenced[i] {
			continue
		}
		heading := strings.TrimRight(lines[i], " \t\r")
		if !strings.HasPrefix(heading, "### ") || isAddedDecisionHeading(heading) {
			continue
		}
		id, ok := parseDecisionHeading(heading)
		visit(i, heading, id, ok)
	}
}

// sectionBounds returns the index of the first line after the H2 heading and the index of the next H2 line, or len(lines) when none follows.
// It returns -1, -1 when the record has no such unfenced heading.
func sectionBounds(lines []string, fenced []bool, heading string) (first, end int) {
	head := -1
	for i, line := range lines {
		if fenced[i] {
			continue
		}
		trimmed := strings.TrimRight(line, " \t\r")
		if head < 0 {
			if trimmed == heading {
				head = i
			}
			continue
		}
		if strings.HasPrefix(trimmed, "## ") {
			return head + 1, i
		}
	}
	if head < 0 {
		return -1, -1
	}
	return head + 1, len(lines)
}

// parseDecisionHeading returns the id `D<n>` of a `### D<n> — <title>` heading, and false when heading has another shape.
func parseDecisionHeading(heading string) (string, bool) {
	rest := strings.TrimPrefix(heading, decisionHeadingPrefix)
	digits := rest[:len(rest)-len(strings.TrimLeft(rest, "0123456789"))]
	if digits == "" || digits[0] == '0' {
		return "", false
	}
	if _, err := strconv.Atoi(digits); err != nil {
		return "", false
	}
	title, ok := strings.CutPrefix(rest[len(digits):], decisionHeadingSeparator)
	if !ok || strings.TrimSpace(title) == "" {
		return "", false
	}
	return "D" + digits, true
}

// bulletLines returns the unfenced lines in [first, end) that belong to a list item:
// the bullet line itself and the lines continuing it.
func bulletLines(lines []string, fenced []bool, first, end int) []string {
	var bullets []string
	inItem := false
	for i := first; i < end; i++ {
		if fenced[i] {
			inItem = false
			continue
		}
		line := strings.TrimRight(lines[i], " \t\r")
		trimmed := strings.TrimLeft(line, " \t")
		switch {
		case isBulletLine(trimmed):
			inItem = true
		case !continuesItem(line):
			inItem = false
		}
		if inItem {
			bullets = append(bullets, line)
		}
	}
	return bullets
}

// The unindented lines that end a list item, as CommonMark lets each interrupt a paragraph.
var (
	atxHeadingLine    = regexp.MustCompile(`^#{1,6}([ \t]|$)`)
	thematicBreakLine = regexp.MustCompile(`^((-[ \t]*){3,}|(\*[ \t]*){3,}|(_[ \t]*){3,})$`)
	// htmlBlockStartLine matches CommonMark's HTML block start conditions 1 to 6;
	// any other tag, an autolink or a `<placeholder>` is paragraph text.
	htmlBlockStartLine = regexp.MustCompile(`(?i)^(<!--|<\?|<![a-z]|<!\[CDATA\[` +
		`|<(script|pre|style|textarea)([ \t>]|$)` +
		`|</?(address|article|aside|base|basefont|blockquote|body|caption|center|col|colgroup|dd|details|dialog|dir|div|dl|dt` +
		`|fieldset|figcaption|figure|footer|form|frame|frameset|h[1-6]|head|header|hr|html|iframe|legend|li|link|main|menu` +
		`|menuitem|nav|noframes|ol|optgroup|option|p|param|search|section|summary|table|tbody|td|tfoot|th|thead|title|tr` +
		`|track|ul)([ \t]|/?>|$))`)
)

// continuesItem reports whether line, right-trimmed and right after a list item's line, continues that item.
// An indented line continues it.
// So does an unindented line, as markdown reads a lazy continuation.
// An unindented ATX heading, thematic break or blockquote ends the item.
// So does the start of an HTML block that can interrupt a paragraph.
// A blank line ends the item.
func continuesItem(line string) bool {
	if line == "" {
		return false
	}
	if line[0] == ' ' || line[0] == '\t' {
		return true
	}
	return line[0] != '>' &&
		!atxHeadingLine.MatchString(line) &&
		!thematicBreakLine.MatchString(line) &&
		!htmlBlockStartLine.MatchString(line)
}

// isBulletLine reports whether line, left-trimmed, starts a markdown list item.
// A spaced thematic break such as `* * *` starts none.
func isBulletLine(line string) bool {
	if thematicBreakLine.MatchString(line) {
		return false
	}
	if len(line) >= 2 && strings.ContainsRune("-*+", rune(line[0])) && line[1] == ' ' {
		return true
	}
	digits := len(line) - len(strings.TrimLeft(line, "0123456789"))
	return digits > 0 && strings.HasPrefix(line[digits:], ". ")
}

// anyContainsWord reports whether any of lines holds word bounded on both sides by a non-alphanumeric rune or the line's end.
func anyContainsWord(lines []string, word string) bool {
	for _, line := range lines {
		for from := 0; ; {
			at := strings.Index(line[from:], word)
			if at < 0 {
				break
			}
			at += from
			stop := at + len(word)
			before, _ := utf8.DecodeLastRuneInString(line[:at])
			after, _ := utf8.DecodeRuneInString(line[stop:])
			if (at == 0 || !isAlphanumeric(before)) && (stop == len(line) || !isAlphanumeric(after)) {
				return true
			}
			from = at + 1
		}
	}
	return false
}

// isAlphanumeric reports whether r is a letter or a digit.
func isAlphanumeric(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}
