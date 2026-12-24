// park.go — the operator's park on a board entry and the park an entry stands under.
// It holds the refusal of a release under a park.
// It also refuses a change to a park from any session but the operator's or an orch's.

package boardengine

import (
	"encoding/json"
	"fmt"
)

// Parks answers the park each entry of one board reading stands under.
type Parks struct {
	bySlug map[string]Task
}

// NewParks returns the parks of tasks, read as they stand.
func NewParks(tasks []Task) Parks {
	bySlug := make(map[string]Task, len(tasks))
	for _, task := range tasks {
		bySlug[task.Slug] = task
	}
	return Parks{bySlug: bySlug}
}

// Of returns the park the entry slug stands under: its own, else that of its nearest parked project.
// parkedBy is the slug of the entry that carries the park, slug itself for its own, and empty when none holds it.
// A slug the reading does not hold stands under none, and a project chain that loops back stops at the loop.
func (p Parks) Of(slug string) (reason, parkedBy string) {
	current, held := p.bySlug[slug]
	if !held {
		return "", ""
	}
	if current.Parked != "" {
		return current.Parked, slug
	}
	visited := map[string]bool{slug: true}
	for current.Project != "" && !visited[current.Project] {
		project, found := p.bySlug[current.Project]
		if !found {
			break
		}
		if project.Parked != "" {
			return project.Parked, project.Slug
		}
		visited[project.Slug] = true
		current = project
	}
	return "", ""
}

// checkParkChanges refuses a write from the session strandName that parks an entry or lifts a park.
// The operator, who writes with no strand name, and an orch thread, which writes the operator's park, pass.
// An entry whose park after differs from the one loaded holds under its slug counts, and so does a new parked entry.
// A write that removes a parked entry lifts its park, unless the entry is done.
// It returns the first refusal in loaded's order, then after's.
func checkParkChanges(strandName string, loaded, after []Task) error {
	if isOperatorOrOrchSession(strandName) {
		return nil
	}
	afterBySlug := make(map[string]Task, len(after))
	for _, task := range after {
		afterBySlug[task.Slug] = task
	}
	loadedSlugs := make(map[string]bool, len(loaded))
	for _, before := range loaded {
		loadedSlugs[before.Slug] = true
		now, kept := afterBySlug[before.Slug]
		if kept && now.Parked == before.Parked {
			continue
		}
		if !kept && (before.Parked == "" || isDone(before)) {
			continue
		}
		return parkChangeRefusal(strandName, before.Slug)
	}
	for _, now := range after {
		if now.Parked != "" && !loadedSlugs[now.Slug] {
			return parkChangeRefusal(strandName, now.Slug)
		}
	}
	return nil
}

// parkChangeRefusal is the refusal of the session strandName's change to the park of the entry slug.
func parkChangeRefusal(strandName, slug string) error {
	return fmt.Errorf("the session %s cannot park entry %q or lift its park: "+
		"only the operator, or an orch on the operator's word, parks an entry or lifts a park; "+
		"way forward: leave the entry's \"parked\" field as it stands, and name the change to the operator", strandName, slug)
}

// checkParkedReleases refuses a write that releases a task or an action standing under a park, as after reads.
// A write releases a task as stampReleases judges it, so a task back at an empty status from a run is no release.
// The refusal names the park's reason and the entry carrying it.
// It returns the first refusal in after's order.
func checkParkedReleases(loaded, after []Task) error {
	loadedBySlug := make(map[string]Task, len(loaded))
	for _, task := range loaded {
		loadedBySlug[task.Slug] = task
	}
	parks := NewParks(after)
	for _, task := range after {
		before, existed := loadedBySlug[task.Slug]
		if !releases(before, existed, task) {
			continue
		}
		reason, parkedBy := parks.Of(task.Slug)
		if parkedBy == "" {
			continue
		}
		subject := fmt.Sprintf("%s %q is parked", task.Kind, task.Slug)
		if parkedBy != task.Slug {
			subject = fmt.Sprintf("task %q belongs to project %q, which is parked", task.Slug, parkedBy)
		}
		return fmt.Errorf("%s: %s; a parked entry and every member of a parked project stay unreleased until the park is lifted; "+
			"way forward: on the operator's word alone, lift it with %s, and release the %s again after that", subject, reason, liftParkCommand(parkedBy), task.Kind)
	}
	return nil
}

// liftParkCommand returns the `lym board upsert` command line that lifts the park of the entry slug names.
// The JSON payload is single-quoted for a shell.
func liftParkCommand(slug string) string {
	payload, _ := json.Marshal(map[string]string{"slug": slug, parkedKey: ""})
	return "lym board upsert '" + string(payload) + "'"
}

// parkedKey is the board.json key of Task.Parked.
const parkedKey = "parked"
