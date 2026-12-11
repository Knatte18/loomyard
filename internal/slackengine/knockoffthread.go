// knockoffthread.go ties an operator's thread reply to the post it answers.
// A thread under a knock-off post or a dobby reminder line reaches the orch with that post's line quoted first.
// It also declares the reminder lines' one format and the open knock-offs whose threads are read past threadRetention.

package slackengine

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/creelengine"
)

// threadParentPrefix opens the line that quotes the post a forwarded thread reply answers.
const threadParentPrefix = "> in reply to: "

// OpenKnockOff is a knock-off the hub's dobbies hold open until its end event.
type OpenKnockOff struct {
	// Kind is the knock-off's kind phrase, Slug the board entry it concerns and Key a halt's key, empty for none.
	Kind, Slug, Key string
	// Posted is when the knock-off was posted to the relay's program.
	Posted time.Time
}

// ReminderLine is what one of the dobby's reminder lines names: a knock-off still open, or a run waiting at a row.
type ReminderLine struct {
	// Slug is the board entry the line concerns.
	Slug string
	// Kind is the knock-off's kind phrase, empty for a wait.
	Kind string
	// Key is the knock-off's key, empty for a keyless knock-off and for a wait.
	Key string
	// Row is the row a run waits at, empty for a knock-off.
	Row string
}

var (
	// knockOffReminder matches a knock-off reminder line: `<slug>: <kind phrase>[ <key>] open for <N> minutes`.
	knockOffReminder = regexp.MustCompile(`^(\S+): (` + strings.Join([]string{
		regexp.QuoteMeta(creelengine.KnockOffPhrase), regexp.QuoteMeta(creelengine.HeldPhrase),
		regexp.QuoteMeta(creelengine.MergeReadyPhrase), regexp.QuoteMeta(creelengine.SplitReadyPhrase),
		regexp.QuoteMeta(creelengine.LegacyKnockOffPhrase),
	}, "|") + `)(?: (\S+))? open for (\d+) minutes$`)
	// waitReminder matches a wait reminder line: `<slug>: waiting at <row> for <N> minutes`.
	waitReminder = regexp.MustCompile(`^(\S+): waiting at (\S+) for (\d+) minutes$`)
)

// FormatKnockOffReminder renders the reminder line of a knock-off of kind and key about slug, open for open.
// It opens with no knock-off header, so the relay mentions no one on it.
func FormatKnockOffReminder(slug, kind, key string, open time.Duration) string {
	named := kind
	if key != "" {
		named += " " + key
	}
	return fmt.Sprintf("%s: %s open for %d minutes", slug, named, int(open.Minutes()))
}

// FormatWaitReminder renders the reminder line of the run slug waiting at row for waited.
func FormatWaitReminder(slug, row string, waited time.Duration) string {
	return fmt.Sprintf("%s: waiting at %s for %d minutes", slug, row, int(waited.Minutes()))
}

// ParseReminderLine reads a reminder line; ok is false for any other text.
func ParseReminderLine(line string) (ReminderLine, bool) {
	if match := knockOffReminder.FindStringSubmatch(line); match != nil {
		return ReminderLine{Slug: match[1], Kind: match[2], Key: match[3]}, true
	}
	if match := waitReminder.FindStringSubmatch(line); match != nil {
		return ReminderLine{Slug: match[1], Row: match[2]}, true
	}
	return ReminderLine{}, false
}

// threadParentLine returns the line a reply in the thread of parentText quotes:
// the parent's first line when it opens with a knock-off header or is a reminder line, else "".
func threadParentLine(parentText string) string {
	line := creelengine.SlackPostFirstLine(parentText)
	if _, header := creelengine.ParseKnockOffHeader(line); header {
		return line
	}
	if _, reminder := ParseReminderLine(line); reminder {
		return line
	}
	return ""
}

// namesOpenKnockOff reports whether a post's text names a knock-off of open, by its header or by its reminder line.
// The earlier knock-off phrase names the same knock-off as the current one.
func namesOpenKnockOff(text string, open []OpenKnockOff) bool {
	line := creelengine.SlackPostFirstLine(text)
	var kind, slug, key string
	if header, ok := creelengine.ParseKnockOffHeader(line); ok {
		kind, slug, key = header.Kind, header.Slug, header.Key
	} else if reminder, ok := ParseReminderLine(line); ok && reminder.Kind != "" {
		kind, slug, key = reminder.Kind, reminder.Slug, reminder.Key
	} else {
		return false
	}
	for _, knockOff := range open {
		if sameKnockOffKind(knockOff.Kind, kind) && knockOff.Slug == slug && knockOff.Key == key {
			return true
		}
	}
	return false
}

// sameKnockOffKind reports whether two kind phrases name the same kind.
// The earlier knock-off phrase reads as the current one.
func sameKnockOffKind(a, b string) bool {
	canonical := func(kind string) string {
		if kind == creelengine.LegacyKnockOffPhrase {
			return creelengine.KnockOffPhrase
		}
		return kind
	}
	return canonical(a) == canonical(b)
}

// earliestPosted returns the Slack timestamp a second before the earliest post of open, and false for an empty open.
func earliestPosted(open []OpenKnockOff) (string, bool) {
	if len(open) == 0 {
		return "", false
	}
	earliest := open[0].Posted
	for _, knockOff := range open[1:] {
		if knockOff.Posted.Before(earliest) {
			earliest = knockOff.Posted
		}
	}
	return slackTimestamp(earliest.Add(-time.Second)), true
}
