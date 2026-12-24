// append.go writes the design calls made after a Discussion into the decision record.
// It writes their `## Decisions` entries and `## PATTERN changes` bullets,
// and it parses those entries and checks that a record keeps them.

package discussionparser

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"
)

// decisionsHeading is the H2 heading that new decision entries are inserted under.
const decisionsHeading = "## Decisions"

// ErrNoDecisionsHeading reports a decision record with no `## Decisions` heading to insert under.
var ErrNoDecisionsHeading = errors.New("decision record has no \"## Decisions\" heading")

// ErrDecisionTextBreaksRecord reports a multi-line decision or rationale that would split the record's sections.
// Such a text leaves a code fence open or holds a heading line outside a fence.
var ErrDecisionTextBreaksRecord = errors.New("it would split the record's sections")

// AddedDecision is one design call recorded after a Discussion.
type AddedDecision struct {
	By        string
	Title     string
	Decision  string
	Rationale string
	Date      time.Time
	// PatternChange, when set, is a PATTERN entry the decision adds, changes or removes.
	// It is written as a bullet of the `## PATTERN changes` section in the same write as the decision's entry.
	PatternChange *PatternChange
	// WithdrawnPattern, when set, is the entry ID of a declared PATTERN change the decision takes back.
	// Its bullet is struck with the decision's entry, which names the ID.
	// Never set it with PatternChange: the withdrawal wins, and PatternChange is not written.
	WithdrawnPattern string
	// DroppedCreates are the Create targets the decision drops, each spelled as the plan spells it.
	// Each is written as its own `Drops Create: `<target>`` line after the Rationale paragraph.
	DroppedCreates []string
}

// AppendDecisions adds every entry of ds, in order, to the end of decisionRecordPath's `## Decisions` section.
// A PatternChange writes a bullet ending in ` — added after Discussion (<by>, <date>)` to `## PATTERN changes`.
// It replaces the bullet for its ID in the section, or else goes after its last bullet, and a missing section is created.
// A WithdrawnPattern removes its ID's bullet, and its entry names the ID in a `Withdraws:` line.
// Every other byte of the record is unchanged, and supportLogPath is only read.
//
// Each entry's By, Title, Decision and Rationale must not be blank, and ds must not be empty.
// A multi-line Decision or Rationale must leave no code fence open and no heading line outside a fence;
// otherwise the error wraps `ErrDecisionTextBreaksRecord`.
// A missing record and a WithdrawnPattern without its bullet are errors wrapping os.ErrNotExist and ErrPatternBulletAbsent.
// A record with no `## Decisions` heading is an error wrapping ErrNoDecisionsHeading.
// After the write, `Validate` checks the record; on an error, or when it has findings, the record is left as it was:
// findings come back with a nil error.
func AppendDecisions(decisionRecordPath, supportLogPath string, ds []AddedDecision) ([]Finding, error) {
	if len(ds) == 0 {
		return nil, errors.New("no decision to append")
	}
	prior, err := os.ReadFile(decisionRecordPath)
	if err != nil {
		return nil, err
	}

	updated := string(prior)
	for _, d := range ds {
		if updated, err = insertDecision(updated, d); err != nil {
			if errors.Is(err, ErrNoDecisionsHeading) {
				return nil, fmt.Errorf("%s: %w", decisionRecordPath, err)
			}
			return nil, err
		}
	}

	info, err := os.Stat(decisionRecordPath)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(decisionRecordPath, []byte(updated), info.Mode().Perm()); err != nil {
		return nil, err
	}

	findings, err := Validate(decisionRecordPath, supportLogPath)
	if err == nil && len(findings) == 0 {
		return nil, nil
	}
	if restoreErr := os.WriteFile(decisionRecordPath, prior, info.Mode().Perm()); restoreErr != nil {
		return nil, errors.Join(err, restoreErr)
	}
	return findings, err
}

// insertDecision returns content with d's entry added at the end of its `## Decisions` section.
// When d.PatternChange or d.WithdrawnPattern is set, it also writes or strikes d's `## PATTERN changes` bullet.
func insertDecision(content string, d AddedDecision) (string, error) {
	by, title := strings.TrimSpace(d.By), strings.TrimSpace(d.Title)
	decision, rationale := entryText(d.Decision), entryText(d.Rationale)
	for name, value := range map[string]string{"by": by, "title": title, "decision": decision, "rationale": rationale} {
		if value == "" {
			return "", fmt.Errorf("decision %s is empty", name)
		}
	}

	var drops strings.Builder
	for _, target := range d.DroppedCreates {
		target = strings.TrimSpace(target)
		if target == "" || strings.ContainsAny(target, "`\n\r") {
			return "", fmt.Errorf("dropped Create target %q is empty or holds a backtick or a newline", target)
		}
		if drops.Len() == 0 {
			drops.WriteString("\n")
		}
		drops.WriteString("Drops Create: `" + target + "`\n")
	}

	at, err := decisionsInsertOffset(content)
	if err != nil {
		return "", err
	}

	for _, field := range []struct{ name, text string }{{"decision", decision}, {"rationale", rationale}} {
		if err := checkMultiLineText(field.name, field.text); err != nil {
			return "", err
		}
	}

	entry := fmt.Sprintf("\n### Added after Discussion (%s, %s): %s\n\n%s\n\n%s\n",
		by, d.Date.UTC().Format("2006-01-02"), title, labeledParagraph("Decision", decision), labeledParagraph("Rationale", rationale)) + drops.String()
	if at > 0 && content[at-1] != '\n' {
		entry = "\n" + entry
	}

	var patternAt, patternEnd int
	var insertion string
	switch withdrawn := strings.TrimSpace(d.WithdrawnPattern); {
	case withdrawn != "":
		var found bool
		patternAt, patternEnd, found = patternBulletRange(content, withdrawn)
		if !found {
			return "", fmt.Errorf("%w: %s", ErrPatternBulletAbsent, withdrawn)
		}
		if patternEnd < len(content) {
			patternEnd++
		}
		entry += "\nWithdraws: `" + withdrawn + "`\n"
	case d.PatternChange != nil:
		bullet := patternChangeAppendedBullet(*d.PatternChange, by, d.Date)
		var replace bool
		patternAt, patternEnd, replace = patternBulletRange(content, strings.TrimSpace(d.PatternChange.ID))
		insertion = bullet
		if !replace {
			var needHeading bool
			patternAt, needHeading = patternChangesInsertOffset(content)
			patternEnd = patternAt
			insertion = patternChangesInsertion(content, patternAt, needHeading, bullet)
		}
	default:
		return content[:at] + entry + content[at:], nil
	}
	if patternAt >= at {
		return content[:at] + entry + content[at:patternAt] + insertion + content[patternEnd:], nil
	}
	return content[:patternAt] + insertion + content[patternEnd:at] + entry + content[at:], nil
}

// labeledParagraph renders text under label as an entry paragraph.
// A multi-line text starts after a blank line below its label,
// so a block such as a code fence or a list on its first line stays a block.
func labeledParagraph(label, text string) string {
	if strings.Contains(text, "\n") {
		return label + ":\n\n" + text
	}
	return label + ": " + text
}

// entryText returns text as an entry writes it: without its trailing whitespace and its leading blank lines.
// A one-line text is trimmed at both ends, since it follows its label on the same line.
// A multi-line text keeps its first line's indent, so an indented code block there stays one.
func entryText(text string) string {
	text = strings.TrimRight(text, " \t\r\n")
	for {
		first, rest, multiLine := strings.Cut(text, "\n")
		if !multiLine {
			return strings.TrimSpace(text)
		}
		if strings.TrimSpace(first) != "" {
			return text
		}
		text = rest
	}
}

// checkMultiLineText checks that text can stand below its label without splitting the record's sections.
// A multi-line text passes only when it leaves no code fence open and holds no heading line outside a fence.
// A one-line text always passes, since it follows its label on the same line.
func checkMultiLineText(name, text string) error {
	if !strings.Contains(text, "\n") {
		return nil
	}
	lines := strings.Split(text, "\n")
	// A blank line after the text is fenced only when a fence is still open at the text's end.
	fenced := fencedLines(append(lines, ""))
	if fenced[len(lines)] {
		return fmt.Errorf("decision %s opens a code fence it never closes, so %w", name, ErrDecisionTextBreaksRecord)
	}
	for i, line := range lines {
		if !fenced[i] && isHeadingLine(line) {
			return fmt.Errorf("decision %s holds the heading line %q, so %w", name, strings.TrimRight(line, "\r"), ErrDecisionTextBreaksRecord)
		}
	}
	return nil
}

// addedDecisionHeadingPrefix starts the heading of every added-decision entry.
const addedDecisionHeadingPrefix = "### Added after Discussion ("

// ParseAddedDecisions returns one AddedDecision per added-decision heading of record outside a fenced block, in order.
// A heading has the form `### Added after Discussion (<by>, <date>): <title>`.
// Each comes back with By, Date (the `2006-01-02` day in UTC) and Title set, and Decision and Rationale empty.
func ParseAddedDecisions(record []byte) ([]AddedDecision, error) {
	lines := strings.Split(string(record), "\n")
	fenced := fencedLines(lines)
	var decisions []AddedDecision
	for i, line := range lines {
		if fenced[i] {
			continue
		}
		heading := strings.TrimRight(line, " \t\r")
		rest, ok := strings.CutPrefix(heading, addedDecisionHeadingPrefix)
		if !ok {
			continue
		}
		decision, ok := parseAddedDecisionHeading(rest)
		if !ok {
			return nil, fmt.Errorf("line %d: %q is not an added-decision heading with an author and a date", i+1, heading)
		}
		decisions = append(decisions, decision)
	}
	return decisions, nil
}

// AddedDecisionTexts returns the entries of the decision record at recordPath, in record order.
// Each text is one `### Added after Discussion` entry: its heading and body, without trailing whitespace.
// It runs to the entry's last non-blank line before the next heading of any level.
// A heading inside a fenced code block starts no entry.
// An empty recordPath, or a missing record, returns nil and no error, as does a record with no entry.
// Other read errors are returned.
func AddedDecisionTexts(recordPath string) ([]string, error) {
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
	_, spans := addedDecisionSpans(lines, fencedLines(lines))
	var texts []string
	for _, span := range spans {
		texts = append(texts, addedDecisionSpanText(lines, span))
	}
	return texts, nil
}

// droppedCreateLine matches a line of an added-decision entry that drops a Create target, capturing the target.
var droppedCreateLine = regexp.MustCompile("^Drops Create: `([^`]+)`$")

// DroppedCreates returns the Create targets the added-decision entries of the record at recordPath drop.
// Each target maps to the title of the entry whose `Drops Create: `<target>“ line names it;
// when several entries drop the same target, the later entry's title is kept.
// It reads only inside added-decision entries and outside fenced blocks.
// An empty recordPath and a missing record return nil and no error.
func DroppedCreates(recordPath string) (map[string]string, error) {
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
	fenced := fencedLines(lines)
	_, spans := addedDecisionSpans(lines, fenced)
	var dropped map[string]string
	for _, span := range spans {
		heading := strings.TrimRight(lines[span.first], " \t\r")
		rest, _ := strings.CutPrefix(heading, addedDecisionHeadingPrefix)
		// addedDecisionSpans keeps only headings that parse, so the parse cannot fail here.
		entry, _ := parseAddedDecisionHeading(rest)
		for i := span.first + 1; i <= span.last; i++ {
			if fenced[i] {
				continue
			}
			if match := droppedCreateLine.FindStringSubmatch(strings.TrimRight(lines[i], " \t\r")); match != nil {
				if dropped == nil {
					dropped = map[string]string{}
				}
				dropped[match[1]] = entry.Title
			}
		}
	}
	return dropped, nil
}

// addedDecisionSpanText returns the text of the added-decision entry at span, without trailing whitespace.
func addedDecisionSpanText(lines []string, span lineSpan) string {
	return strings.TrimRight(strings.Join(lines[span.first:span.last+1], "\n"), " \t\r")
}

// checkAddedDecisionDropped names the Finding for a record that lacks an added-decision entry an earlier version holds.
const checkAddedDecisionDropped = "added-decision-dropped"

// CheckAddedDecisionsKept returns one Finding per added-decision entry an earlier version holds and record lacks.
// An entry is keyed by its author, date and title.
// Findings come in order of first appearance across versions.
// Each Detail names the dropped entry's full heading or bullet and says to restore it from the record's history,
// since an added entry or bullet is never the writer's to remove.
// It then returns one `pattern-change-dropped` Finding per ID of an added bullet that a version holds and record lacks.
// Bullets match by ID alone; an ID named by a `Withdraws:` line of an added-decision entry is exempt, even if re-added.
// A record whose added-decision heading does not parse gets one Finding carrying the parse error, and no other.
// A version with unparsable headings adds no entries, so a garbled historical copy does not block the run;
// one with an unparsable PATTERN changes section adds no bullets.
// A record with an unparsable PATTERN changes section gets no bullet Finding.
// It reads nothing from disk.
func CheckAddedDecisionsKept(record []byte, versions [][]byte) []Finding {
	kept, err := ParseAddedDecisions(record)
	if err != nil {
		return []Finding{{Check: checkAddedDecisionDropped, Detail: err.Error()}}
	}
	return append(checkDroppedAddedDecisions(kept, versions), checkDroppedPatternBullets(record, versions)...)
}

// checkPatternChangeDropped is the Check of a Finding that reports a dropped appended PATTERN change bullet.
const checkPatternChangeDropped = "pattern-change-dropped"

// checkDroppedPatternBullets returns one pattern-change-dropped Finding per ID of an appended PATTERN change bullet.
// An ID is reported when some version holds an appended bullet for it and the record holds none.
// An ID the `Withdraws:` lines of the record's added-decision entries name is exempt,
// and so is an ID already reported.
func checkDroppedPatternBullets(record []byte, versions [][]byte) []Finding {
	keptBullets, problems := ParsePatternChanges(record)
	if len(problems) > 0 {
		return nil
	}
	seen := withdrawnPatternIDs(record)
	for _, c := range keptBullets {
		if c.By != "" {
			seen[c.ID] = true
		}
	}

	var findings []Finding
	for _, version := range versions {
		held, problems := ParsePatternChanges(version)
		if len(problems) > 0 {
			continue
		}
		for _, c := range held {
			if c.By == "" || seen[c.ID] {
				continue
			}
			seen[c.ID] = true
			findings = append(findings, Finding{
				Check: checkPatternChangeDropped,
				Detail: fmt.Sprintf("the record dropped the `%s` bullet added after Discussion (%s, %s) from its `%s` section; restore it from the record's history, since an appended bullet is never the writer's to remove",
					c.ID, c.By, c.Date.UTC().Format("2006-01-02"), patternChangesHeading),
			})
		}
	}
	return findings
}

// withdrawnPatternIDs returns the entry IDs the `Withdraws:` lines of record's added-decision entries name, outside fenced blocks.
func withdrawnPatternIDs(record []byte) map[string]bool {
	lines := strings.Split(string(record), "\n")
	fenced := fencedLines(lines)
	withdrawn := map[string]bool{}
	_, spans := addedDecisionSpans(lines, fenced)
	for _, span := range spans {
		for i := span.first; i <= span.last; i++ {
			if match := patternWithdrawalLine.FindStringSubmatch(strings.TrimRight(lines[i], " \t\r")); match != nil && !fenced[i] {
				withdrawn[match[1]] = true
			}
		}
	}
	return withdrawn
}

// checkDroppedAddedDecisions returns one added-decision-dropped Finding per entry of versions that kept lacks.
// An entry matches on its author, date and title.
func checkDroppedAddedDecisions(kept []AddedDecision, versions [][]byte) []Finding {
	type entryKey struct{ by, date, title string }
	keyOf := func(d AddedDecision) entryKey {
		return entryKey{d.By, d.Date.UTC().Format("2006-01-02"), d.Title}
	}
	seen := make(map[entryKey]bool, len(kept))
	for _, d := range kept {
		seen[keyOf(d)] = true
	}

	var findings []Finding
	for _, version := range versions {
		held, err := ParseAddedDecisions(version)
		if err != nil {
			continue
		}
		for _, d := range held {
			key := keyOf(d)
			if seen[key] {
				continue
			}
			seen[key] = true
			findings = append(findings, Finding{
				Check: checkAddedDecisionDropped,
				Detail: fmt.Sprintf("the record dropped the entry `%s%s, %s): %s`; restore it from the record's history, since an added entry is never the writer's to remove",
					addedDecisionHeadingPrefix, key.by, key.date, key.title),
			})
		}
	}
	return findings
}

// parseAddedDecisionHeading parses the part of an added-decision heading after its opening parenthesis:
// `<by>, <date>): <title>`.
// It returns the entry with By, Date and Title set, and reports whether the part has that form.
func parseAddedDecisionHeading(rest string) (AddedDecision, bool) {
	inside, title, ok := strings.Cut(rest, "): ")
	if !ok {
		return AddedDecision{}, false
	}
	by, dateText, ok := strings.Cut(inside, ", ")
	by = strings.TrimSpace(by)
	if !ok || by == "" {
		return AddedDecision{}, false
	}
	date, err := time.Parse("2006-01-02", strings.TrimSpace(dateText))
	if err != nil {
		return AddedDecision{}, false
	}
	return AddedDecision{By: by, Date: date, Title: strings.TrimSpace(title)}, true
}

// decisionsInsertOffset returns the byte offset in content where a new entry goes:
// just after the last non-blank line of the `## Decisions` section.
// The section ends at the next H2 line or at the end of content.
// Headings inside a fenced code block are not headings.
func decisionsInsertOffset(content string) (int, error) {
	lines := strings.Split(content, "\n")
	starts := make([]int, len(lines))
	offset := 0
	for i, line := range lines {
		starts[i] = offset
		offset += len(line) + 1
	}

	head, end := -1, len(lines)
	fenced := fencedLines(lines)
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
		return 0, ErrNoDecisionsHeading
	}

	for end-1 > head && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	if end == len(lines) {
		return len(content), nil
	}
	return starts[end], nil
}

// fencedLines reports for each line whether it is a fence line or lies inside a fenced code block.
// A heading or marker on such a line is ordinary text.
// A fence opens on a line of at most three leading spaces and a run of at least three backticks or tildes.
// A backtick fence whose info string holds a backtick opens none.
// A fence closes on a line of at most three leading spaces and a run of the opening character,
// at least as long as the opening run, followed only by spaces or tabs.
// An unclosed fence runs to the end of the lines.
// A line indented four or more spaces neither opens nor closes a fence.
// A fence inside a list item or blockquote is not recognized.
func fencedLines(lines []string) []bool {
	fenced := make([]bool, len(lines))
	var openChar byte
	openRun := 0
	for i, line := range lines {
		line = strings.TrimRight(line, "\r")
		char, run, rest := fenceRun(line)
		if openRun == 0 {
			if run >= 3 && !(char == '`' && strings.Contains(rest, "`")) {
				openChar, openRun = char, run
				fenced[i] = true
			}
			continue
		}
		fenced[i] = true
		if char == openChar && run >= openRun && strings.Trim(rest, " \t") == "" {
			openRun = 0
		}
	}
	return fenced
}

// fenceRun splits line into the fence character, the length of its leading run and the text after the run.
// It returns a zero run when the line is indented four or more spaces.
// It also returns a zero run when, after at most three spaces, the line does not start with a backtick or tilde.
func fenceRun(line string) (char byte, run int, rest string) {
	indent := 0
	for indent < len(line) && line[indent] == ' ' {
		indent++
	}
	if indent > 3 || indent == len(line) || (line[indent] != '`' && line[indent] != '~') {
		return 0, 0, ""
	}
	char = line[indent]
	end := indent
	for end < len(line) && line[end] == char {
		end++
	}
	return char, end - indent, line[end:]
}
