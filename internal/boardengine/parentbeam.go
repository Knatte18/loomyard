// parentbeam.go finds the beam an entry belongs to and the beam that drives it.
// Both follow the project links between the board's entries.
// It also gives the text that names how a beam is driven.

package boardengine

import "os"

// ParentBeam returns the slug of the nearest open beam above the entry slug, the empty slug meaning the prime.
// A slug that tasks does not hold gives the prime, and so does a chain that loops back on itself.
func ParentBeam(tasks []Task, slug string) string {
	bySlug := make(map[string]Task, len(tasks))
	for _, task := range tasks {
		bySlug[task.Slug] = task
	}
	current, held := bySlug[slug]
	if !held {
		return ""
	}
	visited := map[string]bool{slug: true}
	nearest := ""
	for current.Project != "" {
		project, found := bySlug[current.Project]
		if !found {
			break
		}
		if visited[project.Slug] {
			return ""
		}
		visited[project.Slug] = true
		if nearest == "" && project.Kind == KindProject && project.Beam && !isDone(project) {
			nearest = project.Slug
		}
		current = project
	}
	return nearest
}

// DrivingBeam returns the slug of the beam that drives the entry slug, the empty slug meaning the prime.
// It is the nearest open self-driven beam above the entry.
// Root-driven beams are passed over.
func DrivingBeam(tasks []Task, slug string) string {
	rootDriven := RootDrivenBeams(tasks)
	beam := ParentBeam(tasks, slug)
	for beam != "" && rootDriven[beam] {
		beam = ParentBeam(tasks, beam)
	}
	return beam
}

// RootDrivenBeams returns the set of the open beam projects among tasks that are root-driven.
func RootDrivenBeams(tasks []Task) map[string]bool {
	beams := map[string]bool{}
	for _, task := range tasks {
		if task.Kind == KindProject && task.Beam && task.RootDriven && !isDone(task) {
			beams[task.Slug] = true
		}
	}
	return beams
}

const (
	// RootDrivenText names a root-driven beam.
	RootDrivenText = "root-driven"
	// SelfDrivenText names a self-driven beam.
	SelfDrivenText = "self-driven"
)

// DrivenText returns RootDrivenText or SelfDrivenText for the beam project t, and "" for any other entry.
func DrivenText(t Task) string {
	switch {
	case t.Kind != KindProject || !t.Beam:
		return ""
	case t.RootDriven:
		return RootDrivenText
	}
	return SelfDrivenText
}

// ReadTasks returns the entries the local board.json under boardDir holds.
// It writes nothing.
// An absent board file is an empty list.
func ReadTasks(boardDir string) ([]Task, error) {
	store := NewStore(boardDir)
	if err := store.Load(); err != nil {
		return nil, err
	}
	return store.ListTasksFull(), nil
}

// ParentBeamOf returns the slug of the beam the entry slug belongs to,
// the empty slug meaning the prime, persisting nothing.
func (b *Board) ParentBeamOf(slug string) (string, error) {
	if b.parentOf != nil {
		return b.parentOf(slug)
	}
	if _, err := os.Stat(b.boardPath); os.IsNotExist(err) {
		return "", nil
	}
	store, err := b.loadStore()
	if err != nil {
		return "", err
	}
	return ParentBeam(store.tasks, slug), nil
}

// BeamUnder returns the slug of the beam an entry with the project link project belongs to,
// the empty slug meaning the prime, persisting nothing.
// It is project itself when project is an open beam project, and otherwise the beam that project belongs to.
// An empty project, and one the board does not hold, read as the prime.
func (b *Board) BeamUnder(project string) (string, error) {
	if project == "" {
		return "", nil
	}
	entry, found, err := b.GetTask(project)
	if err != nil || !found {
		return "", err
	}
	if entry.Kind == KindProject && entry.Beam && !isDone(entry) {
		return project, nil
	}
	return b.ParentBeamOf(project)
}
