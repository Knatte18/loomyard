// touches.go holds the paths an entry's change is expected to touch.
// It also holds the chaining rule that compares two tasks by them.
// Two tasks overlap when a path of one is equal to or under a path of the other;
// when either has no paths, they overlap on a module label both carry instead.

package boardengine

import (
	"fmt"
	"path"
	"slices"
	"strings"
)

// TouchesKey is the board.json and upsert payload key of Task.Touches.
const TouchesKey = "touches"

// normalizeTouches returns the touches of the entry slug of kind in their stored form:
// each path trimmed and cleaned, each once, in the order given, and nil for none.
// It refuses an empty path, an absolute one and one that climbs out of the repository.
// It also refuses a path holding a backslash or a colon.
func normalizeTouches(kind, slug string, touches []string) ([]string, error) {
	var stored []string
	for _, raw := range touches {
		trimmed := strings.TrimSpace(raw)
		cleaned := path.Clean(trimmed)
		if trimmed == "" || path.IsAbs(cleaned) || strings.ContainsAny(cleaned, `\:`) || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
			return nil, fmt.Errorf("%s %q has %s entry %q, and each is a slash-separated path relative to the repository root, such as internal/board or docs/board.md: correct it, or drop it",
				kind, slug, TouchesKey, raw)
		}
		if !slices.Contains(stored, cleaned) {
			stored = append(stored, cleaned)
		}
	}
	return stored, nil
}

// pathUnder reports whether the slash-separated repository path p is dir or lies under it; "." holds every path.
func pathUnder(p, dir string) bool {
	return dir == "." || p == dir || strings.HasPrefix(p, dir+"/")
}

// Overlap is what two tasks' expected changes share by the chaining rule.
// Paths is set when both tasks have paths, and Labels when either has none.
type Overlap struct {
	// Paths are the shared paths: of each pair where one task's path is equal to or under the other's, the narrower one.
	Paths []string
	// Labels are the module labels both tasks carry, compared because one of them has no paths.
	Labels []string
}

// Found reports whether the two tasks overlap.
func (o Overlap) Found() bool {
	return len(o.Paths) > 0 || len(o.Labels) > 0
}

// ExpectedOverlap judges two tasks by the chaining rule from their expected paths and their module labels.
// When both have paths, they overlap on each pair of paths where one is equal to or under the other;
// the narrower path of each pair is reported once, in the order a's paths meet b's.
// When either has none, they overlap on the module labels both carry, each once, in a's order.
func ExpectedOverlap(aPaths, bPaths, aModuleLabels, bModuleLabels []string) Overlap {
	var shared []string
	add := func(value string) {
		if !slices.Contains(shared, value) {
			shared = append(shared, value)
		}
	}
	if len(aPaths) == 0 || len(bPaths) == 0 {
		for _, label := range aModuleLabels {
			if slices.Contains(bModuleLabels, label) {
				add(label)
			}
		}
		return Overlap{Labels: shared}
	}
	for _, a := range aPaths {
		for _, b := range bPaths {
			switch {
			case pathUnder(a, b):
				add(a)
			case pathUnder(b, a):
				add(b)
			}
		}
	}
	return Overlap{Paths: shared}
}

// ModuleLabels returns the labels of t that v does not report as type labels, in t's order.
func ModuleLabels(t Task, v Vocabulary) []string {
	return slices.DeleteFunc(slices.Clone(t.Labels), v.IsType)
}

// expectedPaths returns a reader of the paths each task is expected to change, which reads each started run at most once.
// A task whose run has started is expected to change the paths Config.RunPaths gives for it, when it gives any.
// Any other task is expected to change its touches.
func (b *Board) expectedPaths() func(Task) []string {
	read := map[string][]string{}
	return func(task Task) []string {
		if b.runPaths != nil && IsRunStatus(task.Status) {
			paths, seen := read[task.Slug]
			if !seen {
				paths = b.runPaths(task)
				read[task.Slug] = paths
			}
			if len(paths) > 0 {
				return paths
			}
		}
		return task.Touches
	}
}

// PathFreeLink is one depends_on link between two open tasks whose expected paths share none.
type PathFreeLink struct {
	// Task is the slug of the waiting task, and Dependency the slug of the task it waits on.
	Task       string `json:"task"`
	Dependency string `json:"dependency"`
	// TaskPaths and DependencyPaths are the paths each of the two is expected to change.
	TaskPaths       []string `json:"task_paths"`
	DependencyPaths []string `json:"dependency_paths"`
}

// PathFreeLinks lists each depends_on link, in board order, from an open task to an open task of this board.
// It lists only a link whose two tasks' expected paths share none.
// It leaves out a link where either task has no paths, since nothing then tells the two apart.
// It also leaves out a link to a project, a note, another hub's entry or a task that is done or abandoned.
// A task that builds on another's result needs its link whatever paths the two share,
// so the list holds candidates for a writer to judge, and the call writes nothing.
func (b *Board) PathFreeLinks() ([]PathFreeLink, error) {
	tasks, err := b.ListTasksFull()
	if err != nil {
		return nil, err
	}
	bySlug := make(map[string]Task, len(tasks))
	for _, task := range tasks {
		bySlug[task.Slug] = task
	}
	open := func(task Task) bool {
		return task.Kind == KindTask && !isDone(task) && (task.Status == nil || *task.Status != StatusAbandoned)
	}
	pathsOf := b.expectedPaths()
	links := []PathFreeLink{}
	for _, task := range tasks {
		if !open(task) {
			continue
		}
		for _, dependency := range task.DependsOn {
			other, found := bySlug[dependency]
			if !found || !open(other) {
				continue
			}
			taskPaths, dependencyPaths := pathsOf(task), pathsOf(other)
			if len(taskPaths) == 0 || len(dependencyPaths) == 0 || ExpectedOverlap(taskPaths, dependencyPaths, nil, nil).Found() {
				continue
			}
			links = append(links, PathFreeLink{Task: task.Slug, Dependency: dependency, TaskPaths: taskPaths, DependencyPaths: dependencyPaths})
		}
	}
	return links, nil
}
