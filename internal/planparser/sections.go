// sections.go extracts the optional plan-level body sections of the overview, 00-overview.md, into Plan's fields:
// SharedDecisions, RenameMechanic, Verify and PatternChanges.
// The sections are "## Shared Decisions", "## Rename mechanic", "## verify:" and "## PATTERN changes".

package planparser

import (
	"strings"

	"github.com/Knatte18/loomyard/internal/codefence"
)

// planVerifyHeading is the exact "## " heading loom-plan-spec.md pins for the optional plan-level verify section.
const planVerifyHeading = "## verify:"

// sharedDecisionsHeading and renameMechanicHeading are the exact "## " headings that loom-plan-spec.md pins.
const (
	sharedDecisionsHeading = "## Shared Decisions"
	renameMechanicHeading  = "## Rename mechanic"
)

// extractSection returns the lines strictly between an exact heading match and the next "## " heading or EOF.
// It returns nil when body has no such heading.
// A line in a fenced code block is no heading.
func extractSection(body, heading string) []string {
	lines := strings.Split(body, "\n")
	headingIdx, end := sectionBounds(lines, heading)
	if headingIdx == -1 {
		return nil
	}
	return lines[headingIdx+1 : end]
}

// sectionBounds returns the index of the first line that is heading,
// and the index of the next "## " heading or len(lines) when none follows.
// headingIdx is -1 when no line is heading.
// A line in a fenced code block is no heading.
func sectionBounds(lines []string, heading string) (headingIdx, end int) {
	fenced := codefence.Lines(lines)
	headingIdx = -1
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		switch {
		case fenced[i]:
		case headingIdx == -1:
			if trimmed == heading {
				headingIdx = i
			}
		case strings.HasPrefix(trimmed, "## "):
			return headingIdx, i
		}
	}
	return headingIdx, len(lines)
}

// joinSectionBody joins section's lines back into a single trimmed string, preserving internal blank lines and formatting.
func joinSectionBody(section []string) string {
	if section == nil {
		return ""
	}
	return strings.TrimSpace(strings.Join(section, "\n"))
}

// verifyCommandJoiner chains the verify section's command lines into one shell command line,
// so the first failing command fails the whole check.
const verifyCommandJoiner = " && "

// joinVerifyCommands chains section's command lines, each trimmed, into the single command line the plan's verify runs.
// It returns "" when section is nil or holds only blank, fence, and comment lines.
// Two kinds of line are skipped, judged on the trimmed line:
// a markdown code-fence line, which starts with "```" or "~~~", and a full-line shell comment, which starts with "#".
// A chained fence marker is a shell syntax error at every commit,
// and a chained comment turns every later command into comment text, a silent false pass.
// The section holds one or more commands, one per line, so every command line is kept.
func joinVerifyCommands(section []string) string {
	var commands []string
	for _, raw := range section {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") || strings.HasPrefix(line, "#") {
			continue
		}
		commands = append(commands, line)
	}
	return strings.Join(commands, verifyCommandJoiner)
}

// patternChangesHeading is the exact "## " heading loom-plan-spec.md pins for the optional PATTERN changes section.
const patternChangesHeading = "## PATTERN changes"

// patternEntryPrefix opens the backticked entry id of a PATTERN changes bullet.
const patternEntryPrefix = "PATTERN-"

// patternChangeSeparator joins a bullet's entry id to its action.
const patternChangeSeparator = " — "

// PatternChange is one bullet of the overview's "## PATTERN changes" section.
// It holds the PATTERN entry the task changes, how it changes, and the declared text.
// A line fitting no bullet shape is kept rather than dropped,
// with an empty ID and Action and the whole line as Text.
type PatternChange struct {
	// ID is the backticked entry id without the backticks, such as "PATTERN-cwd-resolution".
	ID string
	// Action is the verb before the colon, or "removes" for a bullet that ends there.
	Action string
	// Text is the trimmed declared text after the colon, empty for "removes".
	Text string
}

// parsePatternChanges reads each non-blank, non-fence line of section as a PATTERN change.
// The shapes are "- `PATTERN-<id>` — <action>: <text>" and "- `PATTERN-<id>` — removes".
// A line of either shape yields its id, action and text;
// any other line yields an entry with only Text set to the trimmed line.
// It returns nil when the section yields no change.
func parsePatternChanges(section []string) []PatternChange {
	var changes []PatternChange
	for _, raw := range section {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			continue
		}
		if change, ok := parsePatternChangeBullet(line); ok {
			changes = append(changes, change)
			continue
		}
		changes = append(changes, PatternChange{Text: line})
	}
	return changes
}

// parsePatternChangeBullet reports line's id, action and text when it fits the PATTERN change bullet shape.
func parsePatternChangeBullet(line string) (PatternChange, bool) {
	rest, ok := strings.CutPrefix(line, "- `"+patternEntryPrefix)
	if !ok {
		return PatternChange{}, false
	}
	id, rest, ok := strings.Cut(rest, "`"+patternChangeSeparator)
	if !ok || id == "" {
		return PatternChange{}, false
	}
	change := PatternChange{ID: patternEntryPrefix + id}
	if rest == "removes" {
		change.Action = rest
		return change, true
	}
	action, text, ok := strings.Cut(rest, ": ")
	if !ok || action == "" || strings.ContainsAny(action, " \t") {
		return PatternChange{}, false
	}
	change.Action = action
	change.Text = strings.TrimSpace(text)
	return change, true
}

// extractPlanSections populates plan's plan-level body sections from the overview's body.
func extractPlanSections(plan *Plan, body string) {
	plan.SharedDecisions = joinSectionBody(extractSection(body, sharedDecisionsHeading))
	plan.RenameMechanic = joinSectionBody(extractSection(body, renameMechanicHeading))
	plan.Verify = joinVerifyCommands(extractSection(body, planVerifyHeading))
	plan.PatternChanges = parsePatternChanges(extractSection(body, patternChangesHeading))
}
