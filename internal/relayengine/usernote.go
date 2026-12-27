// usernote.go files the user note that puts a held run's operator-only step on the board,
// and the ones a caller hands it.
// It also holds the board calls every user note of the relay is read, filed and closed with.

package relayengine

import (
	"cmp"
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

// FileUserNote files note on the board, unless an entry of its slug stands there.
func (m *Relay) FileUserNote(ctx context.Context, note dobbyengine.UserNote) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	standing, err := m.userNoteStands(ctx, note.Slug)
	if err != nil || standing {
		return err
	}
	return m.upsertUserNote(ctx, note)
}

// CloseUserNote closes the user note slug done; one no longer on the board needs no close.
func (m *Relay) CloseUserNote(ctx context.Context, slug string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, err := m.closeUserNote(ctx, slug)
	return err
}

// payNote files the user note halt still owes under key, and returns halt with what stays owed.
// The returned halt also holds the step, where it had none and the run's status names one.
// A halt that still has no step is noted by its own words.
// A failure is logged and recorded once per episode, and a later tick retries it.
func (m *Relay) payNote(ctx context.Context, key string, halt heldHalt) heldHalt {
	if halt.Step == "" {
		halt.Step, _ = m.operatorStep(halt.Slug, halt.Halt)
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
// For a run under an approved goal it names the close alone, since the project's orch resumes the run after it.
// A halt that names no step gives its hand-back's own words instead, and its error text where no hand-back said any.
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
	step := "The step: " + halt.Step
	switch {
	case halt.Step != "":
	case halt.Said != "":
		step = "The halt names no step of its own. Its hand-back said: " + halt.Said
	default:
		step = "The halt names no step of its own. Its error reads: " + cmp.Or(halt.Error, halt.Note)
	}
	project, err := m.goalProject(halt.Slug)
	if err != nil {
		return err
	}
	closeNote := dobbyengine.CloseOperatorStepNote(note)
	next := fmt.Sprintf("Once it is taken:\n\n"+
		"- close this note with %s;\n"+
		"- lift the run's hold with `lym tender resume %s`;\n"+
		"- resume the run with `lym loom resume` in its worktree, "+
		"or with `lym batten run %s` from the prime when the batten run itself halted.\n",
		closeNote, halt.Slug, halt.Slug)
	if project != "" {
		next = fmt.Sprintf("Project `%s` is on hold until then.\n"+
			"Once the step is taken, close this note with %s, and the project goes on by itself.\n", project, closeNote)
	}
	err = m.upsertUserNote(ctx, dobbyengine.UserNote{
		Slug:  note,
		Title: fmt.Sprintf("Operator step for %s at %s", halt.Slug, halt.Halt),
		Body:  fmt.Sprintf("Run `%s` halted at %s and waits for a step only the operator can take.\n\n%s\n\n%s", halt.Slug, halt.Halt, step, next),
		Why:   fmt.Sprintf("run %s halted at %s on a step only the operator can take", halt.Slug, halt.Halt),
		Run:   halt.Slug,
	})
	if err != nil {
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

// goalProject returns the nearest project above run whose approved goal stands, "" when there is none.
func (m *Relay) goalProject(run string) (string, error) {
	if m.deps.GoalProject == nil || run == "" {
		return "", nil
	}
	project, err := m.deps.GoalProject(run)
	if err != nil {
		return "", fmt.Errorf("read the goal %s works towards: %w", run, err)
	}
	return project, nil
}

// upsertUserNote files note with `lym board upsert`.
// The note of a run under an approved goal goes into that goal's project, as a step the goal needs.
func (m *Relay) upsertUserNote(ctx context.Context, note dobbyengine.UserNote) error {
	fields := map[string]any{
		"slug":   note.Slug,
		"title":  note.Title,
		"kind":   boardengine.KindNote,
		"labels": []string{boardengine.UserType},
		"body":   note.Body,
		"why":    note.Why,
	}
	project, err := m.goalProject(note.Run)
	if err != nil {
		return err
	}
	if project != "" {
		fields["project"], fields["goal_need"] = project, boardengine.GoalNeedNeeded
	}
	payload, err := json.Marshal(fields)
	if err != nil {
		return fmt.Errorf("encode the user note %s: %w", note.Slug, err)
	}
	var put verbEnvelope
	if err := m.deps.Verb(ctx, &put, "board", "upsert", string(payload)); err != nil {
		return fmt.Errorf("file the user note %s: %w", note.Slug, err)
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
