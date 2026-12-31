// merge.go — what a merge carries from the entries it removes onto the entry it upserts:
// the outsider mark, the issues, the dossiers, the handles, the creation date and the project.
// A merge also carries each wait, hold and order naming a removed slug.
// It also holds the refusal of a merge that removes a project a surviving entry still names.
// It holds the refusal of a merge that would end an action's hold on open work too.

package boardengine

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// anyOutsiderText reports whether an entry the store holds under one of slugs carries the outsider mark.
func (s *Store) anyOutsiderText(slugs []string) bool {
	for _, t := range s.tasks {
		if t.OutsiderText && slices.Contains(slugs, t.Slug) {
			return true
		}
	}
	return false
}

// carriedIssues returns own followed by the issues of each removeSlugs entry, in removeSlugs order.
// A number already present is not added again,
// and a slug that matches nothing adds nothing.
func (s *Store) carriedIssues(own []int, removeSlugs []string) []int {
	carried := slices.Clone(own)
	for _, slug := range removeSlugs {
		for _, t := range s.tasks {
			if t.Slug != slug {
				continue
			}
			for _, n := range t.Issues {
				if !slices.Contains(carried, n) {
					carried = append(carried, n)
				}
			}
		}
	}
	return carried
}

// carriedDossiers returns the dossiers the entry into names after a merge that removes removeSlugs.
// They are own, then in removeSlugs order each removed dossier and the dossiers each removed entry names.
// Each is named once, and into never names itself.
func (s *Store) carriedDossiers(into string, own, removeSlugs []string) []string {
	carried := slices.Clone(own)
	for _, slug := range removeSlugs {
		removed, _ := s.GetTask(slug)
		named := removed.Dossiers
		if IsDossier(removed.Kind, removed.Labels) {
			named = append([]string{slug}, named...)
		}
		for _, dossier := range named {
			if dossier != into && !slices.Contains(carried, dossier) {
				carried = append(carried, dossier)
			}
		}
	}
	return carried
}

// carriedHandles returns the former handles a merge that removes removeSlugs adds to the entry into.
// They are the handle and the former handles of each removed entry, in removeSlugs order.
// The handle of into itself is left out.
func (s *Store) carriedHandles(into string, removeSlugs []string) []string {
	var carried []string
	for _, slug := range removeSlugs {
		removed, _ := s.GetTask(slug)
		if removed.Handle != "" && slug != into {
			carried = append(carried, removed.Handle)
		}
		carried = append(carried, removed.FormerHandles...)
	}
	return carried
}

// oldestCreated returns the earliest known creation time among own and the removeSlugs entries, zero when none is known.
func (s *Store) oldestCreated(own time.Time, removeSlugs []string) time.Time {
	oldest := own
	for _, t := range s.tasks {
		if !slices.Contains(removeSlugs, t.Slug) || t.Created.IsZero() {
			continue
		}
		if oldest.IsZero() || t.Created.Before(oldest) {
			oldest = t.Created
		}
	}
	return oldest
}

// firstRemovedProject returns the project of the first entry in removeSlugs that the store holds.
// It returns "" when that entry names no project, or when the store holds none of them.
func (s *Store) firstRemovedProject(removeSlugs []string) string {
	for _, slug := range removeSlugs {
		if removed, held := s.GetTask(slug); held {
			return removed.Project
		}
	}
	return ""
}

// checkRemovedProjectsUnnamed refuses a merge that removes a project while a surviving entry still names it in project.
// The upserted entry counts as surviving under its own slug.
func (s *Store) checkRemovedProjectsUnnamed(projected []Task, incoming Task, removeSlugs []string) error {
	for _, slug := range removeSlugs {
		removed, held := s.GetTask(slug)
		if !held || removed.Kind != KindProject || slug == incoming.Slug {
			continue
		}
		var members []string
		for _, t := range projected {
			if t.Slug != incoming.Slug && t.Project == slug {
				members = append(members, t.Slug)
			}
		}
		if incoming.Project == slug {
			members = append(members, incoming.Slug)
		}
		if len(members) > 0 {
			return fmt.Errorf("cannot remove project %q: %s still name it in project: move them to another project, or drop their project, with `lym board upsert` first", slug, strings.Join(members, ", "))
		}
	}
	return nil
}

// mergeOrders rewrites each order naming a removed slug to name into once, in place of the first removed slug.
// An upserted slug that also appears in removeSlugs is not removed, so an order naming it keeps it.
func (s *Store) mergeOrders(removeSlugs []string, into string) {
	for i := range s.tasks {
		s.tasks[i].Order = mergedSlugs(s.tasks[i].Order, removeSlugs, into)
	}
}

// moveWaits rewrites the depends_on of the entries of tasks as a merge that removes removeSlugs and keeps into does.
// standing holds the entries before the merge.
// A wait on a removed entry becomes one on into, named once, and a wait already met is dropped instead.
// The entry into itself loses its waits on the removed entries, so it never waits on itself.
// A done entry and a running action keep their depends_on as it is.
// The old depends_on slices are left unchanged.
func moveWaits(tasks, standing []Task, removeSlugs []string, into string) {
	dependencies := newDependencies(standing)
	// A slug the board does not hold names no entry this merge removes.
	removed := slices.DeleteFunc(slices.Clone(removeSlugs), func(slug string) bool {
		_, held := dependencies.bySlug[slug]
		return !held
	})
	var met, unmet []string
	for _, slug := range removed {
		switch {
		case !dependencies.met(slug):
			unmet = append(unmet, slug)
		case slug != into:
			met = append(met, slug)
		}
	}
	for i, t := range tasks {
		switch {
		case t.Slug == into:
			tasks[i].DependsOn = slices.DeleteFunc(slices.Clone(t.DependsOn), func(slug string) bool { return slices.Contains(removed, slug) })
		case !isDone(t) && !isRunningAction(t):
			// A met wait goes now: removing a project's members first would leave the project reading as unmet.
			tasks[i].DependsOn = slices.DeleteFunc(slices.Clone(mergedSlugs(t.DependsOn, unmet, into)), func(slug string) bool {
				return slices.Contains(met, slug)
			})
		}
	}
}

// moveHolds rewrites the holds of the actions of tasks as a merge that removes removeSlugs and keeps into does.
// standing holds the entries before the merge.
// A hold on a removed open task becomes one on into, named once, also under a running action.
// A done action and the entry into itself keep their holds as they are.
// The old holds slices are left unchanged.
func moveHolds(tasks, standing []Task, removeSlugs []string, into string) {
	removedOpen := removedOpenTasks(standing, removeSlugs, into)
	for i, t := range tasks {
		if t.Kind == KindAction && !isDone(t) && t.Slug != into {
			tasks[i].Holds = mergedSlugs(t.Holds, removedOpen, into)
		}
	}
}

// removedOpenTasks returns the slugs of removeSlugs that name an open task of standing, leaving out into.
func removedOpenTasks(standing []Task, removeSlugs []string, into string) []string {
	bySlug := tasksBySlug(standing)
	return slices.DeleteFunc(slices.Clone(removeSlugs), func(slug string) bool { return slug == into || !isOpenTask(bySlug[slug]) })
}

// checkMovedHolds refuses a merge when an action it leaves holds a removed open task and cannot hold the kept entry.
// An action can hold the kept entry into when that is an open task and no front task.
// standing holds the entries before the merge and after those it leaves.
func checkMovedHolds(standing, after []Task, removeSlugs []string, into string) error {
	left := tasksBySlug(after)
	if kept := left[into]; isOpenTask(kept) && !kept.Front {
		return nil
	}
	for _, slug := range removedOpenTasks(standing, removeSlugs, into) {
		for _, action := range HoldingActions(standing, slug) {
			if _, survives := left[action.Slug]; !survives || action.Slug == into {
				continue
			}
			return fmt.Errorf("cannot merge %q into %q: action %q holds the landing of %q, and %q is no open task the action can hold in its place: "+
				"way forward: merge %q into an open task that is no front task, take it out of %s on the action with `lym board upsert` first, or merge once the action is done",
				slug, into, action.Slug, slug, into, slug, holdsKey)
		}
	}
	return nil
}

// mergedSlugs returns the list a merge that removes removeSlugs and keeps into leaves of slugs.
// A list naming a removed slug names into once, in place of the first removed slug;
// a list naming none is returned as it is.
// A slug of removeSlugs equal to into is not removed.
func mergedSlugs(slugs, removeSlugs []string, into string) []string {
	removed := slices.DeleteFunc(slices.Clone(removeSlugs), func(slug string) bool { return slug == into })
	if !slices.ContainsFunc(slugs, func(slug string) bool { return slices.Contains(removed, slug) }) {
		return slugs
	}
	placed := slices.Contains(slugs, into)
	var merged []string
	for _, slug := range slugs {
		switch {
		case !slices.Contains(removed, slug):
			merged = append(merged, slug)
		case !placed:
			merged = append(merged, into)
			placed = true
		}
	}
	return merged
}
