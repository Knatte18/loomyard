// triage.go holds the prime's dobby's triage of bug notes:
// the memory of the notes it listed and held and of the ticks that read them, and the `[dobby triage]` line.

package dobbyengine

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/hubevents"
)

// triageGapFactor times the longest wait between two ticks is the gap bound:
// a tick that starts longer than that after the last recorded tick ended holds what was filed in between.
const triageGapFactor = 2

// triageGapBound returns the gap bound of a dobby whose probe interval is probe.
// The loop waits the probe interval while a run is in flight.
// While idle it waits a time that doubles up to idleCeiling and is never shorter than the probe interval.
func triageGapBound(probe time.Duration) time.Duration {
	return triageGapFactor * max(idleCeiling, probe)
}

// NoteView is one open board note labelled bug, as the triage reads it.
type NoteView struct {
	Slug   string
	Handle string
	// Created is when the note was added to the board.
	Created time.Time
	// ModuleLabels are the note's labels other than its type label.
	ModuleLabels []string
	// Sketch reports whether the note is a Sketch, and OutsiderText whether it holds text an outsider wrote.
	Sketch       bool
	OutsiderText bool
	// Parked reports whether the note stands under a park, its own or its project's.
	Parked bool
	// Level is the beam.autonomy the note's board chain resolves to.
	Level AutonomyLevel
	// LevelUnread reports that the note's chain did not read, so Level says nothing about it.
	LevelUnread bool
}

// bugNote reports whether the triage lists note: no Sketch, no outsider's text, no park, and a chain at full autonomy.
func (note NoteView) bugNote() bool {
	return !note.Sketch && !note.OutsiderText && !note.Parked && note.Level == AutonomyFull
}

// bugNoteSlugs returns the slugs of the bug notes among notes.
func bugNoteSlugs(notes []NoteView) []string {
	var slugs []string
	for _, note := range notes {
		if note.bugNote() {
			slugs = append(slugs, note.Slug)
		}
	}
	return slugs
}

// recordedBugNotes returns the slugs a tick records as the bug notes the board held:
// the bug notes among notes, and each note whose level did not read that the last recorded tick held as one.
func recordedBugNotes(notes []NoteView, last *TriageTick) []string {
	slugs := bugNoteSlugs(notes)
	if last == nil {
		return slugs
	}
	for _, note := range notes {
		if note.LevelUnread && slices.Contains(last.BugNotes, note.Slug) {
			slugs = append(slugs, note.Slug)
		}
	}
	return slugs
}

// TriageState is the prime's dobby's memory of the bug notes it listed for triage and of the ticks that read them.
type TriageState struct {
	// Stamp is when the dobby first ran triage; a record without it holds every bug note at the first triage.
	Stamp time.Time `json:"stamp,omitzero"`
	// Seen holds the bug notes a posted line listed as new.
	Seen []string `json:"seen,omitempty"`
	// Held holds the bug notes the dobby never lists, which stay the operator's.
	Held []string `json:"held,omitempty"`
	// DueListed holds the bug notes a posted line listed as due.
	DueListed []string `json:"due_listed,omitempty"`
	// LineOwed reports that a concluded agent or a listing that started none owes a line while a bug note is unseen.
	LineOwed bool `json:"line_owed,omitempty"`
	// FullSince is the start of the first tick that read the prime at full after a tick at a lower level or none.
	FullSince time.Time `json:"full_since,omitzero"`
	// FullLeft is the start of the last tick that read the prime at full before a tick read it lower.
	FullLeft time.Time `json:"full_left,omitzero"`
	// LastTick is the last tick the dobby recorded, nil before the first.
	LastTick *TriageTick `json:"last_tick,omitempty"`
}

// TriageTick is one recorded tick of the prime's dobby.
type TriageTick struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
	// BugNotes holds the bug notes the board held at the tick,
	// and the notes whose level did not read at the tick that the previous recorded tick held as bug notes.
	BugNotes []string `json:"bug_notes,omitempty"`
	// Level is the prime's resolved beam.autonomy at the tick.
	Level AutonomyLevel `json:"level"`
}

// triageReading is what one tick read for the triage.
type triageReading struct {
	// Start is the tick's start.
	Start time.Time
	// Level is the prime's resolved beam.autonomy.
	Level AutonomyLevel
	// Notes are the board's open notes labelled bug.
	Notes []NoteView
	// GapBound is the gap after which the tick holds what was filed since the last recorded tick.
	GapBound time.Duration
}

// advanceTriage applies one tick's reading to memory, ahead of the tick's line.
// It drops the notes the board no longer holds from the seen, held and due sets.
// It stores the full-since and full-left times.
// It puts in the held set each unseen bug note the dobby cannot vouch for:
//
//   - at a gap past the bound after the last recorded tick ended, every one created since that tick ended;
//   - at the first triage, with no stamp, every one;
//   - at a triage, every one created before the full-since time and, with a full-left time, at or after it;
//   - at a triage, every one created before the last recorded tick started that was no bug note at that tick.
//
// Only the gap rule runs at every level, so a dobby restarted below full holds what was filed while it was down.
// So a note filed while the prime or its own chain stood below full, or while no dobby ran, never comes due at once.
func advanceTriage(memory *TriageState, reading triageReading) {
	gone := func(slug string) bool {
		return !slices.ContainsFunc(reading.Notes, func(note NoteView) bool { return note.Slug == slug })
	}
	memory.Seen = slices.DeleteFunc(memory.Seen, gone)
	memory.Held = slices.DeleteFunc(memory.Held, gone)
	memory.DueListed = slices.DeleteFunc(memory.DueListed, gone)

	hold := func(note NoteView) {
		if !slices.Contains(memory.Seen, note.Slug) && !slices.Contains(memory.Held, note.Slug) {
			memory.Held = append(memory.Held, note.Slug)
		}
	}
	last := memory.LastTick
	triage := reading.Level == AutonomyFull
	if triage && (last == nil || last.Level != AutonomyFull) {
		memory.FullSince = reading.Start
	}
	if !triage && last != nil && last.Level == AutonomyFull {
		memory.FullLeft = last.Start
	}
	firstTriage := triage && memory.Stamp.IsZero()
	if firstTriage {
		memory.Stamp = reading.Start
	}
	for _, note := range reading.Notes {
		if !note.bugNote() {
			continue
		}
		gap := last != nil && reading.Start.Sub(last.End) > reading.GapBound && note.Created.After(last.End)
		chainBelow := triage && last != nil && note.Created.Before(last.Start) && !slices.Contains(last.BugNotes, note.Slug)
		outsideFull := triage && note.Created.Before(memory.FullSince) &&
			(memory.FullLeft.IsZero() || !note.Created.Before(memory.FullLeft))
		if gap || chainBelow || firstTriage || outsideFull {
			hold(note)
		}
	}
}

// postTriage posts the `[dobby triage]` line when one is owed and a listed bug note is unseen.
// It also posts one on a probe tick for a listed bug note that has waited wait since its creation.
// A note a line already listed as due is not listed as due again.
// A note enters the seen set, or is recorded as listed due, only once the post succeeds.
// An owed line with no unseen note to list is owed no more.
// A failure is logged once per episode, and an owed line is posted on a later tick.
func (d *daemon) postTriage(ctx context.Context, now time.Time, wait time.Duration, notes []NoteView) {
	failed := func(what string, err error) { stepFailed(&d.triageFailures, d.geom.WorktreeName, what, err) }
	current, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		failed("read the state record", err)
		return
	}
	memory := current.Triage
	var listed []NoteView
	var fresh, due []string
	for _, note := range notes {
		if !note.bugNote() || slices.Contains(memory.Held, note.Slug) {
			continue
		}
		listed = append(listed, note)
		if !slices.Contains(memory.Seen, note.Slug) {
			fresh = append(fresh, note.Slug)
		}
		if now.Sub(note.Created) >= wait && !slices.Contains(memory.DueListed, note.Slug) {
			due = append(due, note.Slug)
		}
	}
	owed := memory.LineOwed && len(fresh) > 0
	if !owed && (!d.probeDue || len(due) == 0) {
		if memory.LineOwed {
			failed("drop the owed triage line", UpdateState(d.geom.StatePath, func(s *State) error { s.Triage.LineOwed = false; return nil }))
		}
		return
	}
	line := triageLine(listed, fresh, due, now)
	if err := d.deps.Intake.Post(ctx, line, AutonomyFull); err != nil {
		failed("post the triage line", err)
		return
	}
	err = UpdateState(d.geom.StatePath, func(s *State) error {
		s.Triage.Seen = append(s.Triage.Seen, fresh...)
		s.Triage.DueListed = append(s.Triage.DueListed, due...)
		s.Triage.LineOwed = false
		return nil
	})
	failed("record the triage line", err)
	d.recordEvent(hubevents.KindTriage, "", eventText(line))
	d.logLine(now, fmt.Sprintf("triage line posted: %d bug notes, %d new, %d due", len(listed), len(fresh), len(due)))
}

// triageLine is the `[dobby triage]` line listing every bug note outside the held set, oldest first.
// It asks the orch to bundle and release them, never to propose them, since it goes out only under full autonomy.
// Each names its handle, slug, module labels and age, marked new when fresh holds it and due when due does.
func triageLine(listed []NoteView, fresh, due []string, now time.Time) string {
	listed = slices.Clone(listed)
	slices.SortStableFunc(listed, func(a, b NoteView) int { return a.Created.Compare(b.Created) })
	items := make([]string, len(listed))
	for i, note := range listed {
		item := fmt.Sprintf("%s `%s` (%s) %s old", note.Handle, note.Slug, listOrNone(note.ModuleLabels), boardengine.FormatAge(note.Created, now))
		if slices.Contains(fresh, note.Slug) {
			item += " new"
		}
		if slices.Contains(due, note.Slug) {
			item += " due"
		}
		items[i] = item
	}
	return triageLinePrefix + "bug notes to bundle into darn tasks and release yourself, then report: " + strings.Join(items, "; ")
}
