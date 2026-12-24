// dependency.go — when a depends_on dependency is met, what a dependency on a project waits for, and the cycle walk.

package boardengine

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Dependencies judges depends_on dependencies over one set of board entries.
// A dependency is met once its entry is done, and a slug the entries do not hold was pruned as done.
// A task or an action is done when its status is done, and so is a beam, whose landing into its parent sets that status.
// A plain project is done when its status is done, or when it has a landing member and every landing member is done.
// A landing member is a task or a project whose project key names the project;
// a note never lands, so it holds no project open.
// A dependency on a note is not met whatever the note's status:
// it is met once the note has been promoted and landed, or removed.
// An operator step, a note of the user type, is the exception: closing it done meets it.
// A dependency on another hub's entry is met once the record WithForeign gives holds it seen done.
type Dependencies struct {
	bySlug  map[string]Task
	members map[string][]string
	// foreign is the record that judges each dependency on another hub's entry; an empty one counts each pending.
	foreign ForeignRecord
}

// NewDependencies indexes entries for judging the dependencies among them.
// Every dependency on another hub's entry counts as pending until WithForeign gives the record of those entries.
func NewDependencies(entries []Task) Dependencies {
	dependencies := Dependencies{bySlug: make(map[string]Task, len(entries)), members: map[string][]string{}}
	for _, entry := range entries {
		dependencies.bySlug[entry.Slug] = entry
		if entry.Project != "" && (entry.Kind == KindTask || entry.Kind == KindProject) {
			dependencies.members[entry.Project] = append(dependencies.members[entry.Project], entry.Slug)
		}
	}
	return dependencies
}

// WithForeign returns d judging each dependency on another hub's entry by record:
// met once the record holds the entry seen done.
func (d Dependencies) WithForeign(record ForeignRecord) Dependencies {
	d.foreign = record
	return d
}

// Pending returns the dependencies of task that are not met, in depends_on order, nil when every one is.
func (d Dependencies) Pending(task Task) []string {
	var pending []string
	for _, dep := range task.DependsOn {
		if !d.met(dep) {
			pending = append(pending, dep)
		}
	}
	return pending
}

// shown returns how a listing names the dependency dep:
// its slug, or for another hub's entry the shortname and handle the record gives it, such as `ten:T3`.
func (d Dependencies) shown(dep string) string {
	if _, _, foreign := ParseForeignRef(dep); foreign {
		return d.foreign.Shown(dep)
	}
	return dep
}

// shownPending returns the dependencies of task that are not met as a listing names them, in depends_on order.
func (d Dependencies) shownPending(task Task) []string {
	var shown []string
	for _, dep := range d.Pending(task) {
		shown = append(shown, d.shown(dep))
	}
	return shown
}

// met reports whether a dependency on slug is met.
// A project that is its own landing member, directly or through other projects, is not met.
func (d Dependencies) met(slug string) bool {
	return d.metBelow(slug, map[string]bool{})
}

// metBelow reports whether a dependency on slug is met, given the projects already being judged on the path to it.
// A hand edit can store a membership loop, which reads as not met instead of recursing without end.
func (d Dependencies) metBelow(slug string, judging map[string]bool) bool {
	if _, _, foreign := ParseForeignRef(slug); foreign {
		return d.foreign.Entries[slug].State == ForeignDone
	}
	entry, found := d.bySlug[slug]
	switch {
	case !found:
		return true
	case entry.Kind == KindNote:
		return isUserStep(entry) && isDone(entry)
	case isDone(entry):
		return true
	case entry.Kind != KindProject || entry.Beam || judging[slug]:
		return false
	}
	judging[slug] = true
	defer delete(judging, slug)
	members := d.members[slug]
	return len(members) > 0 && !slices.ContainsFunc(members, func(member string) bool { return !d.metBelow(member, judging) })
}

// waitsOn returns the slugs entry waits on: a project's landing members, and every other entry's depends_on.
func (d Dependencies) waitsOn(entry Task) []string {
	if entry.Kind == KindProject {
		return d.members[entry.Slug]
	}
	return entry.DependsOn
}

// WaitEdges returns the slugs each entry waits on, keyed by the entry's slug:
// a project's landing members, and every other entry's depends_on.
// The map and its slices are the caller's to extend.
func (d Dependencies) WaitEdges() map[string][]string {
	edges := make(map[string][]string, len(d.bySlug))
	for slug, entry := range d.bySlug {
		edges[slug] = slices.Clone(d.waitsOn(entry))
	}
	return edges
}

// Reaches reports whether from waits on to, directly or through other entries, over edges.
// An entry reaches itself.
func Reaches(edges map[string][]string, from, to string) bool {
	seen := map[string]bool{}
	pending := []string{from}
	for len(pending) > 0 {
		current := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if current == to {
			return true
		}
		if seen[current] {
			continue
		}
		seen[current] = true
		pending = append(pending, edges[current]...)
	}
	return false
}

// standsFor returns the entries a dependency on slug waits for.
// They are slug itself and, under a project, each landing member not yet done, at any depth.
func (d Dependencies) standsFor(slug string) []string {
	return d.standsForBelow(slug, map[string]bool{})
}

// standsForBelow returns the entries a dependency on slug waits for, given the projects already listed on the path to it.
// A project already on that path adds nothing, so a stored membership loop ends the walk.
func (d Dependencies) standsForBelow(slug string, listing map[string]bool) []string {
	if listing[slug] {
		return nil
	}
	listing[slug] = true
	defer delete(listing, slug)
	entries := []string{slug}
	for _, member := range d.members[slug] {
		if !d.met(member) {
			entries = append(entries, d.standsForBelow(member, listing)...)
		}
	}
	return entries
}

// overlap reports whether dependencies on a and b wait for a common entry.
func (d Dependencies) overlap(a, b string) bool {
	waitedForByB := d.standsFor(b)
	return slices.ContainsFunc(d.standsFor(a), func(slug string) bool { return slices.Contains(waitedForByB, slug) })
}

// checkCycle refuses entries in which the entry slug waits, directly or through others, on an entry that waits on itself.
// A project waits on its landing members, so a dependency on a project that one of them leads back to is a cycle.
// An action that is not done counts as waiting for every open front task of the prime too,
// and each open task it holds counts as waiting for the action.
// A cycle made of project membership alone passes, since another rule refuses it naming the project field to correct.
func checkCycle(entries []Task, slug string) error {
	dependencies := NewDependencies(entries)
	fronts := frontWaits(entries)
	stored := make(map[string][]string, len(entries))
	membership := make(map[string][]string, len(entries))
	for _, t := range entries {
		stored[t.Slug] = dependencies.waitsOn(t)
		if t.Kind == KindProject {
			membership[t.Slug] = dependencies.members[t.Slug]
		}
	}
	withFronts, withHolds, withBoth := maps.Clone(stored), maps.Clone(stored), maps.Clone(stored)
	for _, t := range entries {
		if t.Kind != KindAction || isDone(t) {
			continue
		}
		addWaits(withFronts, t.Slug, fronts...)
		addWaits(withBoth, t.Slug, fronts...)
		for _, held := range t.Holds {
			if isOpenTask(dependencies.bySlug[held]) {
				addWaits(withHolds, held, t.Slug)
				addWaits(withBoth, held, t.Slug)
			}
		}
	}
	hit, cyclic := findCycle(withBoth, slug)
	if !cyclic {
		return nil
	}
	if _, membershipOnly := findCycle(membership, slug); membershipOnly {
		return nil
	}
	if _, storedAlone := findCycle(stored, slug); storedAlone {
		return fmt.Errorf("cycle detected: %q -> %q", slug, hit)
	}
	if _, byFronts := findCycle(withFronts, slug); byFronts {
		return fmt.Errorf("cycle detected: %q -> %q, since an action waits for every open front task of the prime (%s): way forward: take out the dependency that leads from the front task to the action",
			slug, hit, strings.Join(fronts, ", "))
	}
	if _, byHolds := findCycle(withHolds, slug); byHolds {
		return fmt.Errorf("cycle detected: %q -> %q, since a task an action holds lands only after that action: way forward: take the task out of %s, or take out the dependency that leads from the action to the task",
			slug, hit, holdsKey)
	}
	return fmt.Errorf("cycle detected: %q -> %q, since an action waits for every open front task of the prime (%s) and a task it holds lands only after it: way forward: take the held task out of %s, or take out the dependency that leads from the front task to it",
		slug, hit, strings.Join(fronts, ", "), holdsKey)
}

// addWaits makes the entry from wait on each of to in edges, leaving the slice edges held for it unchanged.
func addWaits(edges map[string][]string, from string, to ...string) {
	edges[from] = slices.Concat(edges[from], to)
}

// findCycle walks adjacency depth-first from start and reports the first slug it meets again on its own path.
func findCycle(adjacency map[string][]string, start string) (string, bool) {
	const (
		onPath   = 1
		finished = 2
	)
	state := make(map[string]int, len(adjacency))
	var walk func(slug string) (string, bool)
	walk = func(slug string) (string, bool) {
		switch state[slug] {
		case finished:
			return "", false
		case onPath:
			return slug, true
		}
		state[slug] = onPath
		for _, next := range adjacency[slug] {
			if hit, cyclic := walk(next); cyclic {
				return hit, true
			}
		}
		state[slug] = finished
		return "", false
	}
	return walk(start)
}
