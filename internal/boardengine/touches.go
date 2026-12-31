// `touches.go` holds the paths an entry's change is expected to touch,
// and the chaining rule that compares two tasks by them.

package boardengine

import (
	"fmt"
	"path"
	"slices"
	"strings"
)

// TouchesKey is the key of `Task.Touches` in `board.json` and in upsert payloads.
const TouchesKey = "touches"

// normalizeTouches returns the touches of the entry slug of kind in their stored form:
// each path trimmed and cleaned, each once, in the order given, and nil for none.
// Each path must be non-empty and slash-separated, relative to the repository root and within it,
// with no backslash or colon.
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

// pathUnder reports whether the slash-separated repository path p is dir or lies under it.
// "." holds every path.
func pathUnder(p, dir string) bool {
	return dir == "." || p == dir || strings.HasPrefix(p, dir+"/")
}

// Overlap is what two tasks' expected changes share by the chaining rule.
type Overlap struct {
	// Paths are the shared paths, set when both tasks have paths:
	// of each pair where one task's path is equal to or under the other's, the narrower one.
	Paths []string
	// ByDirectory reports that both tasks have paths and name no file in common,
	// so the overlap is a guess that rests on a directory one of them lists.
	ByDirectory bool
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
	fileShared := false
	for _, a := range aPaths {
		for _, b := range bPaths {
			fileShared = fileShared || (a == b && namesFile(a))
			switch {
			case pathUnder(a, b):
				add(a)
			case pathUnder(b, a):
				add(b)
			}
		}
	}
	return Overlap{Paths: shared, ByDirectory: len(shared) > 0 && !fileShared}
}

// overlapSeeingFiles returns `ExpectedOverlap` of the two tasks.
// The result rests on no directory alone when isFile reports a file that both list.
// A nil isFile reports none.
func overlapSeeingFiles(aPaths, bPaths, aModuleLabels, bModuleLabels []string, isFile func(string) bool) Overlap {
	overlap := ExpectedOverlap(aPaths, bPaths, aModuleLabels, bModuleLabels)
	if overlap.ByDirectory && isFile != nil {
		overlap.ByDirectory = !slices.ContainsFunc(aPaths, func(p string) bool { return slices.Contains(bPaths, p) && isFile(p) })
	}
	return overlap
}

// ModuleLabels returns the labels of t that v does not report as type labels, in t's order.
func ModuleLabels(t Task, v Vocabulary) []string {
	return slices.DeleteFunc(slices.Clone(t.Labels), v.IsType)
}

// expectedPaths returns a reader of the paths each task is expected to change, which reads each started run at most once.
// A task whose run has started is expected to change the paths `Board.runPaths` gives for it, when it gives any.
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

// LooseLink is one depends_on link between two open tasks whose expected paths name no file in common.
type LooseLink struct {
	// Task is the slug of the waiting task, and Dependency the slug of the task it waits on.
	Task       string `json:"task"`
	Dependency string `json:"dependency"`
	// TaskPaths and DependencyPaths are the paths each of the two is expected to change.
	TaskPaths       []string `json:"task_paths"`
	DependencyPaths []string `json:"dependency_paths"`
	// ByDirectory reports that the two overlap all the same, on a directory one of them lists and on no file.
	ByDirectory bool `json:"by_directory,omitempty"`
}

// LooseLinks lists, in board order, each `Task.DependsOn` link from an open task to another open task of this board
// whose expected paths share none, or overlap on a directory alone.
// A link is left out when either task has no expected paths, since nothing then tells the two apart.
// Links from or to a project, a note, or a done or abandoned task are left out.
// Links to another hub's entry are left out too.
// A task that builds on another's result needs its link whatever paths the two share,
// so each listed link is only a candidate to judge, and the call writes nothing.
func (b *Board) LooseLinks() ([]LooseLink, error) {
	tasks, err := b.ListTasksFull()
	if err != nil {
		return nil, err
	}
	return looseLinks(tasks, b.expectedPaths(), b.isFile), nil
}

// looseLinks returns the links `Board.LooseLinks` lists over tasks.
// Each task's paths are read through pathsOf, and isFile judges whether a path both list is a file.
func looseLinks(tasks []Task, pathsOf func(Task) []string, isFile func(string) bool) []LooseLink {
	bySlug := tasksBySlug(tasks)
	links := []LooseLink{}
	for _, task := range tasks {
		if !isOpenTask(task) {
			continue
		}
		for _, dependency := range task.DependsOn {
			other, found := bySlug[dependency]
			if !found || !isOpenTask(other) {
				continue
			}
			taskPaths, dependencyPaths := pathsOf(task), pathsOf(other)
			if len(taskPaths) == 0 || len(dependencyPaths) == 0 {
				continue
			}
			overlap := overlapSeeingFiles(taskPaths, dependencyPaths, nil, nil, isFile)
			if overlap.Found() && !overlap.ByDirectory {
				continue
			}
			links = append(links, LooseLink{
				Task: task.Slug, Dependency: dependency, TaskPaths: taskPaths, DependencyPaths: dependencyPaths, ByDirectory: overlap.ByDirectory,
			})
		}
	}
	return links
}
