// usernote.go files the user note that puts a held run's operator-only step on the board.
// It also holds the board calls every user note of the relay is read, filed and closed with.

package relayengine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
)

// userNoteWhy is the why of the hub events of the user notes the relay files.
const userNoteWhy = "the run waits on a step only the operator can take, and the board holds it until the operator closes it"

// userNoteDone is the status a user note is closed with once its step is taken.
const userNoteDone = "done"

// verbEnvelope is what the relay reads of the envelope a lym verb prints.
type verbEnvelope struct {
	OK    bool   `json:"ok"`
	Error string `json:"error"`
}

// payNote files the user note halt still owes under key, and returns halt with what stays owed.
// The returned halt also holds the step, where it had none and the run's status names one.
// The note stays owed while the run's status does not give the step, and is owed no more once the status names none.
// A failure is logged and recorded once per episode, and a later tick retries it.
func (m *Relay) payNote(ctx context.Context, key string, halt heldHalt) heldHalt {
	if halt.Step == "" {
		named, read := m.operatorStep(halt.Slug, halt.Halt)
		if named == "" {
			halt.NoteOwed = !read
			return halt
		}
		halt.Step = named
	}
	step := "note " + key
	retried := m.failing[step]
	err := m.noteStep(step, m.fileUserNote(ctx, halt))
	if err == nil {
		halt.NoteOwed = false
		return halt
	}
	if !retried {
		m.record(halt.Slug, fmt.Sprintf("did not file the user note of %s: %v", halt.Slug, err), userNoteWhy)
	}
	return halt
}

// fileUserNote files the user note of halt, unless one stands.
// The note's slug is built from the run's slug and the halt's key, so one halt files one note.
// Its body names the run, the step and the commands that close the note, lift the hold and resume the run.
func (m *Relay) fileUserNote(ctx context.Context, halt heldHalt) error {
	note := dobbyengine.OperatorStepNote(halt.Slug, halt.Halt)
	standing, err := m.userNoteStands(ctx, note)
	if err != nil {
		return err
	}
	if standing {
		m.record(halt.Slug, fmt.Sprintf("filed no user note for %s: %s already stands", halt.Slug, note), userNoteWhy)
		return nil
	}
	body := fmt.Sprintf("Run `%s` halted at %s and waits for a step only the operator can take.\n\n"+
		"The step: %s\n\n"+
		"Once it is taken:\n\n"+
		"- close this note with %s;\n"+
		"- lift the run's hold with `lym tender resume %s`;\n"+
		"- resume the run with `lym loom resume` in its worktree.\n",
		halt.Slug, halt.Halt, halt.Step, dobbyengine.CloseOperatorStepNote(note), halt.Slug)
	title := fmt.Sprintf("Operator step for %s at %s", halt.Slug, halt.Halt)
	why := fmt.Sprintf("run %s halted at %s on a step only the operator can take", halt.Slug, halt.Halt)
	if err := m.upsertUserNote(ctx, note, title, body, why); err != nil {
		return err
	}
	m.record(halt.Slug, fmt.Sprintf("filed the user note %s for %s", note, halt.Slug), userNoteWhy)
	return nil
}

// userNoteStands reports whether the board holds the entry note, read with `lym board get`.
func (m *Relay) userNoteStands(ctx context.Context, note string) (bool, error) {
	var got struct {
		verbEnvelope
		Task *struct {
			Slug string `json:"slug"`
		} `json:"task"`
	}
	if err := m.deps.Verb(ctx, &got, "board", "get", note); err != nil {
		return false, fmt.Errorf("read the user note %s: %w", note, err)
	}
	if !got.OK {
		return false, fmt.Errorf("read the user note %s: %s", note, got.Error)
	}
	return got.Task != nil, nil
}

// upsertUserNote files the user note note, titled title with body, with `lym board upsert`.
// why is the board write's reason.
func (m *Relay) upsertUserNote(ctx context.Context, note, title, body, why string) error {
	payload, err := json.Marshal(map[string]any{
		"slug":   note,
		"title":  title,
		"kind":   boardengine.KindNote,
		"labels": []string{boardengine.UserType},
		"body":   body,
		"why":    why,
	})
	if err != nil {
		return fmt.Errorf("encode the user note %s: %w", note, err)
	}
	var put verbEnvelope
	if err := m.deps.Verb(ctx, &put, "board", "upsert", string(payload)); err != nil {
		return fmt.Errorf("file the user note %s: %w", note, err)
	}
	if !put.OK {
		return errors.New(put.Error)
	}
	return nil
}

// closeUserNote closes the user note note done with `lym board set-status`.
// A note no longer on the board needs no close, and closed is false for it.
func (m *Relay) closeUserNote(ctx context.Context, note string) (closed bool, err error) {
	standing, err := m.userNoteStands(ctx, note)
	if err != nil || !standing {
		return false, err
	}
	payload, err := json.Marshal(map[string]string{"slug": note, "status": userNoteDone})
	if err != nil {
		return false, fmt.Errorf("encode the close of the user note %s: %w", note, err)
	}
	var put verbEnvelope
	if err := m.deps.Verb(ctx, &put, "board", "set-status", string(payload)); err != nil {
		return false, fmt.Errorf("close the user note %s: %w", note, err)
	}
	if !put.OK {
		return false, fmt.Errorf("close the user note %s: %s", note, put.Error)
	}
	return true, nil
}
