// merge.go — what a merge carries from the entries it removes onto the entry it upserts:
// the outsider mark, the issues, the creation date, the project, and each wait and project order naming a removed slug.
// It also holds the refusal of a merge that removes a project a surviving entry still names.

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
	dependencies := NewDependencies(standing)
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
