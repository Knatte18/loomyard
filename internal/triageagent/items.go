// items.go words the notes of a triage line as list items, and what each note's task waits on before its release.

package triageagent

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
)

// Note is one note of a triage line, as its item words it.
type Note struct {
	Slug   string
	Handle string
	// Created is when the note was added to the board.
	Created time.Time
	// Labels are all of the note's labels.
	Labels []string
	// TriageTypes are the type labels the note's triage settings name, which its item leaves out.
	TriageTypes []string
	// ModuleLabels are the labels of Labels that are no type label.
	ModuleLabels []string
	// Touches are the repository-relative paths the note's change is expected to touch, none when it records none.
	Touches []string
	// ModuleWaits are the open tasks that overlap the note, run or stand released and do not wait on it.
	// Two entries overlap on their touches, or on their module labels where either records no touches.
	ModuleWaits []string
	// YieldingTasks are the released enhancements that overlap the note, a bug, and are to wait on its task.
	// None of them is among ModuleWaits.
	YieldingTasks []string
}

// Items words each note of listed, oldest first, as its handle, slug, labels less its triage types and age.
// A note is marked new when fresh holds it and due when due does.
// With waits set, each item ends with what the note's task waits on before its release, and what is to wait on it.
// It waits on each task of its ModuleWaits, and on the task made from each overlapping note of listed ahead of it.
// Bug notes go ahead of all others, and older notes ahead of newer ones.
// Its YieldingTasks are to wait on it.
// Two notes overlap on their touches, or on their module labels where either records no touches.
func Items(listed []Note, fresh, due []string, now time.Time, waits bool) []string {
	listed = oldestFirst(listed)
	items := make([]string, len(listed))
	for i, note := range listed {
		labels := slices.DeleteFunc(slices.Clone(note.Labels), func(label string) bool { return slices.Contains(note.TriageTypes, label) })
		item := fmt.Sprintf("%s `%s` (%s) %s old", note.Handle, note.Slug, listOrNone(labels), boardengine.FormatAge(note.Created, now))
		if slices.Contains(fresh, note.Slug) {
			item += " new"
		}
		if slices.Contains(due, note.Slug) {
			item += " due"
		}
		if waits {
			item += releaseWaits(note, listed)
		}
		items[i] = item
	}
	return items
}

// NoteWaits returns the words that end the item of each note of listed, by the note's slug.
// They say what the note's task waits on before its release, and what is to wait on it.
// The words start with a comma, and a note with no wait either way has no entry.
func NoteWaits(listed []Note) map[string]string {
	waits := map[string]string{}
	for _, note := range listed {
		if words := releaseWaits(note, listed); words != "" {
			waits[note.Slug] = words
		}
	}
	return waits
}

// releaseWaits words what the task made from note waits on before its release, and the tasks that are to wait on it.
// It is empty when there is neither.
// listed holds every note of the line, note included.
// A note waits only on those ahead of it in one order of the line, so no notes of a line wait on each other in a ring.
func releaseWaits(note Note, listed []Note) string {
	var waits []string
	for _, task := range note.ModuleWaits {
		waits = append(waits, "`"+task+"`")
	}
	for _, other := range bugsFirst(listed) {
		if other.Slug == note.Slug {
			break
		}
		if boardengine.ExpectedOverlap(note.Touches, other.Touches, note.ModuleLabels, other.ModuleLabels).Found() {
			waits = append(waits, fmt.Sprintf("the task made from `%s`", other.Slug))
		}
	}
	words := ""
	if len(waits) > 0 {
		words = ", waits on " + strings.Join(waits, ", ")
	}
	if len(note.YieldingTasks) > 0 {
		words += ", to be waited on by `" + strings.Join(note.YieldingTasks, "`, `") + "`"
	}
	return words
}

// bugsFirst returns a copy of listed with the bug notes ahead of the others, each part oldest first.
func bugsFirst(listed []Note) []Note {
	var bugs, others []Note
	for _, note := range oldestFirst(listed) {
		if slices.Contains(note.Labels, boardengine.LabelBug) {
			bugs = append(bugs, note)
		} else {
			others = append(others, note)
		}
	}
	return append(bugs, others...)
}

// oldestFirst returns a copy of listed ordered by creation, notes created together keeping their order.
func oldestFirst(listed []Note) []Note {
	listed = slices.Clone(listed)
	slices.SortStableFunc(listed, func(a, b Note) int { return a.Created.Compare(b.Created) })
	return listed
}

// listOrNone joins values with commas, or says none.
func listOrNone(values []string) string {
	if len(values) == 0 {
		return "none"
	}
	return strings.Join(values, ", ")
}
