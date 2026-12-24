// digestmarkdown.go renders the hub digest as a short markdown summary for the operator.

package reportengine

import (
	"fmt"
	"strings"
	"time"
)

// digestTimeLayout is how the digest prints an event's time, in UTC.
const digestTimeLayout = "01-02 15:04"

// RenderDigestMarkdown renders d as markdown, opening with a note when the span reaches back before the record.
// A section of the wakes and batched events per event class follows when the span holds any.
// One section per entry follows, and one for the events with no entry.
// Each section names its parts only when they hold something.
func RenderDigestMarkdown(d Digest) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Hub digest since %s\n\n", d.Since.UTC().Format(time.RFC3339))
	switch {
	case d.RecordStart.IsZero():
		b.WriteString("The event record holds no event.\n\n")
	case d.PredatesRecord:
		fmt.Fprintf(&b, "The event record starts at %s; nothing before it is shown.\n\n", d.RecordStart.UTC().Format(time.RFC3339))
	}
	if len(d.Deliveries) > 0 {
		b.WriteString("## Deliveries to the orch\n\n")
		for _, delivery := range d.Deliveries {
			fmt.Fprintf(&b, "- %s: %d woke the orch, %d batched, %d of them reported\n", delivery.Class, delivery.Wakes, delivery.Batched, delivery.Reported)
		}
		b.WriteString("\n")
	}
	for _, group := range d.Entries {
		heading := strings.TrimSpace(strings.Join([]string{group.Handle, group.Slug}, " "))
		if group.Title != "" {
			heading += " — " + group.Title
		}
		writeDigestGroup(&b, heading, group)
	}
	writeDigestGroup(&b, "Events with no entry", d.NoEntry)
	return b.String()
}

// joinLines returns text with each run of line breaks replaced by one space, so it stays inside its list item.
func joinLines(text string) string {
	lines := strings.FieldsFunc(text, func(r rune) bool { return r == '\r' || r == '\n' })
	return strings.Join(lines, " ")
}

// writeDigestGroup writes one group's section under heading.
// A group with nothing to show writes nothing.
func writeDigestGroup(b *strings.Builder, heading string, g DigestGroup) {
	if g.Run == nil && len(g.Landed)+len(g.Halted)+len(g.Chosen)+len(g.Waiting) == 0 && g.Other == 0 {
		return
	}
	fmt.Fprintf(b, "## %s\n\n", heading)
	if g.Run != nil {
		fmt.Fprintf(b, "- Now %s at %s\n", g.Run.State, g.Run.Row)
	}
	for _, event := range g.Landed {
		fmt.Fprintf(b, "- Landed %s: %s\n", event.Time.UTC().Format(digestTimeLayout), joinLines(event.What))
	}
	for _, event := range g.Halted {
		fmt.Fprintf(b, "- Halted %s: %s\n", event.Time.UTC().Format(digestTimeLayout), joinLines(event.What))
	}
	for _, event := range g.Chosen {
		fmt.Fprintf(b, "- Chose %s, %s by %s: %s", event.Time.UTC().Format(digestTimeLayout), event.Kind, event.Actor, joinLines(event.What))
		if event.Why != "" {
			fmt.Fprintf(b, ", because %s", joinLines(event.Why))
		}
		b.WriteString("\n")
	}
	for _, wait := range g.Waiting {
		fmt.Fprintf(b, "- Waits for the operator (%s) since %s: %s\n", wait.Wait, wait.Time.UTC().Format(digestTimeLayout), joinLines(wait.What))
	}
	if g.Other > 0 {
		fmt.Fprintf(b, "- %d other events\n", g.Other)
	}
	b.WriteString("\n")
}
