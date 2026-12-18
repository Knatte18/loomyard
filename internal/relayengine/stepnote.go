// stepnote.go files the user note of a step only the operator can take that a run agent's question asks for.
// It closes the note once the run has left the row where its agent asked.

package relayengine

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
)

// askedStepWhy is the why of the hub events of the user notes the relay files and closes for an agent's question.
const askedStepWhy = "a run agent asked for a step only the operator can take, and the board holds it until the run moves on"

// askedStep is what the relay keeps of one step only the operator can take that a run agent's question asks for.
type askedStep struct {
	// Run is the slug of the asker's run, Asker the agent and QuestionID the id of its question.
	Run        string `json:"run"`
	Asker      string `json:"asker"`
	QuestionID int64  `json:"question_id"`
	// Step is the command the operator runs, as the answerer named it.
	Step string `json:"step"`
	// NoteOwed reports that the user note has not been filed yet.
	NoteOwed bool `json:"note_owed,omitempty"`
	// Placed reports that the run's status read when the note was filed; Row and RowExits are where it stood then.
	Placed   bool   `json:"placed,omitempty"`
	Row      string `json:"row,omitempty"`
	RowExits int    `json:"row_exits,omitempty"`
}

// askedStepNote returns the slug of the user note of the step the question questionID of the run slug asks for.
func askedStepNote(slug string, questionID int64) string {
	return dobbyengine.OperatorStepNote(slug, fmt.Sprintf("question-%d", questionID))
}

// takeUpStep files the user note of step, a command only the operator can run that entry's question asks for.
// An empty step, or a relay with no Verb, files none, and a step already taken up files nothing more.
// The step is recorded before the note is filed, so a note that fails stays owed and Tick retries it.
// A step that could not be recorded returns the error, which leaves the verdict for the next tick to read again.
// A failure is logged once per episode.
func (m *Relay) takeUpStep(ctx context.Context, entry answererEntry, step string) error {
	step = strings.ReplaceAll(strings.TrimSpace(step), "`", "")
	if step == "" || m.deps.Verb == nil {
		return nil
	}
	key := askedStepNote(entry.Run, entry.OriginalID)
	record, err := m.readRecord()
	if err := m.noteStep("record the operator step "+key, err); err != nil {
		return err
	}
	if _, taken := record.Steps[key]; taken {
		return nil
	}
	asked := askedStep{Run: entry.Run, Asker: entry.Asker, QuestionID: entry.OriginalID, Step: step, NoteOwed: true}
	if err := m.noteStep("record the operator step "+key, m.putStep(key, asked)); err != nil {
		return err
	}
	_ = m.noteStep("record the operator step "+key, m.putStep(key, m.payStep(ctx, key, asked)))
	return nil
}

// payStep files the user note asked owes under key, and returns asked with what stays owed.
// It first reads where the run's status stands, so the note can close once the run has left that row.
// A failure is logged and recorded once per episode.
func (m *Relay) payStep(ctx context.Context, key string, asked askedStep) askedStep {
	if !asked.Placed && m.deps.RunState != nil {
		status, found, err := m.deps.RunState(asked.Run)
		if m.noteStep("read where "+asked.Run+" stands", err) == nil && found {
			asked.Placed, asked.Row, asked.RowExits = true, status.Row, status.RowExits
		}
	}
	step := "note " + key
	retried := m.failing[step]
	if err := m.noteStep(step, m.fileStepNote(ctx, key, asked)); err != nil {
		if !retried {
			m.record(asked.Run, fmt.Sprintf("did not file the user note %s: %v", key, err), askedStepWhy)
		}
		return asked
	}
	asked.NoteOwed = false
	return asked
}

// fileStepNote files the user note note of asked, unless one stands.
// Its body names the asker, the run, the step and the command that closes the note.
func (m *Relay) fileStepNote(ctx context.Context, note string, asked askedStep) error {
	standing, err := m.userNoteStands(ctx, note)
	if err != nil {
		return err
	}
	if standing {
		m.record(asked.Run, fmt.Sprintf("filed no user note for %s: %s already stands", asked.Run, note), askedStepWhy)
		return nil
	}
	body := fmt.Sprintf("Agent `%s` of run `%s` asked, in its question #%d, for a step only the operator can take.\n\n"+
		"The step: `%s`\n\n"+
		"The question waits on the orch, which answers it once the step is taken.\n"+
		"lym closes this note once the run has moved on; close it sooner with %s.\n",
		asked.Asker, asked.Run, asked.QuestionID, asked.Step, dobbyengine.CloseOperatorStepNote(note))
	title := fmt.Sprintf("Operator step for %s, asked in question #%d", asked.Run, asked.QuestionID)
	why := fmt.Sprintf("an agent of run %s asked for a step only the operator can take", asked.Run)
	if err := m.upsertUserNote(ctx, note, title, body, why); err != nil {
		return err
	}
	m.record(asked.Run, fmt.Sprintf("filed the user note %s for %s", note, asked.Run), askedStepWhy)
	return nil
}

// settleSteps files every user note of an asked step still owed, and closes each filed note whose run has moved on.
// A run has moved on once the run listing no longer holds it.
// It has moved on too once its status stands at another row, or counts more row exits, than when the note was filed.
// A note filed while the status did not read closes only once the run leaves the listing.
// A step whose run left before its note was filed files none.
// A closed note drops its step; a close that fails is retried at the next tick.
func (m *Relay) settleSteps(ctx context.Context) error {
	if m.deps.Verb == nil {
		return nil
	}
	record, err := m.readRecord()
	if err != nil || len(record.Steps) == 0 {
		return err
	}
	var runs []string
	known := false
	if m.deps.Runs != nil {
		runs, known = m.deps.Runs()
	}
	var failures []error
	for _, key := range slices.Sorted(maps.Keys(record.Steps)) {
		asked := record.Steps[key]
		gone := known && !slices.Contains(runs, asked.Run)
		switch {
		case gone && asked.NoteOwed:
			failures = append(failures, m.removeStep(key))
		case asked.NoteOwed:
			failures = append(failures, m.putStep(key, m.payStep(ctx, key, asked)))
		case gone || m.runMovedOn(asked):
			closed, err := m.closeUserNote(ctx, key)
			if err != nil {
				failures = append(failures, err)
				continue
			}
			why := "the run moved on from where its agent asked for the operator's step"
			if closed {
				m.record(asked.Run, fmt.Sprintf("closed the user note %s", key), why)
			} else {
				m.record(asked.Run, fmt.Sprintf("dropped the step of %s: its user note no longer stands", key), why)
			}
			failures = append(failures, m.removeStep(key))
		}
	}
	return errors.Join(failures...)
}

// runMovedOn reports whether the status of asked's run has left the row its note was filed at, or counts more row exits.
// A row exit is a history entry that ends a visit to a row, so a halt or failure at the same row is no move.
// A step with no place, a relay that reads no status, and a status that does not read report false.
func (m *Relay) runMovedOn(asked askedStep) bool {
	if !asked.Placed || m.deps.RunState == nil {
		return false
	}
	status, found, err := m.deps.RunState(asked.Run)
	if m.noteStep("read where "+asked.Run+" stands", err) != nil || !found {
		return false
	}
	return status.Row != asked.Row || status.RowExits != asked.RowExits
}

// putStep records asked under key.
func (m *Relay) putStep(key string, asked askedStep) error {
	return m.updateRecord(func(record *relayRecord) {
		if record.Steps == nil {
			record.Steps = map[string]askedStep{}
		}
		record.Steps[key] = asked
	})
}

// removeStep drops the step recorded under key.
func (m *Relay) removeStep(key string) error {
	return m.updateRecord(func(record *relayRecord) { delete(record.Steps, key) })
}
