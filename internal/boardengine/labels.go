// labels.go — label validation against the board's configured Vocabulary.
//
// validateLabels checks that an entry's labels are configured, unique, and carry the type labels its kind needs.
// Every refusal names the entry's slug and board.yaml's lists as the way forward.

package boardengine

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/shedrun"
)

// The type labels the package reads by name, as the board's default type vocabulary holds them.
const (
	// LabelBug marks an entry that fixes a defect.
	LabelBug = "bug"
	// LabelEnhancement marks an entry that improves existing behaviour.
	LabelEnhancement = "enhancement"
	// LabelFeature marks an entry that adds new behaviour.
	LabelFeature = "feature"
	// LabelResearch marks an entry that is a measurement, bench or study.
	LabelResearch = "research"
)

// withBuiltInType returns types with builtIn appended, unless types already has a label of that name.
func withBuiltInType(types []Label, builtIn Label) []Label {
	if slices.ContainsFunc(types, func(l Label) bool { return l.Name == builtIn.Name }) {
		return types
	}
	return append(slices.Clone(types), builtIn)
}

// validateLabels returns nil for an entry whose labels are configured, each listed once, and meet the type rules below.
// A note carries exactly one type label, and a task or a project carries at least one.
// The user and dossier type labels are allowed only on a note, and the chore type label only on a note with recur.
// A write that turns a dossier into a task or a project is refused, whatever labels it gives the entry.
// A project may not carry the sketch type label, and a task may carry it only with recipe raddle.
// It does not change the order of the labels.
// prior is the entry the board held under the same slug, or nil for a new entry.
// The sketch rule judges only a write that adds the sketch label, changes the kind, or changes the recipe,
// so a legacy task that already carries the label keeps taking writes that leave all three alone.
func validateLabels(t Task, prior *Task, v Vocabulary) error {
	seen := make(map[string]bool, len(t.Labels))
	var typeLabels []string
	for _, label := range t.Labels {
		if !v.Known(label) {
			return fmt.Errorf("entry %q carries label %q, which is in neither %s nor %s in board.yaml: add it to one of them, or drop it from the entry", t.Slug, label, typesName(), labelsName())
		}
		if seen[label] {
			return fmt.Errorf("entry %q carries label %q more than once: list each label once", t.Slug, label)
		}
		seen[label] = true
		if v.IsType(label) {
			typeLabels = append(typeLabels, label)
		}
	}

	switch {
	case t.Kind == KindNote && len(typeLabels) != 1:
		carried := "none"
		if len(typeLabels) > 0 {
			carried = strings.Join(typeLabels, ", ")
		}
		return fmt.Errorf("note %q must carry exactly one type label of %s in board.yaml, and carries: %s", t.Slug, typesName(), carried)
	case t.Kind == KindTask && len(typeLabels) == 0:
		return fmt.Errorf("task %q must carry a type label of %s in board.yaml: add one to its labels", t.Slug, typesName())
	case t.Kind == KindProject && len(typeLabels) == 0:
		return fmt.Errorf("project %q must carry a type label of %s in board.yaml: add one to its labels", t.Slug, typesName())
	}
	if err := checkUserLabel(t); err != nil {
		return err
	}
	if err := checkDossierLabel(t, prior); err != nil {
		return err
	}
	if err := checkChoreLabel(t); err != nil {
		return err
	}
	return checkSketchLabel(t, prior)
}

// checkSketchLabel refuses a project, and a task whose recipe is not raddle, that carries the sketch type label.
// It refuses only a write that adds the label, changes the entry's kind, or changes its recipe.
func checkSketchLabel(t Task, prior *Task) error {
	if (t.Kind != KindTask && t.Kind != KindProject) || !slices.Contains(t.Labels, SketchType) {
		return nil
	}
	if t.Kind == KindTask && t.Recipe == shedrun.RecipeRaddle {
		return nil
	}
	if prior != nil && slices.Contains(prior.Labels, SketchType) && prior.Kind == t.Kind && prior.Recipe == t.Recipe {
		return nil
	}
	if t.Kind == KindProject {
		return fmt.Errorf("project %q carries the %s type label, and a project is never a Sketch: drop the label with `lym board upsert`", t.Slug, SketchType)
	}
	if prior != nil && prior.Kind == KindNote && prior.Discussed {
		return fmt.Errorf("task %q carries the %s type label with recipe %q, and a Sketch becomes a task only as a raddle run's entry; way forward: `%s`, which gives it recipe raddle", t.Slug, SketchType, t.Recipe, SketchPromoteCommand(t.Slug))
	}
	return fmt.Errorf("task %q carries the %s type label with recipe %q, and only a raddle run's entry is a Sketch made a task; way forward: `lym board upsert` setting the entry's recipe to raddle, or dropping the label", t.Slug, SketchType, t.Recipe)
}

// hasAllLabels reports whether t carries every label in want; an empty want matches everything.
func hasAllLabels(t Task, want []string) bool {
	for _, w := range want {
		if !slices.Contains(t.Labels, w) {
			return false
		}
	}
	return true
}

// anyEntryCarries reports whether any entry, of any kind or status, carries label.
func (s *Store) anyEntryCarries(label string) bool {
	for _, t := range s.tasks {
		if slices.Contains(t.Labels, label) {
			return true
		}
	}
	return false
}
