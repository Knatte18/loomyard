// sketch.go holds the Sketch: the built-in sketch type label, and the write that makes an entry a Sketch.

package boardengine

import (
	"errors"
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/shedrun"
)

// SketchType is the built-in type label of a Sketch:
// a note whose Discussion was approved and whose decision record is stored.
// It never runs and waits to be split into tasks or a project.
// Every board's vocabulary carries it, even when `board.yaml` does not list it, since lym itself writes it.
const SketchType = "sketch"

// sketchTypeDescription is the description of the built-in sketch type label when `board.yaml` does not list it.
const sketchTypeDescription = "a note whose Discussion was approved and whose decision record is stored, waiting for triage into tasks or a project"

// ErrSketchRefused matches, through errors.Is, a MakeSketch the board refused as an invalid write.
// After any other MakeSketch error, the entry may or may not be a Sketch.
var ErrSketchRefused = errors.New("board refuses the entry as a Sketch")

// withSketchType returns types led by the built-in sketch type label, unless types already has a label of that name.
func withSketchType(types []Label) []Label {
	if slices.ContainsFunc(types, func(l Label) bool { return l.Name == SketchType }) {
		return types
	}
	return append([]Label{{Name: SketchType, Description: sketchTypeDescription}}, types...)
}

// IsSketch reports whether an entry of kind carrying labels is a Sketch: a note carrying the sketch type label.
func IsSketch(kind string, labels []string) bool {
	return kind == KindNote && slices.Contains(labels, SketchType)
}

// sketchOf returns t made a Sketch:
// a note whose labels are the sketch type label followed by t's labels that vocab does not report as type labels.
// It clears the status, ahead_of, depends_on, isolated, recipe, profile and run settings.
// Every other field, the discussed flag and the account included, stays.
func sketchOf(t Task, vocab Vocabulary) Task {
	return runEndNoteOf(t, vocab, SketchType)
}

// runEndNoteOf returns t made the note its ended run leaves, with its run fields cleared.
// Its labels are typeLabel followed by t's labels that vocab does not report as type labels.
func runEndNoteOf(t Task, vocab Vocabulary, typeLabel string) Task {
	labels := []string{typeLabel}
	for _, label := range t.Labels {
		if !vocab.IsType(label) {
			labels = append(labels, label)
		}
	}
	t = withoutRunFields(t)
	t.Kind = KindNote
	t.Labels = labels
	return t
}

// withoutRunFields returns t with its status, ahead_of, depends_on, isolated, recipe, profile and run settings cleared.
func withoutRunFields(t Task) Task {
	t.Status = nil
	t.AheadOf = nil
	t.DependsOn = []string{}
	t.Isolated = false
	t.Recipe = ""
	t.Profile = ""
	t.RunSettings = nil
	return t
}

// endsAsSketch reports whether the change from before to now turns a task into a Sketch:
// with no status and no other scope change.
// now must equal the sketch of before in every field the scope comparison reads.
// A change to the title, body or any other scope field alongside it is therefore no such change.
func endsAsSketch(before, now Task, vocab Vocabulary, removedDone map[string]bool) bool {
	return before.Kind == KindTask &&
		IsSketch(now.Kind, now.Labels) &&
		now.Status == nil &&
		!scopeChanged(sketchOf(before, vocab), now, removedDone)
}

// MakeSketch makes the entry slug a Sketch under the write lock.
// It writes nothing when the entry is absent, done or already a Sketch.
// It ends a Discussion-only run: the entry leaves its run status in the same write.
// An entry that another depends on becomes a Sketch too, and its dependents keep waiting.
// The error of a write that fails validation matches `ErrSketchRefused` under `errors.Is`.
func (b *Board) MakeSketch(slug string) error {
	_, _, err := b.boardCriticalSection(func(store *Store) (any, error) {
		i, found := store.index(slug)
		if !found || isDone(store.tasks[i]) || IsSketch(store.tasks[i].Kind, store.tasks[i].Labels) {
			return noWrite{}, nil
		}
		incoming := sketchOf(store.tasks[i], b.vocab)
		if err := store.validateWrite(store.tasks, incoming); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrSketchRefused, err)
		}
		store.tasks[i] = incoming
		return nil, nil
	}, nil)
	return err
}

// SketchPromoteCommand returns the command for a plain promote of the Sketch slug, which gives it recipe raddle.
func SketchPromoteCommand(slug string) string {
	return fmt.Sprintf(`lym board promote '{"slug":"%s"}'`, slug)
}

// checkDiscussedPromotion refuses a write that makes a task of a discussed note whose decision record is stored,
// unless the task carries recipe raddle, the discussed flag and the sketch label.
// The discussed flag and the stored record decide, not the label, so a note that lost its sketch label is judged too.
// loaded holds the entries before the write, each under the slug it has after any rename the write made;
// after holds the entries the write leaves.
// recordStored reports whether an entry's record file exists.
func checkDiscussedPromotion(loaded, after []Task, recordStored func(slug string) bool) error {
	loadedBySlug := make(map[string]Task, len(loaded))
	for _, task := range loaded {
		loadedBySlug[task.Slug] = task
	}
	for _, task := range after {
		before, existed := loadedBySlug[task.Slug]
		if task.Kind != KindTask || !existed || before.Kind != KindNote || !before.Discussed || !recordStored(task.Slug) {
			continue
		}
		if task.Recipe == shedrun.RecipeRaddle && task.Discussed && slices.Contains(task.Labels, SketchType) {
			continue
		}
		return fmt.Errorf("entry %q is a discussed note with a stored decision record, which becomes tasks only through a raddle run; way forward: `%s`, which gives it recipe raddle", task.Slug, SketchPromoteCommand(task.Slug))
	}
	return nil
}

// checkRaddleWaits refuses a write that gives an open raddle task a depends_on slug it did not wait on before the write.
// A raddle run only splits its decision record into tasks and reads the board as it stands, so it waits on nothing;
// the parts it files carry the waits.
// A wait the task already held is left alone, so a write that adds none is never refused for it.
// loaded holds the entries before the write, under any rename the write made;
// after holds the entries the write leaves.
func checkRaddleWaits(loaded, after []Task) error {
	loadedBySlug := make(map[string]Task, len(loaded))
	for _, task := range loaded {
		loadedBySlug[task.Slug] = task
	}
	isRaddleTask := func(task Task) bool { return task.Kind == KindTask && task.Recipe == shedrun.RecipeRaddle }
	for _, task := range after {
		if !isRaddleTask(task) || isDone(task) {
			continue
		}
		before, existed := loadedBySlug[task.Slug]
		for _, dep := range task.DependsOn {
			if existed && isRaddleTask(before) && slices.Contains(before.DependsOn, dep) {
				continue
			}
			return fmt.Errorf("entry %q is a raddle task, which only splits its decision record into tasks and reads the board as it stands, so it waits on nothing, and %q in its depends_on is refused; "+
				"way forward: give it no depends_on, and promote a Sketch whose note carries one with \"depends_on\":[]; the parts its run files carry the waits", task.Slug, dep)
		}
	}
	return nil
}
