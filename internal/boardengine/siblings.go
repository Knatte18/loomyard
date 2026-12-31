// siblings.go reports the siblings a depends_on write creates.
// A sibling is an open task that waits on a dependency the write added.
// Its expected changes overlap the written task's by the chaining rule.
// A note never runs, so its depends_on makes no sibling.

package boardengine

import "slices"

// Sibling is one reported pair of open tasks that wait on the same dependency and whose expected changes overlap.
// Task is the slug of the written task and Sibling the slug of the other task.
// Deps are the dependencies that make the pair siblings, each once, in the written task's depends_on order.
type Sibling struct {
	Task    string   `json:"task"`
	Sibling string   `json:"sibling"`
	Deps    []string `json:"deps"`
	// Paths are the paths both tasks are expected to change, set when both have paths.
	Paths []string `json:"paths,omitempty"`
	// Labels are the module labels both tasks carry, in the written task's label order, set when either has no paths.
	Labels []string `json:"labels,omitempty"`
	// Unpathed names each task of the pair that has no paths, Task first; it is set beside Labels.
	Unpathed []string `json:"unpathed,omitempty"`
}

// addedSiblings returns the sibling pairs one write creates, or nil when it adds no dependency.
// before holds the entries as loaded and after the entries as the write left them.
// A dependency counts as added to a task in after that is not done when that task did not hold it as a task before the write,
// and no task the write removed held it; a dependency that is already met is left out.
// Another task in after, neither done nor abandoned, is a sibling of that task
// when it waits on an entry an added dependency waits on and their expected changes overlap.
// Expected changes are the paths pathsOf gives and the module labels each task has under v.
// A dependency on a project waits on the project and each of its landing members not yet done.
// A pair is reported once, in the order of after, and lists the added dependencies found from either side.
func addedSiblings(before, after []Task, v Vocabulary, pathsOf func(Task) []string) []Sibling {
	dependencies := newDependencies(after)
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
			if len(shared) == 0 {
				continue
			}
			xPaths, yPaths := pathsOf(x), pathsOf(y)
			overlap := ExpectedOverlap(xPaths, yPaths, ModuleLabels(x, v), ModuleLabels(y, v))
			if !overlap.Found() {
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
			var unpathed []string
			for _, side := range []struct {
				slug  string
				paths []string
			}{{x.Slug, xPaths}, {y.Slug, yPaths}} {
				if len(side.paths) == 0 {
					unpathed = append(unpathed, side.slug)
				}
			}
			reported[[2]string{x.Slug, y.Slug}] = len(siblings)
			siblings = append(siblings, Sibling{Task: x.Slug, Sibling: y.Slug, Deps: shared, Paths: overlap.Paths, Labels: overlap.Labels, Unpathed: unpathed})
		}
	}
	return siblings
}

// WriteReport is what a board write reports beside its result.
type WriteReport struct {
	Siblings []Sibling
	// BroadTouches are the directories in touches whose files the body names, of each entry whose body or touches changed.
	BroadTouches []BroadTouch
	// ClosedMentions are the entries the write closed that the body of an open entry still names.
	ClosedMentions []ClosedMention
	// StepsWarning names, one line per kind and task, the steps a run's session is refused and the `lym gate test` calls
	// the hub's gate refuses a run's agents, that a task's body names.
	// A task gets its lines when the write leaves it naming such steps or calls, and it is new,
	// its body changed or it did not warn of that kind before.
	// A steps line names those steps as the operator's or the hub orchestrator's.
	// A gate-call line gives two ways forward: name the package or the one test that is the proof,
	// or move the call into the steps the operator or the hub orchestrator takes.
	StepsWarning string
	// ProjectNotice has one line per new note of a run's agent that named no project and got the run's.
	// The line names that project and how to choose another.
	ProjectNotice string
	// RenderWarning is set when the write is saved but writing the board files failed;
	// it names the cause and `lym board rerender`.
	RenderWarning string
}

// report returns the report of one write, from the entries as loaded and as the write left them.
// It leaves out what only the saved write tells: the closed mentions and the render's warning.
func (b *Board) report(before, after []Task) WriteReport {
	return WriteReport{
		Siblings: addedSiblings(before, after, b.vocab, b.expectedPaths()), BroadTouches: addedBroadTouches(before, after),
		StepsWarning: addedStepsWarnings(before, after, b.stepsWarning),
	}
}

// writeReporting runs fn as a board write under the write lock.
// It returns fn's result with the write's report, which describes the board the write saves.
// The report also carries the warning of a render that failed after the save.
// A refused write returns its error and an empty report; no warning in a report refuses a write.
// payloads are the entries fn upserts, as the caller gave them.
// A run agent's new note among them that names no project is placed in the run's project.
func (b *Board) writeReporting(fn func(store *Store) (any, error), payloads ...map[string]any) (any, WriteReport, error) {
	var report WriteReport
	result, saved, err := b.writeNamingClosed(func(store *Store) (any, error) {
		loaded := cloneTasks(store.Tasks())
		result, err := fn(store)
		if err != nil {
			return nil, err
		}
		projectNotice := b.placeRunNotes(loaded, store, payloads)
		report = b.report(loaded, store.Tasks())
		report.ProjectNotice = projectNotice
		return result, nil
	})
	if err != nil {
		return nil, WriteReport{}, err
	}
	report.ClosedMentions, report.RenderWarning = saved.ClosedMentions, saved.RenderWarning
	return result, report, nil
}

// UpsertResult is what an upsert wrote.
// It holds the task, the siblings the write created, and warnings about its decision record and its body.
type UpsertResult struct {
	Task     Task
	Siblings []Sibling
	// BroadTouches are the directories in the task's touches whose files its body names, when either changed.
	BroadTouches []BroadTouch
	// ClosedMentions are the entries the write closed that the body of an open entry still names.
	ClosedMentions []ClosedMention
	// RecordWarning is set when the write changed the body of an entry whose decision record is stored,
	// and the record was not stored against the new body.
	// It is also set when the write corrected the body of a beam project whose run holds its project record.
	// For a stored decision record it names the ways to carry the edit into the record.
	// For a held project record it names `lym loom decision add` for an edit that changes the project's scope.
	RecordWarning string
	// StepsWarning is set when the write leaves a task whose body names what a run may not do:
	// a step a run's session is refused, or a gate call the hub's gate refuses a run's agents.
	// The task must be new, have a changed body or not have warned of that kind before.
	// It names the ways forward for each.
	StepsWarning string
	// ProjectNotice is set when the board chose the project of a run agent's new note that named none;
	// it names that project and how to choose another.
	ProjectNotice string
	// RenderWarning is set when the write is saved but writing the board files failed;
	// it names the cause and `lym board rerender`.
	RenderWarning string
}

// UpsertTaskReporting creates or updates the task whose slug fields holds, under the write lock.
// It returns the task with the siblings the write created beside it.
// Its RecordWarning is set when the write changed the body of an open entry whose decision record is stored,
// and the record was not stored against the new body:
// a run of such an entry reads the record and never the body, so the edit does not reach the run.
// The RecordWarning is also set when the write corrected the body of a beam project whose run holds its project record.
// Its StepsWarning is set when the task's body names a step a run's session is refused,
// and the task is new, its body changed or it did not warn before.
// Such a step, cloning a hub for one, belongs among the steps taken before the run starts.
// Its RenderWarning is set when the write is saved but writing the board files failed.
// A new note from a run's agent that names no project goes into the run's project, and its ProjectNotice says so.
// No warning refuses the write.
func (b *Board) UpsertTaskReporting(fields map[string]any) (UpsertResult, error) {
	var warning string
	result, report, err := b.writeReporting(func(store *Store) (any, error) {
		before, existed := store.GetTask(fields["slug"])
		task, err := store.UpsertTask(fields)
		if err != nil {
			return nil, err
		}
		if existed {
			warning = b.bodyEditRecordWarning(before, task)
		}
		return task, nil
	}, fields)
	if err != nil {
		return UpsertResult{}, err
	}
	return UpsertResult{
		Task: result.(Task), Siblings: report.Siblings, BroadTouches: report.BroadTouches, ProjectNotice: report.ProjectNotice,
		ClosedMentions: report.ClosedMentions, RecordWarning: warning, StepsWarning: report.StepsWarning, RenderWarning: report.RenderWarning,
	}, nil
}
