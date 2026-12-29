// dossier.go holds the dossier: the built-in dossier type label, and the write that makes an entry a dossier.

package boardengine

import (
	"errors"
	"fmt"
	"slices"
)

// DossierType is the built-in type label of a dossier:
// a note whose body is the whole report of a study of whether something can and should be built.
// It never runs and is never made a task: the operator judges it.
// Every board's vocabulary carries it, and its handle letter is D.
const DossierType = "dossier"

// dossierTypeDescription is the description of the built-in dossier type label when `board.yaml` does not list it.
const dossierTypeDescription = "a report on whether something can and should be built, waiting for the operator's yes or no; only lym writes it"

// ErrDossierRefused matches, through errors.Is, a MakeDossier the board refused:
// the entry is absent or done, or the write is invalid.
var ErrDossierRefused = errors.New("board refuses the entry as a dossier")

// IsDossier reports whether an entry of kind carrying labels is a dossier: a note carrying the dossier type label.
func IsDossier(kind string, labels []string) bool {
	return kind == KindNote && slices.Contains(labels, DossierType)
}

// dossierOf returns t made a dossier whose body is report: a note of the dossier type with no run field.
func dossierOf(t Task, vocab Vocabulary, report string) Task {
	t = runEndNoteOf(t, vocab, DossierType)
	t.Body = report
	return t
}

// endsAsDossier reports whether the change from before to now turns a task into a dossier:
// with no status, and with no scope change but the body's.
func endsAsDossier(before, now Task, vocab Vocabulary, removedDone map[string]bool) bool {
	return before.Kind == KindTask &&
		IsDossier(now.Kind, now.Labels) &&
		now.Status == nil &&
		!scopeChanged(dossierOf(before, vocab, now.Body), now, removedDone)
}

// MakeDossier makes the entry slug a dossier under the write lock, with report as its whole body.
// It ends the entry's run on the board: the entry leaves its run status in the same write.
// It writes nothing when the entry is already a dossier holding report.
// The dependents of the entry keep waiting on it.
// The error of a refused write matches `ErrDossierRefused` under `errors.Is`.
func (b *Board) MakeDossier(slug, report string) error {
	_, _, err := b.boardCriticalSection(func(store *Store) (any, error) {
		i, found := store.index(slug)
		if !found {
			return nil, fmt.Errorf("%w: no entry %q is on the board", ErrDossierRefused, slug)
		}
		current := store.tasks[i]
		if isDone(current) {
			return nil, fmt.Errorf("%w: entry %q is done", ErrDossierRefused, slug)
		}
		if IsDossier(current.Kind, current.Labels) && current.Body == report {
			return noWrite{}, nil
		}
		incoming := dossierOf(current, b.vocab, report)
		if err := store.validateWrite(store.tasks, incoming); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrDossierRefused, err)
		}
		store.tasks[i] = incoming
		return nil, nil
	}, nil)
	return err
}

// checkDossierLabel refuses a task or a project that carries the dossier type label, or that replaces a dossier:
// one write never turns a dossier into a task or a project, whatever labels it gives the entry.
// prior is the entry held under the same slug before the write, or nil for a new entry.
func checkDossierLabel(t Task, prior *Task) error {
	if t.Kind == KindNote {
		return nil
	}
	wasDossier := prior != nil && IsDossier(prior.Kind, prior.Labels)
	if !wasDossier && !slices.Contains(t.Labels, DossierType) {
		return nil
	}
	return fmt.Errorf("%s %q is a dossier or carries the %s type label, and a dossier never runs, so it stays a note; way forward: file a task or a project of its own with `lym board upsert`, whose body holds the dossier's conclusion and whose %s names the dossier", t.Kind, t.Slug, DossierType, DossiersKey)
}
