// digestfile.go renders digest.md, the operator's digest of the record's important events, beside the record.
// An append and a replay each render it from the record they wrote, so the file always follows the record.

package hubevents

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// DigestFileRel is digest.md's path relative to the Bolt checkout, as a slash path: a file in the checkout's root.
const DigestFileRel = lymdirs.HubDigestFileName

// DigestWindow is how far back from the record's newest event digest.md reaches.
const DigestWindow = 24 * time.Hour

// digestFileTimeLayout is how digest.md prints an event's time, in UTC.
const digestFileTimeLayout = "01-02 15:04"

// digestNoEntryHeading heads the group of the events that concern no entry.
const digestNoEntryHeading = "Events with no entry"

// DigestFilePath returns digest.md's absolute path in the Bolt checkout at boltDir.
func DigestFilePath(boltDir string) string {
	return filepath.Join(boltDir, filepath.FromSlash(DigestFileRel))
}

// digestGroup is one entry's important events in digest.md, newest first; heading is empty for the events of no entry.
type digestGroup struct {
	heading string
	events  []Event
}

// RenderDigestFile renders digest.md from the record's events.
// It holds the important events of the DigestWindow up to the record's newest event.
// The file is thus a function of the record alone: two machines that hold the same record render the same file.
// The events are grouped by the entry each names, by slug or else by handle.
// The group of the newest event comes first, and the events that concern no entry come last.
// Each group lists its events newest first, each with its time, kind, actor, what and why.
func RenderDigestFile(events []Event) string {
	var newest time.Time
	for _, event := range events {
		if event.Time.After(newest) {
			newest = event.Time
		}
	}
	opens := newest.Add(-DigestWindow)

	var b strings.Builder
	b.WriteString("# Hub digest\n\n")
	if newest.IsZero() {
		b.WriteString("The event record holds no event.\n")
		return b.String()
	}
	fmt.Fprintf(&b, "The important events of the %s up to %s UTC, newest first, grouped by entry.\n",
		durationText(DigestWindow), newest.UTC().Format(time.RFC3339))
	fmt.Fprintf(&b, "It is rendered from `%s` on every change of the record and is overwritten.\n\n", FileRel)

	groups := groupDigestEvents(events, opens)
	if len(groups) == 0 {
		b.WriteString("No important event stands in that span.\n")
		return b.String()
	}
	for _, group := range groups {
		heading := group.heading
		if heading == "" {
			heading = digestNoEntryHeading
		}
		fmt.Fprintf(&b, "## %s\n\n", heading)
		for _, event := range group.events {
			fmt.Fprintf(&b, "- %s %s by %s: %s", event.Time.UTC().Format(digestFileTimeLayout), event.Kind, event.Actor, oneLine(event.What))
			if event.Why != "" {
				fmt.Fprintf(&b, ", because %s", oneLine(event.Why))
			}
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}
	return b.String()
}

// groupDigestEvents returns the important events stamped at or after opens, grouped by entry, newest first.
// The group of the events with no entry comes last.
func groupDigestEvents(events []Event, opens time.Time) []digestGroup {
	shown := slices.DeleteFunc(slices.Clone(events), func(event Event) bool {
		return event.Time.Before(opens) || !Important(event)
	})
	slices.SortStableFunc(shown, func(a, b Event) int {
		if c := b.Time.Compare(a.Time); c != 0 {
			return c
		}
		return strings.Compare(b.ID, a.ID)
	})
	var groups []digestGroup
	index := map[string]int{}
	var noEntry digestGroup
	for _, event := range shown {
		heading := strings.TrimSpace(event.Entry.Handle + " " + event.Entry.Slug)
		if heading == "" {
			noEntry.events = append(noEntry.events, event)
			continue
		}
		key := event.Entry.Slug
		if key == "" {
			key = event.Entry.Handle
		}
		at, held := index[key]
		if !held {
			at = len(groups)
			index[key] = at
			groups = append(groups, digestGroup{heading: heading})
		}
		groups[at].events = append(groups[at].events, event)
	}
	if len(noEntry.events) > 0 {
		groups = append(groups, noEntry)
	}
	return groups
}

// durationText words a whole number of hours, such as `24 hours`.
func durationText(span time.Duration) string {
	return fmt.Sprintf("%d hours", int(span/time.Hour))
}

// writeDigestFile renders digest.md from lines, the record's lines, and writes it in the Bolt checkout at boltDir.
func writeDigestFile(boltDir string, lines []line) error {
	var events []Event
	for _, l := range lines {
		if l.decoded {
			events = append(events, l.event)
		}
	}
	return fsx.AtomicWriteBytes(DigestFilePath(boltDir), []byte(RenderDigestFile(events)))
}
