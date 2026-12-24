// project.go — the write rules that keep a project's membership consistent.

package boardengine

import (
	"fmt"
	"slices"
	"strings"
)

// checkProjectRules judges a write that leaves a project in a state its rules forbid.
// Its inputs are the entries before the write, a renamed entry under its new slug, and the entries the write leaves.
// pairExists reports whether an entry's pair exists on this machine.
// A nil pairExists reads every pair as absent.
// An entry is judged only for a field the write sets or changes, and an entry new to the board counts as set.
// So a stored state that is now refused keeps taking unrelated writes.
// A project the write removes, or changes to another kind, is judged against the members the write leaves.
func checkProjectRules(loaded, after []Task, pairExists func(slug string) bool) error {
	loadedBySlug := make(map[string]Task, len(loaded))
	for _, task := range loaded {
		loadedBySlug[task.Slug] = task
	}
	afterBySlug := make(map[string]Task, len(after))
	for _, task := range after {
		afterBySlug[task.Slug] = task
	}

	for _, task := range after {
		before, existed := loadedBySlug[task.Slug]
		if (!existed || before.Project != task.Project) && task.Project != "" {
			if err := checkProjectField(task, afterBySlug); err != nil {
				return err
			}
		}
		if existed && before.Project != task.Project && pairExists != nil && pairExists(task.Slug) {
			return fmt.Errorf("entry %q has a pair, and a change of its project moves its pair out from under its project's beam: end the pair first with `lym batten cancel %s --remove`, then change project", task.Slug, task.Slug)
		}
		if (!existed || !slices.Equal(before.Order, task.Order)) && len(task.Order) > 0 {
			if err := checkOrderField(task, afterBySlug); err != nil {
				return err
			}
		}
	}
	for _, project := range loaded {
		kept, stays := afterBySlug[project.Slug]
		if project.Kind != KindProject || (stays && kept.Kind == KindProject) {
			continue
		}
		if err := checkRemovedProject(project.Slug, after); err != nil {
			return err
		}
	}
	return nil
}

// checkRemovedProject judges whether the project slug may leave the board.
// A removal and a change of kind both take it off.
// Only an entry in after that names the project and is not done holds the removal back,
// and a done member keeps its project field.
func checkRemovedProject(slug string, after []Task) error {
	var open []string
	for _, task := range after {
		if task.Project == slug && !isDone(task) {
			open = append(open, strings.TrimSpace(task.Handle+" "+task.Slug))
		}
	}
	if len(open) == 0 {
		return nil
	}
	return fmt.Errorf("project %q has open members %s, which would be left naming no project: "+
		"move each to another project with `lym board upsert '{\"slug\":\"<member>\",\"project\":\"<project>\"}'`, "+
		"or out of every project with \"project\":\"\", or remove it, then remove the project or change its kind",
		slug, strings.Join(open, ", "))
}

// checkBeamPayload judges the beam key of an upsert payload against the entry's stored flag.
// The entry counts as new when the store holds none.
// A value equal to the stored one, false for a new entry, is a no-op and is dropped from fields;
// any other value is refused, since only the beam verbs write the flag.
// A payload without the key passes untouched.
func checkBeamPayload(s *Store, fields map[string]any) error {
	value, carried := fields["beam"]
	if !carried {
		return nil
	}
	slug, _ := fields["slug"].(string)
	stored, held := s.GetTask(slug)
	proposed, isBool := value.(bool)
	if !isBool {
		return fmt.Errorf("entry %q has a beam value that is not true or false: drop the beam key from the payload", slug)
	}
	if proposed == stored.Beam {
		delete(fields, "beam")
		return nil
	}
	if !proposed {
		return fmt.Errorf("entry %q is a beam, and the beam flag stays set for the beam's life, which ends when `lym beam land %s` lands it and marks the project done, or when `lym batten cancel %s --remove` ends it and clears the flag: drop the beam key from the payload", slug, slug, slug)
	}
	kind, _ := fields["kind"].(string)
	if held {
		kind = stored.Kind
	}
	if kind == KindProject {
		return fmt.Errorf("entry %q cannot be made a beam by a board write: run `lym beam create %s` to make the project a beam, and drop the beam key from the payload", slug, slug)
	}
	return fmt.Errorf("entry %q cannot be made a beam by a board write: a beam is made from a project entry: make one with `lym board upsert` under a slug of its own, then run `lym beam create <that slug>`, and drop the beam key from the payload", slug)
}

// membershipError builds the refusal of an entry's project or order field that names slug.
func membershipError(entry, field, slug, reason string) error {
	return fmt.Errorf("entry %q has %s %q, which %s: correct the slug, or drop it from %s", entry, field, slug, reason, field)
}

// checkProjectField judges the project that task names.
// It must be an existing, open project that no run holds,
// and it must not be task itself.
// Its chain of projects must not loop.
func checkProjectField(task Task, afterBySlug map[string]Task) error {
	project, found := afterBySlug[task.Project]
	switch {
	case task.Project == task.Slug:
		return membershipError(task.Slug, "project", task.Project, "is the entry itself")
	case !found:
		return membershipError(task.Slug, "project", task.Project, "names no entry")
	case project.Kind != KindProject:
		return membershipError(task.Slug, "project", task.Project, "is not a project")
	case isDone(project):
		return membershipError(task.Slug, "project", task.Project, "is done")
	case RunHolds(project):
		return membershipError(task.Slug, "project", task.Project, "is held by a run")
	}
	visited := map[string]bool{task.Slug: true}
	for current := task.Project; current != ""; current = afterBySlug[current].Project {
		if visited[current] {
			return membershipError(task.Slug, "project", task.Project, "is in a chain of projects that loops back on itself")
		}
		visited[current] = true
	}
	return nil
}

// checkOrderField judges a project's order: every entry it names must belong to this project,
// and no entry may appear in it twice.
func checkOrderField(project Task, afterBySlug map[string]Task) error {
	seen := make(map[string]bool, len(project.Order))
	for _, slug := range project.Order {
		if seen[slug] {
			return membershipError(project.Slug, "order", slug, "is named twice")
		}
		seen[slug] = true
		if afterBySlug[slug].Project != project.Slug {
			return membershipError(project.Slug, "order", slug, "is no entry of this project")
		}
	}
	return nil
}
