// patternchanges.go parses, checks and rewrites the decision record's optional `## PATTERN changes` section.
// The section declares the PATTERN entries a task adds, changes or removes.

package discussionparser

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/codefence"
)

// patternChangesHeading is the H2 heading of the optional PATTERN changes section.
const patternChangesHeading = "## PATTERN changes"

// checkPatternChangeMalformed is the check name for a bullet of the PATTERN changes section
// that breaks the bullet shape.
const checkPatternChangeMalformed = "pattern-change-malformed"

// ErrPatternChangesInvalid reports a decision record whose `## PATTERN changes` section is malformed.
var ErrPatternChangesInvalid = errors.New("decision record's PATTERN changes section is malformed")

// ErrPatternBulletAbsent reports a withdrawal of an entry the record's `## PATTERN changes` section holds no bullet for.
var ErrPatternBulletAbsent = errors.New("decision record's \"## PATTERN changes\" section holds no bullet to withdraw")

// The actions a PATTERN change bullet declares.
const (
	patternActionAdds    = "adds"
	patternActionChanges = "changes"
	patternActionRemoves = "removes"
	// PatternActionBackground replaces one place in the entry's background and leaves its rule text alone.
	PatternActionBackground = "background"
)

// patternEditArrow stands between the quoted old and new text of a `background` bullet.
const patternEditArrow = " → "

// PatternActionWithdraws is the action an added decision names to strike a declared bullet.
// It is no bullet action, since a withdrawal leaves no bullet behind.
const PatternActionWithdraws = "withdraws"

// patternWithdrawalLine matches the line closing an added-decision entry that withdrew a bullet, capturing the entry ID.
var patternWithdrawalLine = regexp.MustCompile("^Withdraws: `(PATTERN-[a-z0-9-]+)`$")

// patternBulletHead matches the start of a bullet: the backticked entry ID and the em dash, capturing the ID and the rest of the line.
var patternBulletHead = regexp.MustCompile("^- `(PATTERN-[a-z0-9-]+)` — (.+)$")

// patternBulletSuffix matches the suffix appended to a bullet after the Discussion, capturing the author and the day.
var patternBulletSuffix = regexp.MustCompile(` — added after Discussion \(([^,()]+), ([0-9]{4}-[0-9]{2}-[0-9]{2})\)$`)

// PatternChange is one entry of the decision record's `## PATTERN changes` section:
// a PATTERN entry the task adds, changes or removes.
// By and Date are set only on a bullet appended after the Discussion.
type PatternChange struct {
	// ID is the entry ID with its `PATTERN-` prefix and no backticks.
	ID string
	// Action is `adds`, `changes`, `removes` or `background`.
	Action string
	// Text is the new entry text, the quoted old and new text for `background`, and empty for `removes`.
	Text string
	By   string
	Date time.Time
}

// BackgroundChange returns the change that replaces oldText by newText in the background of the entry id.
// Neither text may be blank.
func BackgroundChange(id, oldText, newText string) PatternChange {
	return PatternChange{ID: id, Action: PatternActionBackground, Text: strconv.Quote(oldText) + patternEditArrow + strconv.Quote(newText)}
}

// BackgroundEdit returns the text a `background` change replaces and the text it puts there.
// It reports false for any other action, and for a Text that is not two quoted texts that are not blank.
func (c PatternChange) BackgroundEdit() (oldText, newText string, ok bool) {
	if c.Action != PatternActionBackground {
		return "", "", false
	}
	oldText, rest, ok := cutQuoted(c.Text)
	if !ok {
		return "", "", false
	}
	rest, ok = strings.CutPrefix(rest, patternEditArrow)
	if !ok {
		return "", "", false
	}
	newText, rest, ok = cutQuoted(rest)
	if !ok || rest != "" {
		return "", "", false
	}
	return oldText, newText, true
}

// cutQuoted returns the double-quoted text that opens text, unquoted, and what follows it.
// It reports false when text opens with none or with a blank one.
func cutQuoted(text string) (unquoted, rest string, ok bool) {
	quoted, err := strconv.QuotedPrefix(text)
	if err != nil || quoted[0] != '"' {
		return "", "", false
	}
	if unquoted, err = strconv.Unquote(quoted); err != nil || strings.TrimSpace(unquoted) == "" {
		return "", "", false
	}
	return unquoted, text[len(quoted):], true
}

// place returns the key of what the change rewrites, which at most one bullet of a section may name.
// It is the entry ID for a change of the entry itself, and the ID with the old text for an edit of its background.
func (c PatternChange) place() string {
	if oldText, _, ok := c.BackgroundEdit(); ok {
		return c.ID + "\n" + oldText
	}
	return c.ID
}

// Bullet renders the change as the section's bullet, without the appended-after-Discussion suffix.
func (c PatternChange) Bullet() string {
	bullet := "- `" + c.ID + "` — " + c.Action
	if c.Action == patternActionRemoves {
		return bullet
	}
	return bullet + ": " + c.Text
}

// ParsePatternChanges reads the `## PATTERN changes` section of record and returns its entries in order.
// The section runs from its heading to the next H2 outside a fenced block.
// The findings name the line of each malformed entry.
// A record without the section returns nil and no finding.
// A finding's Path is left empty for the caller to set.
func ParsePatternChanges(record []byte) ([]PatternChange, []Finding) {
	lines := strings.Split(string(record), "\n")
	first, end := sectionBounds(lines, codefence.Lines(lines), patternChangesHeading)

	var changes []PatternChange
	var findings []Finding
	seen, removed, edited := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for i := first; i < end; i++ {
		line := strings.TrimRight(lines[i], " \t\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		change, problem := parsePatternBullet(line)
		removes, edits := change.Action == patternActionRemoves, change.Action == PatternActionBackground
		switch {
		case problem != "":
		case seen[change.place()] && edits:
			problem = "a second `background` bullet for one place of `" + change.ID + "`"
		case seen[change.place()]:
			problem = "a second bullet for `" + change.ID + "`"
		case removes && edited[change.ID] || edits && removed[change.ID]:
			problem = "`" + change.ID + "` is removed and has its background edited; keep one of the two"
		}
		if problem != "" {
			findings = append(findings, Finding{
				Check:  checkPatternChangeMalformed,
				Detail: fmt.Sprintf("line %d: %s", i+1, problem),
			})
			continue
		}
		seen[change.place()] = true
		removed[change.ID] = removed[change.ID] || removes
		edited[change.ID] = edited[change.ID] || edits
		changes = append(changes, change)
	}
	return changes, findings
}

// parsePatternBullet parses one non-blank line of the section.
// The second result is empty for a bullet of the shape,
// and the first result is meaningful only then.
func parsePatternBullet(line string) (PatternChange, string) {
	head := patternBulletHead.FindStringSubmatch(line)
	if head == nil {
		return PatternChange{}, fmt.Sprintf("%q is not a bullet of the shape - `PATTERN-<id>` — adds|changes: <text>, background: \"<old text>\" → \"<new text>\" or removes, with <id> in [a-z0-9-]+", line)
	}
	change := PatternChange{ID: head[1]}
	rest := head[2]

	if suffix := patternBulletSuffix.FindStringSubmatchIndex(rest); suffix != nil {
		date, err := time.Parse("2006-01-02", rest[suffix[4]:suffix[5]])
		if err != nil {
			return PatternChange{}, fmt.Sprintf("the appended suffix of `%s` carries an invalid date", change.ID)
		}
		change.By = strings.TrimSpace(rest[suffix[2]:suffix[3]])
		change.Date = date
		rest = rest[:suffix[0]]
	}

	if rest == patternActionRemoves {
		change.Action = patternActionRemoves
		return change, ""
	}
	if strings.HasPrefix(rest, patternActionRemoves) {
		return PatternChange{}, fmt.Sprintf("`%s` removes an entry and takes no text", change.ID)
	}
	action, text, _ := strings.Cut(rest, ":")
	action, text = strings.TrimSpace(action), strings.TrimSpace(text)
	change.Action, change.Text = action, text
	switch action {
	case patternActionAdds, patternActionChanges:
		if text == "" {
			return PatternChange{}, fmt.Sprintf("`%s` %s an entry and needs its new text after a colon", change.ID, action)
		}
	case PatternActionBackground:
		if _, _, ok := change.BackgroundEdit(); !ok {
			return PatternChange{}, fmt.Sprintf("`%s` edits a background and needs \"<old text>\" → \"<new text>\" after a colon, both in double quotes with a line break written \\n, and neither blank", change.ID)
		}
	default:
		return PatternChange{}, fmt.Sprintf("`%s` has unknown action %q; want adds, changes, background or removes", change.ID, action)
	}
	return change, ""
}

// checkPatternChangeOverCap is the check name for an `adds` or `changes` bullet
// whose rule text is over the PATTERN.md entry cap.
const checkPatternChangeOverCap = "pattern-change-over-cap"

// patternEntryTextCap is the longest a PATTERN.md entry's rule text may be, in runes.
// It equals the cap of the PATTERN.md format, a value this leaf package may not import.
const patternEntryTextCap = 280

// patternLinkTailRe matches the background link that may close a prescribed entry text, with its separator.
var patternLinkTailRe = regexp.MustCompile(` — \[background\]\([^)]*\)$`)

// patternRuleText returns text without a trailing background link and then a trailing " (test)" marker.
// The cap measures this rule text only.
func patternRuleText(text string) string {
	return strings.TrimSuffix(patternLinkTailRe.ReplaceAllString(text, ""), " (test)")
}

// patternOverCapFindings returns one pattern-change-over-cap finding per over-cap change, in order.
// A bullet appended after the Discussion is measured like any other, since the entry text it prescribes is the same.
// The finding's Path is left empty.
func patternOverCapFindings(changes []PatternChange) []Finding {
	var findings []Finding
	for _, c := range changes {
		if c.Action == patternActionRemoves || c.Action == PatternActionBackground {
			continue
		}
		length := len([]rune(patternRuleText(c.Text)))
		if length <= patternEntryTextCap {
			continue
		}
		wayForward := "shorten the text or move its detail to the entry's background file"
		if c.By != "" {
			wayForward = "the bullet was appended after the Discussion, so ask the parent to re-record the entry with a shorter `--pattern-text` through `lym loom decision add`, which replaces the bullet"
		}
		findings = append(findings, Finding{
			Check:  checkPatternChangeOverCap,
			Detail: fmt.Sprintf("`%s` %s a rule text of %d characters, over the %d cap of a PATTERN.md entry's rule text; way forward: %s", c.ID, c.Action, length, patternEntryTextCap, wayForward),
		})
	}
	return findings
}

// PatternTextOverCap reports whether the rule text of the given text runs past the PATTERN.md entry cap.
func PatternTextOverCap(text string) bool {
	return len([]rune(patternRuleText(text))) > patternEntryTextCap
}

// PatternClusterMapping moves one declared PATTERN change onto the live entry that absorbs it.
type PatternClusterMapping struct {
	// SketchID is the entry ID the record's bullet names.
	SketchID string
	// Entry is the live entry's ID, and Text its whole new text.
	Entry string
	Text  string
}

// MapPatternChanges returns record with each mapping's bullet rewritten in place as a `changes` bullet.
// The bullet names the live entry that absorbs the change.
// A `background` bullet is never the one rewritten.
// Every other byte stays,
// and with no mappings record comes back unchanged.
func MapPatternChanges(record []byte, mappings []PatternClusterMapping) ([]byte, error) {
	content := string(record)
	for _, mapping := range mappings {
		start, end, found := patternBulletAt(content, PatternChange{ID: mapping.SketchID})
		if !found {
			return nil, fmt.Errorf("the decision record's %q section holds no bullet for %s", patternChangesHeading, mapping.SketchID)
		}
		change := PatternChange{ID: mapping.Entry, Action: patternActionChanges, Text: strings.TrimSpace(mapping.Text)}
		content = content[:start] + change.Bullet() + content[end:]
	}
	return []byte(content), nil
}

// notesHeading is the optional H2 heading a new PATTERN changes section is placed before.
const notesHeading = "## Notes for the plan writer"

// patternChangeAppendedBullet renders change as a bullet marked as added after the Discussion.
// It names by and the UTC day of date in that suffix.
// The fields are trimmed.
// A `removes` bullet keeps the text it carries, so `ParsePatternChanges` refuses it.
func patternChangeAppendedBullet(change PatternChange, by string, date time.Time) string {
	change.ID = strings.TrimSpace(change.ID)
	change.Action = strings.TrimSpace(change.Action)
	change.Text = strings.TrimSpace(change.Text)
	bullet := change.Bullet()
	if change.Action == patternActionRemoves && change.Text != "" {
		bullet += ": " + change.Text
	}
	return bullet + " — added after Discussion (" + by + ", " + date.UTC().Format("2006-01-02") + ")"
}

// patternChangesInsertOffset returns the byte offset in content where a new PATTERN changes bullet or section goes.
// When the section exists, the offset is after its last non-blank line and needHeading is false.
// Otherwise needHeading is true, and the offset is the start of the `## Notes for the plan writer` heading line;
// without that heading, it is the end of content.
// Headings inside a fenced code block are not headings.
func patternChangesInsertOffset(content string) (offset int, needHeading bool) {
	lines := strings.Split(content, "\n")
	fenced := codefence.Lines(lines)
	if first, end := sectionBounds(lines, fenced, patternChangesHeading); first >= 0 {
		return lineStart(lines, lastNonBlankEnd(lines, first, end)), false
	}
	if notesFirst, _ := sectionBounds(lines, fenced, notesHeading); notesFirst >= 0 {
		return lineStart(lines, notesFirst-1), true
	}
	return len(content), true
}

// patternBullet is where one `## PATTERN changes` bullet stands in a record, without its newline,
// and the place its change rewrites.
type patternBullet struct {
	start, end int
	place      string
}

// patternBullets returns the `## PATTERN changes` bullets of content that name id, in order.
// A bullet of a malformed shape is among them, as long as its entry ID and dash are in place, and its place is id.
// It returns none when the record has no such section.
// Headings and bullets inside a fenced code block are not headings or bullets.
func patternBullets(content, id string) []patternBullet {
	lines := strings.Split(content, "\n")
	fenced := codefence.Lines(lines)
	first, sectionEnd := sectionBounds(lines, fenced, patternChangesHeading)
	var bullets []patternBullet
	for i := first; i < sectionEnd; i++ {
		if fenced[i] {
			continue
		}
		line := strings.TrimRight(lines[i], " \t\r")
		head := patternBulletHead.FindStringSubmatch(line)
		if head == nil || head[1] != id {
			continue
		}
		start := lineStart(lines, i)
		bullet := patternBullet{start: start, end: start + len(lines[i]), place: id}
		if change, problem := parsePatternBullet(line); problem == "" {
			bullet.place = change.place()
		}
		bullets = append(bullets, bullet)
	}
	return bullets
}

// patternBulletAt returns the byte range in content of the bullet that rewrites the same place as change.
// The range excludes the newline, and found is false when no bullet does.
func patternBulletAt(content string, change PatternChange) (start, end int, found bool) {
	for _, bullet := range patternBullets(content, change.ID) {
		if bullet.place == change.place() {
			return bullet.start, bullet.end, true
		}
	}
	return 0, 0, false
}

// patternChangesInsertion returns the text that places bullet into content at offset.
// It is the bullet alone when needHeading is false;
// otherwise it is a new `## PATTERN changes` section holding the bullet.
func patternChangesInsertion(content string, offset int, needHeading bool, bullet string) string {
	prefix := ""
	if offset == len(content) && offset > 0 && content[offset-1] != '\n' {
		prefix = "\n"
	}
	if !needHeading {
		return prefix + bullet + "\n"
	}
	section := patternChangesHeading + "\n\n" + bullet + "\n"
	if offset < len(content) {
		return section + "\n"
	}
	if !strings.HasSuffix(content, "\n\n") {
		prefix += "\n"
	}
	return prefix + section
}

// DeclaredPatternChanges returns the bullets of the decision record's `## PATTERN changes` section in order.
// The bullets carry no appended suffix.
// An empty recordPath or a record that does not exist returns nil and no error, as does a record without the section.
// Other errors reading the record are returned unchanged.
// A malformed section is reported as an error wrapping `ErrPatternChangesInvalid`.
func DeclaredPatternChanges(recordPath string) ([]string, error) {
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
	changes, findings := ParsePatternChanges(data)
	if len(findings) > 0 {
		details := make([]string, len(findings))
		for i, f := range findings {
			details[i] = f.Detail
		}
		return nil, fmt.Errorf("%w: %s, section %s: %s; way forward: the operator fixes and commits the `%s` section of the decision record (the orch never edits the record and escalates this refusal to the operator), confirms it with `lym loom validate-discussion`, then",
			ErrPatternChangesInvalid, recordPath, patternChangesHeading, strings.Join(details, "; "), patternChangesHeading)
	}
	var bullets []string
	for _, c := range changes {
		bullets = append(bullets, c.Bullet())
	}
	return bullets, nil
}

// DraftPatternChanges returns the bullets of the `## PATTERN changes` section of a decision record still being written.
// The bullets come in order and carry no appended suffix.
// A malformed section counts as declaring nothing, so the session that mends it can be launched.
// An empty recordPath, a record that does not exist and a record without the section declare nothing either.
func DraftPatternChanges(recordPath string) ([]string, error) {
	bullets, err := DeclaredPatternChanges(recordPath)
	if errors.Is(err, ErrPatternChangesInvalid) {
		return nil, nil
	}
	return bullets, err
}
