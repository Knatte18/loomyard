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
// It never runs and waits for the triage that breaks it into tasks or a project.
// Every board's vocabulary carries it, whatever board.yaml lists, since lym itself writes it.
const SketchType = "sketch"

// sketchTypeDescription is the description of the built-in sketch type label when board.yaml does not list it.
const sketchTypeDescription = "a note whose Discussion was approved and whose decision record is stored, waiting for triage into tasks or a project"

// ErrSketchRefused matches, through errors.Is, a MakeSketch the board refused as an invalid write.
// Any other MakeSketch error is a failure of the write itself, after which the entry may or may not be a Sketch.
var ErrSketchRefused = errors.New("board refuses the entry as a Sketch")

// withSketchType returns types led by the built-in sketch type label, unless board.yaml already lists it.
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
// It clears the status and every field a run, a landing or the dependency graph reads.
// Every other field, the discussed flag included, stays.
func sketchOf(t Task, vocab Vocabulary) Task {
	labels := []string{SketchType}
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

// withoutRunFields returns t with no status and with every field a run, a landing or the dependency graph reads cleared.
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
// It is the change a Discussion-only run's end makes to the entry its run holds.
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
// The run lock lets that write through, so the entry never reads as a released task.
// An entry that another depends on becomes a Sketch too, and its dependents keep waiting.
// A refusal of the write matches ErrSketchRefused.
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

// SketchPromoteCommand returns the command that makes the Sketch slug a raddle run's entry:
// a plain promote, which gives a Sketch recipe raddle.
// A refusal of any other way to make a Sketch a task names it as the way forward.
func SketchPromoteCommand(slug string) string {
	return fmt.Sprintf(`lym board promote '{"slug":"%s"}'`, slug)
}

// checkDiscussedPromotion refuses a write that makes a task of a discussed note whose decision record is stored:
// the write passes only when the task carries recipe raddle, the discussed flag and the sketch label.
// The rule keys on the flag and the stored record, never on the label,
// so a note stripped of its sketch label by a note write is judged too.
// loaded holds the entries before the write, under any rename the write made;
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
