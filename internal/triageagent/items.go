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
}

// Items words each note of listed, oldest first, as its handle, slug, labels less its triage types and age.
// A note is marked new when fresh holds it and due when due does.
// With waits set, each item ends with what the note's task waits on before its release.
// That is each task of its ModuleWaits, and the task made from each older note of listed that overlaps it.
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
			item += releaseWaits(note, listed[:i])
		}
		items[i] = item
	}
	return items
}

// NoteWaits returns, by the slug of each note of listed, what its task waits on before its release:
// each task of its ModuleWaits, and the task made from each older note of listed that overlaps it.
// The words start with ", waits on ", and a note whose task waits on nothing has no entry.
func NoteWaits(listed []Note) map[string]string {
	listed = oldestFirst(listed)
	waits := map[string]string{}
	for i, note := range listed {
		if words := releaseWaits(note, listed[:i]); words != "" {
			waits[note.Slug] = words
		}
	}
	return waits
}

// releaseWaits words what the task made from note waits on before its release, empty when it waits on nothing.
// Each note waits only on older ones, so two notes of a line never wait on each other.
func releaseWaits(note Note, older []Note) string {
	var waits []string
	for _, task := range note.ModuleWaits {
		waits = append(waits, "`"+task+"`")
	}
	for _, other := range older {
		if boardengine.ExpectedOverlap(note.Touches, other.Touches, note.ModuleLabels, other.ModuleLabels).Found() {
			waits = append(waits, fmt.Sprintf("the task made from `%s`", other.Slug))
		}
	}
	if len(waits) == 0 {
		return ""
	}
	return ", waits on " + strings.Join(waits, ", ")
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
