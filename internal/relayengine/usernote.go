// usernote.go files the user note that puts a held run's operator-only step on the board.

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

// payNote files the user note halt still owes under key, and returns halt with what stays owed.
// A halt with no step yet reads it first.
// The note stays owed while the run's status does not give the step, and is owed no more once the status names none.
// A failure is logged and recorded once per episode, and Tick retries it.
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

// fileUserNote files the user note of halt with `lym board upsert`, once it read with `lym board get` that none stands.
// The note's slug is built from the run's slug and the halt's key, so one halt files one note.
// Its body names the run, the step and the commands that close the note, lift the hold and resume the run.
func (m *Relay) fileUserNote(ctx context.Context, halt heldHalt) error {
	note := dobbyengine.OperatorStepNote(halt.Slug, halt.Halt)
	var got struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
		Task  *struct {
			Slug string `json:"slug"`
		} `json:"task"`
	}
	if err := m.deps.Verb(ctx, &got, "board", "get", note); err != nil {
		return fmt.Errorf("read the user note %s: %w", note, err)
	}
	if !got.OK {
		return fmt.Errorf("read the user note %s: %s", note, got.Error)
	}
	if got.Task != nil {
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
	payload, err := json.Marshal(map[string]any{
		"slug":   note,
		"title":  fmt.Sprintf("Operator step for %s at %s", halt.Slug, halt.Halt),
		"kind":   boardengine.KindNote,
		"labels": []string{boardengine.UserType},
		"body":   body,
		"why":    fmt.Sprintf("run %s halted at %s on a step only the operator can take", halt.Slug, halt.Halt),
	})
	if err != nil {
		return fmt.Errorf("encode the user note %s: %w", note, err)
	}
	var put struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := m.deps.Verb(ctx, &put, "board", "upsert", string(payload)); err != nil {
		return fmt.Errorf("file the user note %s: %w", note, err)
	}
	if !put.OK {
		return errors.New(put.Error)
	}
	m.record(halt.Slug, fmt.Sprintf("filed the user note %s for %s", note, halt.Slug), userNoteWhy)
	return nil
}
