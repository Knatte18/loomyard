// text.go renders the compact listing that "list --text" and "find --text" print instead of JSON.
// It also renders the prime-owner line that opens the "list --text" listing and places its root project row.

package boardcli

import (
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Knatte18/loomyard/internal/boardengine"
)

// columnGap separates the listing's columns.
const columnGap = "  "

// sketchesHeading is the line the listing puts over its Sketches.
const sketchesHeading = "sketches:"

// choresHeading is the line the listing puts over its chores.
const choresHeading = "chores:"

// RenderCompact renders the entries as a compact listing, one line per entry, in the order given.
// Each line holds the handle, kind, priority, age, time since last revision, slug and title;
// the labels follow, joined by commas.
// Each column is padded to its widest value.
// Each column except kind, slug, title and labels is left out when no entry fills it.
// An entry under a project then shows "project" and the project's slug.
// A project in a lane then shows "lane" and its lane.
// A beam project then shows whether it is root-driven or self-driven.
// An entry that waits on a dependency not yet met then shows "after" and those dependencies' slugs, joined by commas.
// A released task then shows "q" and its place in its release queue.
// An entry that has a cell in accounts, by slug, then shows it in an account column after the labels.
// A nil accounts map holds no cell.
// A goal project's line shows its goal mark after its columns.
// A line then shows "[<status>]" when the entry's status is set.
// An entry under its own park then ends with "parked:" and the park's reason.
// An entry under its project's park ends with "parked by" and the project's slug instead.
// An action's line ends with "script" and the name of its script.
// The line of a task a chore filed ends with "from chore" and the chore's slug, and a chore's with what it does and when.
// The Sketches follow the other entries, in the order given, under a sketches: line.
// The chores come last, in the order given, under a chores: line.
// The priority column holds high or low and is blank for a normal entry.
// The ages are as of now, blank for an unknown date.
// Empty input renders as the empty string.
func RenderCompact(tasks []boardengine.BriefTask, accounts map[string]string, now time.Time) string {
	var handleWidth, kindWidth, priorityWidth, ageWidth, revisedWidth, slugWidth, titleWidth, labelsWidth, projectWidth, laneWidth, drivenWidth, accountWidth, afterWidth, queueWidth int
	for _, t := range tasks {
		handleWidth = max(handleWidth, utf8.RuneCountInString(t.Handle))
		kindWidth = max(kindWidth, utf8.RuneCountInString(t.Kind))
		priorityWidth = max(priorityWidth, utf8.RuneCountInString(t.Priority))
		ageWidth = max(ageWidth, len(boardengine.FormatAge(t.Created, now)))
		revisedWidth = max(revisedWidth, len(boardengine.FormatAge(t.Revised, now)))
		slugWidth = max(slugWidth, utf8.RuneCountInString(t.Slug))
		titleWidth = max(titleWidth, utf8.RuneCountInString(t.Title))
		labelsWidth = max(labelsWidth, utf8.RuneCountInString(strings.Join(t.Labels, ",")))
		projectWidth = max(projectWidth, utf8.RuneCountInString(projectText(t)))
		laneWidth = max(laneWidth, utf8.RuneCountInString(laneText(t)))
		drivenWidth = max(drivenWidth, utf8.RuneCountInString(t.Driven))
		accountWidth = max(accountWidth, utf8.RuneCountInString(accounts[t.Slug]))
		afterWidth = max(afterWidth, utf8.RuneCountInString(afterText(t)))
		queueWidth = max(queueWidth, len(queueText(t)))
	}

	var sb, sketches, chores strings.Builder
	for _, t := range tasks {
		line := ""
		if handleWidth > 0 {
			line += pad(t.Handle, handleWidth) + columnGap
		}
		line += pad(t.Kind, kindWidth) + columnGap
		if priorityWidth > 0 {
			line += pad(t.Priority, priorityWidth) + columnGap
		}
		if ageWidth > 0 {
			line += pad(boardengine.FormatAge(t.Created, now), ageWidth) + columnGap
		}
		if revisedWidth > 0 {
			line += pad(boardengine.FormatAge(t.Revised, now), revisedWidth) + columnGap
		}
		line += pad(t.Slug, slugWidth) + columnGap +
			pad(t.Title, titleWidth) + columnGap +
			pad(strings.Join(t.Labels, ","), labelsWidth)
		if projectWidth > 0 {
			line += columnGap + pad(projectText(t), projectWidth)
		}
		if laneWidth > 0 {
			line += columnGap + pad(laneText(t), laneWidth)
		}
		if drivenWidth > 0 {
			line += columnGap + pad(t.Driven, drivenWidth)
		}
		if accountWidth > 0 {
			line += columnGap + pad(accounts[t.Slug], accountWidth)
		}
		if afterWidth > 0 {
			line += columnGap + pad(afterText(t), afterWidth)
		}
		if queueWidth > 0 {
			line += columnGap + pad(queueText(t), queueWidth)
		}
		if t.GoalMark != "" {
			line += columnGap + t.GoalMark
		}
		if t.Status != nil && *t.Status != "" {
			line += columnGap + "[" + *t.Status + "]"
		}
		switch t.ParkedBy {
		case "":
		case t.Slug:
			line += columnGap + "parked: " + t.Parked
		default:
			line += columnGap + "parked by " + t.ParkedBy
		}
		if t.TriageSkip != "" {
			line += columnGap + "triage skip: " + t.TriageSkip
		}
		if t.GoalNeed != "" {
			line += columnGap + "goal: " + t.GoalNeed
		}
		if t.RecurText != "" {
			line += columnGap + t.RecurText
		}
		if t.Chore != "" {
			line += columnGap + "from chore " + t.Chore
		}
		if t.Script != "" {
			line += columnGap + "script " + t.Script
		}
		target := &sb
		switch {
		case boardengine.IsSketch(t.Kind, t.Labels):
			target = &sketches
		case boardengine.IsChore(t.Kind, t.Labels):
			target = &chores
		}
		target.WriteString(strings.TrimRight(line, " "))
		target.WriteByte('\n')
	}
	if sketches.Len() > 0 {
		sb.WriteString(sketchesHeading + "\n")
		sb.WriteString(sketches.String())
	}
	if chores.Len() > 0 {
		sb.WriteString(choresHeading + "\n")
		sb.WriteString(chores.String())
	}
	return sb.String()
}

// projectText returns the listing's project cell of t:
// "project" and its project's slug, or "" when it is under no project.
func projectText(t boardengine.BriefTask) string {
	if t.Project == "" {
		return ""
	}
	return "project " + t.Project
}

// laneText returns the listing's lane cell of t:
// "lane" and its lane, or "" when it is in no lane.
func laneText(t boardengine.BriefTask) string {
	if t.Lane == "" {
		return ""
	}
	return "lane " + t.Lane
}

// afterText returns the listing's after cell of t:
// "after" and the names of its unmet dependencies, or "" when it waits on none.
// An entry of another hub is named by its hub's shortname and slug, such as `ten:standing-approval`.
func afterText(t boardengine.BriefTask) string {
	if len(t.After) == 0 {
		return ""
	}
	return "after " + strings.Join(t.After, ",")
}

// queueText returns the listing's queue cell of t:
// "q" and its place in its release queue, or "" when it is not queued.
func queueText(t boardengine.BriefTask) string {
	if t.Queue == 0 {
		return ""
	}
	return "q" + strconv.Itoa(t.Queue)
}

// primeOwnerLine returns the line that opens the `list --text` listing, naming the machine that owns the hub's prime.
// The line says none when primeOwner is empty.
func primeOwnerLine(primeOwner string) string {
	if primeOwner == "" {
		primeOwner = "none"
	}
	return "prime owner: " + primeOwner + "\n"
}

// withRootProjectRow returns tasks with the root project's P0 row inserted before the first project, note or done entry.
// The row goes at the end when there is none, so that in README order it leads the projects.
func withRootProjectRow(tasks []boardengine.BriefTask) []boardengine.BriefTask {
	at := slices.IndexFunc(tasks, func(t boardengine.BriefTask) bool {
		return t.Kind == boardengine.KindProject || t.Kind == boardengine.KindNote || t.IsDone()
	})
	if at < 0 {
		at = len(tasks)
	}
	return slices.Insert(tasks, at, boardengine.RootProjectBrief())
}

// pad right-pads s with spaces to width characters, so a multi-byte character counts as one column.
func pad(s string, width int) string {
	return s + strings.Repeat(" ", width-utf8.RuneCountInString(s))
}
