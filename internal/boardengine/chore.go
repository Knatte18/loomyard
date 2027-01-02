// chore.go holds the chore: the built-in chore note type, and the rule that every recurring note carries it.

package boardengine

import (
	"fmt"
	"slices"
)

// ChoreType is the built-in type label of a chore:
// a note that files a released task, or sends itself as mail, each period or interval its recur field names.
// A note with recur is a chore, and a chore always has a recur.
// Every board's vocabulary carries it, and its handle letter is C.
const ChoreType = "chore"

// choreTypeDescription is the description of the built-in chore type label when `board.yaml` does not list it.
const choreTypeDescription = "a note that files a released task, or mails a reminder, each day, week, month or interval such as 2h; a note given recur becomes one by itself, and the type it had goes to its tasks"

// The board.json keys of Task.RecurType and Task.Chore.
const (
	recurTypeKey = "recur_type"
	choreKey     = "chore"
)

// builtInTypes lists the type labels every board's vocabulary carries.
var builtInTypes = []string{SketchType, DossierType, UserType, ChoreType}

// IsChore reports whether an entry of kind carrying labels is a chore: a note carrying the chore type label.
func IsChore(kind string, labels []string) bool {
	return kind == KindNote && slices.Contains(labels, ChoreType)
}

// settleChore gives t the labels its recur calls for.
// A note with recur gets the chore type label in place of its other type label, which becomes its RecurType.
// A chore with no other type label and no RecurType takes enhancement, or else the first type that is not built in.
// An entry with no recur loses its RecurType, which takes the place of the chore type label when t carries that alone.
// A Sketch, a dossier and an entry with several other type labels keep their labels.
func settleChore(t *Task, vocab Vocabulary) {
	isOtherType := func(label string) bool { return label != ChoreType && vocab.IsType(label) }
	var others []string
	for _, label := range t.Labels {
		if isOtherType(label) {
			others = append(others, label)
		}
	}
	marked := slices.Contains(t.Labels, ChoreType)
	if t.Recur == "" {
		if marked && t.RecurType != "" {
			if len(others) == 0 {
				t.Labels = choreTaskLabels(*t)
			} else {
				t.Labels = slices.DeleteFunc(slices.Clone(t.Labels), func(label string) bool { return label == ChoreType })
			}
		}
		t.RecurType = ""
		return
	}
	if t.Kind != KindNote || IsSketch(t.Kind, t.Labels) || IsDossier(t.Kind, t.Labels) {
		return
	}
	switch {
	case len(others) == 1:
		t.RecurType = others[0]
		labels := []string{ChoreType}
		for _, label := range t.Labels {
			if label != ChoreType && label != t.RecurType {
				labels = append(labels, label)
			}
		}
		t.Labels = labels
	case len(others) == 0 && marked && t.RecurType == "":
		t.RecurType = choreTaskType(vocab)
	}
}

// choreTaskType returns the type label the tasks of a chore carry when the chore names none.
// It is enhancement when vocab has it, else the first type that is not built in, and "" when there is none.
func choreTaskType(vocab Vocabulary) string {
	if vocab.IsType(LabelEnhancement) {
		return LabelEnhancement
	}
	for _, label := range vocab.Types {
		if !slices.Contains(builtInTypes, label) {
			return label
		}
	}
	return ""
}

// choreTaskLabels returns the labels of a task chore files: its own, with its RecurType in place of the chore type label.
func choreTaskLabels(chore Task) []string {
	labels := slices.Clone(chore.Labels)
	for i, label := range labels {
		if label == ChoreType {
			labels[i] = chore.RecurType
		}
	}
	return labels
}

// checkChoreLabel refuses the chore type label on an entry that is no note or has no recur.
func checkChoreLabel(t Task) error {
	switch {
	case !slices.Contains(t.Labels, ChoreType):
		return nil
	case t.Kind != KindNote:
		return fmt.Errorf("%s %q carries the %s type label, and a chore never runs, so it stays a note; way forward: replace the label with another type label", t.Kind, t.Slug, ChoreType)
	case t.Recur == "":
		return fmt.Errorf("note %q carries the %s type label and no %s, and a chore acts by its %s; way forward: set %q to %s, or replace the label with another type label",
			t.Slug, ChoreType, recurKey, recurKey, recurKey, recurForms)
	}
	return nil
}

// settleChore applies the chore rule to t under the store's vocabulary, and does nothing in a store that has none.
func (s *Store) settleChore(t *Task) {
	if s.vocab != nil {
		settleChore(t, *s.vocab)
	}
}

// patchedEntry returns existing with fields laid over it, its labels settled for its recur.
// It records on the store that existing was given a body when fields holds one.
// Fields that move existing onto the profile lean must give their own quotes.
func (s *Store) patchedEntry(existing Task, fields map[string]any) (Task, error) {
	if err := checkLeanPatch(existing, fields); err != nil {
		return Task{}, err
	}
	patched, err := ApplyPatch(existing, fields)
	if err != nil {
		return Task{}, err
	}
	if _, given := fields["body"]; given {
		if s.bodyGiven == nil {
			s.bodyGiven = map[string]bool{}
		}
		s.bodyGiven[existing.Slug] = true
	}
	s.settleChore(&patched)
	return patched, nil
}

// newEntry returns the entry fields describe under the id nextID, its labels settled for its recur.
func (s *Store) newEntry(fields map[string]any, nextID int) (Task, error) {
	made, err := NewTask(fields, nextID)
	if err != nil {
		return Task{}, err
	}
	s.settleChore(&made)
	return made, nil
}
