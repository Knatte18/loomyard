// append.go writes the design calls made after a Discussion into the decision record.
// It writes their `## Decisions` entries and `## PATTERN changes` bullets,
// and it parses those entries and checks that a record keeps them.

package discussionparser

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/codefence"
	"github.com/Knatte18/loomyard/internal/fsx"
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
	// WithdrawnPattern, when set, is the entry ID whose declared PATTERN changes the decision takes back.
	// Every bullet of the ID is struck with the decision's entry, which names the ID.
	// Never set it with PatternChange: the withdrawal wins, and PatternChange is not written.
	WithdrawnPattern string
	// DroppedCreates are the Create targets the decision drops, each spelled as the plan spells it.
	// Each is written as its own `Drops Create: `<target>`` line after the Rationale paragraph.
	DroppedCreates []string
}

// AppendDecisions adds every entry of ds, in order, to the end of decisionRecordPath's `## Decisions` section.
// A PatternChange writes a bullet ending in ` — added after Discussion (<by>, <date>)` to `## PATTERN changes`.
// It replaces the bullet for its ID in the section, or else goes after its last bullet, and a missing section is created.
// An edit of a background replaces only the edit of the same old text, and no other bullet replaces one.
// A WithdrawnPattern removes its ID's bullets, and its entry names the ID in a `Withdraws:` line.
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
	if err := fsx.AtomicWriteInExistingDir(decisionRecordPath, []byte(updated), info.Mode().Perm()); err != nil {
		return nil, err
	}

	findings, err := Validate(decisionRecordPath, supportLogPath)
	if err == nil && len(findings) == 0 {
		return nil, nil
	}
	if restoreErr := fsx.AtomicWriteInExistingDir(decisionRecordPath, prior, info.Mode().Perm()); restoreErr != nil {
		return nil, errors.Join(err, restoreErr)
	}
	return findings, err
}

// insertDecision returns content with d's entry added at the end of its `## Decisions` section.
// When d.PatternChange or d.WithdrawnPattern is set, it also writes or strikes d's `## PATTERN changes` bullets.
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

	withdrawn := strings.TrimSpace(d.WithdrawnPattern)
	if withdrawn != "" {
		if len(patternBullets(content, withdrawn)) == 0 {
			return "", fmt.Errorf("%w: %s", ErrPatternBulletAbsent, withdrawn)
		}
		entry += "\nWithdraws: `" + withdrawn + "`\n"
	}
	content = content[:at] + entry + content[at:]
	switch {
	case withdrawn != "":
		return strikePatternBullets(content, withdrawn), nil
	case d.PatternChange != nil:
		return placePatternBullet(content, *d.PatternChange, by, d.Date), nil
	}
	return content, nil
}

// strikePatternBullets returns content without the `## PATTERN changes` bullet lines that name id.
func strikePatternBullets(content, id string) string {
	bullets := patternBullets(content, id)
	for _, bullet := range slices.Backward(bullets) {
		content = content[:bullet.start] + strings.TrimPrefix(content[bullet.end:], "\n")
	}
	return content
}

// placePatternBullet returns content with the bullet of change, marked as added by the author by on date.
// It takes the place of the bullet that rewrites the same place, or else goes last in the section.
func placePatternBullet(content string, change PatternChange, by string, date time.Time) string {
	change.ID = strings.TrimSpace(change.ID)
	bullet := patternChangeAppendedBullet(change, by, date)
	if start, end, found := patternBulletAt(content, change); found {
		return content[:start] + bullet + content[end:]
	}
	at, needHeading := patternChangesInsertOffset(content)
	return content[:at] + patternChangesInsertion(content, at, needHeading, bullet) + content[at:]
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
	if codefence.Unclosed(lines) >= 0 {
		return fmt.Errorf("decision %s opens a code fence it never closes, so %w", name, ErrDecisionTextBreaksRecord)
	}
	fenced := codefence.Lines(lines)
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
	fenced := codefence.Lines(lines)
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
	var texts []string
	for _, span := range addedDecisionSpans(lines, codefence.Lines(lines)) {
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
	fenced := codefence.Lines(lines)
	var dropped map[string]string
	for _, span := range addedDecisionSpans(lines, fenced) {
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
// It then returns one `pattern-change-dropped` Finding per added bullet that a version holds and record lacks.
// Bullets match by ID, and edits of a background by ID and old text.
// An ID named by a `Withdraws:` line of an added-decision entry is exempt, even if re-added.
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

// checkDroppedPatternBullets returns one pattern-change-dropped Finding per place whose appended bullet was dropped.
// A place is reported once, when some version holds an appended bullet for it and the record holds none.
// An ID the `Withdraws:` lines of the record's added-decision entries name is exempt.
func checkDroppedPatternBullets(record []byte, versions [][]byte) []Finding {
	keptBullets, problems := ParsePatternChanges(record)
	if len(problems) > 0 {
		return nil
	}
	withdrawn, seen := withdrawnPatternIDs(record), map[string]bool{}
	for _, c := range keptBullets {
		if c.By != "" {
			seen[c.place()] = true
		}
	}

	var findings []Finding
	for _, version := range versions {
		held, problems := ParsePatternChanges(version)
		if len(problems) > 0 {
			continue
		}
		for _, c := range held {
			if c.By == "" || withdrawn[c.ID] || seen[c.place()] {
				continue
			}
			seen[c.place()] = true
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
	fenced := codefence.Lines(lines)
	withdrawn := map[string]bool{}
	for _, span := range addedDecisionSpans(lines, fenced) {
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
	first, end := sectionBounds(lines, codefence.Lines(lines), decisionsHeading)
	if first < 0 {
		return 0, ErrNoDecisionsHeading
	}
	return lineStart(lines, lastNonBlankEnd(lines, first, end)), nil
}
