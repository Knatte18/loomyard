// `dependency.go` judges when a depends_on dependency is met, what a dependency on a project waits for,
// and which entries form a cycle.

package boardengine

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Dependencies judges depends_on dependencies over one set of board entries.
// A dependency is met once its entry is done.
// One on an entry the board no longer holds is never met, since only a project removed before it landed leaves one.
// A task, an action or a beam is done when its status is done;
// a beam's landing sets that status.
// A plain project is done when its status is done,
// or when it has a landing member and every landing member is done.
// A landing member is a task or a project whose project key names the project;
// a note never lands, so it holds no project open.
// A dependency on a note is met only once the note is promoted and landed.
// One on an operator step, a note of the user type, or on a setup step is met once the note is closed done.
// A dependency on another hub's entry is met once the board's record of those entries holds it seen done.
type Dependencies struct {
	bySlug  map[string]Task
	members map[string][]string
	// foreign is the record that judges each dependency on another hub's entry.
	// An empty one counts each pending.
	foreign ForeignRecord
}

// newDependencies returns a `Dependencies` for judging the dependencies among entries.
// Every dependency on another hub's entry counts as pending, since it holds no record of those entries.
func newDependencies(entries []Task) Dependencies {
	dependencies := Dependencies{bySlug: make(map[string]Task, len(entries)), members: map[string][]string{}}
	for _, entry := range entries {
		dependencies.bySlug[entry.Slug] = entry
		if entry.Project != "" && (entry.Kind == KindTask || entry.Kind == KindProject) {
			dependencies.members[entry.Project] = append(dependencies.members[entry.Project], entry.Slug)
		}
	}
	return dependencies
}

// withForeign returns d judging each dependency on another hub's entry by record:
// met once the record holds the entry seen done.
func (d Dependencies) withForeign(record ForeignRecord) Dependencies {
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

// RemovedWaitError is the error of an entry that waits on projects removed before they landed.
type RemovedWaitError struct {
	// Slug is the entry that waits.
	Slug string
	// Removed holds the slugs of the removed projects.
	Removed []string
}

// Error names the entry, the removed projects and what to do next.
func (e *RemovedWaitError) Error() string {
	return fmt.Sprintf("%q waits on %s, which was removed from the board without landing, so nothing ever ends the wait; "+
		"way forward: where the work holds without it, take it out with `lym board set-deps '{\"slug\":\"%s\",\"depends_on\":[<the other waits>]}'`, "+
		"where another entry does that work now, name that entry in its place, and otherwise remove %q",
		e.Slug, strings.Join(e.Removed, ", "), e.Slug, e.Slug)
}

// RemovedWait returns the error of a task that waits on projects removed before they landed.
// It is nil when task waits on none.
func (d Dependencies) RemovedWait(task Task) *RemovedWaitError {
	var removed []string
	for _, dep := range task.DependsOn {
		if d.removed(dep) {
			removed = append(removed, dep)
		}
	}
	if len(removed) == 0 {
		return nil
	}
	return &RemovedWaitError{Slug: task.Slug, Removed: removed}
}

// removed reports whether dep names an entry of this board that the board no longer holds.
func (d Dependencies) removed(dep string) bool {
	_, _, foreign := ParseForeignRef(dep)
	_, held := d.bySlug[dep]
	return !foreign && !held
}

// shown returns the name under which dependency `dep` is shown:
// its slug, or for another hub's entry the shortname and handle the record gives it, such as `ten:T3`.
// A project removed before it landed is marked so.
func (d Dependencies) shown(dep string) string {
	if _, _, foreign := ParseForeignRef(dep); foreign {
		return d.foreign.Shown(dep)
	}
	if d.removed(dep) {
		return dep + " (removed without landing)"
	}
	return dep
}

// endsUnlanded reports whether a removal of entry from entries takes a project off the board before it landed.
func endsUnlanded(entries []Task, entry Task) bool {
	return entry.Kind == KindProject && !newDependencies(entries).met(entry.Slug)
}

// shownPending returns the dependencies of task that are not met, in depends_on order.
// Each is named by its slug, another hub's entry by its depends_on value, such as `ten:standing-approval`.
// A dependency that is gone, unread or removed before it landed is marked so.
func (d Dependencies) shownPending(task Task) []string {
	var shown []string
	for _, dep := range d.Pending(task) {
		if _, _, foreign := ParseForeignRef(dep); foreign {
			shown = append(shown, dep+d.foreign.mark(dep))
			continue
		}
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
// A membership loop in the stored entries reads as not met.
func (d Dependencies) metBelow(slug string, judging map[string]bool) bool {
	if _, _, foreign := ParseForeignRef(slug); foreign {
		return d.foreign.Entries[slug].State == ForeignDone
	}
	entry, found := d.bySlug[slug]
	switch {
	case !found:
		return false
	case entry.Kind == KindNote:
		return (isUserStep(entry) || IsSetupStep(entry)) && isDone(entry)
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
// A project already on that path adds nothing, so a stored membership loop contributes nothing more.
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

// checkCycle returns an error when a cycle is reachable from `slug` over what entries wait on, and nil otherwise.
// A project waits on its landing members, so a dependency on a project that one of them leads back to closes a cycle.
// An action that is not done counts as waiting for every open front task of the prime too,
// and each open task it holds counts as waiting for the action.
// A cycle made of project membership alone returns nil,
// since another rule refuses it, naming the project field to correct.
func checkCycle(entries []Task, slug string) error {
	dependencies := newDependencies(entries)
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

// findCycle returns the first slug at which a cycle reachable from start closes, and reports whether one is reachable.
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
