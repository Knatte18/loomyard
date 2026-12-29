// layer.go holds the derived task fields: the layer of each task, which places it in the README, and the render order.
// Layers are computed on each call and never stored on a task.

package boardengine

import (
	"fmt"
	"sort"
)

// The non-letter layers: running, ready (an open task waiting on nothing open), isolated, draft, project, action, done.
const (
	runningLayer  = "Running"
	readyLayer    = "Ready"
	isolatedLayer = "Z"
	draftLayer    = "Draft"
	projectLayer  = "Project"
	actionLayer   = "Action"
	doneLayer     = "__done__"
)

// ComputeLayers returns the layer of each task, keyed by slug.
// A done task is `__done__`.
// An open task that a run holds is `Running`.
// Otherwise an open project is `Project`, never `Ready` or a letter.
// Otherwise an open action is `Action`.
// Otherwise an open draft is `Draft`, whatever its dependencies or isolation.
// Otherwise an open isolated task is `Z`.
// An open task that is not a draft and has no open dependency is readyLayer.
// Any other open task with an open dependency gets the letter one past its deepest open dependency:
// `A` when that dependency weighs as a ready task, `B` when it is `A`, and so on up to `Y`.
// A met dependency adds nothing.
// A dependency on a running task, a draft or an isolated task weighs as one on a ready task,
// unless that task is a project or an action.
// Nothing starts a draft until it is released, so it weighs as ready.
// A dependency on an open action weighs as one on a task with the same dependencies,
// unless the action is a draft or a run holds it; then it weighs as one on a ready task.
// A dependency on a project weighs as one on its deepest open landing member,
// or as one on a ready task when it has none.
// `foreign` judges a dependency on another hub's entry.
// One that is not met weighs as one on a ready task.
func ComputeLayers(tasks []Task, foreign ForeignRecord) (map[string]string, error) {
	dependencies := newDependencies(tasks).withForeign(foreign)
	layerMap := make(map[string]string)

	for _, t := range tasks {
		if isDone(t) {
			layerMap[t.Slug] = doneLayer
		} else if RunHolds(t) {
			layerMap[t.Slug] = runningLayer
		} else if t.Kind == KindProject {
			layerMap[t.Slug] = projectLayer
		} else if t.Kind == KindAction {
			layerMap[t.Slug] = actionLayer
		} else if isDraft(t) {
			layerMap[t.Slug] = draftLayer
		} else if t.Isolated {
			layerMap[t.Slug] = isolatedLayer
		}
	}

	taskMap := make(map[string]*Task)
	for i := range tasks {
		taskMap[tasks[i].Slug] = &tasks[i]
	}

	color := make(map[string]string)
	for slug := range taskMap {
		color[slug] = "white"
	}

	var detectCycleDFS func(slug string) error
	detectCycleDFS = func(slug string) error {
		if color[slug] == "black" {
			return nil
		}
		if color[slug] == "gray" {
			return fmt.Errorf("cycle detected involving %s", slug)
		}

		color[slug] = "gray"
		t := taskMap[slug]
		for _, dep := range dependencies.waitsOn(*t) {
			if _, ok := taskMap[dep]; !ok || dependencies.met(dep) {
				continue
			}
			if err := detectCycleDFS(dep); err != nil {
				return err
			}
		}
		color[slug] = "black"
		return nil
	}

	for slug := range taskMap {
		if color[slug] == "white" {
			if err := detectCycleDFS(slug); err != nil {
				return nil, err
			}
		}
	}

	depth := make(map[string]int)

	var getDepth func(slug string) (int, error)
	getDepth = func(slug string) (int, error) {
		if d, ok := depth[slug]; ok {
			return d, nil
		}

		t := taskMap[slug]
		if t == nil {
			return 0, nil
		}

		if t.Kind == KindProject {
			projectDepth := 0
			for _, member := range dependencies.waitsOn(*t) {
				if dependencies.met(member) {
					continue
				}
				d, err := getDepth(member)
				if err != nil {
					return 0, err
				}
				projectDepth = max(projectDepth, d)
			}
			depth[slug] = projectDepth
			return projectDepth, nil
		}

		// An action's layer hides that it waits as a task does, so only a draft or running one weighs as ready.
		waitsAsTask := layerMap[slug] == actionLayer && !isDraft(*t) && !isRunningAction(*t)
		if layerMap[slug] != "" && !waitsAsTask {
			// Special tasks don't contribute to depth.
			depth[slug] = 0
			return 0, nil
		}

		maxDepth := -1
		for _, dep := range t.DependsOn {
			// A met dependency adds no depth.
			// A running one weighs as a ready one, at depth 0.
			if dependencies.met(dep) {
				continue
			}
			// An open dependency the board holds no entry for names another hub's entry or a project removed before it landed.
			if _, onBoard := taskMap[dep]; !onBoard {
				maxDepth = max(maxDepth, 0)
				continue
			}
			d, err := getDepth(dep)
			if err != nil {
				return 0, err
			}
			if d > maxDepth {
				maxDepth = d
			}
		}

		// Depth 0 is ready,
		// and depth n from 1 on is the nth letter, so the letters stop at Y.
		d := maxDepth + 1
		if d > 25 {
			return 0, fmt.Errorf("layer depth exceeds A..Y cap")
		}

		depth[slug] = d
		return d, nil
	}

	for slug := range taskMap {
		if _, ok := layerMap[slug]; ok {
			continue
		}
		d, err := getDepth(slug)
		if err != nil {
			return nil, err
		}
		if d == 0 {
			layerMap[slug] = readyLayer
		} else {
			layerMap[slug] = string(rune('A' + d - 1))
		}
	}

	return layerMap, nil
}

// TaskWithLayer wraps a Task with its computed layer string.
// It is never JSON-encoded: the embedded Task's MarshalJSON is promoted onto it and would drop Layer.
type TaskWithLayer struct {
	Task
	Layer string
}

// kindRank returns the sort rank of a kind:
// tasks first, then actions, projects and notes.
func kindRank(kind string) int {
	switch kind {
	case KindAction:
		return 1
	case KindProject:
		return 2
	case KindNote:
		return 3
	}
	return 0
}

// RenderOrder returns tasks in the board's render order.
// Open tasks come first, then open actions, open projects and open notes, then done entries.
// Open tasks order by dependency layer, then by handle;
// open actions, projects and notes order by handle, so each type's notes run by number;
// done entries take the kinds in the same order, each by handle.
// A handle orders by letter, then by number, and entries with equal handles by ID.
// `foreign` judges which dependencies on other hubs' entries are met.
func RenderOrder(tasks []Task, foreign ForeignRecord) ([]TaskWithLayer, error) {
	layerMap, err := ComputeLayers(tasks, foreign)
	if err != nil {
		return nil, err
	}

	var result []TaskWithLayer
	for _, t := range tasks {
		result = append(result, TaskWithLayer{
			Task:  t,
			Layer: layerMap[t.Slug],
		})
	}

	bucketOrder := map[string]int{runningLayer: 0, readyLayer: 1, isolatedLayer: 27, draftLayer: 28, doneLayer: 29}
	for letter := 'A'; letter <= 'Y'; letter++ {
		bucketOrder[string(letter)] = 2 + int(letter-'A')
	}

	sort.Slice(result, func(i, j int) bool {
		doneI := result[i].Layer == doneLayer
		doneJ := result[j].Layer == doneLayer
		if doneI != doneJ {
			return doneJ
		}
		if result[i].Kind != result[j].Kind {
			return kindRank(result[i].Kind) < kindRank(result[j].Kind)
		}
		// An open note's README group is its type label, which its handle letter already groups,
		// and a project has no layer to order by, so only a task's layer plays a part.
		if result[i].Kind != KindNote && result[i].Kind != KindProject {
			bucketI := bucketOrder[result[i].Layer]
			bucketJ := bucketOrder[result[j].Layer]
			if bucketI != bucketJ {
				return bucketI < bucketJ
			}
		}
		if c := compareHandles(result[i].Handle, result[j].Handle); c != 0 {
			return c < 0
		}
		return result[i].ID < result[j].ID
	})

	return result, nil
}

// kindName returns the capitalised display name of an entry kind.
func kindName(kind string) string {
	switch kind {
	case KindTask:
		return "Task"
	case KindProject:
		return "Project"
	case KindAction:
		return "Action"
	}
	return "Note"
}
