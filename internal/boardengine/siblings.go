// siblings.go reports the siblings a depends_on write creates.
// A sibling is an open task that shares a module label with the written task and waits on a dependency the write added.
// A note never runs, so its depends_on makes no sibling.

package boardengine

import "slices"

// Sibling is one reported pair of open tasks that wait on the same dependency and share a module label.
// Task is the slug of the written task and Sibling the slug of the other task.
// Deps are the dependencies that make the pair siblings, each once, in the written task's depends_on order.
// Labels are the module labels both carry, in the written task's label order.
type Sibling struct {
	Task    string   `json:"task"`
	Sibling string   `json:"sibling"`
	Deps    []string `json:"deps"`
	Labels  []string `json:"labels"`
}

// SharedModuleLabels returns the labels a and b both carry that v does not report as type labels, in a's order.
// It returns nil when there are none.
func SharedModuleLabels(a, b Task, v Vocabulary) []string {
	var shared []string
	for _, label := range a.Labels {
		if v.IsType(label) || !slices.Contains(b.Labels, label) || slices.Contains(shared, label) {
			continue
		}
		shared = append(shared, label)
	}
	return shared
}

// addedSiblings returns the siblings one write creates.
// before holds the entries as loaded and after the entries as the mutation left them.
// A task X in after that is not done has the dependencies its depends_on gained over its baseline.
// Dependencies that are already met are left out.
// X's baseline is the depends_on that X and every before task absent from after held as tasks in before,
// so a merge warns only on dependencies none of the merged tasks had,
// and a promoted note's own dependencies count as added.
// Another task in after is a sibling of X when it is neither done nor abandoned and shares a module label with X.
// It must also wait on an entry an added dependency waits on.
// A dependency on a project waits on the project and on each of its landing members not yet done.
// A pair found from both sides is reported once, in the first orientation in after order, with both sides' dependencies.
// A write that adds no dependency returns nil.
func addedSiblings(before, after []Task, v Vocabulary) []Sibling {
	dependencies := NewDependencies(after)
	afterSlugs := make(map[string]Task, len(after))
	for _, task := range after {
		afterSlugs[task.Slug] = task
	}
	var removedDeps []string
	beforeDeps := make(map[string][]string, len(before))
	for _, task := range before {
		if task.Kind != KindTask {
			continue
		}
		beforeDeps[task.Slug] = task.DependsOn
		if _, kept := afterSlugs[task.Slug]; !kept {
			removedDeps = append(removedDeps, task.DependsOn...)
		}
	}

	var siblings []Sibling
	reported := map[[2]string]int{}
	for _, x := range after {
		if x.Kind != KindTask || isDone(x) {
			continue
		}
		var added []string
		for _, dep := range x.DependsOn {
			if slices.Contains(added, dep) || slices.Contains(beforeDeps[x.Slug], dep) || slices.Contains(removedDeps, dep) {
				continue
			}
			if _, found := afterSlugs[dep]; found && dependencies.met(dep) {
				continue
			}
			added = append(added, dep)
		}
		if len(added) == 0 {
			continue
		}

		for _, y := range after {
			if y.Slug == x.Slug || y.Kind != KindTask || isDone(y) || (y.Status != nil && *y.Status == StatusAbandoned) {
				continue
			}
			var shared []string
			for _, dep := range added {
				if slices.ContainsFunc(y.DependsOn, func(yDep string) bool {
					return yDep == dep || (!dependencies.met(yDep) && dependencies.overlap(dep, yDep))
				}) {
					shared = append(shared, dep)
				}
			}
			labels := SharedModuleLabels(x, y, v)
			if len(shared) == 0 || len(labels) == 0 {
				continue
			}
			if index, seen := reported[[2]string{y.Slug, x.Slug}]; seen {
				for _, dep := range shared {
					if !slices.Contains(siblings[index].Deps, dep) {
						siblings[index].Deps = append(siblings[index].Deps, dep)
					}
				}
				continue
			}
			reported[[2]string{x.Slug, y.Slug}] = len(siblings)
			siblings = append(siblings, Sibling{Task: x.Slug, Sibling: y.Slug, Deps: shared, Labels: labels})
		}
	}
	return siblings
}

// writeReportingSiblings runs fn as a board write under the write lock.
// It returns fn's result with the siblings the write created.
// The siblings are computed inside the locked mutation from the entries as loaded and as fn left them,
// so they describe the board the write saves.
// A refused write returns its error and no siblings; the check itself never refuses.
func (b *Board) writeReportingSiblings(fn func(store *Store) (any, error)) (any, []Sibling, error) {
	var siblings []Sibling
	result, err := b.boardCriticalSection(func(store *Store) (any, error) {
		loaded := cloneTasks(store.Tasks())
		result, err := fn(store)
		if err != nil {
			return nil, err
		}
		siblings = addedSiblings(loaded, store.Tasks(), b.vocab)
		return result, nil
	}, nil)
	if err != nil {
		return nil, nil, err
	}
	return result, siblings, nil
}

// UpsertResult is what an upsert wrote.
// It holds the task, the siblings the write created, and a warning about its decision record.
type UpsertResult struct {
	Task     Task
	Siblings []Sibling
	// RecordWarning is set when the write changed the body of an entry whose decision record is stored,
	// and the record was not stored against the new body;
	// it names the ways to carry the edit into the record.
	RecordWarning string
}

// UpsertTaskReporting creates or updates the task identified by fields["slug"] under the write lock.
// It returns the task with the siblings the write created beside it.
// It also returns a warning when the write changed the body of an open entry whose decision record is stored:
// a run of such an entry reads the record and never the body, so the edit does not reach the run.
// The warning never refuses the write.
// Field validation (allowlist, slug shape) is the store's job.
func (b *Board) UpsertTaskReporting(fields map[string]any) (UpsertResult, error) {
	var warning string
	result, siblings, err := b.writeReportingSiblings(func(store *Store) (any, error) {
		before, existed := store.GetTask(fields["slug"])
		task, err := store.UpsertTask(fields)
		if err != nil {
			return nil, err
		}
		if existed {
			warning = b.bodyEditRecordWarning(before, task)
		}
		return task, nil
	})
	if err != nil {
		return UpsertResult{}, err
	}
	return UpsertResult{Task: result.(Task), Siblings: siblings, RecordWarning: warning}, nil
}
