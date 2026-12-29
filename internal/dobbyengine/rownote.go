// rownote.go files the user note of a row where a running child waits for a step at the machine.
// It closes the note once the child has left the row or the run has left the listing.

package dobbyengine

import (
	"context"
	"fmt"
	"maps"
	"slices"
)

// RowNoteState is the user note of the row one run's child waits at, kept so a restarted dobby closes it.
type RowNoteState struct {
	// Note is the note's slug, and Row the row it is about.
	Note string `json:"note"`
	Row  string `json:"row"`
	// Filed reports that the note was filed, so one the operator closed is not filed again.
	Filed bool `json:"filed,omitempty"`
}

// rowNotes brings the row notes in line with the listed runs, given the recorded ones by slug.
// The note of a run that does not read stands as recorded.
func (d *daemon) rowNotes(ctx context.Context, recorded map[string]RowNoteState) {
	seams := d.deps.WaitReminders
	if seams.FileNote == nil || seams.CloseNote == nil {
		return
	}
	listed := make(map[string]bool, len(d.runs))
	for _, run := range d.runs {
		listed[run.Slug] = true
		d.rowNote(ctx, run, recorded[run.Slug])
	}
	for _, run := range d.unreadRuns {
		listed[run.Slug] = true
	}
	for _, slug := range slices.Sorted(maps.Keys(recorded)) {
		if !listed[slug] {
			d.closeRowNote(ctx, slug, recorded[slug])
		}
	}
}

// rowNote files a note for run when its running child stands at a row of WaitReminders.NoteRows.
// It closes the recorded note once the child stands at another row.
// A child that does not read keeps what is recorded.
func (d *daemon) rowNote(ctx context.Context, run RunView, note RowNoteState) {
	driven := run.State == runStateRunning && !run.CancelMarker
	if !driven && note.Note == "" {
		return
	}
	child, found, err := d.deps.RunNotices.ReadChild(run.Slug)
	if err != nil {
		d.waitFailures.Fail(run.Slug+"|note", "dobbyengine: the child is unreadable; its row note stands as recorded", "slug", run.Slug, "error", err)
		return
	}
	d.waitFailures.Recover(run.Slug+"|note", "dobbyengine: the child reads again for its row note", "slug", run.Slug)
	if !found {
		return
	}
	if note.Note != "" && child.CurrentProducer != note.Row {
		if !d.closeRowNote(ctx, run.Slug, note) {
			return
		}
		note = RowNoteState{}
	}
	step, atMachine := d.deps.WaitReminders.NoteRows[child.CurrentProducer]
	if !atMachine || !driven || child.State != childStateRunning || note.Filed {
		return
	}
	if note.Note == "" {
		note = RowNoteState{Note: OperatorStepNote(run.Slug, fmt.Sprintf("%s-%d", child.CurrentProducer, child.HistoryLen)), Row: child.CurrentProducer}
		// The slug is recorded before the note is filed, so a crash between the two leaves a note that is closed.
		if !d.keepRowNote(run.Slug, &note) {
			return
		}
	}
	err = d.deps.WaitReminders.FileNote(ctx, UserNote{
		Slug:  note.Note,
		Title: fmt.Sprintf("Step at the machine for %s at %s", run.Slug, note.Row),
		Body: fmt.Sprintf("Run `%s` waits at %s for a step only the operator can take.\n\n"+
			"The step: %s.\n\nlym closes this note once the run has left the row.\n", run.Slug, note.Row, step),
		Why: fmt.Sprintf("run %s waits at %s on a step only the operator can take", run.Slug, note.Row),
		Run: run.Slug,
	})
	if err != nil {
		d.waitFailures.Fail(run.Slug+"|file-note", "dobbyengine: the user note of a row was not filed", "slug", run.Slug, "note", note.Note, "error", err)
		return
	}
	d.waitFailures.Recover(run.Slug+"|file-note", "dobbyengine: the user note of a row is filed again", "slug", run.Slug)
	note.Filed = true
	d.keepRowNote(run.Slug, &note)
}

// closeRowNote closes the note of the run slug and forgets it, and reports whether both succeeded.
func (d *daemon) closeRowNote(ctx context.Context, slug string, note RowNoteState) bool {
	if err := d.deps.WaitReminders.CloseNote(ctx, note.Note); err != nil {
		d.waitFailures.Fail(slug+"|close-note", "dobbyengine: the user note of a row was not closed", "slug", slug, "note", note.Note, "error", err)
		return false
	}
	d.waitFailures.Recover(slug+"|close-note", "dobbyengine: the user note of a row is closed again", "slug", slug)
	return d.keepRowNote(slug, nil)
}

// keepRowNote records note as the row note of the run slug and reports whether the write succeeded.
// A nil note forgets the recorded one.
func (d *daemon) keepRowNote(slug string, note *RowNoteState) bool {
	err := UpdateState(d.geom.StatePath, func(s *State) error {
		if note == nil {
			delete(s.RowNotes, slug)
			return nil
		}
		if s.RowNotes == nil {
			s.RowNotes = map[string]RowNoteState{}
		}
		s.RowNotes[slug] = *note
		return nil
	})
	if err != nil {
		d.waitFailures.Fail(slug+"|note-state", "dobbyengine: the row note could not be recorded", "slug", slug, "error", err)
		return false
	}
	d.waitFailures.Recover(slug+"|note-state", "dobbyengine: the row note is recorded again", "slug", slug)
	return true
}
